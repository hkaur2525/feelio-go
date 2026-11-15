# Insights: SQL Queries and Logic over the Knowledge Graph

Status: reflects the code as of this writing. Audience: engineers reviewing or extending the parent dashboard "insights" feature.

Source of truth (read these when this doc and the code disagree):

| Concern | File |
|---|---|
| Schema | `migrations/0005_kg_graph.up.sql`, `0004_kg_extraction.up.sql` (`kg_claims`), `0007_kg_forget.up.sql` |
| Read queries (ranking, neighbours, timelines, surges) | `internal/memory/kg/read.go` |
| Write queries (upsert, mention log, recompute, prune) | `internal/memory/kg/write.go` |
| Entity resolution (pgvector) | `internal/memory/kg/resolver.go` |
| Ontology (labels, relations, taxonomies) | `internal/memory/kg/ontology.go` |
| Dashboard service (composes the queries) | `internal/memory/insights/insights.go`, `forget.go` |
| HTTP layer | `internal/api/insights.go` |
| Memory card (agent briefing) reader | `internal/memory/card/builder.go` |

---

## 1. Overview

Each child (`family_members.id`) has a private temporal knowledge graph in PostgreSQL:

- `kg_nodes`: entities (people, emotions, themes, ...).
- `kg_edges`: typed relationships between two nodes.
- `kg_node_mentions_log` / `kg_edge_mentions_log`: append-only history, one row per entity per call.
- `kg_node_aliases`: alternate names that resolve to a node.

The dashboard never scans transcripts. All insights are computed in SQL from the nodes, edges and mention logs, plus `kg_claims` for the "explain" trail and `calls`, `extraction_runs`, `kg_jobs` for the overview counters.

Key design properties that every query relies on:

1. Tenant isolation. Every table carries `family_member_id`, and every query filters on it. Edges reference nodes by composite FK `(node_id, family_member_id)`, so an edge cannot join two children's nodes. Joins repeat `AND x.family_member_id = y.family_member_id`.
2. Session-based counting. The log has `UNIQUE (node_id, call_id)` and `UNIQUE (edge_id, call_id)`. One log row = one session. `COUNT(*)` over log rows = number of sessions, and `SUM(count_in_call)` = raw mentions.
3. Counters on `kg_nodes`/`kg_edges` are derived caches. They are rebuilt from the log (section 6). Ranking queries read the log directly, not the counters.
4. Inference level. Edge mentions carry `stated | observed | inferred`. Only `stated` and `observed` are agent-safe. Parent-facing insights include `inferred` and label it as such.

```mermaid
flowchart LR
    A[calls + transcript] --> B[extraction: claims + graph]
    B --> C[(kg_claims)]
    B --> D[(kg_nodes / kg_edges)]
    B --> E[(node / edge mentions_log)]
    E -->|RecomputeNodes/Edges| D
    E --> F[kg read.go queries]
    D --> F
    F --> G[insights.Service]
    G --> H[HTTP /insights/memberID/...]
    F --> I[card.Builder: agent-safe only]
```

---

## 2. Data model (the parts the queries use)

### 2.1 `kg_nodes`

| Column | Notes |
|---|---|
| `id`, `family_member_id` | PK, tenant key. `UNIQUE (id, family_member_id)` is the FK target. |
| `label` | One of `SELF, PERSON, PLACE, ACTIVITY, EMOTION, SITUATION, TRIGGER, COPING_STRATEGY, NEED, THEME` (CHECK). |
| `canonical_key` | Normalised identity. `UNIQUE (family_member_id, label, canonical_key)`. |
| `name`, `description` | Display text. First wording wins. |
| `embedding vector(768)`, `embedding_model` | Only for open labels. Both NULL or both set (CHECK). |
| `total_mentions`, `distinct_sessions`, `first_seen`, `last_seen` | Derived from the node mention log. |

Indexes: `(family_member_id, label)`, `(family_member_id, last_seen DESC)`, HNSW on `embedding` with `vector_cosine_ops` (`m=16, ef_construction=64`).

### 2.2 `kg_edges`

| Column | Notes |
|---|---|
| `source_id`, `target_id`, `relation` | `UNIQUE (family_member_id, source_id, target_id, relation)`, `CHECK (source_id <> target_id)`. |
| `relation` | One of 13 values (CHECK), for example `FEELS_ABOUT`, `TRIGGERED_BY`, `HELPS_WITH`. |
| `total_occurrences`, `distinct_sessions`, `first_seen`, `last_seen` | Derived from the edge mention log. |
| `inference_level` | Strongest level seen across sessions (stated > observed > inferred). |
| `confidence` | Mean confidence across mentions. |
| `is_active` | Filter in every read query. No code path in the repo currently sets it to `false`, so today it is always `true`. |

Indexes: partial `(family_member_id, source_id) WHERE is_active`, partial `(family_member_id, target_id) WHERE is_active`, `(family_member_id, last_seen DESC)`.

### 2.3 Mention logs

`kg_node_mentions_log(node_id, call_id, mentioned_at, count_in_call, extraction_run_id)` and `kg_edge_mentions_log(edge_id, call_id, mentioned_at, count_in_call, evidence_snippet, claim_keys text[], inference_level, confidence, extraction_run_id)`.

`mentioned_at` is the call start time. Indexes: `(family_member_id, mentioned_at DESC)`, `(node_id|edge_id, mentioned_at DESC)`, `(call_id)`.

### 2.4 Ontology rules (enforced in Go, not SQL)

Which labels a relation may connect (`relationRules` in `ontology.go`) is checked in Go. Closed taxonomies (`EMOTION`, `COPING_STRATEGY`, `NEED`) are resolved by key only. `PERSON` is alias-only (never vector matched), because names such as "Sam" and "Sara" embed close together.

---

## 3. Shared building blocks

### 3.1 Recency-decayed weight

Used by `TopNodes`, `TopEdges` and `Neighbors`. One point per session (one log row), discounted exponentially by age:

```sql
SUM(exp(-$lambda * GREATEST(EXTRACT(EPOCH FROM ($now - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
```

- `lambda` = `DefaultLambda` = 0.03 per day, so the half-life is ln(2)/0.03, about 23 days.
- `GREATEST(..., 0)` clamps future-dated mentions to age 0 (weight 1, never above 1).
- Because it sums over log rows, repeated mentions inside one call do not inflate the score. Only distinct sessions do.
- Ties are broken by `last_seen DESC`.

Worked example: a node seen in 3 sessions at ages 0, 23 and 46 days scores about 1 + 0.5 + 0.25 = 1.75. A node seen in one session today scores 1.0.

### 3.2 `RankParams` (parameters shared by ranking queries)

| Field | Effect in SQL |
|---|---|
| `Labels` | Nodes: `n.label = ANY(...)`. Edges: source label OR target label matches. Empty array means no filter (`cardinality($x::text[]) = 0 OR ...`). |
| `Relations` | Edges only: `e.relation = ANY(...)`. |
| `Lambda` | Decay rate, default 0.03. |
| `Now` | Reference time, default `time.Now().UTC()`. Services inject it for testability. |
| `Since` | `m.mentioned_at >= since`. Zero means epoch (avoids a NULL parameter). |
| `AgentSafeOnly` | Adds `m.inference_level <> 'inferred'` (edges only). |
| `Limit` | 1..500, default 50. |

### 3.3 Column lists

`nodeCols` selects node counters. `edgeCols` selects the edge plus both end nodes' `label, canonical_key, name` (`s.*` = source, `t.*` = target). Display names for closed-taxonomy labels are derived from the key in Go (`kg.DisplayName`, for example `left_out` becomes "left out"), not from `name`.

---

## 4. Read queries

### 4.1 `TopNodes` (`kg.TopNodes`)

Ranks a child's nodes by decayed session weight.

```sql
SELECT n.id, n.family_member_id, n.label, n.canonical_key, n.name, n.description,
       n.total_mentions, n.distinct_sessions, n.first_seen, n.last_seen,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($4::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
WHERE n.family_member_id = $1
  AND (cardinality($2::text[]) = 0 OR n.label = ANY($2::text[]))
  AND m.mentioned_at >= $5::timestamptz
GROUP BY n.id
ORDER BY w DESC, n.last_seen DESC
LIMIT $6
```

Parameters: `$1` member, `$2` labels, `$3` lambda, `$4` now, `$5` since, `$6` limit.

Notes for review:

- `GROUP BY n.id` selects other `n.*` columns. This is valid because `id` is the primary key.
- The weight is windowed by `Since`, but the returned `total_mentions`, `distinct_sessions`, `first_seen`, `last_seen` are all-time counters. A node shown in a 90-day view can therefore display all-time session counts.
- Inner join: nodes with no mention rows (inside the window) never appear.
- Used by: Overview lists, Network nodes, People, Coping strategies, Themes, and ingest `knownNodes` (hands the LLM the child's top open-label nodes for consistent naming).

### 4.2 `TopEdges` (`kg.TopEdges`)

```sql
SELECT <edgeCols>,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($4::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active
  AND (cardinality($2::text[]) = 0 OR s.label = ANY($2::text[]) OR t.label = ANY($2::text[]))
  AND (cardinality($7::text[]) = 0 OR e.relation = ANY($7::text[]))
  AND m.mentioned_at >= $5::timestamptz
  AND (NOT $8::boolean OR m.inference_level <> 'inferred')
GROUP BY e.id, s.id, t.id
ORDER BY w DESC, e.last_seen DESC
LIMIT $6
```

Parameters: `$1` member, `$2` labels, `$3` lambda, `$4` now, `$5` since, `$6` limit, `$7` relations, `$8` agent-safe flag.

Notes for review:

- The label filter matches if either end has the label (OR), not both.
- With `AgentSafeOnly`, `inferred` log rows are excluded from the weight. An edge with only inferred rows drops out. An edge with mixed rows stays, but `e.inference_level` and `e.confidence` on the returned row are the edge-level aggregates (which may be `stated`/`observed` driven), not recomputed over the filtered rows.
- Callers:
  - Network: no filters, limit 120 by default (max 400).
  - Coping: `Relations = [HELPS_WITH]`, limit 30.
  - Memory card: `Relations = agentRelations` (SUPPORTED_BY, ENJOYS, COPES_WITH, HELPS_WITH, CONFLICT_WITH, WORRIES_ABOUT, DISLIKES, FEELS_ABOUT, TRIGGERED_BY), `AgentSafeOnly = true`, `Since = now - 180d`, limit 60.

### 4.3 `Neighbors` (`kg.Neighbors`)

Existence check first (tenant guard), then the edges touching the anchor node.

```sql
-- tenant guard
SELECT EXISTS (SELECT 1 FROM kg_nodes WHERE id = $1 AND family_member_id = $2)
```

```sql
SELECT <edgeCols>,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($4::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w,
       CASE WHEN e.source_id = $2 THEN 'out' ELSE 'in' END AS dir
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active AND (e.source_id = $2 OR e.target_id = $2)
  AND (NOT $6::boolean OR m.inference_level <> 'inferred')
GROUP BY e.id, s.id, t.id
ORDER BY w DESC, e.last_seen DESC
LIMIT $5
```

Notes: `dir` is `out` when the anchor is the source, `in` otherwise. There is no `Since` filter, so this is all-time history, decayed. The `source_id <> target_id` CHECK means the CASE is unambiguous. Used by Node detail (limit 20) and People (limit 6 per person, so up to N+1 queries for N people).

### 4.4 Single-entity timeline (`NodeTimeline`, `EdgeTimeline`)

One shared function with table and column names from two fixed call sites (never user input). The bucket is validated against an allowlist `day | week | month` and passed as a bound parameter to `date_trunc`.

```sql
SELECT EXISTS (SELECT 1 FROM <kg_nodes|kg_edges> WHERE id = $1 AND family_member_id = $2);  -- tenant guard

SELECT date_trunc($3, mentioned_at) AS bucket, COUNT(*)::int, SUM(count_in_call)::int
FROM <kg_node_mentions_log|kg_edge_mentions_log>
WHERE family_member_id = $1 AND <node_id|edge_id> = $2 AND mentioned_at >= $4::timestamptz
GROUP BY 1 ORDER BY 1
```

Output per bucket: `sessions` (log rows) and `mentions` (sum of in-call counts). Empty buckets are not returned (no `generate_series` gap fill), so the client must fill gaps. `EdgeTimeline` exists in `kg` but is not currently wired into any insights endpoint.

### 4.5 `LabelTimeline` (emotion trend and similar)

One query that returns the history for the top-N nodes of a label.

```sql
WITH top AS (
    SELECT n.id, n.canonical_key, n.name, COUNT(*) AS sessions
    FROM kg_nodes n
    JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
    WHERE n.family_member_id = $1 AND n.label = $2 AND m.mentioned_at >= $4::timestamptz
    GROUP BY n.id
    ORDER BY sessions DESC, n.name
    LIMIT $5
)
SELECT t.id, t.canonical_key, t.name, date_trunc($3, m.mentioned_at) AS bucket,
       COUNT(*)::int, SUM(m.count_in_call)::int
FROM top t
JOIN kg_node_mentions_log m ON m.node_id = t.id AND m.family_member_id = $1 AND m.mentioned_at >= $4::timestamptz
GROUP BY t.id, t.canonical_key, t.name, t.sessions, 4
ORDER BY t.sessions DESC, t.name, 4
```

Logic:

- `top` picks the N nodes of the label with the most sessions in the window. This ranking is by raw session count, not decayed weight.
- The outer query buckets each chosen node's mentions.
- Go groups consecutive rows by node id into `LabelSeries{Points[]}`. This relies on the `ORDER BY t.sessions DESC, t.name, 4` keeping each node's rows contiguous. Two nodes with equal sessions and equal name would interleave, which cannot occur in practice because `name` is unique per label for closed taxonomies, but is worth knowing.
- Label and bucket are validated (`ValidLabel`, `ValidBucket`). Limit is clamped to 1..50, default 10.
- The service defaults: label `EMOTION`, bucket `week`, window `days` clamped 7..730 (default 90).

### 4.6 `Surges` (unusual increase detection)

Finds edges that came up in many more sessions recently than their own history suggests.

Go computes:

```
recentFrom    = now - RecentDays
baseFrom      = now - BaselineDays          (BaselineDays defaults to RecentDays + 30)
baselineWeeks = (BaselineDays - RecentDays) / 7
```

Defaults: `RecentDays = 7`, `MinSessions = 2`, `Factor = 2`, `Limit = 20`.

```sql
SELECT <edgeCols>, 0::float8,
       COUNT(*) FILTER (WHERE m.mentioned_at >= $2)::int AS recent,
       (COUNT(*) FILTER (WHERE m.mentioned_at < $2 AND m.mentioned_at >= $3))::float8 / $4::float8 AS baseline
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active AND m.mentioned_at >= $3 AND m.mentioned_at <= $7
  AND (NOT $8::boolean OR m.inference_level <> 'inferred')
GROUP BY e.id, s.id, t.id
HAVING COUNT(*) FILTER (WHERE m.mentioned_at >= $2) >= $5
   AND COUNT(*) FILTER (WHERE m.mentioned_at >= $2)::float8
       > $6::float8 * ((COUNT(*) FILTER (WHERE m.mentioned_at < $2 AND m.mentioned_at >= $3))::float8 / $4::float8)
ORDER BY COUNT(*) FILTER (WHERE m.mentioned_at >= $2)::float8
         / GREATEST((COUNT(*) FILTER (WHERE m.mentioned_at < $2 AND m.mentioned_at >= $3))::float8 / $4::float8, 0.25) DESC
LIMIT $9
```

Parameters: `$1` member, `$2` recentFrom, `$3` baseFrom, `$4` baselineWeeks, `$5` MinSessions, `$6` Factor, `$7` now, `$8` agent-safe flag, `$9` limit.

Definitions:

- `recent` = sessions in `[recentFrom, now]`.
- `baseline` = sessions per week in `[baseFrom, recentFrom)`.
- Included when `recent >= MinSessions` and `recent > Factor * baseline`.
- Ranked by `recent / max(baseline, 0.25)`. The floor of 0.25 sessions per week stops a zero baseline from producing infinite scores. The same floor is applied in Go to fill `Surge.Factor`.

Worked example (defaults): an edge with 3 sessions this week and 2 sessions over the previous 30 days has baseline `2 / (30/7) = 0.467`. Threshold is `2 * 0.467 = 0.93`. 3 > 0.93, so it surges, with factor `3 / 0.467 = 6.4`.

Notes for review:

- Edges with no baseline (new edges) qualify whenever `recent >= 2`, since `x > 0` holds. The doc comment calls these "new".
- The `HAVING` comparison uses the raw baseline, while the `ORDER BY` and displayed `Factor` use the 0.25 floor. The floor only lowers the displayed factor for very small baselines (below 0.25 per week), where dividing by the raw value would give a larger number. Example: recent=2, baseline=0.1 passes the filter (2 > 0.2) and displays a factor of 2 / 0.25 = 8 instead of 20. For baselines of 0.25 or more the filter and the rank agree. Reviewers should be aware the filter and the rank use slightly different baselines.
- `0::float8` stands in for the decayed weight column so the scan list matches `scanEdgeStat`. Surge items always have `weight = 0`.
- The service clamps `RecentDays` to 3..30 (default 7). The Overview calls with defaults and `Limit = 5`.
- No `Since` index is used beyond `(edge_id, mentioned_at DESC)` and `(family_member_id, mentioned_at DESC)`. The query scans a bounded time window per member.

### 4.7 Point lookups and counts

| Function | SQL |
|---|---|
| `GetNode` | `SELECT <nodeCols> FROM kg_nodes n WHERE n.id = $1 AND n.family_member_id = $2` |
| `GetEdge` | `edgeCols` joined to both end nodes, `WHERE e.id = $1 AND e.family_member_id = $2` (no `is_active` filter, weight returned as 0) |
| `CountNodesByLabel` | `SELECT label, count(*)::int FROM kg_nodes WHERE family_member_id = $1 GROUP BY label` |

`Node()` in the service builds an `Item` from `GetNode` with no weight (`Weight = 0`). It is only a header for the node page.

### 4.8 Overview session counters (non-graph tables)

```sql
SELECT count(*)::int,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM extraction_runs r
                                      WHERE r.call_id = c.id AND r.status = 'completed'))::int,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM kg_jobs j
                                      WHERE j.call_id = c.id AND j.job_type = 'extract_call'
                                        AND j.status IN ('queued', 'running')))::int,
       max(c.started_at)
FROM calls c WHERE c.family_member_id = $1 AND c.status = 'completed'
```

Returns `sessions`, `analyzed_sessions`, `pending_sessions`, `last_session_at`. "Pending" intentionally means a job is queued or running. Skipped calls or calls whose job gave up are not pending, otherwise the dashboard would poll forever.

### 4.9 Explain edge trail (`ExplainEdge`)

Answers "why does the graph say this?". Three steps:

1. `GetEdge` (tenant guard, edge header).
2. Latest 20 sessions for the edge:

```sql
SELECT m.call_id, m.extraction_run_id, m.mentioned_at, m.inference_level,
       m.confidence::float8, m.evidence_snippet, m.claim_keys
FROM kg_edge_mentions_log m
WHERE m.edge_id = $1 AND m.family_member_id = $2
ORDER BY m.mentioned_at DESC LIMIT 20
```

3. For each occurrence with claim keys, fetch the claims of that same extraction run:

```sql
SELECT claim_key, claim_text, inference_level, evidence
FROM kg_claims
WHERE extraction_run_id = $1 AND family_member_id = $2 AND claim_key = ANY($3::text[])
ORDER BY priority_rank
```

`claim_key` is only unique per run (`UNIQUE (extraction_run_id, claim_key)`), so the run id is required to resolve it. `evidence` is JSONB `[{"quote","role"}]`, parsed into short quotes in Go. `evidence_snippet` is blanked by the retention job (`UPDATE kg_edge_mentions_log SET evidence_snippet = '' WHERE mentioned_at < now() - interval`), so older occurrences may show no snippet.

Note: step 3 is a query per occurrence (up to 20), an N+1 pattern. It is acceptable at the 20 cap but can be collapsed into one query with `extraction_run_id = ANY(...)`.

---

## 5. How the service composes the queries

| Endpoint (under `/insights/{memberID}`) | Service method | Queries |
|---|---|---|
| `GET /` | `Overview` | 4.8, `CountNodesByLabel`, five `TopNodes`, `Surges` |
| `GET /network` | `Network` | `TopNodes` (default 60, max 200), `TopEdges` (default 120, max 400) |
| `GET /trend` | `Trend` | `LabelTimeline` |
| `GET /people` | `People` | `TopNodes(PERSON)` then `Neighbors` each |
| `GET /coping` | `Coping` | `TopNodes(COPING_STRATEGY)`, `TopEdges(HELPS_WITH)` |
| `GET /themes` | `Themes` | `TopNodes(THEME, SITUATION, TRIGGER)` limit 40, split in Go |
| `GET /surges` | `Surges` | `Surges` |
| `GET /nodes/{id}` | `Node` | `GetNode`, `NodeTimeline`, `Neighbors` |
| `GET /edges/{id}/explain` | `ExplainEdge` | 4.9 |
| `POST /calls/{id}/extract` | `RequeueCall` | ownership `EXISTS` on `calls`, then enqueue `extract_call` job |
| `DELETE /nodes/{id}` | `ForgetNode` | section 7 |
| `DELETE /` | `ClearMemory` | section 7 |

Overview list definitions (window `Window` = 90 days via `Since`, decayed ranking):

| Field | Labels | Limit |
|---|---|---|
| `emotions` | `EMOTION` | 8 |
| `people` | `PERSON` | 8 |
| `themes` | `THEME, SITUATION, TRIGGER` | 8 |
| `coping` | `COPING_STRATEGY` | 6 |
| `needs` | `NEED` | 6 |
| `surges` | edges | 5 |

Go-side logic that is not in SQL:

- `Item.New`: `now - first_seen < 14 days`.
- Themes split: `Recurring` when `distinct_sessions >= 2`, else `New` when first seen within 14 days. Items matching neither are dropped. Note this uses all-time `distinct_sessions`.
- Network: nodes and edges are fetched independently, then only edges whose both ends are in the returned node set are kept. A strong edge can be dropped if one end is outside the node top-N.
- Parameter clamping through `clampInt(v, lo, hi, def)` (0 means default). Bucket values are validated at the HTTP layer and in `kg` (`ValidBucket`).
- Authorisation. The API verifies the signed-in parent owns `memberID` (`GetFamilyMember` with `OwnerID`). A non-owner gets the same 404 as a missing child. The insights package itself only scopes by `family_member_id`.

Display rules: inferred items are returned with `inference = "inferred"`, and are labelled as interpretations in the UI. Results are observations, not diagnoses.

---

## 6. Write path that feeds the insights

All of this runs inside a transaction per call (`kg.InTx`), after an embedding step done outside the transaction (`Resolver.Prepare`).

### 6.1 Entity resolution (`Resolver.Resolve`)

Order for each extracted entity:

1. Exact key: `kg_nodes` by `(member, label, canonical_key)`.
2. Alias: `kg_node_aliases` joined to `kg_nodes` by `(member, label, alias_key)`.
3. Vector (open labels except `PERSON`): nearest neighbour of the same member, label and embedding model.

```sql
SELECT id, canonical_key, name, 1 - (embedding <=> $1::text::vector) AS similarity
FROM kg_nodes
WHERE family_member_id = $2 AND label = $3 AND embedding_model = $4 AND embedding IS NOT NULL
ORDER BY embedding <=> $1::text::vector
LIMIT 1
```

   A match requires `similarity >= threshold(label)`. If pgvector is 0.8 or newer, `SELECT set_config('hnsw.iterative_scan', 'relaxed_order', true)` is set for the transaction, so the filtered HNSW scan still returns rows. On older versions it logs a warning and may miss a match (the entity is created as new).
4. Batch: cosine similarity in Go against entities newly created earlier in the same call.
5. New.

`SELF`, `EMOTION`, `COPING_STRATEGY` and `NEED` never use vectors. They map to fixed taxonomy keys (with synonyms), and an unknown emotion word is dropped (`ErrUnresolvable`).

### 6.2 Upserts and log writes

| Step | Behaviour |
|---|---|
| `UpsertNode` | `INSERT ... ON CONFLICT (family_member_id, label, canonical_key) DO UPDATE`: keeps the first `name`, fills `description` only if empty, `COALESCE`s the embedding (set once), touches `updated_at`. Counters untouched. |
| `AddAlias` | `ON CONFLICT (family_member_id, label, alias_key) DO NOTHING`. |
| `UpsertEdge` | `ON CONFLICT (family_member_id, source_id, target_id, relation) DO UPDATE SET is_active = true`. Counters untouched. |
| `AddNodeMention` | `ON CONFLICT (node_id, call_id)`: adds `count_in_call`, replaces `extraction_run_id`. |
| `AddEdgeMention` | `ON CONFLICT (edge_id, call_id)`: adds counts, keeps first non-empty snippet, unions `claim_keys` (sorted, deduped), keeps the strongest `inference_level` and the higher `confidence`. |

### 6.3 Re-extraction and counter rebuild

Re-running a call is idempotent:

1. `ClearCall` deletes that call's rows from both logs (`DELETE ... RETURNING` in a CTE) and returns the affected node and edge ids.
2. The pipeline writes the new mentions.
3. `RecomputeNodes` and `RecomputeEdges` rebuild counters from the log for the affected ids:

```sql
-- nodes
UPDATE kg_nodes n SET total_mentions = s.total, distinct_sessions = s.sessions,
       first_seen = s.first_at, last_seen = s.last_at, updated_at = now()
FROM (SELECT node_id, SUM(count_in_call)::int AS total, COUNT(*)::int AS sessions,
             MIN(mentioned_at) AS first_at, MAX(mentioned_at) AS last_at
      FROM kg_node_mentions_log
      WHERE family_member_id = $1 AND node_id = ANY($2::uuid[]) GROUP BY node_id) s
WHERE n.id = s.node_id AND n.family_member_id = $1
```

   The edge version also sets `inference_level` (`stated` if any row is stated, else `observed` if any, else `inferred`) and `confidence = ROUND(AVG(confidence), 3)`.
4. `PruneOrphans` deletes edges and then nodes that have no remaining mention rows (`NOT EXISTS` on the log). Edges go first.

Consequence: the edge-level `inference_level` is the strongest across all sessions, while `confidence` is a mean across sessions. These two are aggregated differently by design.

---

## 7. Forget and clear (affect what insights return)

`ForgetNode` (single transaction):

1. `GetNode`, refuse `SELF` with `ErrProtected` (HTTP 409).
2. Insert the node key and all its alias keys into `kg_suppressions` so extraction does not recreate them.
3. Mark active `kg_claims` whose text contains the node name (`position(lower(name) in lower(claim_text)) > 0`) as `superseded`. This is a case-insensitive substring match, so short names can over-match other claims.
4. `DELETE FROM kg_nodes WHERE id = $1 AND family_member_id = $2`, which cascades to edges, aliases and both mention logs.
5. After commit, queue a `rebuild_card` job.

`ClearMemory` (single transaction): delete all `kg_nodes` for the member (cascade), delete `kg_claims` and `memory_cards`, fail queued or running `kg_jobs`, upsert `kg_memory_state.cleared_at = now()` so older calls are not re-analysed.

Calls, transcripts and summaries are never touched.

---

## 8. Performance and indexing notes

| Query | Index it relies on |
|---|---|
| `TopNodes` | `kg_node_mentions_member_time_idx (family_member_id, mentioned_at DESC)`, PK on nodes |
| `TopEdges`, `Surges` | `kg_edge_mentions_member_time_idx`, PK on edges, PK on nodes (for both joins) |
| `Neighbors` | partial `kg_edges_source_idx` and `kg_edges_target_idx`, then `kg_edge_mentions_edge_time_idx` |
| Timelines | `kg_node_mentions_node_time_idx`, `kg_edge_mentions_edge_time_idx` |
| Explain | `kg_edge_mentions_edge_time_idx`, `kg_claims UNIQUE (extraction_run_id, claim_key)` |
| Resolver | UNIQUE `(family_member_id, label, canonical_key)`, alias PK, HNSW cosine index |
| Re-extraction | `kg_*_mentions_call_idx (call_id)` |

Cost characteristics:

- Ranking queries aggregate over a child's whole mention log (or the `Since` window) at request time. A child with a few hundred sessions yields only thousands of log rows, so this is cheap. There is no cache or materialised view. If volume grows, candidates are a materialised weight table or caching `Overview` per member for short TTLs.
- `exp(...)` is evaluated per log row. It cannot be indexed, but the row count is bounded by the member filter.
- `People` runs 1 + N `Neighbors` queries (each with an existence check, so 1 + 2N round trips). `ExplainEdge` runs up to 1 + 20 queries. Both are bounded by small caps.
- The HNSW index is filtered by member, label and model, which is why iterative scan matters. The `nearest` query is the only one that uses it.

---

## 9. Review checklist and known caveats

1. All-time counters vs windowed rank. `TopNodes` ranks within `Since`, but the displayed `sessions` and `mentions` are all-time. Decide whether the UI should label them as such.
2. `Surges` filter vs rank baseline differ (raw vs 0.25 floor). Documented in 4.6.
3. `AgentSafeOnly` filters the weight, but the returned edge-level `inference_level` and `confidence` are aggregates over all mentions.
4. `is_active` is read everywhere but never set to `false` by the current code. Treat it as reserved.
5. `ForgetNode` claim retirement uses substring matching on the node name.
6. `Themes` split drops items that are neither recurring nor new (single session older than 14 days).
7. `Network` can omit edges whose end nodes fall outside the node limit.
8. N+1 patterns in `People` and `ExplainEdge`.
9. No gap filling in timelines. Clients must handle missing buckets.
10. Tenant isolation depends on two layers: the API ownership check, and `family_member_id` in every query plus composite FKs. New queries must include both the filter and the matching join predicates.
11. Inferred relationships are shown to parents but must stay out of anything sent to the agent. Always pass `AgentSafeOnly = true` for agent-facing reads.

## 10. Adding a new insight (guidance)

1. Start from the mention log (session-accurate) rather than the counters on `kg_nodes`/`kg_edges`.
2. Filter by `family_member_id` first, and repeat it in every join.
3. Use `COUNT(*)` for sessions and `SUM(count_in_call)` for mentions.
4. Use bound parameters. Where an identifier must vary (table, bucket), validate against an allowlist as `timeline` does.
5. Put SQL in `internal/memory/kg/read.go`, compose in `insights.Service`, expose in `internal/api/insights.go`, and set `AgentSafeOnly` if the result can reach the agent.

---

## 11. Chart-based summary: `GET /insights/{memberID}/summary?days=30|90`

Added for the chart-based Insights view (section 13). It is one endpoint that returns structured numbers; the sentences shown on the page are written by the frontend from those numbers (`frontend/lib/insights-summary-text.ts`), so there is no LLM involved.

| Item | Location |
|---|---|
| Emotion groups | `internal/memory/kg/emotion_groups.go` |
| Windowed queries | `internal/memory/kg/summary.go` (the existing `read.go` is unchanged) |
| Composition | `internal/memory/insights/summary.go` (`Service.Summary`) |
| HTTP | `internal/api/insights.go` (`insSummary`) |

`days` may be empty (means 90), `30` or `90`. Anything else returns a 422 field error and never reaches the service. Ownership is checked exactly as for the other insights routes.

### 11.1 Windows

The current window is `[now - days, now + 1s)` and the prior window is the same length directly before it, `[now - 2*days, now - days)`. All windows are half-open, so no call is counted in both. The extra second keeps a call that started this very moment in the current window.

### 11.2 Emotion groups

The closed emotion taxonomy (26 keys) is grouped into four families. A test (`emotion_groups_test.go`) requires every key in `kg.Emotions` to be in exactly one group, so a new emotion cannot be added without choosing a group.

| Group | Label | Emotions |
|---|---|---|
| `positive` | Positive | happy, excited, proud, calm, hopeful, grateful, loved |
| `low` | Low or sad | sad, lonely, left_out, hurt, disappointed, tired, bored |
| `frustrated` | Frustrated or angry | angry, frustrated, jealous, annoyed |
| `worried` | Worried or anxious | anxious, worried, scared, nervous, overwhelmed, embarrassed, guilty, confused |

The groups describe the kind of feeling that came up. They are not a score of whether a child is doing well.

### 11.3 Counting rules

- Proportions and trends use plain session counts inside the window. Decay is not used, so "last 90 days" is not secretly weighted towards recent weeks.
- A group's session count is `COUNT(DISTINCT call_id)`. Two feelings of the same group in one call count once. A call can touch several groups, so the group sessions add up to more than the number of conversations. A group's `share` is its sessions divided by the sum of all groups' sessions.
- Rankings (topics, "what helps", "what feelings came up around") use the same decayed weight as section 3.1, measured at the end of the window, but they also return the number of sessions inside the window. This avoids the mismatch noted in section 9 (point 1), where an all-time counter sat next to a windowed rank.
- The emotion mix reads `kg_node_mentions_log`, the same source as the current Feelings section. Interpreted (inferred) feelings are therefore included, as on the original page.

### 11.4 Queries (all in `kg/summary.go`)

Every query filters on `family_member_id` and repeats it on each join, like the queries in section 4. `unnest($keys, $groups)` carries the emotion-to-group mapping from Go into SQL, so the mapping lives in one place.

**Emotion groups in a window** (`EmotionGroupCounts`):

```sql
SELECT g.grp, COUNT(DISTINCT m.call_id)::int, COALESCE(SUM(m.count_in_call), 0)::int
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
JOIN unnest($4::text[], $5::text[]) AS g(key, grp) ON g.key = n.canonical_key
WHERE n.family_member_id = $1 AND n.label = 'EMOTION'
  AND m.mentioned_at >= $2::timestamptz AND m.mentioned_at < $3::timestamptz
GROUP BY g.grp
```

**Emotion groups per week** (`EmotionGroupWeekly`): the same query with `date_trunc('week', m.mentioned_at)` added to the select and the `GROUP BY`. Weeks with no data are not returned. The frontend fills the gaps with zero.

**Conversations** (`CountCalls`, `CompletedCallsWeekly`):

```sql
SELECT count(*)::int,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM extraction_runs r WHERE r.call_id = c.id AND r.status = 'completed'))::int
FROM calls c
WHERE c.family_member_id = $1 AND c.status = 'completed' AND c.started_at >= $2 AND c.started_at < $3
```

The weekly version selects `date_trunc('week', started_at), COUNT(*)` and groups by it.

**Topics in a window** (`WindowNodes`, labels THEME, SITUATION, TRIGGER):

```sql
SELECT <nodeCols>,
       COUNT(*)::int AS ws,                                    -- sessions inside the window
       SUM(exp(-$3 * GREATEST(EXTRACT(EPOCH FROM ($5 - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
WHERE n.family_member_id = $1 AND (cardinality($2::text[]) = 0 OR n.label = ANY($2::text[]))
  AND m.mentioned_at >= $4 AND m.mentioned_at < $5
GROUP BY n.id
ORDER BY w DESC, n.last_seen DESC
LIMIT $6
```

`WindowEdges` is the same idea for active edges (with both end nodes), filtered by relation. It serves `HELPS_WITH` and `TRIGGERED_BY`.

**Feelings about a person** (`PersonEmotionGroups`): the distinct calls in which an emotion of a group had a `FEELS_ABOUT` edge to a `PERSON`.

```sql
SELECT t.id, t.canonical_key, t.name, g.grp, COUNT(DISTINCT m.call_id)::int, MAX(m.mentioned_at)
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id AND s.label = 'EMOTION'
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id AND t.label = 'PERSON'
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
JOIN unnest($4::text[], $5::text[]) AS g(key, grp) ON g.key = s.canonical_key
WHERE e.family_member_id = $1 AND e.is_active AND e.relation = 'FEELS_ABOUT'
  AND m.mentioned_at >= $2 AND m.mentioned_at < $3
GROUP BY t.id, t.canonical_key, t.name, g.grp
```

### 11.5 What `Service.Summary` returns

| Field | Source |
|---|---|
| `headline.conversations`, `analyzed`, `prior_conversations` | `CountCalls` for the current and prior window |
| `headline.top_group*` | the group with the most sessions (ties go to the earlier group in display order); empty when no feelings came up |
| `headline.new_themes` | topics whose `first_seen` is inside the window |
| `headline.surge_count` | number of surges (below) |
| `emotion_mix.current` / `.prior` | `EmotionGroupCounts` for each window. Always lists all four groups, zeros included. `current` also lists the emotions inside each group (from `WindowNodes` on EMOTION) |
| `emotion_weekly` | `EmotionGroupWeekly`, pivoted to one entry per week with all four groups |
| `conversations_weekly` | `CompletedCallsWeekly` |
| `surges` | `kg.Surges` with a 7-day recent window, limit 8 |
| `themes` | `WindowNodes` (THEME, SITUATION, TRIGGER), top 12 shown, with a `status` |
| `helps`, `triggers` | `WindowEdges` for `HELPS_WITH` and `TRIGGERED_BY`, top 12 each |
| `people_feelings` | `PersonEmotionGroups`, grouped per person, busiest 8 |

A topic's `status` is `new` when it was first seen inside the window, `recurring` when it is older and came up in two or more conversations of the window, and `earlier` otherwise.

All list fields are empty arrays, never `null`, so the frontend does not need null checks.

### 11.6 Surges, in plain words

A surge is a relationship in the child's graph (for example "worried about school") that came up in noticeably more conversations in the last week than it normally does. It is judged against its own history, not against other topics.

- Recent window: the last 7 days. Baseline: the 30 days before that, turned into a weekly rate (the count divided by about 4.3 weeks).
- It is listed when it came up in at least 2 conversations in the recent window and more than 2 times its weekly baseline. Something with no history qualifies as soon as it appears in 2 conversations.
- It is ranked by `recent / max(baseline, 0.25)`. The 0.25 floor stops a zero baseline from giving an infinite score.
- Example: 3 conversations this week against 2 in the previous 30 days gives a baseline of 0.47 per week, so the factor is about 6.4 and it is listed.
- In the chart-based view the surge window is always the last 7 days, whichever time period (30 or 90 days) is selected.
- A surge does not mean something is wrong. It can be a good thing, and it can come from just a couple of extra conversations.

### 11.7 Review notes for the summary

1. `people_feelings` keeps person names. The headline does not show a "most mentioned person". Remove `PeopleFeelings` from `Summary` and the "How each person comes up" card if the table should go too.
2. The weekly buckets use `date_trunc('week', ...)`, which follows the database session time zone. The frontend snaps each server week to the nearest UTC Monday, so a non-UTC database still draws correctly.
3. `EmotionGroupCounts` counts interpreted feelings as well. To count only stated and observed ones, count `EXPERIENCES` edge mentions (`SELF` to `EMOTION`) instead, which carry an inference level.
4. The database-backed tests (`kg/summary_test.go`, `insights/summary_test.go`) need a Postgres with pgvector (`TEST_DATABASE_URL`). Without it they skip. The pure helper tests always run.

---

## 12. Which endpoints each Insights view calls

| Endpoint | Classic view | Chart view |
|---|---|---|
| `GET /features` | yes (shared: decides whether the page and nav item exist) | yes |
| `GET /insights/{id}/` (overview) | yes | no |
| `GET /insights/{id}/trend?label=EMOTION...` | yes | no |
| `GET /insights/{id}/people` | yes | no |
| `GET /insights/{id}/themes` | yes | no |
| `GET /insights/{id}/coping` | yes | no |
| `GET /insights/{id}/summary?days=` | no | yes (one request per selected period) |
| `GET /insights/{id}/edges/{edge}/explain` | on click ("Why?") | on click ("Why?") |
| `DELETE /insights/{id}/nodes/{node}`, `DELETE /insights/{id}/` | on click (Forget, Clear memory) | not in this view |
| `GET /insights/{id}/network`, `/surges`, `/nodes/{id}` | not used | not used |

The chart view makes one request on load instead of five. Switching between 30 and 90 days is one more request per period, and each period is cached, so going back is instant.

Forget and clear invalidate every query under `["insights", member]`, which includes the summary, so the chart view refreshes after the classic view changes memory.

---

## 13. Switching between Insights views

Both views live at the same URL, `/dashboard/insights/`, with the same family member picker. The page picks one of two components:

| View | Component | Value |
|---|---|---|
| Original list view | `MemberInsights` in `frontend/app/dashboard/insights/page.tsx` | `classic` |
| Chart-based view | `ChartsInsights` in `frontend/components/insights-charts/charts-insights.tsx` | `charts` |

The choice is made by `resolveInsightsView()` in `frontend/lib/insights-view.ts`. The first rule that gives a valid value wins:

1. The URL parameter `?view=classic` or `?view=charts`. Use it to compare both views without rebuilding. The member picker keeps `view` and `days` when you switch child.
2. The build setting `NEXT_PUBLIC_INSIGHTS_VIEW=classic|charts`, read when `next build` runs.
3. The code default, `DEFAULT_INSIGHTS_VIEW` in `frontend/lib/insights-view.ts` (currently `"classic"`).

Unknown values are ignored and the next rule applies.

**To make the chart view the default for everyone**, change one line in `frontend/lib/insights-view.ts`:

```ts
export const DEFAULT_INSIGHTS_VIEW: InsightsView = "charts"; // was "classic"
```

or build with the environment variable set:

```sh
NEXT_PUBLIC_INSIGHTS_VIEW=charts npm run build
```

The build entry points pass it through for you:

```sh
make frontend-build INSIGHTS_VIEW=charts          # or: NEXT_PUBLIC_INSIGHTS_VIEW=charts make frontend-build
make docker INSIGHTS_VIEW=charts                  # Docker build argument of the same name
gcloud builds submit --config deploy/cloudbuild.yaml --substitutions=_INSIGHTS_VIEW=charts
```

Leaving it empty keeps the code default.

**To go back**, set it to `"classic"` again (or unset the variable) and rebuild.

Notes:

- The frontend is a static export (`output: "export"`), and `NEXT_PUBLIC_*` values are inlined when `next build` runs. Changing the variable or the constant needs a rebuild. Only the `?view=` parameter works without one.
- The 30/90-day choice in the chart view is kept in `?days=` (default 90), so it can be bookmarked and survives a refresh.
- The classic view is untouched. The only change to `page.tsx` is the one conditional that picks the component and the member links that carry `view` and `days`.

**To remove the old view later:**

1. Delete `MemberInsights` and the sections only it uses from `page.tsx`, and render `ChartsInsights` directly.
2. Delete `lib/insights-view.ts` and its test, and remove the `view` handling from `memberHref` in `page.tsx`.
3. Remove the hooks only the classic view used (`useOverview`, `useTrend`, `usePeople`, `useThemes`, `useCoping`) from `lib/insights.ts`. The matching backend routes can stay, or be removed with their service methods and tests.

**To remove the chart view instead:** delete `frontend/components/insights-charts/`, `lib/insights-chart-data.ts`, `lib/insights-summary-text.ts`, the `Summary` types and `useSummary` in `lib/insights.ts`, the `recharts` dependency, and (optionally) the `/summary` route with `insights/summary.go` and `kg/summary.go`.
