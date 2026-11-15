# Tasks: Realtime WebRTC live provider

Status: implemented (commit `0033c2a`). Checkboxes reflect that the code, tests and docs exist in the repo. Tests were not re-run when this file was written.
Requirement references point to `requirements.md`.

- [x] 1. Config, provider switch and `/features`
  - Add provider, model, voice, transcribe model, TTL and per-provider credentials to `internal/config`. Validate per provider at startup. Redact secrets in logged config. Extend `getFeatures` to return `live_provider`. Update `.env.example`.
  - Tests: config validation table (three providers, missing fields), extended `/features` test.
  - _Requirements: R1, R2_

- [x] 2. Provider-aware ephemeral-token minter and `calls.provider` column
  - `internal/realtime` `Minter` interface with OpenAI and Azure implementations (URLs and auth per R4). Session body with type, model, instructions, voice, input transcription, semantic VAD and short expiry. Migration for `calls.provider`, sqlc regenerate, `CreateCall` takes provider.
  - Tests: `httptest` fake per provider checking path, auth header, body, `webrtc_url`, error mapping.
  - _Requirements: R3, R4, R9_

- [x] 3. `POST /calls/realtime` (start)
  - Extract shared start checks. Build prompt with `BuildSystemInstruction` (with prior transcript on resume), mint token, return the R3 payload with `no-store`. Mount routes by mode.
  - Tests: consent required, wrong member, resume, ended call, provider failure gives 502 with no leak, wrong-mode route.
  - _Requirements: R3, R6_

- [x] 4. Checkpoint and finish endpoints, Manager without Gemini client
  - `PUT /calls/{id}/transcript` and idempotent `POST /calls/{id}/finish` with validation and caps. Build `live.Manager` with a nil live client in realtime modes. Keep the sweeper.
  - Tests: ownership, idempotency, empty transcript, oversized payload, stale checkpointed call, nil-client Manager.
  - _Requirements: R5, R9_

- [x] 5. CSP for the realtime origin
  - Extend `SecurityOptions` with extra `connect-src` origins. Pass the provider origin from `main.go`. Check `media-src` and `blob:` needs.
  - Tests: `security_test.go` for each provider and for gemini mode.
  - _Requirements: R8_

- [x] 6. Frontend feature flag and avatar stream playback
  - Read the Next.js docs in `frontend/node_modules/next/dist/docs/` first. Extend `useFeatures`. Add `AvatarHandle.playStream` with the muted `<audio>` workaround.
  - Tests: wiring with mocked `AudioContext` and `MediaStream`.
  - _Requirements: R2, R7_

- [x] 7. `RealtimeCallClient`, `TranscriptCollector` and mic capture
  - Implement per the design. Pass the remote track to `avatar.playStream`.
  - Tests: collector table tests, client tests with fake peer connection and data channel.
  - _Requirements: R4, R5, R7_

- [x] 8. Checkpoint, finish, unload and reconnect wiring
  - 20 s checkpoints when changed, finish on End, `keepalive` fetch on `pagehide`, reconnect with `call_id` and bounded backoff, local `max_call_seconds`.
  - Tests: fake timers for cadence, end flow, unload and reconnect.
  - _Requirements: R5, R6_

- [x] 9. Select the client in `call-screen.tsx`
  - Branch on `live_provider`. Disable "Start call" until features load. Consistent error handling for capacity, consent and mic permission.
  - Tests: `call-screen.test.tsx` for both modes.
  - _Requirements: R2, R9_

- [x] 10. Docs and hardening (no deploy changes)
  - Update `.env.example` and README (variables, per-provider setup, data-flow diagram, privacy note). Write `docs/REALTIME.md` with a per-provider smoke checklist. Do not modify `deploy/cloudbuild.yaml`. Run the full Go and frontend suites and lint.
  - _Requirements: R8_
