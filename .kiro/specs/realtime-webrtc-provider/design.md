# Design: Realtime WebRTC live provider

Full operational detail lives in `docs/REALTIME.md`. This file records the design decisions from the approved plan.

## Overview
The browser connects straight to OpenAI or Azure OpenAI over WebRTC using a short-lived token minted by the Feelio server. The browser builds the transcript and posts it to the server, which runs the same finalize, summary and memory pipeline used for Gemini calls.

## Architecture
```mermaid
sequenceDiagram
  participant B as Browser
  participant S as Feelio server
  participant P as OpenAI / Azure OpenAI
  B->>S: GET /features -> {live_provider}
  B->>S: POST /calls/realtime {member_id[, call_id]}
  S->>S: create/resume call, build instructions + memory
  S->>P: POST .../realtime/client_secrets
  P-->>S: ephemeral value
  S-->>B: {call_id, token, webrtc_url, opening_cue, max_call_seconds}
  B->>P: SDP offer (Bearer ephemeral) -> SDP answer
  B<<->>P: WebRTC audio + oai-events datachannel
  loop ~20s
    B->>S: PUT /calls/{id}/transcript (checkpoint)
  end
  B->>S: POST /calls/{id}/finish {turns}
  S->>S: Finalize + StartSummary + KG enqueue
```

## Components and Interfaces

### Server components
- `internal/config`: `LIVE_PROVIDER`, `REALTIME_MODEL`, `REALTIME_VOICE`, `REALTIME_TRANSCRIBE_MODEL`, `REALTIME_SECRET_TTL`, `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `AZURE_OPENAI_ENDPOINT` or `AZURE_OPENAI_RESOURCE`, `AZURE_OPENAI_API_KEY`, `AZURE_REALTIME_DEPLOYMENT`, `AZURE_TRANSCRIBE_DEPLOYMENT`. Validated per provider at startup.
- `internal/realtime`: `Minter` interface `Mint(ctx, SessionSpec) (Secret, error)`. `Secret` holds `Token`, `ExpiresAt`, `WebRTCURL`. One implementation per provider. 15 s timeout, safe error mapping, never logs token or key.
- `internal/api/calls_realtime.go`: start, checkpoint and finish handlers. Shared checks (rate limit, consent, ownership, resume or create) are factored out of `startCall`.
- `live.Manager`: built without a Gemini live client in realtime modes. Still provides Finalize, StartSummary, RetrySummary and the sweeper. `CallRuntime.Available()` is true when there is no live client.
- `internal/web/security.go`: `SecurityOptions` accepts extra `connect-src` origins.
- Migration: `calls.provider` (default `'gemini'`).

### Frontend components
- `useFeatures` returns `{memory, live_provider}`.
- `RealtimeCallClient`: `getUserMedia` (echo cancellation, noise suppression), `RTCPeerConnection` with an `oai-events` data channel, SDP exchange against `webrtc_url`, `response.create` with `opening_cue` on open, mute via `track.enabled`, End via `close()`. Emits the same `CallEvents` and `CallState` as `CallClient`.
- `TranscriptCollector`: pure module. Handles input-transcription-completed and output transcript delta and done events, in both GA names (`response.output_audio_transcript.*`) and legacy names (`response.audio_transcript.*`). Orders turns by item order because the user's transcript can arrive after the assistant starts. Emits `onCaption`, `onInterrupted` (on `input_audio_buffer.speech_started`) and `onTurnComplete`. Exposes `turns()`.
- `AvatarHandle.playStream(stream)`: `createMediaStreamSource` on `head.audioCtx` into `audioSpeechGainNode`, so TalkingHead gain and HeadAudio lip-sync share one clock. The stream is also attached to a muted `<audio>` element because Chromium otherwise delivers no data to WebAudio.
- `call-screen.tsx` picks `CallClient` or `RealtimeCallClient` from `live_provider`. UI, consent, mute, end dialog and avatar are shared.

## Data Models
- `calls.provider text not null default 'gemini'` (migration). `calls.model` records `gpt-realtime-2.1` or the Azure deployment.
- `SessionSpec`: model, instructions, voice, transcription model, semantic VAD, expiry.
- `Secret`: `Token`, `ExpiresAt`, `WebRTCURL`.
- Start response: `{call_id, provider, token, expires_in, webrtc_url, model, opening_cue, max_call_seconds}`.
- Checkpoint and finish body: `{turns: [{role: "member"|"companion", text, ...}]}`, with caps on turn count, text length and body size.
- `GET /features`: `{memory, live_provider}`.

## Key decisions and trade-offs
| Decision | Reason | Cost |
| --- | --- | --- |
| Browser holds the provider session (WebRTC) | Lowest latency, no server media relay, no server capacity slots | Transcript is built client-side and needs validation and checkpoints |
| Minter behind an interface | Two providers now, Entra ID later | One extra abstraction |
| Server returns `webrtc_url` | Client has no provider branching | Server must know both URL shapes |
| Accept browser `session.update` risk | A user can only alter their own call | Server-proxied SDP would close it, deferred |
| Summaries stay on Gemini | No change to the summary and memory pipeline | `GEMINI_API_KEY` needed in all modes |
| `keepalive` fetch on unload | `sendBeacon` cannot send the Bearer header | Slightly less reliable than a beacon on some browsers |

## Error handling
- Provider mint failure: 502 with a generic message.
- Wrong-mode route: clear error.
- Reconnect: bounded backoff (`backoffMs`), then surface an error state.
- Abandoned call with empty transcript: finalized as abandoned or skipped by the sweeper.

## Testing strategy
- Go: config table tests, `httptest` fake provider per minter, handler tests (consent, wrong member, resume, ended call, 502 without leak, wrong mode), finish idempotency and validation, sweeper over a checkpointed call, Manager with nil client, CSP per provider.
- Frontend: collector table tests (out-of-order, partial, interrupted), client tests with fake `RTCPeerConnection` and `RTCDataChannel`, fake-timer tests for checkpoint, end, unload and reconnect, `call-screen` tests for both modes, `playStream` with a mocked `AudioContext`.
- Manual: per-provider smoke checklist in `docs/REALTIME.md`.

## Correctness Properties
- The API key and the stored system prompt are never returned to the browser by any endpoint, and the minted token is never logged.
- `POST /calls/{id}/finish` is idempotent: calling it again on a finished call returns 200 and changes nothing.
- A call is only readable or writable by its owner. Another user's `call_id` behaves as not found.
- With `LIVE_PROVIDER` unset, behavior is identical to the Gemini-only app.
- After a call ends by any path (End, tab death swept later, reconnect failure), the transcript stored is the last checkpoint or final turns, and the summary and memory jobs run exactly once.
- The CSP includes a provider origin only in the matching mode.
