import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { QuietCuer } from "@/lib/call/quiet-cues";

const config = { quiet: ["[q0]", "[q1]", "[q2]"], unanswered: "[reply]", afterMs: 12_000 };

function setup() {
  const sent: string[] = [];
  let muted = false;
  const q = new QuietCuer(config, (c) => sent.push(c), () => muted);
  return { q, sent, mute: (m: boolean) => (muted = m) };
}

const ev = (type: string) => ({ type });

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

describe("QuietCuer", () => {
  it("nudges after the companion finishes and the child stays quiet, with backing-off wording and a cap", () => {
    const { q, sent } = setup();
    q.start();
    q.handle(ev("output_audio_buffer.started")); // greeting plays
    vi.advanceTimersByTime(30_000);
    expect(sent).toEqual([]); // never while the companion is talking

    q.handle(ev("output_audio_buffer.stopped"));
    vi.advanceTimersByTime(11_999);
    expect(sent).toEqual([]);
    vi.advanceTimersByTime(1);
    expect(sent).toEqual(["[q0]"]);

    // Each nudge gets a reply; the child still says nothing.
    for (let i = 0; i < 3; i++) {
      q.handle(ev("output_audio_buffer.started"));
      q.handle(ev("output_audio_buffer.stopped"));
      vi.advanceTimersByTime(12_000);
    }
    expect(sent).toEqual(["[q0]", "[q1]", "[q2]"]); // capped at three per silence
  });

  it("resets the count when the child talks", () => {
    const { q, sent } = setup();
    q.start();
    vi.advanceTimersByTime(12_000);
    q.handle(ev("output_audio_buffer.started"));
    q.handle(ev("output_audio_buffer.stopped"));
    vi.advanceTimersByTime(12_000);
    expect(sent).toEqual(["[q0]", "[q1]"]);

    q.handle(ev("input_audio_buffer.speech_started"));
    q.handle(ev("input_audio_buffer.speech_stopped"));
    q.handle(ev("output_audio_buffer.started")); // the companion answers
    q.handle(ev("output_audio_buffer.stopped"));
    vi.advanceTimersByTime(12_000);
    expect(sent.at(-1)).toBe("[q0]"); // a fresh silence starts gently again
  });

  it("asks for a reply when the child spoke and the companion stayed silent", () => {
    const { q, sent } = setup();
    q.start();
    q.handle(ev("input_audio_buffer.speech_started"));
    vi.advanceTimersByTime(30_000);
    expect(sent).toEqual([]); // never while the child is talking
    q.handle(ev("input_audio_buffer.speech_stopped"));
    vi.advanceTimersByTime(12_000);
    expect(sent).toEqual(["[reply]"]);
  });

  it("does not ask for a reply when the companion answered", () => {
    const { q, sent } = setup();
    q.start();
    q.handle(ev("input_audio_buffer.speech_started"));
    q.handle(ev("input_audio_buffer.speech_stopped"));
    q.handle(ev("output_audio_buffer.started"));
    q.handle(ev("output_audio_buffer.stopped"));
    vi.advanceTimersByTime(12_000);
    expect(sent).toEqual(["[q0]"]);
  });

  it("re-arms after an interruption", () => {
    const { q, sent } = setup();
    q.start();
    q.handle(ev("output_audio_buffer.started"));
    q.handle(ev("output_audio_buffer.cleared"));
    vi.advanceTimersByTime(12_000);
    expect(sent).toEqual(["[q0]"]);
  });

  it("stays quiet while muted, and waits a full period after unmuting", () => {
    const { q, sent, mute } = setup();
    q.start();
    mute(true);
    vi.advanceTimersByTime(60_000);
    expect(sent).toEqual([]);
    mute(false);
    q.onMuteChanged();
    vi.advanceTimersByTime(11_000);
    expect(sent).toEqual([]);
    vi.advanceTimersByTime(1_000);
    expect(sent).toEqual(["[q0]"]);
  });

  it("covers a nudge whose reply never plays", () => {
    const { q, sent } = setup();
    q.start();
    vi.advanceTimersByTime(24_000);
    expect(sent).toEqual(["[q0]", "[q1]"]);
  });

  it("stop() cancels everything, and an empty config never cues", () => {
    const { q, sent } = setup();
    q.start();
    q.stop();
    vi.advanceTimersByTime(60_000);
    expect(sent).toEqual([]);

    const none: string[] = [];
    const off = new QuietCuer({ quiet: [], unanswered: "", afterMs: 12_000 }, (c) => none.push(c), () => false);
    off.start();
    vi.advanceTimersByTime(60_000);
    expect(none).toEqual([]);
  });
});
