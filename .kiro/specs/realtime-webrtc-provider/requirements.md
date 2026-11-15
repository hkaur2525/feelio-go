# Requirements: Realtime WebRTC live provider (OpenAI and Azure OpenAI)

Reconstructed from the approved plan in Kiro session `sess_08ef3b2d` (2026-11-08). Implemented in commit `0033c2a`. Detailed behavior is in `docs/REALTIME.md`.

## Introduction
Feelio's "Talk" flow originally supported only Gemini Live through a server-side WebSocket. This feature adds a second path. The browser connects directly to the OpenAI Realtime API (OpenAI direct or Azure OpenAI) over WebRTC with a server-minted ephemeral token. The browser builds the transcript and sends it to the backend, which runs the same finalize, summary and knowledge-graph pipeline as before.

## Requirements

### R1. Provider selection
**User story:** As an operator, I want to pick the voice provider in server config, so that I can switch engines without a frontend rebuild.
1. WHEN `LIVE_PROVIDER` is `gemini`, `openai` or `azure_openai` THEN the server SHALL use that provider.
2. WHEN `LIVE_PROVIDER` is unset THEN the server SHALL use `gemini`, and existing behavior SHALL be unchanged.
3. WHEN a realtime provider is selected and a required key, endpoint or deployment is missing THEN startup SHALL fail with a clear error.
4. All provider settings SHALL live in server env only. Nothing provider-specific SHALL go in frontend env files.
5. Secrets SHALL be redacted from logged config.

### R2. Frontend discovery
**User story:** As the frontend, I want to learn the active provider from the backend, so that the same "Talk" button works in every mode.
1. `GET /api/v1/features` (authenticated) SHALL return `{memory, live_provider}`.
2. The "Start call" action SHALL stay disabled until features have loaded.

### R3. Starting a call
**User story:** As a signed-in parent or child, I want the call to start with the same safety checks as before.
1. `POST /api/v1/calls/realtime` SHALL apply the same rate limit, consent and member-ownership checks as the Gemini start.
2. The server SHALL build the same safety-focused prompt, including profile and memory briefing, and mint an ephemeral token from the provider.
3. The response SHALL contain `call_id`, `provider`, `token`, `expires_in`, `webrtc_url`, `model`, `opening_cue` and `max_call_seconds`, with `Cache-Control: no-store`.
4. The API key and the system prompt text SHALL never reach the browser outside the token's session config.
5. IF the provider fails THEN the server SHALL return 502 and SHALL NOT leak secrets in the response or logs.
6. The realtime route SHALL be mounted only in realtime modes, and `POST /calls` only in gemini mode (a clear error for the wrong mode).

### R4. Provider-specific endpoints
1. For `openai`, the server SHALL mint at `{base}/v1/realtime/client_secrets` with Bearer auth, and return `webrtc_url` `{base}/v1/realtime/calls`.
2. For `azure_openai`, the server SHALL mint at `https://{resource}.openai.azure.com/openai/v1/realtime/client_secrets` with the `api-key` header and no `api-version`, and return `webrtc_url` `.../openai/v1/realtime/calls?webrtcfilter=on`.
3. The default model SHALL be `gpt-realtime-2.1` (for Azure, the deployment name).
4. The browser client SHALL be provider-agnostic and use only the `webrtc_url` it is given.

### R5. Transcript and finish
1. The browser SHALL build the transcript from `oai-events` data-channel events and send it to `PUT /api/v1/calls/{id}/transcript` about every 20 s when it has changed.
2. On End, the browser SHALL call `POST /api/v1/calls/{id}/finish` with the turns. The server SHALL finalize, start the summary and enqueue memory extraction.
3. `finish` SHALL be idempotent. An already-finished call returns 200 with current state.
4. The server SHALL validate roles (`member` or `companion`), cap turn count, text length and body size, use server time for `ended_at`, and scope every call to its owner.
5. WHEN the tab dies mid-call THEN the existing stale-call sweeper (about 3 minutes) SHALL finalize the call from its last checkpoint.
6. On page unload the browser SHALL use `fetch` with `keepalive: true`, not `sendBeacon`.

### R6. Reconnect
1. WHEN the WebRTC connection drops THEN the client SHALL call `POST /calls/realtime` with `call_id` and reconnect with bounded backoff.
2. The server SHALL mint a fresh token and give the companion the stored transcript as prior conversation.
3. The client SHALL enforce `max_call_seconds` locally.

### R7. Avatar
1. The remote WebRTC audio track SHALL drive TalkingHead audio and HeadAudio lip-sync on one audio clock.

### R8. Security and privacy
1. The server CSP `connect-src` SHALL include the provider origin only in the matching realtime mode.
2. The README and `.env.example` SHALL document that the child's profile and memory briefing are sent to the provider as instructions, and that call audio goes to it directly.
3. `deploy/cloudbuild.yaml` SHALL NOT be changed by this feature. The operator supplies secrets and env.

### R9. Shared downstream behavior
1. Summaries SHALL stay on Gemini, so `GEMINI_API_KEY` is still required for summaries in every mode.
2. `calls.provider` SHALL record which provider ran each call, and `calls.model` the model.
3. Call history, summaries, "Try again", risk flags and memory SHALL behave the same in every mode.

## Out of scope
- Entra ID auth (keep the minter behind an interface for later).
- Server-proxied SDP exchange (would block `session.update` from the browser; accepted risk for now).
- A non-Gemini summarizer.
