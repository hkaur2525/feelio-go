# Memory: the knowledge graph

Feelio builds a per-child knowledge graph from finished calls. It has two uses:

1. **A short briefing for the companion.** At the start of a call the system prompt gets a few lines about
   what the child has said before (people, things they enjoy, what helped, topics to handle gently).
2. **Insights for the parent.** The dashboard (Dashboard > Insights) shows feelings over time, people,
   recurring topics, coping, things that came up more lately, and why each item is there.

It is designed after the chronograph project (nodes, edges, an append-only mention log, counts and
recency-weighted scores), made multi-tenant by `family_member_id`, and stored in the same PostgreSQL
database (pgvector for entity matching).

The feature is **off by default** (`KG_ENABLED=false`). With it off nothing below runs and the server behaves
exactly as before.

## Where the code is

All of it lives under `internal/memory/`, separate from the core app packages in `internal/`:

| Package | Role |
|---|---|
| `internal/memory/kg` | The graph: ontology, repository (counts, recency scores), entity resolver. `kg/kgtest` has test helpers. |
| `internal/memory/extraction` | The extraction interface (standard library only) and `extraction/twostep`, the two-call pipeline, prompts and normalisers. |
| `internal/memory/llm`, `internal/memory/embedder` | Provider interfaces with Azure OpenAI and mock implementations. |
| `internal/memory/ingest` | Turns one finished call into graph rows. |
| `internal/memory/jobs` | The durable job queue, worker and quote retention. |
| `internal/memory/card` | The memory briefing given to the companion. |
| `internal/memory/insights` | Read and edit views behind the parent dashboard. |
| `internal/memory/eval` | Scores extraction against golden transcripts. |

The core app touches it in only a few places: `internal/live` (queues a finished call, adds the briefing to the
prompt, through a small `KnowledgeGraph` interface), `internal/api/insights.go` (the dashboard routes),
`internal/config/kg.go` (settings) and `cmd/server/kg.go` (wiring and the `kg` admin command).

## Privacy and safety decisions

- **Transcripts of children are sent to the extraction LLM** (Azure OpenAI by default) and to the embedding
  model. Before enabling, confirm the Azure resource's region and data-handling terms are acceptable.
- **The companion only gets what the child said or clearly meant.** Every claim and relationship is tagged
  `stated`, `observed` or `inferred`. Inferred items appear in the parent's dashboard, marked "Our
  interpretation", and are never put in the companion's briefing.
- **Claims must be grounded.** A claim is kept only if one of its quotes really occurs in the transcript. A
  "stated" claim backed only by the companion's own words is demoted to inferred. A relationship is never more
  certain than the claims behind it.
- **Text from the model is treated as data.** Names and claims are stripped of markup and control characters
  before reaching the system prompt, and the briefing section tells the model it is data, not instructions.
- **The parent is in control.** "Why?" shows the conversations, claims and quotes behind an item. "Forget"
  removes an item and what is linked to it, and stops it being learned again. "Clear everything" erases the
  child's whole memory and stops older calls refilling it. Calls, transcripts and summaries are never touched.
- **Quotes expire.** Verbatim quotes kept as evidence are erased after `KG_EVIDENCE_RETENTION_DAYS` (default 365;
  0 keeps them). The graph itself stays.
- **Deleting a family member deletes their whole graph** (foreign keys cascade). Edges cannot join two
  children's nodes (composite foreign keys include `family_member_id`).
- Logs carry counts and ids, not transcript text. Failure messages stored on runs and jobs are clipped,
  single-line and never contain transcript text.
- The safety net that flags self-harm or abuse for the parent (`internal/live/summary.go`) is separate and does
  not depend on the graph.

## How it works

```
call ends -> Finalize stores the transcript
          -> summary job (Gemini, unchanged)
          -> kg_jobs row (extract_call)                      [only when KG_ENABLED]
worker (SKIP LOCKED) -> LLM call 1: claims (+ short quotes)  -> stored (own transaction)
                     -> LLM call 2: graph from the claims    (never the raw transcript)
                     -> normalise + cap -> batch embed -> resolve entities
                     -> one transaction: nodes, edges, mention rows, counters, run completed
                     -> rebuild the memory briefing (memory_cards)
next call -> briefing read by primary key -> added to the system prompt
```

No database transaction is ever open across a network call. A projection failure keeps the claims. A failed
re-run leaves the earlier graph untouched.

### Data model (migrations 0004 to 0007)

| Table | Purpose |
|---|---|
| `extraction_runs` | One row per attempt: pipeline and prompt versions, models, status, token counts. |
| `kg_claims` | The claim layer: text, `stated/observed/inferred`, confidence, quotes (jsonb). |
| `kg_nodes` | Entities per child: label, canonical key, counters, `embedding vector(768)` + `embedding_model`. |
| `kg_node_aliases` | Other wordings that point at a node ("the cafeteria" -> lunch room). |
| `kg_edges` | Relationships per child with counters, strongest inference level and mean confidence. |
| `kg_node_mentions_log`, `kg_edge_mentions_log` | Append-only history, **one row per entity per call** (`unique (entity, call)`). |
| `kg_jobs` | Durable queue (`extract_call`, `rebuild_card`), claimed with `FOR UPDATE SKIP LOCKED`. |
| `memory_cards` | The precomputed briefing, one row per child. |
| `kg_suppressions`, `kg_memory_state` | What the parent asked to forget; when memory was last cleared. |

**Counting.** A child saying "Sam" ten times in one call is one session of Sam. The log keeps the in-call count
(`count_in_call`); counters are derived from the log (`distinct_sessions`, `total_mentions`, first/last seen), so
re-extracting a call is idempotent: its rows are deleted and written again, counters are recomputed, and entities
left with no mentions are pruned. Scores weight recency: one point per session, discounted by
`exp(-0.03 * days)` (half-life about 23 days).

**Ontology.** Labels: SELF, PERSON, PLACE, ACTIVITY, EMOTION, SITUATION, TRIGGER, COPING_STRATEGY, NEED, THEME.
Relations (with allowed label pairs) are in `internal/memory/kg/ontology.go`; a test keeps the migration's CHECK lists in
sync. EMOTION, COPING_STRATEGY and NEED come from fixed vocabularies, so counts stay clean.

**Entity resolution** (`internal/memory/kg/resolver.go`): exact key, then alias, then (open labels only) nearest
embedding of the same child, label and embedding model above the label's threshold, then other entities of the
same call, then new. PERSON is matched by key or alias only, because names like "Sam" and "Sara" embed close
together. The vector query runs with pgvector 0.8's iterative scan so the HNSW index plus a tenant filter cannot
return too few rows.

### Providers

Both model calls sit behind interfaces, selected by environment variable:

- `internal/memory/llm.JSONCompleter` (`KG_LLM_PROVIDER`): `azure_openai`, `mock`. Anthropic, Bedrock, Gemini and OpenAI
  are recognised names that return "not implemented" until built.
- `internal/memory/embedder.Embedder` (`EMBEDDING_PROVIDER`): `azure_openai`, `mock`. Same reserved names.

For Azure OpenAI, use the resource's v1 endpoint as the base URL
(`https://<resource>.openai.azure.com/openai/v1/`) and the **deployment name** as the model. Embeddings are
requested at 768 dimensions (`text-embedding-3-*` can shorten its output). The column is `vector(768)`, so
changing dimension needs a migration and a re-embed; startup refuses a mismatching `EMBEDDING_DIMENSION`.
Switching embedding model later is safe without a migration: vectors from another model are ignored by the
resolver (`embedding_model` is compared) until nodes are re-embedded.

## Configuration

All keys are in `.env.example`; in Cloud Run they go in the `feelio_secrets` secret with the rest of `.env`.

| Key | Meaning |
|---|---|
| `KG_ENABLED` | Master switch (default `false`). |
| `EMBEDDING_PROVIDER`, `EMBEDDING_MODEL`, `EMBEDDING_API_KEY`, `EMBEDDING_BASE_URL`, `EMBEDDING_DIMENSION` | Embeddings. Dimension must stay 768. |
| `KG_LLM_PROVIDER`, `KG_LLM_MODEL`, `KG_LLM_API_KEY`, `KG_LLM_BASE_URL`, `KG_LLM_TIMEOUT`, `KG_LLM_MAX_RETRIES` | Extraction LLM. |
| `KG_CLAIM_MODEL`, `KG_GRAPH_MODEL` | Optional per-call model overrides (a cheaper model often suffices for the graph call). |
| `KG_SIMILARITY_THRESHOLD`, `KG_SIMILARITY_THRESHOLDS` | Merge threshold, and per-label overrides such as `THEME=0.9`. |
| `KG_CLAIM_CAP`, `KG_ENTITY_CAP`, `KG_RELATIONSHIP_CAP` | Budgets per call (8 / 12 / 18). |
| `KG_EVIDENCE_RETENTION_DAYS` | How long quotes are kept (default 365, 0 = forever). |

Startup validation reports every problem at once, refuses mock providers in production when the feature is on,
and refuses a dimension mismatch.

## Database: Cloud SQL

1. Use PostgreSQL with pgvector. HNSW needs pgvector 0.5 or newer; the resolver's iterative scan needs 0.8 or
   newer (it logs a warning and still works on older versions, but a filtered lookup may miss a match).
   Check with `SELECT extversion FROM pg_extension WHERE extname = 'vector';` after the first migration, and
   `SELECT * FROM pg_available_extensions WHERE name = 'vector';` before.
2. Migration `0004` runs `CREATE EXTENSION IF NOT EXISTS vector`. On Cloud SQL the default `postgres` user
   (`cloudsqlsuperuser`) can do this; a custom migration user may need to be granted that role first.
3. Run migrations with the direct (non-pooled) URL as before (`DATABASE_URL_DIRECT`).
4. The HNSW index is created with `m = 16, ef_construction = 64`. Build time is trivial at this scale.

Neon (current dev setup) also supports pgvector.

## Operating it

```sh
make migrate-up
go run ./cmd/embedcheck "my friend Sam"      # verifies EMBEDDING_* (prints the dimension)
go run ./cmd/llmcheck                        # verifies KG_LLM_* (a one-line JSON reply)
go run ./cmd/extractcheck                    # runs extraction on a sample transcript, no database
go run ./cmd/kgeval                          # scores extraction on internal/memory/eval/testdata/golden.json

go run ./cmd/server kg status                # job counts by state
go run ./cmd/server kg enqueue <call_id>     # queue a call
go run ./cmd/server kg ingest <call_id>      # extract a call now and print the child's graph
```

`kg ingest` and the checks use the configured providers even when `KG_ENABLED=false`.

Failures: a failed attempt is retried with backoff (30 s doubling to 1 h, 5 attempts). The reason is in
`kg_jobs.last_error` and `extraction_runs.error`. A job whose worker died is returned to the queue after 15
minutes. Parents can re-queue a call from the dashboard API (`POST /api/v1/insights/{member}/calls/{call}/extract`).

### Rollout

1. Deploy with `KG_ENABLED=false` and run the migrations (additive; no behaviour change).
2. Set `KG_ENABLED=true` with the mock providers in a test environment and run a call.
3. Switch to Azure OpenAI, run `embedcheck`, `llmcheck`, `kgeval`, then `kg ingest` on a test call.
4. Enable in production.

### Rollback

Set `KG_ENABLED=false` and restart. Calls stop being queued, the worker stops, the briefing is no longer added to
prompts and the Insights page disappears. No migration is reverted; the tables stay and stop receiving writes.
To remove a child's data entirely, use "Clear everything" in the dashboard or delete the family member.

## Tests

`internal/testdb` starts an embedded PostgreSQL, which has **no pgvector**. For those databases it applies only
the core migrations (up to `migrations.CoreVersion`), so existing tests are unaffected. Tests that need the
graph tables (`testdb.NewKG`) skip unless `TEST_DATABASE_URL` points at a PostgreSQL with pgvector, for example:

```sh
docker run --rm -p 5433:5432 -e POSTGRES_PASSWORD=postgres pgvector/pgvector:pg17
TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5433/postgres?sslmode=disable' go test ./...
```

That database's public schema is wiped and re-migrated for each test, so use a disposable one.

## Known limits

- Extraction quality depends on the model; run `kgeval` (and add cases) before changing a prompt or model. Prompt
  text is fingerprinted by a test: change a prompt and you must bump its version in `internal/memory/extraction`.
- "Forget" suppresses a node's key and its recorded aliases. A brand-new wording of the same thing that was never
  recorded as an alias can still appear as a new node.
- A child's name stored on their SELF node is the name at the time of the first extraction.
- The dashboard describes patterns; it does not assess. Whether a pattern matters needs a person who knows the child.
