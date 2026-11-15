# Feelio

A mobile-first web app where family members can talk with a friendly AI companion avatar, and
parents get a short summary of each conversation.

- **Backend:** Go (`chi`, `pgx`, `sqlc`, `golang-migrate`) serving REST, a WebSocket for live calls,
  and the static frontend, all from one binary. Talks to the Gemini Live API for voice and
  a cheap stable model (`gemini-3.6-flash`, falling back to `gemini-2.5-flash`) for summaries.
- **Frontend:** Next.js (App Router, static export), TypeScript, React, Tailwind, shadcn/ui-style
  components. The 3D avatar is [TalkingHead](https://github.com/met4citizen/TalkingHead) with
  [HeadAudio](https://github.com/met4citizen/HeadAudio) lip-sync.
- **Data:** PostgreSQL (Neon). Text transcripts and summaries only; audio is never stored.
- **Deploy:** one Docker image on Google Cloud Run.

## Layout

```
cmd/server        server entrypoint (`serve`, `migrate up|down|version|force`)
cmd/devdb         local PostgreSQL for development (no Docker or Neon needed)
internal/
  api/            REST handlers: auth, profile, family members, calls
  auth/           argon2id passwords, JWT access tokens and WebSocket tickets
  live/           concurrent call sessions, Gemini bridge, transcripts, summaries, sweeper
  profile/        validation + prompt text for family-member profiles (shared question config)
  web/            static site handler, CSP and security headers
  store/          sqlc-generated queries (edit internal/store/queries/*.sql, run `make sqlc`)
  db/, config/, httpx/, logging/, server/, testdb/
migrations/       NNNN_name.{up,down}.sql
frontend/         Next.js app (frontend/out is embedded into the Go binary)
deploy/           Cloud Run service + Cloud Build config
docs/             DEPLOY.md, RUNBOOK.md, MEMORY.md, REALTIME.md, UPGRADING_TALKINGHEAD.md
```

## Run it locally

You need Go 1.26+, Node 20+, and a Gemini API key. No Docker required.

```sh
# 1. A local database (leave running; prints a DATABASE_URL)
make dev-db

# 2. In another terminal
cp .env.example .env        # then set DATABASE_URL (from step 1), JWT_SECRET, GEMINI_API_KEY
make migrate-up
make frontend-build         # builds frontend/out, which the Go binary embeds
make run                    # http://localhost:8080
```

To iterate on the UI with hot reload, run the Go server as above and, in `frontend/`,
`NEXT_PUBLIC_API_BASE=http://localhost:8080 npm run dev` (open http://localhost:3000; add
`http://localhost:3000` to `ALLOWED_ORIGINS` in `.env`).

Without `GEMINI_API_KEY` everything except voice calls works.

To use Neon instead of the local database, put the **pooled** connection string in `DATABASE_URL`
(with `DATABASE_SIMPLE_PROTOCOL=true`) and the **direct** one in `DATABASE_URL_DIRECT` (used for migrations).

## Test

```sh
make test                                     # Go: unit + integration (starts an embedded PostgreSQL)
cd frontend && npm test && npm run lint && npm run typecheck
FEELIO_LOAD_TEST=1 go test -race -run TestLoad -timeout 10m ./internal/live/   # 200 concurrent calls, fake model
```

The first Go integration run downloads a PostgreSQL build (cached in `~/.embedded-postgres-go`).
Set `TEST_DATABASE_URL` to use your own database instead (it will be wiped), or
`FEELIO_SKIP_DB_TESTS=1` to skip database tests.

The embedded PostgreSQL has no pgvector, so it only gets the core migrations. Tests for the memory feature
(knowledge graph) skip unless `TEST_DATABASE_URL` points at a PostgreSQL with pgvector; see `docs/MEMORY.md`.

## How a call works

1. The browser asks `POST /api/v1/calls` for a call and a 30-second signed **ticket**.
2. It opens `wss://…/ws/call?ticket=…`; audio flows as binary frames (PCM16 mono 24 kHz), control
   and captions as JSON.
3. The server opens a Gemini Live session with a safety-focused system prompt built from the
   family member's profile, relays audio both ways, and builds a text transcript. Every 20 s it
   checkpoints the transcript and the Gemini resume handle to PostgreSQL.
4. If the connection or instance dies, the browser reconnects with a new ticket and the call
   resumes (from any instance).
5. On "End", the server saves the transcript and tells the browser the call ended immediately. The
   summary is then produced in the background with `gemini-3.6-flash`, falling back to
   `gemini-2.5-flash` if that fails or times out. If both fail the call shows "Summary unavailable" and
   the parent can press **Try again**. The parent sees it under **Calls** ("Summary on its way…" until then). Calls
   nobody ended are finalised by a background sweeper.

## Voice providers

`LIVE_PROVIDER` (server env) picks the voice engine. The app learns it from `GET /api/v1/features`
(`live_provider`), so nothing about the provider goes in frontend env files.

| `LIVE_PROVIDER` | Media path | Needs |
| --- | --- | --- |
| `gemini` (default) | Browser ⇄ Feelio server (WebSocket) ⇄ Gemini Live | `GEMINI_API_KEY` |
| `openai` | Browser ⇄ OpenAI Realtime (WebRTC) | `OPENAI_API_KEY` |
| `azure_openai` | Browser ⇄ Azure OpenAI Realtime (WebRTC) | `AZURE_OPENAI_ENDPOINT` (or `AZURE_OPENAI_RESOURCE`), `AZURE_OPENAI_API_KEY`, `AZURE_REALTIME_DEPLOYMENT` |

The realtime model defaults to `gpt-realtime-2.1` (`REALTIME_MODEL`). For Azure the value that matters is
your **deployment name** (`AZURE_REALTIME_DEPLOYMENT`), which must point at a realtime model deployment.
The voice comes from `LIVE_VOICE` (Gemini) or `REALTIME_VOICE` (OpenAI / Azure, e.g. `marin`, `cedar`); the
active one is reported by `/features` as `live_voice`. The companion's words are taken from the model's own
transcript. What the child said needs a separate transcription model (`REALTIME_TRANSCRIBE_MODEL`, default
`gpt-4o-mini-transcribe`; `off` disables it, leaving only the companion's lines in the saved transcript).
Summaries still use Gemini, so keep `GEMINI_API_KEY` set in every mode (without it calls are saved but their
summary shows "unavailable"). Call history, summaries and memory work the same in every mode.

### How a WebRTC call works (`openai`, `azure_openai`)

1. The browser asks `POST /api/v1/calls/realtime` (with the same consent and ownership checks as Gemini).
   The server creates the call, builds the same safety-focused prompt (profile and memory included) and asks
   the provider for a short-lived **ephemeral token** (`…/realtime/client_secrets`). The browser gets the
   token, the provider's WebRTC URL and the opening cue; it never sees the API key or the prompt.
2. The browser POSTs its SDP offer to that URL with the token and exchanges audio directly with the provider.
   The avatar lip-syncs from the incoming audio track.
3. The browser builds the transcript from the provider's data-channel events and saves it to
   `PUT /api/v1/calls/{id}/transcript` every 20 s (and when the page is hidden).
4. On "End" it sends the final transcript to `POST /api/v1/calls/{id}/finish`. From there the pipeline is the
   same as Gemini: the call is stored, summarised in the background and queued for memory extraction. A call
   whose browser vanished is finished by the sweeper from its last checkpoint.
5. If the connection drops, the browser asks `POST /calls/realtime` again with the `call_id`; the server mints
   a new token and gives the companion the conversation so far.

The server's Content-Security-Policy allows `connect-src` to the provider's origin only in these modes.
Known limit: the token's session settings can be changed by the user's own browser (`session.update`); this
only affects their own call.

**Privacy:** in these modes the child's profile and memory briefing are sent to OpenAI or Azure OpenAI as the
companion's instructions, and the call audio goes to them directly. Confirm the provider's region and
data-handling terms first, as with the memory feature below.

## Safety and privacy notes

The companion is an AI, not a therapist, and the app says so before the first call. It has
crisis-handling rules in its prompt and a keyword backstop that flags worrying content to the
parent. **This is product design, not legal advice**: children's-data rules (COPPA, GDPR-K, and
similar), crisis-line numbers (`internal/live/prompt.go`) and the psychological question wording
(`frontend/lib/profile-questions.json`) need review by qualified people before launch.

## Memory

Optionally (`KG_ENABLED=true`), finished calls are turned into a per-child knowledge graph that gives the
companion a short briefing next time and powers **Insights** for parents. Transcripts are then sent to the
configured LLM and embedding providers, so read `docs/MEMORY.md` first.

See `docs/DEPLOY.md` to deploy, `docs/RUNBOOK.md` for operations, `docs/MEMORY.md` for the memory feature,
`docs/REALTIME.md` for the OpenAI / Azure OpenAI voice providers, and
`docs/UPGRADING_TALKINGHEAD.md` for keeping the avatar libraries current.
