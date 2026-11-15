import { afterEach, describe, expect, it, vi } from "vitest";

import { attachRemoteStream } from "@/lib/call/stream-playback";

afterEach(() => vi.unstubAllGlobals());

function setup() {
  const audio = { muted: false, autoplay: false, srcObject: null as unknown, play: vi.fn(async () => {}), pause: vi.fn() };
  vi.stubGlobal("Audio", function () {
    return audio;
  });
  const source = { connect: vi.fn(), disconnect: vi.fn() };
  const ctx = { createMediaStreamSource: vi.fn(() => source) } as unknown as AudioContext;
  const destination = {} as AudioNode;
  const stream = {} as MediaStream;
  return { audio, source, ctx, destination, stream };
}

describe("attachRemoteStream", () => {
  it("feeds the stream into the graph and keeps a muted element attached (Chromium needs it)", () => {
    const t = setup();
    attachRemoteStream(t.ctx, t.destination, t.stream);
    expect(t.ctx.createMediaStreamSource).toHaveBeenCalledWith(t.stream);
    expect(t.source.connect).toHaveBeenCalledWith(t.destination);
    expect(t.audio.srcObject).toBe(t.stream);
    expect(t.audio.muted).toBe(true); // the sound is played once, through the graph
    expect(t.audio.play).toHaveBeenCalled();
  });

  it("detaches everything", () => {
    const t = setup();
    const detach = attachRemoteStream(t.ctx, t.destination, t.stream);
    detach();
    expect(t.source.disconnect).toHaveBeenCalled();
    expect(t.audio.pause).toHaveBeenCalled();
    expect(t.audio.srcObject).toBeNull();
  });

  it("survives a blocked play() and a double disconnect", async () => {
    const t = setup();
    t.audio.play.mockRejectedValue(new Error("blocked"));
    t.source.disconnect.mockImplementation(() => {
      throw new Error("not connected");
    });
    const detach = attachRemoteStream(t.ctx, t.destination, t.stream);
    await Promise.resolve();
    expect(() => detach()).not.toThrow();
  });
});
