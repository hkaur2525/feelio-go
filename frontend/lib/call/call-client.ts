import { ApiError } from "@/lib/api";
import type { Mic } from "@/lib/call/mic";
import {
  backoffMs,
  CLOSE,
  parseServerMessage,
  type CallSummary,
  type ServerMessage,
  type StartCallResponse,
} from "@/lib/call/protocol";

export type CallState = "idle" | "starting" | "connecting" | "live" | "reconnecting" | "ending" | "ended" | "error";

export interface CallEvents {
  onState(state: CallState, detail?: string): void;
  onCaption(role: "member" | "companion", text: string): void;
  onAudio(pcm: Int16Array): void;
  onInterrupted(): void;
  onTurnComplete(): void;
  /** summary is null when the server couldn't produce one (it can be retried later). */
  onSummary(summary: CallSummary | null): void;
  onEnded(status: "completed" | "abandoned"): void;
}

/** The subset of WebSocket the client needs (lets tests inject a fake). */
export interface SocketLike {
  binaryType: string;
  readyState: number;
  bufferedAmount: number;
  onopen: ((ev: unknown) => void) | null;
  onmessage: ((ev: { data: unknown }) => void) | null;
  onclose: ((ev: { code: number }) => void) | null;
  onerror: ((ev: unknown) => void) | null;
  send(data: string | ArrayBuffer): void;
  close(code?: number, reason?: string): void;
}

export interface CallDeps {
  /** Creates a call (or a fresh ticket for an existing one). */
  startCall(memberId: string, callId?: string): Promise<StartCallResponse>;
  openMic(onChunk: (pcm: ArrayBuffer) => void): Promise<Mic>;
  createSocket(wsPath: string, ticket: string): SocketLike;
}

const WS_OPEN = 1;
const MAX_RECONNECTS = 6;
const END_TIMEOUT_MS = 45_000;
/** Don't let a stalled network buffer more than ~5 s of microphone audio. */
const MAX_BUFFERED_BYTES = 24_000 * 2 * 5;

/**
 * Drives one call: microphone capture, the WebSocket to the server (with
 * reconnect/resume), and events for the UI. It has no DOM or React dependencies.
 */
export class CallClient {
  private state: CallState = "idle";
  private ws: SocketLike | null = null;
  private mic: Mic | null = null;
  private callId: string | undefined;
  private muted = false;
  private attempt = 0;
  private finished = false; // server said ended, or we gave up for good
  private userEnding = false;
  private disposed = false;
  private reconnectTimer: ReturnType<typeof setTimeout> | undefined;
  private endTimer: ReturnType<typeof setTimeout> | undefined;
  private lastServerError: string | undefined;

  constructor(
    private memberId: string,
    private deps: CallDeps,
    private events: CallEvents,
  ) {}

  get currentState(): CallState {
    return this.state;
  }
  get id(): string | undefined {
    return this.callId;
  }

  /** Opens the microphone, then starts the call. Call from a user gesture. */
  async start(): Promise<void> {
    if (this.state !== "idle") return;
    this.setState("starting");
    try {
      this.mic = await this.deps.openMic((chunk) => this.onMicChunk(chunk));
    } catch (err) {
      this.setState("error", (err as Error).message);
      throw err;
    }
    if (this.disposed) {
      this.mic.stop();
      return;
    }
    await this.connect();
  }

  setMuted(muted: boolean) {
    this.muted = muted;
  }
  get isMuted(): boolean {
    return this.muted;
  }

  /** Ends the call. The server finalises it and the "ended" event follows. */
  end() {
    if (this.finished || this.userEnding || this.state === "idle") return;
    this.userEnding = true;
    this.setState("ending");
    this.stopMic();
    if (this.ws?.readyState === WS_OPEN) {
      this.ws.send(JSON.stringify({ type: "end" }));
      // If the server never answers, give up locally; it still finalises on its own.
      this.endTimer = setTimeout(() => this.finish("completed"), END_TIMEOUT_MS);
    } else {
      // Not connected right now: the server's stale-call sweeper finalises it shortly.
      this.finish("completed");
    }
  }

  /** Releases everything. If the call is live, the server is told to end it. */
  dispose() {
    if (this.disposed) return;
    this.disposed = true;
    clearTimeout(this.reconnectTimer);
    clearTimeout(this.endTimer);
    this.stopMic();
    if (this.ws) {
      const ws = this.ws;
      if (!this.finished && ws.readyState === WS_OPEN) ws.send(JSON.stringify({ type: "end" }));
      ws.onopen = ws.onmessage = ws.onclose = ws.onerror = null;
      ws.close(CLOSE.NORMAL);
      this.ws = null;
    }
  }

  // ---- internals ----------------------------------------------------------

  private setState(state: CallState, detail?: string) {
    this.state = state;
    this.events.onState(state, detail);
  }

  private stopMic() {
    this.mic?.stop();
    this.mic = null;
  }

  private onMicChunk(chunk: ArrayBuffer) {
    const ws = this.ws;
    if (this.muted || !ws || ws.readyState !== WS_OPEN || this.state !== "live") return;
    if (ws.bufferedAmount > MAX_BUFFERED_BYTES) return; // network can't keep up: drop, don't pile up
    ws.send(chunk);
  }

  private async connect() {
    if (this.disposed || this.finished) return;
    this.setState(this.attempt > 0 ? "reconnecting" : "connecting");

    let resp: StartCallResponse;
    try {
      resp = await this.deps.startCall(this.memberId, this.callId);
    } catch (err) {
      if (this.disposed) return;
      if (err instanceof ApiError) {
        if (err.status === 409 && err.code === "call_ended") return this.finish("completed");
        if (err.status === 403 && err.code === "consent_required") return this.fail("Please accept the notice before starting a call.");
        // 401/404 and other client errors will not fix themselves.
        if (err.status >= 400 && err.status < 500 && err.status !== 429) return this.fail(err.message);
      }
      return this.scheduleReconnect((err as Error).message);
    }
    if (this.disposed) return;
    this.callId = resp.call_id;

    const ws = this.deps.createSocket(resp.ws_path, resp.ticket);
    ws.binaryType = "arraybuffer";
    this.ws = ws;
    ws.onmessage = (ev) => this.onMessage(ev.data);
    ws.onclose = (ev) => this.onClose(ws, ev.code);
    ws.onerror = () => {
      /* onclose follows with the details */
    };
  }

  private onMessage(data: unknown) {
    if (data instanceof ArrayBuffer) {
      if (data.byteLength >= 2) this.events.onAudio(new Int16Array(data, 0, Math.floor(data.byteLength / 2)));
      return;
    }
    if (typeof data !== "string") return;
    const msg = parseServerMessage(data);
    if (msg) this.onServerMessage(msg);
  }

  private onServerMessage(msg: ServerMessage) {
    switch (msg.type) {
      case "status":
        if (msg.state === "ready") {
          this.attempt = 0;
          if (!this.userEnding) this.setState("live");
        } else if (msg.state === "reconnecting") {
          this.setState("reconnecting");
        } else if (msg.state === "summarizing") {
          this.setState("ending");
        } else if (msg.call_id) {
          this.callId = msg.call_id;
        }
        break;
      case "caption":
        this.events.onCaption(msg.role, msg.text);
        break;
      case "interrupted":
        this.events.onInterrupted();
        break;
      case "turn_complete":
        this.events.onTurnComplete();
        break;
      case "summary":
        this.events.onSummary(msg.summary);
        break;
      case "summary_failed":
        this.events.onSummary(null);
        break;
      case "ended":
        this.finish(msg.status);
        break;
      case "error":
        this.lastServerError = msg.message;
        break;
    }
  }

  private onClose(ws: SocketLike, code: number) {
    if (ws !== this.ws) return; // an older socket
    this.ws = null;
    if (this.disposed || this.finished) return;

    if (code === CLOSE.TAKEOVER) {
      this.finished = true;
      this.stopMic();
      return this.setState("error", "This call was opened on another device or tab.");
    }
    if (this.userEnding) {
      // We asked to end and the socket closed before "ended" arrived. The server
      // finalises the call regardless.
      return this.finish("completed");
    }
    // Server restart (1012), network drop (1006), companion trouble (1011), ...: resume.
    this.scheduleReconnect(this.lastServerError);
  }

  private scheduleReconnect(reason?: string) {
    this.attempt++;
    if (this.attempt > MAX_RECONNECTS) {
      this.finished = true;
      this.stopMic();
      return this.setState("error", reason || "The connection was lost. Your conversation so far was saved.");
    }
    this.setState("reconnecting");
    this.reconnectTimer = setTimeout(() => void this.connect(), backoffMs(this.attempt));
  }

  private fail(message: string) {
    this.finished = true;
    this.stopMic();
    this.setState("error", message);
  }

  private finish(status: "completed" | "abandoned") {
    if (this.finished && this.state === "ended") return;
    this.finished = true;
    clearTimeout(this.endTimer);
    clearTimeout(this.reconnectTimer);
    this.stopMic();
    const ws = this.ws;
    this.ws = null;
    if (ws) {
      ws.onopen = ws.onmessage = ws.onclose = ws.onerror = null;
      ws.close(CLOSE.NORMAL);
    }
    this.setState("ended");
    this.events.onEnded(status);
  }
}
