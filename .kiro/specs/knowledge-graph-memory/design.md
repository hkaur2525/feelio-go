# Design: Knowledge-graph memory and analytics

Operational detail lives in `docs/MEMORY.md` and `docs/INSIGHTS_QUERIES.md`.

## Overview
After each call, a background job extracts grounded claims from the transcript, turns them into a per-child temporal knowledge graph in PostgreSQL, and rebuilds a short memory card. The card feeds the companion's next call. Parents see the graph through Insights, with controls to forget.

## Architecture
```mermaid
flowchart TD
    Call[Live call ends] --> Fin[Finalize: transcript stored]
    Fin --> Sum[Summary job - Gemini, unchanged]
    Fin --> Job[(kg_jobs: extract_call)]
    Job --> W[Worker SKIP LOCKED]
    W --> C1[LLM call 1: claims]
    C1 --> Tx1[(extraction_runs + kg_claims)]
    Tx1 --> C2[LLM call 2: graph projection]
    C2 --> N[Normalize and cap]
    N --> Emb[Embedder batch, 768 dims]
    Emb --> Res[Resolver: exact, alias, vector, new]
    Res --> G[(kg_nodes, kg_edges, mention logs)]
    G --> Card[Build memory card]
    Card --> MC[(memory_cards)]
    MC --> Conn[Next call: BuildSystemInstruction]
    G --> API[Analytics API] --> Dash[Parent dashboard]
```

## Components and Interfaces
All packages live under `internal/memory/`.
| Package | Role |
| --- | --- |
| `kg` | Ontology, repository (upserts, counters, decayed reads, surges, timelines), resolver, emotion groups |
| `extraction`, `extraction/twostep` | Strategy interface (stdlib only), two-call pipeline, prompts (`go:embed` with fingerprint test), normalizers |
| `llm` | `JSONCompleter`, Azure OpenAI (strict json_schema), mock, retry, error classification |
| `embedder` | `Embedder` (Embed, Dimension, Name), Azure OpenAI, deterministic mock, factory |
| `ingest` | One call's extraction into graph rows |
| `jobs` | `SKIP LOCKED` queue, worker, evidence retention |
| `card` | Memory card builder |
| `insights` | Read and edit views behind the dashboard (explain, forget) |
| `eval` | Golden-set scoring |

Core app touch points: `internal/live` (enqueue on finalize, briefing in prompt, via a small `KnowledgeGraph` interface), `internal/api/insights.go` (routes), `internal/config/kg.go`, `cmd/server/kg.go` (wiring, `kg` admin command).

## Data Models
Migrations 0004 to 0007.
- `kg_nodes(id, family_member_id, label, canonical_key, name, description, embedding vector(768), embedding_model, total_mentions, distinct_sessions, first_seen, last_seen)`. Unique `(family_member_id, label, canonical_key)`. HNSW index on `embedding`, btree on `(family_member_id, label)`.
- `kg_node_aliases(family_member_id, label, alias_key, node_id)`.
- `kg_edges(family_member_id, source_id, target_id, relation, total_occurrences, distinct_sessions, first_seen, last_seen, is_active, inference_level, confidence, properties)`. Unique on `(family_member_id, source_id, target_id, relation)`.
- `kg_node_mentions_log`, `kg_edge_mentions_log`: one row per entity per call (`unique (entity_id, call_id)`), so `distinct_sessions` is exact and re-runs are idempotent. The edge log also stores evidence snippet, claim ids, inference level and confidence.
- `extraction_runs`, `kg_claims`, `kg_jobs`, `memory_cards(family_member_id PK, card jsonb, rendered_text, updated_at, source_run_id)`.
- `kg_suppressions` and `kg_memory_state` support forget and clear (added after the original plan).
- Reprocessing a call deletes that call's log rows and rebuilds them. Counters are recomputed from the log in the same transaction.

## Key decisions
| Decision | Reason |
| --- | --- |
| Build after the call, in a job | Keeps the call path fast and failures isolated. Idempotent re-runs. |
| Briefing precomputed, no in-call tool | Simple, predictable prompt size. |
| Only `stated` and `observed` go to the companion | Avoid the companion acting on guesses about a child. |
| `vector(768)` with HNSW | Smaller index, fits Cloud SQL pgvector. Store `embedding_model` and compare only same-model vectors. A model change needs a re-embed job. |
| `hnsw.iterative_scan = relaxed_order` | A multi-tenant filter on HNSW can return too few rows without it. Proven by a multi-tenant test. |
| PERSON by exact or alias only | Name embeddings are close ("Sam", "Sara"). Wrong merges are worse than duplicates. |
| Commit claims before call 2 | No open transaction across network calls. A failed call 2 keeps claims. |
| Composite FKs with `family_member_id` | The database refuses cross-tenant edges even if code has a bug. |

## Configuration (placeholders only in `.env.example`)
`KG_ENABLED`, `EMBEDDING_PROVIDER|MODEL|DIMENSION|API_KEY|BASE_URL`, `KG_LLM_PROVIDER|MODEL|API_KEY|BASE_URL|TIMEOUT|MAX_RETRIES`, optional `KG_CLAIM_MODEL`, `KG_GRAPH_MODEL`, `KG_SIMILARITY_THRESHOLD` and `KG_SIMILARITY_THRESHOLDS` (per label), `KG_CLAIM_CAP`, `KG_ENTITY_CAP`, `KG_RELATIONSHIP_CAP`, `KG_EVIDENCE_RETENTION_DAYS`.

## Error handling
- Extraction failures mark the run and job failed with a clipped message, using a context that survives cancellation, then retry with backoff.
- Embedder dimension mismatch fails at startup and at call time.
- Card read failure falls back to no MEMORY section.

## Testing strategy
- Go: mock determinism, config defaults and invalid values, provider request shape via `httptest`, unique constraints, cross-member isolation, cascade delete, counts after two sessions, reprocess equals original state, Sam vs Sara, multi-tenant HNSW, normalizer idempotence, prompt-injection transcript, ingest failure matrix, concurrent workers, `KG_ENABLED=false` no-op, prompt tests (inferred items absent, missing card gives no section), owner-scoped handler tests.
- pgvector tests skip without a pgvector `TEST_DATABASE_URL` (embedded Postgres has no pgvector).
- Eval harness over `internal/memory/eval/testdata/golden.json`; `cmd/kgeval` runs it.

## Correctness Properties
- Tenancy: no query returns, and no foreign key allows, a row linking data from two family members.
- Idempotence: running extraction twice for one call yields the same graph state as running it once.
- Counter integrity: `distinct_sessions` equals the number of distinct calls in the mention log for that entity.
- Safety: no `inferred` item appears in the companion's memory card or prompt.
- Grounding: every kept claim has at least one quote that occurs in the transcript.
- PERSON nodes are never merged by vector similarity.
- Disabled by default: with `KG_ENABLED=false`, no jobs are enqueued or run and calls behave as before.
- Cascade: deleting a family member removes all of their graph rows.
- Forget: a forgotten item is not recreated by later extraction.
