# Project structure

```
cmd/server        server entrypoint (`serve`, `migrate up|down|version|force`)
cmd/devdb         local PostgreSQL for development
cmd/embedcheck, extractcheck, kgeval, llmcheck   developer check tools
internal/
  api/            REST handlers: auth, profile, family members, calls
  auth/           argon2id passwords, JWT tokens, WebSocket tickets
  live/           call sessions, Gemini bridge, transcripts, summaries, sweeper, prompt
  realtime/       OpenAI / Azure OpenAI WebRTC provider support
  memory/         knowledge-graph memory and insights
  profile/        profile validation and prompt text
  web/            static site handler, CSP and security headers
  store/          sqlc-generated queries (queries/*.sql are the source)
  db/ config/ httpx/ logging/ server/ testdb/
migrations/       NNNN_name.{up,down}.sql
frontend/         Next.js app (app/, components/, lib/, test/, public/avatars)
deploy/           Cloud Run service + Cloud Build config
docs/             DEPLOY, RUNBOOK, MEMORY, REALTIME, GUARDRAILS, UPGRADING_TALKINGHEAD
scripts/          check-upstream.sh
```

## Where to put things
- New REST endpoint: handler in `internal/api/`, query in `internal/store/queries/`, migration if the schema changes.
- Call behavior and safety prompt: `internal/live/`.
- Frontend page or component: `frontend/app/` or `frontend/components/`. Shared logic and config in `frontend/lib/`.
- Tests sit next to the Go code (`*_test.go`) and under `frontend/test/`.
- Behavior documentation goes in `docs/`, not in code comments alone.

## Ignored or generated
`frontend/out`, `frontend/.next`, `node_modules`, `bin/`, `.env*` (except `.env.example`), and `backend-nodejs/` (unreleased port) are not source of truth.
