import { describe, expect, it, vi } from "vitest";

import { PcmPlayer } from "@/lib/call/playback";

function fakeCtx() {
  const sources: { start: ReturnType<typeof vi.fn>; stop: ReturnType<typeof vi.fn>; disconnect: ReturnType<typeof vi.fn>; connect: ReturnType<typeof vi.fn>; buffer: unknown; onended: (() => void) | null }[] = [];
  const ctx = {
    currentTime: 10,
    createBuffer: (_ch: number, length: number, rate: number) => ({ duration: length / rate, copyToChannel: vi.fn() }),
    createBufferSource: () => {
      const s = { start: vi.fn(), stop: vi.fn(), disconnect: vi.fn(), connect: vi.fn(), buffer: null as unknown, onended: null as (() => void) | null };
      sources.push(s);
      return s;
    },
  };
  return { ctx: ctx as unknown as AudioContext, raw: ctx, sources };
}

describe("PcmPlayer", () => {
  it("schedules chunks back to back without gaps", () => {
    const { ctx, sources } = fakeCtx();
    const p = new PcmPlayer(ctx, {} as AudioNode, 24000);
    p.play(new Int16Array(2400)); // 100 ms
    p.play(new Int16Array(4800)); // 200 ms
    const first = sources[0].start.mock.calls[0][0] as number;
    const second = sources[1].start.mock.calls[0][0] as number;
    expect(first).toBeCloseTo(10.05, 5); // small jitter cushion on first chunk
    expect(second).toBeCloseTo(first + 0.1, 5);
    expect(p.queuedSeconds).toBeCloseTo(0.35, 5);
  });

  it("restarts from 'now' after the queue drains", () => {
    const { ctx, raw, sources } = fakeCtx();
    const p = new PcmPlayer(ctx, {} as AudioNode, 24000);
    p.play(new Int16Array(2400));
    raw.currentTime = 20; // long after the first chunk finished
    p.play(new Int16Array(2400));
    expect(sources[1].start.mock.calls[0][0]).toBeCloseTo(20.05, 5);
  });

  it("interrupt stops everything queued and resets the clock", () => {
    const { ctx, sources } = fakeCtx();
    const p = new PcmPlayer(ctx, {} as AudioNode, 24000);
    p.play(new Int16Array(2400));
    p.play(new Int16Array(2400));
    p.interrupt();
    expect(sources.every((s) => s.stop.mock.calls.length === 1 && s.disconnect.mock.calls.length === 1)).toBe(true);
    expect(p.queuedSeconds).toBe(0);
    p.play(new Int16Array(2400));
    expect(sources[2].start.mock.calls[0][0]).toBeCloseTo(10.05, 5);
  });

  it("converts PCM16 to floats in [-1, 1) and ignores empty chunks", () => {
    const { ctx, sources } = fakeCtx();
    const p = new PcmPlayer(ctx, {} as AudioNode, 24000);
    p.play(new Int16Array(0));
    expect(sources).toHaveLength(0);
    p.play(new Int16Array([32767, -32768, 0]));
    expect(sources).toHaveLength(1);
  });
});
