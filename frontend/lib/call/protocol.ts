// WebSocket protocol between the browser and the Go server (internal/live/session.go).
//
//  browser -> server   binary: PCM16 mono 24 kHz microphone audio
//                      text:   {"type":"end"}
//  server  -> browser  binary: PCM16 mono 24 kHz companion audio
//                      text:   ServerMessage (below)

export const AUDIO_SAMPLE_RATE = 24000;

export type ServerMessage =
  | { type: "status"; state: "connecting" | "ready" | "reconnecting" | "summarizing"; call_id?: string }
  | { type: "caption"; role: "member" | "companion"; text: string }
  | { type: "interrupted" }
  | { type: "turn_complete" }
  | { type: "summary"; summary: CallSummary; call_id?: string }
  | { type: "summary_failed"; call_id?: string }
  | { type: "ended"; status: "completed" | "abandoned"; call_id?: string }
  | { type: "error"; code: string; message: string };

export interface CallSummary {
  summary: string;
  mood_observed: string;
  topics: string[];
  concerns: string[];
  risk_level: "none" | "watch" | "urgent";
  risk_flags: { level: "watch" | "urgent"; reason: string }[];
  suggested_followups: string[];
}

export interface StartCallResponse {
  call_id: string;
  ticket: string;
  ws_path: string;
  expires_in: number;
}

/** Close codes the server uses (internal/live/session.go). */
export const CLOSE = {
  NORMAL: 1000,
  GOING_AWAY: 1001,
  SERVICE_RESTART: 1012, // server is restarting: reconnect and resume
  INTERNAL_ERROR: 1011, // companion unavailable
  TAKEOVER: 4001, // the call was opened on another connection
} as const;

export function parseServerMessage(data: string): ServerMessage | null {
  try {
    const m = JSON.parse(data) as { type?: unknown };
    return typeof m.type === "string" ? (m as ServerMessage) : null;
  } catch {
    return null;
  }
}

/** Builds the ws(s):// URL for a call ticket. `base` is the API origin ("" = this page's origin). */
export function callSocketUrl(base: string, wsPath: string, ticket: string, pageOrigin: string): string {
  const origin = (base || pageOrigin).replace(/\/$/, "");
  return `${origin.replace(/^http/, "ws")}${wsPath}?ticket=${encodeURIComponent(ticket)}`;
}

/** Exponential backoff with a cap: 1s, 2s, 4s, 8s, 10s... */
export function backoffMs(attempt: number): number {
  return Math.min(1000 * 2 ** Math.max(0, attempt - 1), 10_000);
}

/** POST /calls/realtime: everything the browser needs to open a WebRTC session (OpenAI / Azure OpenAI). */
export interface RealtimeStartResponse {
  call_id: string;
  provider: "openai" | "azure_openai";
  /** Short-lived provider token. Treat it like a password: never log or store it. */
  token: string;
  expires_in: number;
  /** Where to POST the SDP offer (Content-Type application/sdp). */
  webrtc_url: string;
  model: string;
  /** Instruction that makes the companion speak first. Empty when there is nothing to say. */
  opening_cue: string;
  max_call_seconds: number;
  resumed: boolean;
  /** Re-engagement cues for a quiet child (same wording as Gemini calls). Empty disables. */
  quiet_cues?: string[];
  unanswered_cue?: string;
  quiet_after_seconds?: number;
}

/** One spoken turn as stored with the call. */
export interface TranscriptTurn {
  role: "member" | "companion";
  text: string;
  ts: string;
}

export interface FinishResponse {
  status: "completed" | "abandoned";
  summary_status: string;
}
