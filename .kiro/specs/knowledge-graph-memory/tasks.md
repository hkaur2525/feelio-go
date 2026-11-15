# Tasks: Knowledge-graph memory and analytics

Status: implemented (commit `46da2bd`). Checkboxes reflect that the code, migrations, tests and docs exist in the repo. Tests were not re-run when this file was written.
Requirement references point to `requirements.md`.

- [x] 1. Embedder interface, mock, Azure OpenAI implementation, config and factory
  - Port `Embedder`, `EmbedOne`, `ValidateDimension`. Deterministic mock. Azure implementation on `openai-go` (BaseURL to the Azure v1 endpoint, deployment as model, `dimensions=768`, order and dimension checks). Factory returns "not implemented" for future providers. Extend `internal/config` and `.env.example` (placeholders only).
  - Tests: mock determinism, config defaults and invalid values, dimension mismatch, Azure request shape.
  - Demo: `cmd/embedcheck`.
  - _Requirements: R6_

- [x] 2. LLM `JSONCompleter` interface, mock and Azure OpenAI implementation
  - Strict json_schema structured outputs, tolerant parser, HTTP error classification, scriptable mock for claim and graph call kinds, timeout and retry config.
  - Tests: provider via `httptest`, malformed response, error classification.
  - Demo: `cmd/llmcheck`.
  - _Requirements: R6_

- [x] 3. Schema migrations and tenancy tests
  - Migrations 0004 to 0007 (extension, `kg_*`, logs, aliases, HNSW, runs, claims, jobs, memory cards, suppressions, memory state), each with a down file. sqlc queries. Confirm Cloud SQL pgvector supports HNSW and iterative scan.
  - Tests: unique constraints, cross-member isolation, cascade delete.
  - _Requirements: R5, R10_

- [x] 4. Graph repository (counts and chronology)
  - COALESCE upserts, one log row per entity per call, counters recomputed from the log, idempotent reprocess, reads for decayed weight, neighbors and timeline buckets.
  - Tests: counts after two sessions, reprocess equals original, tenant isolation.
  - _Requirements: R5_

- [x] 5. Canonical resolver
  - Exact, alias, label-scoped vector (with iterative scan), then new. PERSON exact or alias only. Closed taxonomies skip vectors. Per-label thresholds. Batch embedding.
  - Tests: Sam vs Sara, near-duplicate merge with mock, different embedding model skipped, multi-tenant HNSW.
  - _Requirements: R4_

- [x] 6. Two-step extraction
  - `extraction.Strategy` seam (stdlib only), claims then projection, normalizers (closed ontology, dedupe, orphan drop, caps, fixpoint), prompts via `go:embed` with fingerprint test, existing node keys as hints, transcript treated as untrusted.
  - Tests: normalizer idempotence, ontology enforcement, prompt-injection transcript.
  - Demo: `cmd/extractcheck`.
  - _Requirements: R3_

- [x] 7. Ingest service
  - Claims committed before call 2, then embed, then resolve and write in one transaction. Run status recorded, failure context survives cancellation.
  - Tests: failure matrix, idempotent rerun, end to end with mock LLM and embedder.
  - _Requirements: R2, R3, R5_

- [x] 8. Job queue, worker and wiring
  - `SKIP LOCKED` queue with attempts and backoff. Enqueue from Finalize. Worker behind `KG_ENABLED`. Sweeper re-queues stale jobs. Owner retry endpoint.
  - Tests: concurrent workers, crash recovery, disabled no-op.
  - _Requirements: R1, R2_

- [x] 9. Memory card and prompt injection
  - Rank by decayed weight, distinct sessions and recency, `stated` and `observed` only, about 600 tokens. MEMORY section in `BuildSystemInstruction`. Read failure never blocks connect.
  - Tests: `prompt_test.go` additions, inferred items absent, missing card gives no section.
  - _Requirements: R7_

- [x] 10. Analytics API
  - Owner-scoped endpoints (snapshot, timelines, people, coping, themes, surges, explain edge) with bucket allowlist and limit caps.
  - Tests: handler tests with a fake store, cross-owner 404.
  - _Requirements: R8_

- [x] 11. Dashboard UI
  - Parent-facing Insights page following existing frontend conventions. Observational wording, loading, empty and accessible states.
  - Tests: component tests, accessibility pass.
  - _Requirements: R8_

- [x] 12. Privacy, ops and docs
  - Forget one item and clear all, with card rebuild. Evidence retention. Logs without transcript text. `.env.example` placeholders. `docs/MEMORY.md`. Eval harness with a golden set.
  - Open item to confirm: the original plan also called for adding the new env vars to `deploy/cloudbuild.yaml` through Secret Manager. Check that file before treating deploy config as complete.
  - _Requirements: R1, R9, R10_

## Follow-up noted in the plan
- `.env.example` is tracked in git and still holds what looks like a real Neon connection string (host `*.neon.tech`, with user and password) and an 88-character `JWT_SECRET`. It was committed in `0fa8a79`, `46da2bd` and `0033c2a`. Rotate both, replace them with placeholders, and consider purging them from git history if the repo is or will be public.
