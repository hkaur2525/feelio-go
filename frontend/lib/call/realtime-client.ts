import { ApiError } from "@/lib/api";
import type { CallEvents, CallState } from "@/lib/call/call-client";
import { backoffMs, type FinishResponse, type RealtimeStartResponse, type TranscriptTurn } from "@/lib/call/protocol";
import { QuietCuer } from "@/lib/call/quiet-cues";
import { TranscriptCollector } from "@/lib/call/realtime-transcript";

// A call over WebRTC straight to the OpenAI Realtime API (OpenAI or Azure OpenAI).
// The server only creates the call and mints a short-lived token; audio flows
// browser <-> provider. The transcript is built here from the provider's events and
// sent to the server in checkpoints and once more when the call ends.
//
// The client has no DOM or React dependencies: everything environmental comes
// through RealtimeDeps, so tests inject fakes.

export interface RealtimeEvents extends Omit<CallEvents, "onAudio"> {
  /** The companion's voice, to play (and lip-sync) through the avatar. */
  onRemoteStream(stream: MediaStream): void;
}

/** The subset of RTCDataChannel the client needs. */
export interface DataChannelLike {
  readyState: string;
  onopen: ((ev: unknown) => void) | null;
  onmessage: ((ev: { data: unknown }) => void) | null;
  onclose: ((ev: unknown) => void) | null;
  onerror: ((ev: unknown) => void) | null;
  send(data: string): void;
  close(): void;
}

/** The subset of RTCPeerConnection the client needs. */
export interface PeerLike {
  connectionState: string;
  ontrack: ((ev: { streams: readonly MediaStream[] }) => void) | null;
  onconnectionstatechange: (() => void) | null;
  addTrack(track: MediaStreamTrack, stream: MediaStream): unknown;
  createDataChannel(label: string): DataChannelLike;
  createOffer(): Promise<{ sdp?: string }>;
  setLocalDescription(desc: { type: "offer"; sdp?: string }): Promise<void>;
  setRemoteDescription(desc: { type: "answer"; sdp: string }): Promise<void>;
  close(): void;
}

export interface RealtimeDeps {
  /** Creates a call, or a fresh token for an existing one (reconnect). */
  startCall(memberId: string, callId?: string): Promise<RealtimeStartResponse>;
  openMic(): Promise<MediaStream>;
  createPeerConnection(): PeerLike;
  /** POSTs the SDP offer to the provider with the ephemeral token; resolves to the answer SDP. */
  exchangeSdp(url: string, token: string, offerSdp: string): Promise<string>;
  checkpoint(callId: string, turns: TranscriptTurn[], opts?: { keepalive?: boolean }): Promise<void>;
  finish(callId: string, turns: TranscriptTurn[], opts?: { keepalive?: boolean }): Promise<FinishResponse>;
  /** Calls cb when the page is being unloaded; returns an unsubscribe function. */
  onPageHide(cb: () => void): () => void;
}

const CHECKPOINT_MS = 20_000;
const MAX_RECONNECTS = 4;
/** Give up on one connection attempt (SDP exchange + channel open) after this long. */
const SETUP_TIMEOUT_MS = 15_000;
/** "disconnected" often heals by itself; only treat it as lost after this long. */
const DISCONNECT_GRACE_MS = 4_000;
/** After End, keep listening briefly so the speaker's last sentence gets transcribed. */
const END_SETTLE_MS = 800;
const FINISH_RETRIES = 2;

export class RealtimeCallClient {
  private state: CallState = "idle";
  private pc: PeerLike | null = null;
  private dc: DataChannelLike | null = null;
  private mic: MediaStream | null = null;
  private callId: string | undefined;
  private muted = false;
  private attempt = 0;
  private generation = 0; // bumped whenever the peer connection is replaced or torn down
  private finished = false;
  private userEnding = false;
  private disposed = false;
  private reconnectTimer: ReturnType<typeof setTimeout> | undefined;
  private setupTimer: ReturnType<typeof setTimeout> | undefined;
  private graceTimer: ReturnType<typeof setTimeout> | undefined;
  private checkpointTimer: ReturnType<typeof setInterval> | undefined;
  private maxTimer: ReturnType<typeof setTimeout> | undefined;
  private unsubscribePageHide: (() => void) | undefined;
  private sentVersion: number; // transcript version the server has
  private checkpointInFlight = false;
  private collector: TranscriptCollector;
  private quiet: QuietCuer | null = null;

  constructor(
    private memberId: string,
    private deps: RealtimeDeps,
    private events: RealtimeEvents,
  ) {
    this.collector = new TranscriptCollector({
      onCaption: (role, text) => this.events.onCaption(role, text),
      onInterrupted: () => this.events.onInterrupted(),
      onTurnComplete: () => this.events.onTurnComplete(),
    });
    this.sentVersion = this.collector.version; // nothing to save until something is said
  }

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
      this.mic = await this.deps.openMic();
    } catch (err) {
      this.setState("error", (err as Error).message);
      throw err;
    }
    if (this.disposed) {
      this.stopMic();
      return;
    }
    this.applyMute();
    this.unsubscribePageHide = this.deps.onPageHide(() => this.onPageHide());
    await this.connect();
  }

  setMuted(muted: boolean) {
    this.muted = muted;
    this.applyMute();
    this.quiet?.onMuteChanged();
  }
  get isMuted(): boolean {
    return this.muted;
  }

  /** Ends the call: sends the final transcript, then emits "ended". */
  end() {
    if (this.finished || this.userEnding || this.state === "idle") return;
    this.userEnding = true;
    this.setState("ending");
    clearTimeout(this.reconnectTimer);
    clearTimeout(this.setupTimer);
    // Stop sending audio but keep listening a moment for the last transcripts.
    this.quiet?.stop();
    this.mic?.getAudioTracks().forEach((t) => (t.enabled = false));
    setTimeout(() => void this.finishCall(), END_SETTLE_MS);
  }

  /** Releases everything. A call that is still running is finished in the background. */
  dispose() {
    if (this.disposed) return;
    this.disposed = true;
    if (!this.finished && this.callId && this.state !== "idle" && this.state !== "error") {
      // The page may be going away: let this request outlive it.
      void this.deps.finish(this.callId, this.collector.turns(), { keepalive: true }).catch(() => {});
    }
    this.stopTimers();
    this.unsubscribePageHide?.();
    this.teardownPeer();
    this.stopMic();
  }

  // ---- connection -----------------------------------------------------------

  private async connect() {
    if (this.disposed || this.finished || this.userEnding) return;
    this.setState(this.attempt > 0 ? "reconnecting" : "connecting");

    let resp: RealtimeStartResponse;
    try {
      resp = await this.deps.startCall(this.memberId, this.callId);
    } catch (err) {
      if (this.disposed || this.userEnding) return;
      if (err instanceof ApiError) {
        if (err.status === 409 && err.code === "call_ended") return this.complete("completed");
        if (err.status === 403 && err.code === "consent_required") return this.fail("Please accept the notice before starting a call.");
        // 401/404/422 and other client errors will not fix themselves; 429 and 5xx might.
        if (err.status >= 400 && err.status < 500 && err.status !== 429) return this.fail(err.message);
      }
      return this.scheduleReconnect((err as Error).message);
    }
    if (this.disposed || this.userEnding) return;
    this.callId = resp.call_id;
    if (!this.maxTimer && resp.max_call_seconds > 0) {
      this.maxTimer = setTimeout(() => this.end(), resp.max_call_seconds * 1000);
    }

    const gen = ++this.generation;
    const pc = this.deps.createPeerConnection();
    this.pc = pc;
    const mic = this.mic;
    if (mic) for (const track of mic.getAudioTracks()) pc.addTrack(track, mic);
    pc.ontrack = (ev) => {
      const stream = ev.streams[0];
      if (stream && gen === this.generation) this.events.onRemoteStream(stream);
    };
    pc.onconnectionstatechange = () => this.onConnectionState(gen, pc.connectionState);

    const dc = pc.createDataChannel("oai-events");
    this.dc = dc;
    dc.onopen = () => this.onChannelOpen(gen, resp);
    dc.onmessage = (ev) => {
      if (gen === this.generation) this.onChannelMessage(ev.data);
    };
    dc.onclose = () => this.onLost(gen, "The connection closed.");
    dc.onerror = () => {
      /* onclose follows */
    };
    this.setupTimer = setTimeout(() => this.onLost(gen, "The call took too long to connect."), SETUP_TIMEOUT_MS);

    try {
      const offer = await pc.createOffer();
      await pc.setLocalDescription({ type: "offer", sdp: offer.sdp });
      if (!offer.sdp) throw new Error("The browser produced no audio offer.");
      const answer = await this.deps.exchangeSdp(resp.webrtc_url, resp.token, offer.sdp);
      if (gen !== this.generation) return;
      await pc.setRemoteDescription({ type: "answer", sdp: answer });
    } catch (err) {
      this.onLost(gen, (err as Error).message);
    }
  }

  private onChannelOpen(gen: number, resp: RealtimeStartResponse) {
    if (gen !== this.generation || this.userEnding || this.finished) return;
    clearTimeout(this.setupTimer);
    this.attempt = 0;
    this.setState("live");
    this.checkpointTimer ??= setInterval(() => void this.checkpoint(), CHECKPOINT_MS);
    // Re-engage a quiet child, with the server's wording (as Gemini calls do).
    this.quiet?.stop();
    this.quiet = new QuietCuer(
      { quiet: resp.quiet_cues ?? [], unanswered: resp.unanswered_cue ?? "", afterMs: (resp.quiet_after_seconds ?? 12) * 1000 },
      (cue) => this.sendCue(cue),
      () => this.muted,
    );
    this.quiet.start();
    // The companion speaks first.
    if (resp.opening_cue) this.sendCue(resp.opening_cue);
  }

  /**
   * Asks the companion to speak with an app cue. The cue goes into the conversation
   * as a system message, and the response is requested without its own
   * `instructions`: instructions on response.create would *replace* the session's
   * system prompt (persona, age guidance, safety rules, profile, memory) for that reply.
   * The collector ignores system items, so cues never reach the transcript.
   */
  private sendCue(text: string) {
    this.send({
      type: "conversation.item.create",
      item: { type: "message", role: "system", content: [{ type: "input_text", text }] },
    });
    this.send({ type: "response.create" });
  }

  private onChannelMessage(data: unknown) {
    if (typeof data !== "string") return;
    let ev: unknown;
    try {
      ev = JSON.parse(data);
    } catch {
      return; /* not JSON: ignore */
    }
    this.collector.handle(ev);
    this.quiet?.handle(ev);
  }

  private onConnectionState(gen: number, state: string) {
    if (gen !== this.generation) return;
    if (state === "connected") {
      clearTimeout(this.graceTimer);
      this.graceTimer = undefined;
    } else if (state === "disconnected") {
      this.graceTimer ??= setTimeout(() => this.onLost(gen, "The connection was interrupted."), DISCONNECT_GRACE_MS);
    } else if (state === "failed" || state === "closed") {
      this.onLost(gen, "The connection was lost.");
    }
  }

  /** The peer connection died. Save what we have and try again with a fresh token. */
  private onLost(gen: number, reason: string) {
    if (gen !== this.generation || this.disposed || this.finished || this.userEnding) return;
    this.teardownPeer();
    void this.checkpoint();
    this.scheduleReconnect(reason);
  }

  private scheduleReconnect(reason?: string) {
    this.attempt++;
    if (this.attempt > MAX_RECONNECTS) {
      // The last checkpoint is kept; the server's sweeper finishes the call.
      this.finished = true;
      this.stopTimers();
      this.stopMic();
      return this.setState("error", reason || "The connection was lost. Your conversation so far was saved.");
    }
    this.setState("reconnecting");
    this.reconnectTimer = setTimeout(() => void this.connect(), backoffMs(this.attempt));
  }

  // ---- ending ---------------------------------------------------------------

  private async finishCall() {
    if (this.disposed || this.finished) return;
    const callId = this.callId;
    this.stopTimers();
    this.teardownPeer();
    this.stopMic();
    if (!callId) return this.complete("abandoned"); // never got as far as creating a call

    const turns = this.collector.turns();
    for (let i = 0; i <= FINISH_RETRIES; i++) {
      try {
        const res = await this.deps.finish(callId, turns);
        return this.complete(res.status);
      } catch (err) {
        if (this.disposed) return;
        if (err instanceof ApiError && err.status >= 400 && err.status < 500 && err.status !== 429) break;
        await new Promise((r) => setTimeout(r, backoffMs(i + 1)));
      }
    }
    // Couldn't deliver the final transcript. The last checkpoint is on the server
    // and its sweeper finishes the call, so the conversation is not lost.
    this.complete("completed");
  }

  private onPageHide() {
    // Don't end the call (the page may come back from the back/forward cache);
    // just make sure the server has everything said so far.
    if (!this.finished) void this.checkpoint({ keepalive: true });
  }

  private async checkpoint(opts?: { keepalive?: boolean }) {
    const callId = this.callId;
    const version = this.collector.version;
    if (!callId || version === this.sentVersion || this.checkpointInFlight || this.disposed) return;
    this.checkpointInFlight = true;
    try {
      await this.deps.checkpoint(callId, this.collector.turns(), opts);
      this.sentVersion = version;
    } catch {
      /* try again next time; the final request carries the full transcript anyway */
    } finally {
      this.checkpointInFlight = false;
    }
  }

  // ---- helpers --------------------------------------------------------------

  private send(msg: object) {
    if (this.dc?.readyState === "open") this.dc.send(JSON.stringify(msg));
  }

  private applyMute() {
    this.mic?.getAudioTracks().forEach((t) => (t.enabled = !this.muted));
  }

  private setState(state: CallState, detail?: string) {
    this.state = state;
    this.events.onState(state, detail);
  }

  private teardownPeer() {
    this.generation++;
    this.quiet?.stop();
    this.quiet = null;
    clearTimeout(this.setupTimer);
    clearTimeout(this.graceTimer);
    this.graceTimer = undefined;
    const { pc, dc } = this;
    this.pc = this.dc = null;
    if (dc) {
      dc.onopen = dc.onmessage = dc.onclose = dc.onerror = null;
      try {
        dc.close();
      } catch {
        /* already closed */
      }
    }
    if (pc) {
      pc.ontrack = pc.onconnectionstatechange = null;
      try {
        pc.close();
      } catch {
        /* already closed */
      }
    }
  }

  private stopTimers() {
    clearTimeout(this.reconnectTimer);
    clearTimeout(this.setupTimer);
    clearTimeout(this.graceTimer);
    clearTimeout(this.maxTimer);
    clearInterval(this.checkpointTimer);
    this.maxTimer = this.checkpointTimer = this.graceTimer = undefined;
  }

  private stopMic() {
    this.mic?.getTracks().forEach((t) => t.stop());
    this.mic = null;
  }

  private fail(message: string) {
    this.finished = true;
    this.stopTimers();
    this.teardownPeer();
    this.stopMic();
    this.setState("error", message);
  }

  private complete(status: "completed" | "abandoned") {
    if (this.finished && this.state === "ended") return;
    this.finished = true;
    this.stopTimers();
    this.teardownPeer();
    this.stopMic();
    this.unsubscribePageHide?.();
    this.setState("ended");
    this.events.onEnded(status);
  }
}
