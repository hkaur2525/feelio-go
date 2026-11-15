import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/lib/api";
import { CallClient, type CallDeps, type CallEvents, type CallState, type SocketLike } from "@/lib/call/call-client";
import { MicError } from "@/lib/call/mic";
import { backoffMs, callSocketUrl, CLOSE } from "@/lib/call/protocol";

class FakeSocket implements SocketLike {
  binaryType = "blob";
  readyState = 1;
  bufferedAmount = 0;
  onopen: SocketLike["onopen"] = null;
  onmessage: SocketLike["onmessage"] = null;
  onclose: SocketLike["onclose"] = null;
  onerror: SocketLike["onerror"] = null;
  sent: (string | ArrayBuffer)[] = [];
  closedWith: number | undefined;
  constructor(public path: string, public ticket: string) {}
  send(d: string | ArrayBuffer) {
    this.sent.push(d);
  }
  close(code?: number) {
    this.closedWith = code;
    this.readyState = 3;
  }
  // test helpers
  serverSends(msg: object) {
    this.onmessage?.({ data: JSON.stringify(msg) });
  }
  serverAudio(samples: number[]) {
    this.onmessage?.({ data: new Int16Array(samples).buffer });
  }
  serverCloses(code: number) {
    this.readyState = 3;
    this.onclose?.({ code });
  }
  texts() {
    return this.sent.filter((s): s is string => typeof s === "string").map((s) => JSON.parse(s));
  }
  binaries() {
    return this.sent.filter((s): s is ArrayBuffer => typeof s !== "string");
  }
}

function setup() {
  const sockets: FakeSocket[] = [];
  const micStop = vi.fn();
  let micChunk: (b: ArrayBuffer) => void = () => {};
  const states: CallState[] = [];
  const log = { captions: [] as string[], audio: [] as Int16Array[], summaries: [] as unknown[], ended: [] as string[], interrupted: 0 };

  const startCall = vi.fn(async (_memberId: string, callId?: string) => ({
    call_id: callId ?? "call-1",
    ticket: `ticket-${sockets.length + 1}`,
    ws_path: "/ws/call",
    expires_in: 30,
  }));
  const deps: CallDeps = {
    startCall,
    openMic: vi.fn(async (onChunk) => {
      micChunk = onChunk;
      return { stop: micStop };
    }),
    createSocket: (path, ticket) => {
      const s = new FakeSocket(path, ticket);
      sockets.push(s);
      return s;
    },
  };
  const events: CallEvents = {
    onState: (s) => states.push(s),
    onCaption: (role, text) => log.captions.push(`${role}:${text}`),
    onAudio: (pcm) => log.audio.push(pcm),
    onInterrupted: () => log.interrupted++,
    onTurnComplete: () => {},
    onSummary: (s) => log.summaries.push(s),
    onEnded: (s) => log.ended.push(s),
  };
  const client = new CallClient("member-1", deps, events);
  return { client, deps, startCall, sockets, micStop, mic: (b: ArrayBuffer) => micChunk(b), states, log };
}

async function goLive(t: ReturnType<typeof setup>) {
  await t.client.start();
  t.sockets[0].serverSends({ type: "status", state: "ready" });
}

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("CallClient", () => {
  it("opens the mic, gets a ticket, connects and goes live on ready", async () => {
    const t = setup();
    await t.client.start();
    expect(t.sockets).toHaveLength(1);
    expect(t.sockets[0].ticket).toBe("ticket-1");
    expect(t.sockets[0].binaryType).toBe("arraybuffer");
    expect(t.states).toEqual(["starting", "connecting"]);
    t.sockets[0].serverSends({ type: "status", state: "ready" });
    expect(t.client.currentState).toBe("live");
  });

  it("forwards mic audio only while live and unmuted", async () => {
    const t = setup();
    await t.client.start();
    t.mic(new Int16Array(10).buffer);
    expect(t.sockets[0].binaries()).toHaveLength(0); // not live yet

    t.sockets[0].serverSends({ type: "status", state: "ready" });
    t.mic(new Int16Array(10).buffer);
    expect(t.sockets[0].binaries()).toHaveLength(1);

    t.client.setMuted(true);
    t.mic(new Int16Array(10).buffer);
    expect(t.sockets[0].binaries()).toHaveLength(1);
    t.client.setMuted(false);
    t.mic(new Int16Array(10).buffer);
    expect(t.sockets[0].binaries()).toHaveLength(2);

    t.sockets[0].bufferedAmount = 10_000_000; // stalled network
    t.mic(new Int16Array(10).buffer);
    expect(t.sockets[0].binaries()).toHaveLength(2);
  });

  it("delivers companion audio, captions and interruptions", async () => {
    const t = setup();
    await goLive(t);
    t.sockets[0].serverAudio([1, -2, 3]);
    t.sockets[0].serverSends({ type: "caption", role: "companion", text: "Hi!" });
    t.sockets[0].serverSends({ type: "interrupted" });
    expect(Array.from(t.log.audio[0])).toEqual([1, -2, 3]);
    expect(t.log.captions).toEqual(["companion:Hi!"]);
    expect(t.log.interrupted).toBe(1);
  });

  it("ends the call: sends end, stops the mic, finishes on ended", async () => {
    const t = setup();
    await goLive(t);
    t.client.end();
    expect(t.sockets[0].texts()).toEqual([{ type: "end" }]);
    expect(t.micStop).toHaveBeenCalled();
    expect(t.client.currentState).toBe("ending");

    t.sockets[0].serverSends({ type: "status", state: "summarizing" });
    t.sockets[0].serverSends({ type: "summary", summary: { summary: "ok" } });
    t.sockets[0].serverSends({ type: "ended", status: "completed" });
    expect(t.log.summaries).toHaveLength(1);
    expect(t.log.ended).toEqual(["completed"]);
    expect(t.client.currentState).toBe("ended");
    expect(t.sockets[0].closedWith).toBe(CLOSE.NORMAL);
  });

  it("reports a failed summary as null", async () => {
    const t = setup();
    await goLive(t);
    t.client.end();
    t.sockets[0].serverSends({ type: "summary_failed" });
    expect(t.log.summaries).toEqual([null]);
  });

  it("gives up waiting for ended after 45 seconds", async () => {
    const t = setup();
    await goLive(t);
    t.client.end();
    await vi.advanceTimersByTimeAsync(45_000);
    expect(t.client.currentState).toBe("ended");
    expect(t.log.ended).toEqual(["completed"]);
  });

  it("resumes the same call with a new ticket after a server restart", async () => {
    const t = setup();
    await goLive(t);
    t.sockets[0].serverCloses(CLOSE.SERVICE_RESTART);
    expect(t.client.currentState).toBe("reconnecting");

    await vi.advanceTimersByTimeAsync(backoffMs(1));
    expect(t.startCall).toHaveBeenLastCalledWith("member-1", "call-1"); // same call id
    expect(t.sockets).toHaveLength(2);
    expect(t.sockets[1].ticket).toBe("ticket-2");
    t.sockets[1].serverSends({ type: "status", state: "ready" });
    expect(t.client.currentState).toBe("live");

    // After a successful resume the retry budget is restored.
    t.sockets[1].serverCloses(1006);
    await vi.advanceTimersByTimeAsync(backoffMs(1));
    expect(t.sockets).toHaveLength(3);
  });

  it("keeps the mic open while reconnecting but sends nothing", async () => {
    const t = setup();
    await goLive(t);
    t.sockets[0].serverCloses(1006);
    t.mic(new Int16Array(10).buffer);
    expect(t.micStop).not.toHaveBeenCalled();
    expect(t.sockets[0].binaries()).toHaveLength(0);
  });

  it("stops after too many failed reconnects but keeps the call recoverable server-side", async () => {
    const t = setup();
    await goLive(t);
    t.startCall.mockRejectedValue(new TypeError("offline"));
    t.sockets[0].serverCloses(1006);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(t.client.currentState).toBe("error");
    expect(t.micStop).toHaveBeenCalled();
  });

  it("treats a takeover as final and does not reconnect", async () => {
    const t = setup();
    await goLive(t);
    t.sockets[0].serverCloses(CLOSE.TAKEOVER);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(t.client.currentState).toBe("error");
    expect(t.sockets).toHaveLength(1);
  });

  it("finishes if the call already ended while we were away", async () => {
    const t = setup();
    await goLive(t);
    t.startCall.mockRejectedValueOnce(new ApiError(409, "call_ended", "ended"));
    t.sockets[0].serverCloses(1006);
    await vi.advanceTimersByTimeAsync(backoffMs(1));
    expect(t.client.currentState).toBe("ended");
    expect(t.log.ended).toEqual(["completed"]);
  });

  it("does not retry non-recoverable API errors", async () => {
    const t = setup();
    t.startCall.mockRejectedValueOnce(new ApiError(403, "consent_required", "no"));
    await t.client.start();
    expect(t.client.currentState).toBe("error");
    expect(t.sockets).toHaveLength(0);
  });

  it("retries when the server is at capacity", async () => {
    const t = setup();
    t.startCall.mockRejectedValueOnce(new ApiError(503, "at_capacity", "busy"));
    await t.client.start();
    expect(t.client.currentState).toBe("reconnecting");
    await vi.advanceTimersByTimeAsync(backoffMs(1));
    expect(t.sockets).toHaveLength(1);
  });

  it("surfaces a mic permission error and never contacts the server", async () => {
    const t = setup();
    (t.deps.openMic as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new MicError("mic_denied", "blocked"));
    await expect(t.client.start()).rejects.toBeInstanceOf(MicError);
    expect(t.client.currentState).toBe("error");
    expect(t.startCall).not.toHaveBeenCalled();
  });

  it("tells the server to end the call when the page is closed mid-call", async () => {
    const t = setup();
    await goLive(t);
    t.client.dispose();
    expect(t.sockets[0].texts()).toEqual([{ type: "end" }]);
    expect(t.micStop).toHaveBeenCalled();
    t.client.dispose(); // idempotent
  });
});

describe("protocol helpers", () => {
  it("builds websocket URLs from the page origin or an API base", () => {
    expect(callSocketUrl("", "/ws/call", "a b", "https://feelio.example")).toBe("wss://feelio.example/ws/call?ticket=a%20b");
    expect(callSocketUrl("http://localhost:8080/", "/ws/call", "t", "http://localhost:3000")).toBe("ws://localhost:8080/ws/call?ticket=t");
  });
  it("caps the reconnect backoff", () => {
    expect([1, 2, 3, 4, 5, 9].map(backoffMs)).toEqual([1000, 2000, 4000, 8000, 10000, 10000]);
  });
});
