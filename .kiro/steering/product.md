# Product: Feelio

Feelio is a mobile-first web app. Family members (mainly children) talk by voice with a friendly AI companion avatar. Parents get a short summary of each conversation.

## Core behavior
- Voice calls use a 3D avatar (TalkingHead) with lip-sync (HeadAudio).
- Voice engine is chosen by the server env var `LIVE_PROVIDER`: `gemini` (default), `openai`, or `azure_openai`. The frontend learns it from `GET /api/v1/features`.
- After a call ends, the transcript is saved and a summary is produced in the background (Gemini, with fallback model). If both fail, the parent can retry.
- Optional memory (`KG_ENABLED=true`): finished calls become a per-child knowledge graph that feeds the companion a short briefing and powers parent **Insights**.

## Rules that must not be broken
- Audio is never stored. Only text transcripts and summaries are persisted.
- The companion is an AI, not a therapist. The app says so before the first call.
- The prompt has crisis-handling rules, and a keyword backstop flags worrying content to the parent. Treat changes to `internal/live/prompt.go` and `frontend/lib/profile-questions.json` as safety-sensitive.
- API keys and the system prompt never reach the browser. Realtime modes use short-lived ephemeral tokens.
- Children's-data rules (COPPA, GDPR-K) and crisis-line numbers need review by qualified people. Do not present anything as legal advice.

## Further reading
`README.md`, `docs/MEMORY.md`, `docs/REALTIME.md`, `docs/GUARDRAILS.md`, `docs/DEPLOY.md`, `docs/RUNBOOK.md`.
