import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/lib/api";
import type { CallState } from "@/lib/call/call-client";
import { MicError } from "@/lib/call/mic";
import type { RealtimeStartResponse } from "@/lib/call/protocol";
import { RealtimeCallClient, type DataChannelLike, type PeerLike, type RealtimeDeps } from "@/lib/call/realtime-client";

class FakeChannel implements DataChannelLike {
  readyState = "connecting";
  onopen: DataChannelLike["onopen"] = null;
  onmessage: DataChannelLike["onmessage"] = null;
  onclose: DataChannelLike["onclose"] = null;
  onerror: DataChannelLike["onerror"] = null;
  sent: Record<string, unknown>[] = [];
  send(d: string) {
    this.sent.push(JSON.parse(d));
  }
  close() {
    this.readyState = "closed";
  }
  open() {
    this.readyState = "open";
    this.onopen?.({});
  }
  emit(ev: object) {
    this.onmessage?.({ data: JSON.stringify(ev) });
  }
}

class FakePeer implements PeerLike {
  connectionState = "new";
  ontrack: PeerLike["ontrack"] = null;
  onconnectionstatechange: PeerLike["onconnectionstatechange"] = null;
  tracks: MediaStreamTrack[] = [];
  channel = new FakeChannel();
  closed = false;
  addTrack(t: MediaStreamTrack) {
    this.tracks.push(t);
  }
  createDataChannel() {
    return this.channel;
  }
  async createOffer() {
    return { sdp: "offer-sdp" };
  }
  async setLocalDescription() {}
  remote: string | undefined;
  async setRemoteDescription(d: { sdp: string }) {
    this.remote = d.sdp;
  }
  close() {
    this.closed = true;
  }
  setState(s: string) {
    this.connectionState = s;
    this.onconnectionstatechange?.();
  }
}

function fakeStream() {
  const track = { enabled: true, stop: vi.fn() } as unknown as MediaStreamTrack;
  const stream = { getAudioTracks: () => [track], getTracks: () => [track] } as unknown as MediaStream;
  return { stream, track };
}

const START: RealtimeStartResponse = {
  call_id: "call-1", provider: "openai", token: "ek_1", expires_in: 120, webrtc_url: "https://rt.example/v1/realtime/calls",
  model: "gpt-realtime-2.1", opening_cue: "[say hi]", max_call_seconds: 1800, resumed: false,
};

function setup(overrides: Partial<RealtimeDeps> = {}) {
  const peers: FakePeer[] = [];
  const mic = fakeStream();
  const states: CallState[] = [];
  const log = { captions: [] as string[], ended: [] as string[], streams: 0, interrupted: 0, errors: [] as (string | undefined)[] };
  let pageHide: () => void = () => {};
  const unsubscribe = vi.fn();
  const startCall = vi.fn(async (_m: string, callId?: string) => ({ ...START, call_id: callId ?? "call-1", token: `ek_${peers.length + 1}` }));
  const checkpoint = vi.fn<RealtimeDeps["checkpoint"]>(async () => {});
  const finish = vi.fn<RealtimeDeps["finish"]>(async () => ({ status: "completed", summary_status: "pending" }));
  const deps: RealtimeDeps = {
    startCall,
    openMic: vi.fn(async () => mic.stream),
    createPeerConnection: () => {
      const p = new FakePeer();
      peers.push(p);
      return p;
    },
    exchangeSdp: vi.fn(async () => "answer-sdp"),
    checkpoint,
    finish,
    onPageHide: (cb) => {
      pageHide = cb;
      return unsubscribe;
    },
    ...overrides,
  };
  const client = new RealtimeCallClient("member-1", deps, {
    onState: (s, d) => {
      states.push(s);
      if (s === "error") log.errors.push(d);
    },
    onCaption: (_r, text) => log.captions.push(text),
    onInterrupted: () => log.interrupted++,
    onTurnComplete: () => {},
    onSummary: () => {},
    onEnded: (s) => log.ended.push(s),
    onRemoteStream: () => log.streams++,
  });
  return { client, peers, mic, states, log, deps, startCall, checkpoint, finish, unsubscribe, hidePage: () => pageHide() };
}

/** Starts a call and opens its data channel. */
async function goLive(s: ReturnType<typeof setup>) {
  await s.client.start();
  await vi.advanceTimersByTimeAsync(0);
  s.peers[s.peers.length - 1].channel.open();
}

const say = (p: FakePeer, id: string, role: "assistant" | "user", text: string) => {
  p.channel.emit({ type: "conversation.item.added", item: { id, type: "message", role } });
  p.channel.emit(
    role === "assistant"
      ? { type: "response.output_audio_transcript.done", item_id: id, transcript: text }
      : { type: "conversation.item.input_audio_transcription.completed", item_id: id, transcript: text },
  );
};

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("RealtimeCallClient", () => {
  it("connects with the server's token, sends the opening cue and goes live", async () => {
    const s = setup();
    await goLive(s);

    expect(s.startCall).toHaveBeenCalledWith("member-1", undefined);
    expect(s.deps.exchangeSdp).toHaveBeenCalledWith(START.webrtc_url, "ek_1", "offer-sdp");
    expect(s.peers[0].remote).toBe("answer-sdp");
    expect(s.peers[0].tracks).toHaveLength(1);
    expect(s.states).toEqual(["starting", "connecting", "live"]);
    // The cue is a conversation message, and the response keeps the session's system prompt
    // (no `instructions` override on response.create).
    expect(s.peers[0].channel.sent).toEqual([
      { type: "conversation.item.create", item: { type: "message", role: "system", content: [{ type: "input_text", text: "[say hi]" }] } },
      { type: "response.create" },
    ]);

    s.peers[0].ontrack?.({ streams: [s.mic.stream] });
    expect(s.log.streams).toBe(1);
  });

  it("skips the cue when the server sent none", async () => {
    const s = setup({ startCall: vi.fn(async () => ({ ...START, opening_cue: "" })) });
    await goLive(s);
    expect(s.peers[0].channel.sent).toEqual([]);
  });

  it("nudges a quiet child with the server's cue, keeping the system prompt, and stops when the call ends", async () => {
    const s = setup({
      startCall: vi.fn(async () => ({ ...START, opening_cue: "", quiet_cues: ["[are you there?]"], unanswered_cue: "[reply]", quiet_after_seconds: 12 })),
    });
    await goLive(s);
    const ch = s.peers[0].channel;
    ch.emit({ type: "output_audio_buffer.started" });
    ch.emit({ type: "output_audio_buffer.stopped" });
    await vi.advanceTimersByTimeAsync(12_000);
    expect(ch.sent).toEqual([
      { type: "conversation.item.create", item: { type: "message", role: "system", content: [{ type: "input_text", text: "[are you there?]" }] } },
      { type: "response.create" },
    ]);

    s.client.end();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ch.sent).toHaveLength(2); // nothing more after End
  });

  it("mutes by disabling the microphone track", async () => {
    const s = setup();
    await goLive(s);
    s.client.setMuted(true);
    expect((s.mic.track as unknown as { enabled: boolean }).enabled).toBe(false);
    s.client.setMuted(false);
    expect((s.mic.track as unknown as { enabled: boolean }).enabled).toBe(true);
  });

  it("reports microphone errors and does not call the server", async () => {
    const s = setup({ openMic: vi.fn(async () => Promise.reject(new MicError("mic_denied", "Microphone access is blocked."))) });
    await expect(s.client.start()).rejects.toThrow("blocked");
    expect(s.states).toEqual(["starting", "error"]);
    expect(s.startCall).not.toHaveBeenCalled();
  });

  it("shows captions and builds the transcript from provider events", async () => {
    const s = setup();
    await goLive(s);
    say(s.peers[0], "a1", "assistant", "Hi Mia!");
    s.peers[0].channel.emit({ type: "input_audio_buffer.speech_started" });
    say(s.peers[0], "u1", "user", "Hello");
    expect(s.log.captions).toEqual(["Hi Mia!", "Hello"]);
    expect(s.log.interrupted).toBe(1);

    s.client.end();
    await vi.advanceTimersByTimeAsync(1000);
    const [, turns] = s.finish.mock.calls[0];
    expect(turns.map((t) => [t.role, t.text])).toEqual([["companion", "Hi Mia!"], ["member", "Hello"]]);
  });

  it("checkpoints only when the transcript changed", async () => {
    const s = setup();
    await goLive(s);
    await vi.advanceTimersByTimeAsync(20_000);
    expect(s.checkpoint).not.toHaveBeenCalled(); // nothing said yet

    say(s.peers[0], "a1", "assistant", "Hi Mia!");
    await vi.advanceTimersByTimeAsync(20_000);
    expect(s.checkpoint).toHaveBeenCalledTimes(1);
    expect(s.checkpoint.mock.calls[0][0]).toBe("call-1");

    await vi.advanceTimersByTimeAsync(20_000);
    expect(s.checkpoint).toHaveBeenCalledTimes(1); // unchanged since the last one

    say(s.peers[0], "u1", "user", "Hello");
    await vi.advanceTimersByTimeAsync(20_000);
    expect(s.checkpoint).toHaveBeenCalledTimes(2);
  });

  it("retries a failed checkpoint on the next tick", async () => {
    const s = setup();
    s.checkpoint.mockRejectedValueOnce(new Error("offline"));
    await goLive(s);
    say(s.peers[0], "a1", "assistant", "Hi");
    await vi.advanceTimersByTimeAsync(20_000);
    await vi.advanceTimersByTimeAsync(20_000);
    expect(s.checkpoint).toHaveBeenCalledTimes(2);
  });

  it("ends: waits briefly, sends the final transcript, emits ended and releases the microphone", async () => {
    const s = setup();
    await goLive(s);
    say(s.peers[0], "a1", "assistant", "Hi Mia!");

    s.client.end();
    expect(s.states.at(-1)).toBe("ending");
    expect(s.finish).not.toHaveBeenCalled(); // still listening for the last words
    await vi.advanceTimersByTimeAsync(1000);

    expect(s.finish).toHaveBeenCalledTimes(1);
    expect(s.finish.mock.calls[0][0]).toBe("call-1");
    expect(s.states.at(-1)).toBe("ended");
    expect(s.log.ended).toEqual(["completed"]);
    expect(s.peers[0].closed).toBe(true);
    expect((s.mic.track.stop as ReturnType<typeof vi.fn>).mock.calls).toHaveLength(1);
    // End is idempotent.
    s.client.end();
    await vi.advanceTimersByTimeAsync(2000);
    expect(s.finish).toHaveBeenCalledTimes(1);
  });

  it("retries the final request, then ends anyway (the checkpoint is on the server)", async () => {
    const s = setup();
    s.finish.mockRejectedValue(new ApiError(503, "x", "down"));
    await goLive(s);
    s.client.end();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(s.finish).toHaveBeenCalledTimes(3);
    expect(s.log.ended).toEqual(["completed"]);
  });

  it("does not retry a final request the server rejects for good", async () => {
    const s = setup();
    s.finish.mockRejectedValue(new ApiError(404, "not_found", "Call not found."));
    await goLive(s);
    s.client.end();
    await vi.advanceTimersByTimeAsync(5000);
    expect(s.finish).toHaveBeenCalledTimes(1);
    expect(s.log.ended).toEqual(["completed"]);
  });

  it("reconnects with a fresh token and the same call after the connection fails", async () => {
    const s = setup();
    await goLive(s);
    say(s.peers[0], "a1", "assistant", "Hi Mia!");

    s.peers[0].setState("failed");
    expect(s.states.at(-1)).toBe("reconnecting");
    expect(s.peers[0].closed).toBe(true);
    expect(s.checkpoint).toHaveBeenCalledTimes(1); // saves what was said before retrying

    await vi.advanceTimersByTimeAsync(1000);
    expect(s.startCall).toHaveBeenLastCalledWith("member-1", "call-1");
    expect(s.deps.exchangeSdp).toHaveBeenLastCalledWith(START.webrtc_url, "ek_2", "offer-sdp");
    s.peers[1].channel.open();
    expect(s.states.at(-1)).toBe("live");

    // The conversation continues in the same transcript.
    say(s.peers[1], "a2", "assistant", "Welcome back");
    s.client.end();
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.finish.mock.calls[0][1].map((t) => t.text)).toEqual(["Hi Mia!", "Welcome back"]);
  });

  it("gives a brief 'disconnected' time to recover before treating it as lost", async () => {
    const s = setup();
    await goLive(s);
    s.peers[0].setState("disconnected");
    await vi.advanceTimersByTimeAsync(2000);
    s.peers[0].setState("connected");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(s.peers).toHaveLength(1);
    expect(s.states.at(-1)).toBe("live");

    s.peers[0].setState("disconnected");
    await vi.advanceTimersByTimeAsync(4500);
    expect(s.states.at(-1)).toBe("reconnecting");
  });

  it("gives up after repeated failures, keeping the saved conversation", async () => {
    const s = setup({ exchangeSdp: vi.fn(async () => Promise.reject(new Error("sdp rejected"))) });
    await s.client.start();
    await vi.advanceTimersByTimeAsync(120_000);
    expect(s.states.at(-1)).toBe("error");
    expect(s.log.errors.at(-1)).toBe("sdp rejected");
    expect(s.log.ended).toEqual([]);
  });

  it("times out a connection that never opens", async () => {
    const s = setup();
    await s.client.start();
    await vi.advanceTimersByTimeAsync(16_000);
    expect(s.states.at(-1)).toBe("reconnecting");
  });

  it("fails fast when the server refuses the call", async () => {
    const s = setup({ startCall: vi.fn(async () => Promise.reject(new ApiError(403, "consent_required", "Consent."))) });
    await s.client.start();
    expect(s.states.at(-1)).toBe("error");
    const s2 = setup({ startCall: vi.fn(async () => Promise.reject(new ApiError(409, "call_ended", "Ended."))) });
    await s2.client.start();
    expect(s2.log.ended).toEqual(["completed"]);
    const s3 = setup({ startCall: vi.fn(async () => Promise.reject(new ApiError(502, "provider_unavailable", "Try again."))) });
    await s3.client.start();
    expect(s3.states.at(-1)).toBe("reconnecting"); // a provider outage is retried
  });

  it("ends the call by itself at the server's time limit", async () => {
    const s = setup({ startCall: vi.fn(async () => ({ ...START, max_call_seconds: 60 })) });
    await goLive(s);
    await vi.advanceTimersByTimeAsync(61_000);
    expect(s.finish).toHaveBeenCalledTimes(1);
    expect(s.log.ended).toEqual(["completed"]);
  });

  it("on page hide saves a checkpoint that survives unload, without ending the call", async () => {
    const s = setup();
    await goLive(s);
    say(s.peers[0], "a1", "assistant", "Hi");
    s.hidePage();
    await vi.advanceTimersByTimeAsync(0);
    expect(s.checkpoint).toHaveBeenCalledWith("call-1", expect.any(Array), { keepalive: true });
    expect(s.finish).not.toHaveBeenCalled();
    expect(s.states.at(-1)).toBe("live");
  });

  it("dispose finishes a running call in the background and closes everything", async () => {
    const s = setup();
    await goLive(s);
    say(s.peers[0], "a1", "assistant", "Hi");
    s.client.dispose();
    expect(s.finish).toHaveBeenCalledWith("call-1", expect.any(Array), { keepalive: true });
    expect(s.peers[0].closed).toBe(true);
    expect(s.unsubscribe).toHaveBeenCalled();
    s.client.dispose(); // harmless twice
    expect(s.finish).toHaveBeenCalledTimes(1);
  });

  it("dispose after the call ended sends nothing more", async () => {
    const s = setup();
    await goLive(s);
    s.client.end();
    await vi.advanceTimersByTimeAsync(1000);
    s.client.dispose();
    expect(s.finish).toHaveBeenCalledTimes(1);
  });
});
