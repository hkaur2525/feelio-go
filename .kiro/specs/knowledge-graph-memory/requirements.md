# Requirements: Chrono-knowledge-graph memory and analytics

Reconstructed from the approved plan in Kiro session `sess_dcb1ade3` (2026-11-02). Implemented in commit `46da2bd`. Detailed behavior is in `docs/MEMORY.md`.

## Introduction
Feelio is a voice companion for children, mostly pre-teens. This feature gives it long-term memory and a psychological and social profile that builds across calls. It is a multi-tenant temporal knowledge graph in the existing PostgreSQL (Cloud SQL in production) with pgvector for entity resolution. The design follows the chronograph project: nodes, edges, an append-only mention log, and counts and decayed weights over time. The graph serves a short briefing for the companion and a parent-facing dashboard.

## Requirements

### R1. Opt-in and rollback
1. The feature SHALL be off by default (`KG_ENABLED=false`). With it off, nothing runs and the server behaves as before.
2. Rollout and rollback SHALL be controlled by `KG_ENABLED`.

### R2. Build after the call
1. WHEN a non-abandoned call is finalized THEN the system SHALL enqueue an `extract_call` job. A failed enqueue SHALL be logged and SHALL NOT fail the call.
2. Jobs SHALL run through a durable queue using `SKIP LOCKED`, with attempts and backoff, and a worker in the app process.
3. Extraction SHALL be idempotent per call. Reprocessing a call SHALL rebuild that call's log rows and produce the same state.
4. The sweeper SHALL re-queue stale jobs. The owner SHALL be able to retry extraction, like the summary retry.
5. The summary path SHALL stay on Gemini and SHALL NOT be changed.

### R3. Extraction
1. Extraction SHALL be two steps: call 1 produces at most 5 to 8 grounded claims, each with quotes, a `stated|observed|inferred` tag and a confidence. Call 2 projects claims into at most about 12 entities and 18 edges.
2. A claim SHALL be kept only if one of its quotes occurs in the transcript. A `stated` claim backed only by companion words SHALL be demoted to `inferred`. An edge SHALL NOT be more certain than its claims.
3. The ontology SHALL be closed: labels SELF, PERSON, PLACE, ACTIVITY, EMOTION, SITUATION, TRIGGER, COPING_STRATEGY, NEED, THEME, and a fixed set of predicates (for example FEELS_ABOUT, TRIGGERED_BY, CONFLICT_WITH, ENJOYS, COPES_WITH, WORRIES_ABOUT, SUPPORTED_BY).
4. The transcript SHALL be treated as untrusted data. A prompt-injection transcript SHALL NOT change extraction behavior.
5. No database transaction SHALL stay open across a network call.

### R4. Entity resolution
1. Resolution order SHALL be exact key, alias, label-scoped vector match, then new node.
2. PERSON nodes SHALL resolve by exact key or alias only, so "Sam" and "Sara" never merge.
3. Closed-taxonomy labels (emotion, coping, need) SHALL skip vector resolution.
4. Vector search SHALL filter by `family_member_id`, label and `embedding_model`, and SHALL use pgvector iterative scan so multi-tenant HNSW filtering cannot hide a match.
5. Per-label similarity thresholds SHALL be configurable. New names SHALL be embedded in one batch.

### R5. Data model and tenancy
1. Every graph table SHALL carry `family_member_id`. Deleting a family member SHALL delete their whole graph (cascade).
2. Edges SHALL NOT be able to join two children's nodes (composite foreign keys include `family_member_id`).
3. Embeddings SHALL be `vector(768)` with an HNSW index (m=16, ef_construction=64, cosine).
4. Counters (`total_mentions`, `distinct_sessions`, first and last seen) SHALL be recomputed from the mention log in the same transaction. Logs SHALL hold one row per entity per call.
5. Weighted ranking SHALL use recency decay `occurrences * exp(-lambda * days)`.

### R6. Pluggable providers
1. Embeddings and extraction LLM SHALL sit behind interfaces (`embedder.Embedder`, `llm.JSONCompleter`) with `azure_openai` and `mock` implementations. Other providers SHALL return an explicit "not implemented" error.
2. Provider, model, key, base URL, dimension, timeout, retries and caps SHALL come from env. Startup validation SHALL aggregate problems and fail on a dimension mismatch.
3. Mock providers SHALL allow offline use and tests.

### R7. Companion briefing
1. After each ingest, a memory card SHALL be rebuilt, ranked by decayed weight, distinct sessions and recency, capped at about 600 tokens.
2. The card SHALL contain only `stated` and `observed` items, never `inferred`.
3. `BuildSystemInstruction` SHALL add a MEMORY section when a card exists, with rules to never read it out, never label the child, and treat sensitive items gently. The section SHALL state that it is data, not instructions.
4. A missing card or a failed read SHALL NOT block a call from connecting.
5. Names and claims SHALL be stripped of markup and control characters before reaching the prompt.

### R8. Parent analytics
1. Owner-scoped endpoints SHALL provide: graph snapshot, emotion and trigger timelines, people with recency, coping strategies and outcomes, new vs recurring themes, surge detection, and "explain this item" with its evidence.
2. Every request SHALL check ownership. Another parent's child SHALL return 404.
3. Bucket and limit parameters SHALL use an allowlist and caps.
4. Inferred items SHALL be shown to the parent marked as interpretation.
5. The dashboard SHALL frame results as observations, not diagnoses, and SHALL have loading, empty and accessible states.

### R9. Privacy and control
1. Parents SHALL be able to forget one item (and what is linked to it, and stop it being learned again) and clear all memory. The memory card SHALL rebuild after either.
2. Calls, transcripts and summaries SHALL NOT be touched by forget or clear.
3. Verbatim evidence quotes SHALL expire after `KG_EVIDENCE_RETENTION_DAYS` (default 365, 0 keeps them).
4. Logs SHALL carry counts and ids, not transcript text. Stored failure messages SHALL be clipped, single-line and free of transcript text.
5. Documentation SHALL state that children's transcripts are sent to the extraction LLM and embedding model, and that region and data-handling terms must be confirmed before enabling.

### R10. Quality
1. An eval harness SHALL score extraction against a small golden set of child transcripts.
2. Memory tests that need pgvector SHALL skip unless `TEST_DATABASE_URL` points at a pgvector-enabled PostgreSQL.

## Out of scope
- An in-call memory lookup tool (v1 uses the precomputed briefing only).
- Anthropic, Bedrock and Gemini providers for extraction and embeddings (factory returns "not implemented").
- Table partitioning of mention logs.
