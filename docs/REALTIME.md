# Realtime voice: OpenAI and Azure OpenAI over WebRTC

Feelio can run calls on two kinds of voice engine:

- **Gemini Live** (`LIVE_PROVIDER=gemini`, the default). The browser streams audio to the Feelio server over a
  WebSocket, and the server relays it to Gemini Live. This path is unchanged and described in the README.
- **The OpenAI Realtime API** (`LIVE_PROVIDER=openai` or `azure_openai`), using `gpt-realtime-2.1` by default.
  The browser connects **directly** to OpenAI or Azure OpenAI over WebRTC, using a short-lived token the Feelio
  server mints. The server never carries audio. The browser builds the transcript and hands it to the server,
  which runs the same finalise, summary and memory pipeline as for Gemini.

This document covers the second path end to end: the design, the code, the configuration, how to test it, and
the known limits.

## Goals and non-goals

Goals:

- One switch (`LIVE_PROVIDER` in the server env) picks the voice engine. The app learns it from the server, so
  nothing about the provider lives in frontend env files.
- Provider keys stay on the server. The browser only ever holds a token that expires in minutes and is bound to
  a session the server configured (model, prompt, voice).
- The same product: the same consent screen, avatar with lip-sync, prompt (persona, safety rules, profile, memory),
  call history, summaries, risk flags and memory as Gemini calls.
- No lost conversations: periodic checkpoints, an unload checkpoint, reconnect, and the existing stale-call
  sweeper.
- OpenAI direct and Azure OpenAI behind one interface, with the browser code unaware of which one it is using.

Non-goals (for now):

- Running both engines at once or choosing per user. `/features` is the place to add that later (see
  [Future work](#future-work)).
- Moving summaries off Gemini. Summaries still use `GEMINI_API_KEY` in every mode.
- Microsoft Entra ID authentication for Azure (API key only today; the minter is an interface so it can be added).
- Proxying the SDP exchange through the server (see [Security](#security)).

## Architecture

```mermaid
flowchart LR
  subgraph Browser
    UI[Call screen] --> RC[RealtimeCallClient]
    RC --> TC[TranscriptCollector]
    RC --> AV[AvatarStage<br/>TalkingHead + HeadAudio]
  end
  subgraph Feelio server
    API[/REST API /api/v1/]
    MINT[internal/realtime<br/>Minter]
    PREP[live.RealtimePreparer<br/>prompt + memory]
    MGR[live.Manager<br/>finalise, summary, sweeper]
    DB[(PostgreSQL)]
    KG[Memory worker]
  end
  P[(OpenAI / Azure OpenAI<br/>Realtime)]
  G[(Gemini<br/>summaries)]

  RC -- "1 POST /calls/realtime" --> API
  API --> PREP --> DB
  API --> MINT -- "2 POST client_secrets" --> P
  RC -- "3 SDP offer + token" --> P
  RC <-. "4 audio (WebRTC media)<br/>events (oai-events channel)" .-> P
  RC -- "5 PUT /calls/{id}/transcript" --> API
  RC -- "6 POST /calls/{id}/finish" --> API
  API --> MGR --> DB
  MGR --> G
  MGR --> KG
```

Compared with Gemini, three responsibilities move:

| Concern | Gemini (`gemini`) | Realtime (`openai`, `azure_openai`) |
| --- | --- | --- |
| Media path | Browser ⇄ server (WebSocket) ⇄ Gemini | Browser ⇄ provider (WebRTC) |
| Who holds the provider session | Server (`live.session`) | Browser (`RealtimeCallClient`) |
| Who builds the transcript | Server (`live.Transcript`) | Browser (`TranscriptCollector`) |
| Checkpoints | Server, every 20 s | Browser → `PUT /calls/{id}/transcript`, every 20 s |
| Capacity limit | `MAX_CONCURRENT_CALLS` slots on the instance | Not applicable (no media on the server) |
| Reconnect | New ticket, Gemini resume handle | New token, prior transcript in the prompt |
| Finalise, summary, memory | `live.Manager` | `live.Manager` (same code) |

Everything after the call ends is shared, so call history, summaries, "Try again", risk flags and memory
behave the same whichever engine ran the call.

## Call lifecycle

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser
  participant S as Feelio server
  participant P as OpenAI / Azure OpenAI
  B->>S: GET /features
  S-->>B: {memory, live_provider, live_voice}
  Note over B: User taps "Start call" (mic permission, audio unlocked)
  B->>S: POST /calls/realtime {member_id}
  S->>S: rate limit, consent, member ownership, create call row
  S->>S: load profile + memory briefing, build system prompt
  S->>P: POST …/realtime/client_secrets (API key, session config)
  P-->>S: {value: ek_…, expires_at}
  S-->>B: {call_id, token, webrtc_url, opening_cue, max_call_seconds, …}
  B->>P: POST webrtc_url (application/sdp, Bearer ek_…)
  P-->>B: SDP answer
  B-->>P: mic track (WebRTC)
  P-->>B: companion audio track → avatar
  B->>P: oai-events: conversation.item.create (system: opening_cue), then response.create
  loop conversation
    P-->>B: transcript and lifecycle events (oai-events)
    B->>S: PUT /calls/{id}/transcript (every 20 s if changed)
  end
  Note over B: "End call"
  B->>S: POST /calls/{id}/finish {turns}
  S->>S: FinishCall, enqueue memory extraction
  S-->>B: {status: completed, summary_status: pending}
  S->>S: summarise in background (Gemini)
```

### 1. Learning the provider

`GET /api/v1/features` (authenticated) returns:

```json
{ "memory": true, "live_provider": "azure_openai", "live_voice": "marin" }
```

The talk page (`frontend/app/dashboard/talk/page.tsx`) waits for this and passes `live_provider` to
`CallScreen`. The "Start call" button does not appear until it has loaded, so the app never starts a call on
the wrong engine. `live_voice` is informational: the voice is fixed by the server in the session config.

### 2. Starting a call: `POST /api/v1/calls/realtime`

Request:

```json
{ "member_id": "…", "call_id": "…optional, to resume…" }
```

The handler (`internal/api/calls_realtime.go`, `startRealtimeCall`) first runs `beginCall`, the checks shared
with the Gemini start (`internal/api/calls.go`):

1. Per-user rate limit (the same limiter as Gemini starts).
2. Call consent must be recorded (`403 consent_required` otherwise).
3. The family member must belong to the user (`404` otherwise).
4. Create the call row, or for `call_id`: check it belongs to this user and member and is still `in_progress`
   (`409 call_ended` if not).

Then:

5. `live.RealtimePreparer.PrepareRealtime` loads the call context through the same `DBLoader` the Gemini
   WebSocket uses: profile, interests, psychological profile, social needs, country (for crisis lines), and the
   memory briefing (best effort, 400 ms budget). It builds the system prompt with `live.BuildSystemInstruction`.
   When resuming a call that has a stored transcript, that transcript goes into the prompt as `Prior`, and the
   opening cue becomes `live.ResumeCue` ("the connection dropped… pick up where you left off") instead of
   `live.OpeningCue`.
6. The minter asks the provider for an ephemeral token (see [Token minting](#token-minting)).

Response (`201`, `Cache-Control: no-store`):

```json
{
  "call_id": "…",
  "provider": "openai",
  "token": "ek_…",
  "expires_in": 120,
  "webrtc_url": "https://api.openai.com/v1/realtime/calls",
  "model": "gpt-realtime-2.1",
  "opening_cue": "[The call has just connected. Greet Mia warmly …]",
  "max_call_seconds": 1800,
  "resumed": false
}
```

The system prompt is **not** in the response. It is baked into the token's session on the server, so the
browser never sees the child's profile text.

Errors: `429 rate_limited`, `403 consent_required`, `404 not_found`, `409 call_ended`, `422` (bad member id), and
`502 provider_unavailable` if minting fails. The `502` body is a generic message. The provider's status and
message go to the server log (`mint realtime token`), never to the client.

### 3. Connecting: WebRTC to the provider

`RealtimeCallClient` (`frontend/lib/call/realtime-client.ts`):

1. Opens the microphone with echo cancellation, noise suppression and auto gain (`getMicStream` in
   `frontend/lib/call/mic.ts`). Echo cancellation matters because the companion plays from the same device.
2. Creates an `RTCPeerConnection`, adds the mic track, and opens the `oai-events` data channel.
3. Creates an SDP offer and POSTs it to `webrtc_url` with `Authorization: Bearer <token>` and
   `Content-Type: application/sdp`. The answer SDP becomes the remote description.
4. When the data channel opens: the state becomes `live`, the checkpoint timer starts, and it starts the
   conversation, because the model does not speak first on its own. It adds `opening_cue` as a **system message**
   (`conversation.item.create`), then sends a bare `response.create`. The cue must not go in
   `response.create.instructions`: those override the session's instructions for that response, so the greeting
   would run without the persona, age guidance, safety rules, profile and memory.
5. The remote audio track is handed to the avatar (`AvatarHandle.playStream`).

The client has no provider-specific code: the server decides the URL (OpenAI or Azure) and the token.

### 4. During the call

- **Audio** flows over WebRTC media in both directions. Turn-taking uses the provider's `semantic_vad`.
  Barge-in is handled by the provider. Over WebRTC the server truncates unplayed audio itself.
- **Mute** sets `track.enabled = false` on the mic track. The connection stays up.
- **Events** arrive on `oai-events` and go to the `TranscriptCollector` (see [Transcript](#transcript)), which
  drives captions, interruption and turn-complete events for the UI.
- **Checkpoints**: every 20 s, if the transcript changed since the last successful save, the client sends
  `PUT /calls/{id}/transcript {turns}`. A failed checkpoint is retried on the next tick. Each checkpoint also
  refreshes the call's `updated_at`, which keeps the sweeper away.
- **Page hide** (`pagehide`): the client sends a checkpoint with `fetch(…, {keepalive: true})` so it survives the
  page going away. It does **not** end the call, because the page may come back from the back/forward cache.
  `sendBeacon` is not used because it cannot send the `Authorization` header.
- **Time limit**: the client ends the call itself after `max_call_seconds` (from `MAX_CALL_MINUTES`).
- **Quiet child** (`frontend/lib/call/quiet-cues.ts`, the counterpart of `internal/live/quiet.go`): the model only
  speaks when something happens, and silence is not an event, so a prompt rule alone can't make it check in.
  `idle_timeout_ms` exists but only with `server_vad`, and it has no backoff. Instead, the start response carries
  `quiet_cues` (`live.QuietCue` wording, three of them), `unanswered_cue` and `quiet_after_seconds` (12). The
  client watches `output_audio_buffer.started` / `.stopped` / `.cleared` and `input_audio_buffer.speech_started` /
  `.stopped`, all forwarded by Azure's `webrtcfilter`.
  - 12 s after the companion finishes with no reply, it sends the next quiet cue, gentler first.
  - 12 s after the child stops talking with no companion reply, it sends the unanswered cue.
  - It sends at most three cues per silence, and the count resets when the child talks.
  - It never sends cues while either side is speaking, while muted, or after End.

  Cues are sent like the opening cue: a system item plus a bare `response.create`, so the system prompt stays in
  force and the cue stays out of the transcript.

### 5. Ending: `POST /api/v1/calls/{id}/finish`

On "End call" the client stops sending audio (mic track disabled) but keeps listening for 800 ms. This lets
the transcription of the child's last sentence arrive. Then it tears down the peer connection and sends the
final transcript:

```json
{ "turns": [ { "role": "companion", "text": "Hi Mia! …", "ts": "2026-…Z" }, { "role": "member", "text": "…", "ts": "…" } ] }
```

The server (`live.Manager.FinishClientCall`):

1. Loads the call scoped to the owner (`404` for anyone else).
2. If it is already finished, returns the stored `{status, summary_status}`. **Finish is idempotent**: a retry,
   a late unload request or a race with the sweeper changes nothing.
3. If the final transcript is empty (for example the browser lost its connection), it uses the last checkpoint
   instead of throwing the conversation away.
4. Calls `Manager.Finalize`, the same as Gemini: the call is stored as `completed` (or `abandoned` with no turns,
   summary `skipped`), and memory extraction is queued when `KG_ENABLED=true`.
5. Starts the summary in the background (`Manager.StartSummary`).

Response `200 {"status":"completed","summary_status":"pending"}`. The browser shows the "Great talking with
you" screen, and the parent sees the summary under Calls when it is ready.

If `finish` fails with a network or 5xx error the client retries twice with backoff. A 4xx is not retried. In
every case the call screen ends: the last checkpoint is already on the server and the sweeper finishes the call.

### 6. Failure and recovery

| What happens | What the client does | What the server does |
| --- | --- | --- |
| `connectionState` becomes `disconnected` | Waits 4 s; if it recovers, nothing | Nothing |
| `failed` or `closed`, the data channel closes, or setup takes more than 15 s | Checkpoints, tears down, reconnects with backoff (1 s, 2 s, 4 s, 8 s), up to 4 times | `POST /calls/realtime` with `call_id`: new token, prior transcript in the prompt, resume cue |
| Reconnects exhausted | Error screen ("what we heard so far was saved") | Sweeper finishes the call from the last checkpoint after `StaleAfter` (3 min) |
| `POST /calls/realtime` → 409 `call_ended` | Shows the call as ended | Nothing |
| `POST /calls/realtime` → 403, 404, 422 | Error, no retry | Nothing |
| `POST /calls/realtime` → 429 or 5xx (including 502) | Retries with backoff | Logs the provider error |
| Tab closed or crashed mid-call | `pagehide` checkpoint (best effort); `dispose()` sends `finish` with `keepalive` when navigating away inside the app | Sweeper finishes the call from the last checkpoint |
| Server restarts mid-call | Nothing (media does not touch the server) | Checkpoints and finish work on any instance |

A server restart does not interrupt a realtime call, because no audio goes through the server. This differs
from Gemini, where the browser reconnects on close code 1012.

## Token minting

`internal/realtime/minter.go` implements:

```go
type Minter interface {
    Mint(ctx context.Context, spec SessionSpec) (Secret, error) // Secret{Token, ExpiresAt, WebRTCURL, Model}
    Provider() string   // "openai" | "azure_openai"
    ModelLabel() string // stored in calls.model, e.g. "openai/gpt-realtime-2.1"
}
```

| | OpenAI | Azure OpenAI |
| --- | --- | --- |
| Mint URL | `{OPENAI_BASE_URL}/v1/realtime/client_secrets` | `{AZURE_OPENAI_ENDPOINT}/openai/v1/realtime/client_secrets` (no `api-version`) |
| Auth header | `Authorization: Bearer $OPENAI_API_KEY` | `api-key: $AZURE_OPENAI_API_KEY` |
| `session.model` | model id (`gpt-realtime-2.1`) | **deployment name** (`AZURE_REALTIME_DEPLOYMENT`) |
| `expires_after` | sent (`REALTIME_SECRET_TTL`) | not sent (unconfirmed for Azure); the provider default applies |
| WebRTC URL given to the browser | `{base}/v1/realtime/calls` | `{endpoint}/openai/v1/realtime/calls?webrtcfilter=on` |

The session body:

```json
{
  "expires_after": { "anchor": "created_at", "seconds": 120 },
  "session": {
    "type": "realtime",
    "model": "gpt-realtime-2.1",
    "instructions": "<full Feelio system prompt>",
    "audio": {
      "input": {
        "transcription": { "model": "gpt-4o-mini-transcribe" },
        "turn_detection": { "type": "semantic_vad" }
      },
      "output": { "voice": "marin" }
    }
  }
}
```

`output_modalities` is not set, so it takes the API default `["audio"]`: the model replies with audio **plus a
transcript of what it said**. The API does not allow requesting text and audio at the same time.

Behaviour:

- 15 s timeout per mint. The response body is read with a 1 MiB cap.
- Errors: a non-200 becomes `*realtime.UpstreamError{Status, Message}`, where `Message` is the provider's
  `error.message` truncated to 200 characters. A missing or unreadable token is an error.
- Neither the request (key, prompt) nor the token is ever logged.

## Transcript

### Where each side comes from

The two sides of the conversation come from different places, and this matters for every downstream feature:

| Side | Source | Event |
| --- | --- | --- |
| Companion | The realtime model's own transcript of its speech | `response.output_audio_transcript.delta` / `.done` |
| Child | A **separate** speech-to-text model run by the provider alongside the session | `conversation.item.input_audio_transcription.completed` |

The realtime model is speech to speech: it consumes the child's audio directly and does not produce text for
it. OpenAI's reference for `client_secrets` describes input transcription as off by default and not native to
the model. It runs asynchronously through the transcription endpoint and is guidance about what was said,
not precisely what the model heard. Turning VAD on does not enable it. Without it the child's event never
fires, and the saved transcript, summary and memory would contain only the companion's lines.

**Azure needs a transcription deployment.** On Azure, `audio.input.transcription.model` must be the name of an
existing transcription model **deployment** on the same resource, not a model id. If no deployment has that name,
Azure fails each transcription with `conversation.item.input_audio_transcription.failed`. With `webrtcfilter=on`
that event (like `error`) is not forwarded to the browser. The symptom is a call that works normally, but the
stored transcript has only `companion` turns. The fix is to deploy `gpt-4o-mini-transcribe` (or `gpt-4o-transcribe`
/ `whisper-1`) in Foundry on the realtime model's resource, and set `AZURE_TRANSCRIBE_DEPLOYMENT` to its deployment
name. The startup log shows the value in use as `realtime_transcribe_model`.

So Feelio **turns it on by default** (`REALTIME_TRANSCRIBE_MODEL=gpt-4o-mini-transcribe`). Set it to
`gpt-4o-transcribe` for better accuracy on young children's speech, or `off` / `none` to disable it. Its usage is
billed separately from the realtime model.

### TranscriptCollector

`frontend/lib/call/realtime-transcript.ts` is a pure module, with no DOM or WebRTC, that turns events into
ordered turns.

| Event | Effect |
| --- | --- |
| `conversation.item.added` / `.created` (message, role `user` or `assistant`) | Registers the item at its position, right after `previous_item_id` |
| `conversation.item.input_audio_transcription.completed` | Sets the child's text; caption |
| `response.output_audio_transcript.delta` (and legacy `response.audio_transcript.delta`) | Appends the companion's text; caption per fragment |
| `response.output_audio_transcript.done` (and legacy `.done`) | Replaces the text with the final transcript |
| `input_audio_buffer.speech_started` | `onInterrupted` (closes the caption line) |
| `response.done` | `onTurnComplete` |
| anything else, or malformed JSON | Ignored |

Ordering: the child's transcription finishes **after** the companion has started replying. Turns are placed by
the server's item order (`previous_item_id`), not by the order events arrive. Without this, transcripts would
read "companion, companion, child".

Other rules: empty turns are dropped, each turn is capped at 4,000 characters, and `version` only increases when
text changes. The client uses `version` to skip checkpoints that would change nothing.

### Server-side validation

The browser is untrusted. `readTranscript` in `internal/api/calls_realtime.go`:

- Rejects unknown fields and bodies over 1 MiB (`400`).
- Rejects more than 2,000 turns (`413`).
- Rejects roles other than `member` and `companion` (`422`).
- Trims text, drops empty turns, strips invalid UTF-8, caps text at 4,000 characters.
- Replaces missing or future timestamps with the server time.
- `ended_at` and the duration always come from the server clock.

## Avatar and lip-sync

Gemini delivers raw PCM, which `PcmPlayer` plays into TalkingHead's `audioSpeechGainNode`. HeadAudio, the
viseme model, listens on that node. WebRTC delivers a `MediaStream` instead, so `AvatarHandle` gained:

- `playStream(stream)`: `attachRemoteStream` (`frontend/lib/call/stream-playback.ts`) does
  `audioCtx.createMediaStreamSource(stream).connect(audioSpeechGainNode)`. The companion's voice then goes through
  the same gain and the same HeadAudio analysis on the same `AudioContext` clock, and lip-sync works as for Gemini.
- `stopStream()`: disconnects. It is called on end, error, reset and unmount.

Chromium does not deliver samples from a remote WebRTC stream to Web Audio unless the stream is also attached to
a media element. `attachRemoteStream` attaches it to a **muted** `Audio` element, so the sound plays once,
through the graph. `audioCtx.resume()` still happens in the "Start call" click (`unlock()`), which mobile Safari
requires.

`interrupt()` has nothing to drop for a stream: over WebRTC the provider truncates unplayed audio itself.

## Configuration

All settings are server env. Values are validated at startup, and a realtime provider with a missing key or
endpoint stops the server with a clear error. Secrets are redacted from the startup log.

| Variable | Default | Used by | Notes |
| --- | --- | --- | --- |
| `LIVE_PROVIDER` | `gemini` | all | `gemini`, `openai` or `azure_openai` (case-insensitive) |
| `REALTIME_MODEL` | `gpt-realtime-2.1` | openai, azure | OpenAI model id; on Azure, overridden by `AZURE_REALTIME_DEPLOYMENT` |
| `REALTIME_VOICE` | `marin` | openai, azure | `alloy`, `ash`, `ballad`, `coral`, `echo`, `sage`, `shimmer`, `verse`, `marin`, `cedar`. Lower-cased. Fixed per session once the model has spoken |
| `REALTIME_TRANSCRIBE_MODEL` | `gpt-4o-mini-transcribe` | openai, azure | Child-side transcription; `off` / `none` disables |
| `REALTIME_SECRET_TTL` | `120` | openai | Seconds, 10–7200; how long a token may start a connection |
| `OPENAI_API_KEY` | | openai | Required |
| `OPENAI_BASE_URL` | `https://api.openai.com` | openai | Must be a bare https origin |
| `AZURE_OPENAI_ENDPOINT` | | azure | `https://{resource}.openai.azure.com`, bare https origin |
| `AZURE_OPENAI_RESOURCE` | | azure | Alternative to the endpoint: just the resource name |
| `AZURE_OPENAI_API_KEY` | | azure | Required |
| `AZURE_REALTIME_DEPLOYMENT` | | azure | Deployment name of the realtime model, e.g. one you named `gpt-realtime-2.1` |
| `AZURE_TRANSCRIBE_DEPLOYMENT` | (falls back to `REALTIME_TRANSCRIBE_MODEL`) | azure | Deployment name of a transcription model (e.g. `gpt-4o-mini-transcribe`) on the **same resource**. Required for the child's side of the transcript; `off` disables |
| `LIVE_VOICE` | `Aoede` | gemini | Gemini voice; voice names differ between providers, so they are separate settings |
| `GEMINI_API_KEY` | | all | Gemini calls **and summaries in every mode**; without it realtime calls are saved but summaries fail |
| `MAX_CALL_MINUTES` | `30` | all | Sent to the browser as `max_call_seconds` |

Examples:

```sh
# OpenAI direct
LIVE_PROVIDER=openai
OPENAI_API_KEY=sk-…
REALTIME_VOICE=marin
GEMINI_API_KEY=…            # summaries

# Azure OpenAI
LIVE_PROVIDER=azure_openai
AZURE_OPENAI_RESOURCE=my-resource          # or AZURE_OPENAI_ENDPOINT=https://my-resource.openai.azure.com
AZURE_OPENAI_API_KEY=…
AZURE_REALTIME_DEPLOYMENT=gpt-realtime-2.1 # your deployment name
AZURE_TRANSCRIBE_DEPLOYMENT=my-mini-transcribe # deployment of gpt-4o-mini-transcribe on the same resource
GEMINI_API_KEY=…
```

For Azure, deploy a realtime model in a supported region in the Foundry portal first, and check that the
transcription model you choose is available on the same resource. Deployment secrets and env are supplied the
same way as the rest of the server's settings. Nothing in `deploy/cloudbuild.yaml` is specific to this feature.

## Security

- **Keys** stay on the server. The browser gets a provider token that expires in minutes and is tied to the
  session config the server chose. The token is sent with `Cache-Control: no-store`, kept only in memory, and never
  logged on either side.
- **Prompt** (profile, memory) is in the token's session and is not sent to the browser.
- **Content-Security-Policy**: `connect-src` gets the provider's origin (`https://api.openai.com` or the Azure
  endpoint) only in realtime modes. `cleanOrigins` in `internal/web/security.go` accepts only bare https origins,
  so configuration cannot inject policy text.
- **Authorization**: every endpoint requires the user's Bearer token. Calls are always looked up by
  `(id, owner_id)`, so another user's call is a `404`, never a `403` that would reveal it exists.
- **Untrusted transcript**: validated and capped as described in [Server-side validation](#server-side-validation).
  A user can only write the transcript of their own in-progress call, and a late checkpoint cannot alter a
  finished call: `CheckpointCall` only updates `in_progress` rows, and `CheckpointClientCall` refuses finished calls.
- **Known limit, `session.update`**: the user's own browser holds the token and could change its session over the
  data channel (for example the instructions). This only affects that user's own call and cannot read anyone
  else's data. Proxying the SDP exchange through the server, so the browser never holds the token, is the
  hardening option if this matters.
- **Rate limiting**: realtime starts share the per-user call limiter with Gemini, which bounds how many tokens one
  user can mint.

## Privacy

In realtime modes:

- The child's **audio** goes directly to OpenAI or Azure OpenAI.
- The **system prompt** sent to the provider contains the profile answers and, with memory on, the memory
  briefing.
- The child's speech is also sent to the provider's **transcription** model.

Confirm the provider's region, retention and data-handling terms (and, for Azure, the resource's region and abuse
monitoring settings) before enabling a realtime provider for real families, as with the memory feature
(`docs/MEMORY.md`). Feelio itself still stores only text (transcript and summary), never audio.

## Code map

Server:

| File | Role |
| --- | --- |
| `internal/config/realtime.go` | `LIVE_PROVIDER`, realtime settings, validation, `IsRealtime`, `RealtimeOrigin`, `ActiveVoice` |
| `internal/realtime/minter.go` | Ephemeral-token minting for OpenAI and Azure |
| `internal/api/calls.go` | `beginCall` (checks shared by both start endpoints); route switch per mode |
| `internal/api/calls_realtime.go` | `POST /calls/realtime`, `PUT /calls/{id}/transcript`, `POST /calls/{id}/finish`, transcript validation, `RealtimeService` |
| `internal/api/insights.go` | `GET /features` (`FeaturesDTO`) |
| `internal/live/realtime.go` | `RealtimePreparer` (prompt + cues), `Manager.CheckpointClientCall`, `Manager.FinishClientCall` |
| `internal/live/prompt.go` | `BuildSystemInstruction`, `OpeningCue`, `ResumeCue` |
| `internal/web/security.go` | CSP `ConnectOrigins` |
| `cmd/server/main.go` | Wiring per provider: Manager without a Gemini client, minter, summarizer fallback |

Routes per mode: in realtime modes `POST /calls/` (Gemini ticket) is not mounted and `/ws/call` is not served.
In Gemini mode the three realtime routes are not mounted. `GET /calls`, `GET /calls/{id}` and
`POST /calls/{id}/summary` work in both.

Frontend:

| File | Role |
| --- | --- |
| `frontend/lib/call/realtime-client.ts` | `RealtimeCallClient`: WebRTC, data channel, checkpoints, finish, reconnect, time limit |
| `frontend/lib/call/realtime-transcript.ts` | `TranscriptCollector` |
| `frontend/lib/call/stream-playback.ts` | `attachRemoteStream` for the avatar |
| `frontend/lib/call/protocol.ts` | `RealtimeStartResponse`, `TranscriptTurn`, `FinishResponse` |
| `frontend/lib/call/mic.ts` | `getMicStream` (shared with the Gemini PCM capture) |
| `frontend/lib/api.ts` | `keepalive` option |
| `frontend/lib/insights.ts` | `useFeatures`, `Features`, `LiveProvider` |
| `frontend/components/call/avatar-stage.tsx` | `playStream` / `stopStream` |
| `frontend/components/call/call-screen.tsx` | Picks `CallClient` or `RealtimeCallClient`; `realtimeDeps` (fetch, SDP exchange, pagehide) |
| `frontend/app/dashboard/talk/page.tsx` | Loads `/features` before showing the call screen |

`RealtimeCallClient` and `CallClient` emit the same `CallState` values and `CallEvents` callbacks. The call screen,
consent, mute, end dialog and status labels are shared.

## Data model

There is no schema change. Realtime calls use the existing `calls` table:

- `model` records the engine and model: `openai/gpt-realtime-2.1` or `azure_openai/<deployment>` (Gemini calls
  keep the Gemini model name). Use it to tell providers apart in reports.
- `transcript` holds the browser's checkpoints and the final transcript, in the same `[{role, text, ts}]` shape as
  Gemini.
- `resume_handle` stays empty. Resume works through the prior transcript instead.

A dedicated `calls.provider` column was considered and left out: the test database without pgvector applies only
the core migrations, and `model` already identifies the provider.

## Testing

Automated (run with `make test` and `cd frontend && npm test`):

| Area | File | What it covers |
| --- | --- | --- |
| Config | `internal/config/config_test.go` | Provider validation, Azure endpoint and resource, TTL range, secrets redacted, voice per provider, transcriber default and `off` |
| Minter | `internal/realtime/minter_test.go` | Per provider: URL, auth header, no `api-version`, body shape, deployment name, `webrtc_url`; transcription included by default and omitted when off; safe errors |
| API | `internal/api/calls_realtime_test.go` | Consent, ownership, resume, ended call, provider failure without leaks, prompt not in the response, routes per mode, transcript validation and error mapping |
| Features | `internal/api/insights_test.go` | `live_provider`, `live_voice` |
| Call pipeline | `internal/live/realtime_test.go` | Checkpoint, finish, summary, idempotent finish, late checkpoint refused, owner scoping, empty call abandoned, empty final keeps the checkpoint, sweeper finishes an abandoned browser, prompt and cues on fresh and resumed calls |
| CSP | `internal/web/security_test.go` | Extra origins, unsafe values rejected |
| Collector | `frontend/lib/call/realtime-transcript.test.ts` | Streaming and final text, out-of-order transcripts, legacy event names, empty and long turns, version |
| Client | `frontend/lib/call/realtime-client.test.ts` | Connect, opening cue, mute, mic errors, captions, checkpoint cadence and retry, end flow, finish retry, reconnect with a new token, disconnect grace, give up, setup timeout, server refusals, time limit, page hide, dispose |
| Avatar audio | `frontend/lib/call/stream-playback.test.ts` | Graph wiring, muted element, detach |
| Call screen | `frontend/components/call/call-screen.test.tsx` | Gemini vs realtime start endpoint |

All provider traffic in these tests is faked. Nothing calls OpenAI or Azure.

### Manual smoke test (per provider)

1. Set the provider env and start the server. Check the startup log for `realtime voice provider enabled` with the
   right provider and model.
2. Sign in and check `GET /api/v1/features` returns the expected `live_provider` and `live_voice`.
3. In the page's response headers, check the CSP `connect-src` includes the provider origin.
4. Start a call. The companion should greet the child by name within a few seconds, and the avatar's mouth should
   move with the voice.
5. Talk for over 20 s and check `GET /api/v1/calls/{id}`: the transcript should have both `member` and `companion`
   turns, in order.
6. Interrupt the companion mid-sentence: it should stop and listen.
7. Toggle mute: the companion should not hear you.
8. End the call: the end screen appears at once, and the summary appears under Calls shortly after.
9. Start another call and turn the network off for ~10 s, then on: the status should show "Reconnecting…", and the
   companion should continue without greeting again.
10. Start a call and close the tab: within ~4 minutes the call should show as completed with the transcript up to
    the last checkpoint.
11. With `KG_ENABLED=true`, check the call is picked up by memory extraction, and the next call's companion
    mentions something from it.

For debugging, the browser's `chrome://webrtc-internals` shows the peer connection. Server-side, look for
`mint realtime token` (provider errors) and the usual `summary failed` and `queue memory extraction` logs.

## Known limits and open questions

- **Azure session fields**: `semantic_vad`, the transcription setting and `expires_after` follow the OpenAI GA
  reference. Azure's handling of each should be confirmed on a real resource. `expires_after` is deliberately not
  sent to Azure.
- **Silent transcription failures on Azure**: `webrtcfilter=on` keeps the prompt private, but also hides
  `input_audio_transcription.failed` and `error` from the browser. The collector logs `.failed` to the console
  where it does arrive (OpenAI direct). Seeing such failures on Azure needs a server-side observer connection
  (Microsoft's WebSocket observer on the call), which Feelio does not have yet.
- **Transcription accuracy** with young children is untested. Try `gpt-4o-transcribe` if `gpt-4o-mini-transcribe`
  struggles. A `language` or prompt hint could be added to the session.
- **Quiet cues run in the browser**: if the tab is in the background and the browser throttles timers, a nudge
  can come late. A server-side observer connection would let the server run them instead, as it does for Gemini.
- **Keyword safety backstop**: risk flags come from the summary, which runs on the final transcript and so works the
  same. Any live, in-call server-side check that depends on the server seeing the stream does not apply.
- **Interrupted companion text**: when the child barges in, the stored companion turn may contain words the child
  never heard. The provider truncates the audio but not the transcript.
- **Voice changes** take effect on the next call. The voice cannot change mid-session once the model has spoken.

## Future work

- `GET /features` → per-user **capabilities**: provider, voices, entitlements, plan, and limits. The response is
  already a struct (`FeaturesDTO`), so new fields are additive.
- Per-user or per-plan provider choice: `beginCall` is shared, and both start endpoints can be mounted side by side.
- Microsoft Entra ID for Azure: another `Minter` implementation with a cached bearer token
  (`https://ai.azure.com/.default` scope).
- Server-proxied SDP exchange, so the browser never holds the token (closes the `session.update` gap).
- Moving summaries to the realtime provider's text models, removing the Gemini dependency in realtime modes.

## References

- OpenAI: [Realtime API guide](https://developers.openai.com/api/docs/guides/realtime),
  [Realtime conversations](https://developers.openai.com/api/docs/guides/realtime-conversations),
  [Create client secret](https://developers.openai.com/api/reference/resources/realtime/subresources/client_secrets/methods/create).
- Microsoft: [Use the GPT Realtime API via WebRTC](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/how-to/realtime-audio-webrtc).
- In this repo: `README.md` (Gemini call flow), `docs/MEMORY.md` (memory), `docs/RUNBOOK.md` (operations).
