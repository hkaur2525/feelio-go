import { describe, expect, it, vi } from "vitest";

import { TranscriptCollector } from "@/lib/call/realtime-transcript";

function setup() {
  let t = Date.parse("2026-01-01T00:00:00Z");
  const events = { onCaption: vi.fn(), onInterrupted: vi.fn(), onTurnComplete: vi.fn() };
  const c = new TranscriptCollector(events, () => (t += 1000));
  return { c, events };
}

const item = (id: string, role: "user" | "assistant", previous?: string | null) => ({
  type: "conversation.item.added",
  previous_item_id: previous ?? null,
  item: { id, type: "message", role },
});

describe("TranscriptCollector", () => {
  it("builds a conversation from streamed companion text and speaker transcripts", () => {
    const { c, events } = setup();
    c.handle(item("a1", "assistant"));
    c.handle({ type: "response.output_audio_transcript.delta", item_id: "a1", delta: "Hi " });
    c.handle({ type: "response.output_audio_transcript.delta", item_id: "a1", delta: "Mia!" });
    c.handle({ type: "response.output_audio_transcript.done", item_id: "a1", transcript: "Hi Mia!" });
    c.handle({ type: "response.done" });
    c.handle(item("u1", "user", "a1"));
    c.handle({ type: "conversation.item.input_audio_transcription.completed", item_id: "u1", transcript: " I had a rough day " });

    expect(c.turns().map((t) => [t.role, t.text])).toEqual([
      ["companion", "Hi Mia!"],
      ["member", "I had a rough day"],
    ]);
    // Fragments are captioned as they stream; the final text isn't repeated.
    expect(events.onCaption.mock.calls).toEqual([
      ["companion", "Hi "],
      ["companion", "Mia!"],
      ["member", "I had a rough day"],
    ]);
    expect(events.onTurnComplete).toHaveBeenCalledTimes(1);
  });

  it("orders turns by the server's item order when the speaker's transcript arrives late", () => {
    const { c } = setup();
    c.handle(item("a1", "assistant"));
    c.handle(item("u1", "user", "a1")); // the speaker answered...
    c.handle(item("a2", "assistant", "u1")); // ...and the companion replied
    c.handle({ type: "response.output_audio_transcript.done", item_id: "a2", transcript: "Sorry to hear that." });
    c.handle({ type: "response.output_audio_transcript.done", item_id: "a1", transcript: "How was your day?" });
    // Transcription of what the speaker said finishes last.
    c.handle({ type: "conversation.item.input_audio_transcription.completed", item_id: "u1", transcript: "Not good" });

    expect(c.turns().map((t) => t.text)).toEqual(["How was your day?", "Not good", "Sorry to hear that."]);
  });

  it("uses the final text when no fragments streamed, and accepts the older event names", () => {
    const { c, events } = setup();
    c.handle({ type: "response.audio_transcript.done", item_id: "a1", transcript: "Hello there" });
    expect(c.turns().map((t) => t.text)).toEqual(["Hello there"]);
    expect(events.onCaption).toHaveBeenCalledWith("companion", "Hello there");
    c.handle({ type: "response.audio_transcript.delta", item_id: "a2", delta: "Bye" });
    expect(c.turns().map((t) => t.text)).toEqual(["Hello there", "Bye"]);
  });

  it("drops empty turns, and the final text replaces streamed fragments", () => {
    const { c } = setup();
    c.handle(item("u1", "user"));
    c.handle({ type: "conversation.item.input_audio_transcription.completed", item_id: "u1", transcript: "  " });
    c.handle({ type: "response.output_audio_transcript.delta", item_id: "a1", delta: "Hel" });
    c.handle({ type: "response.output_audio_transcript.done", item_id: "a1", transcript: "Hello" });
    expect(c.turns().map((t) => t.text)).toEqual(["Hello"]);
  });

  it("reports interruptions and ignores unknown or malformed events", () => {
    const { c, events } = setup();
    c.handle({ type: "input_audio_buffer.speech_started" });
    expect(events.onInterrupted).toHaveBeenCalledTimes(1);
    for (const junk of [null, undefined, 7, "x", {}, { type: "session.created" }, { type: "response.output_audio_transcript.delta" }, item("s", "user" as never), { type: "conversation.item.added", item: { id: "t", type: "function_call" } }]) {
      c.handle(junk);
    }
    expect(c.turns()).toEqual([]);
  });

  it("bumps its version only when the text changes", () => {
    const { c } = setup();
    const v0 = c.version;
    c.handle(item("a1", "assistant"));
    c.handle({ type: "response.done" });
    expect(c.version).toBe(v0);
    c.handle({ type: "response.output_audio_transcript.delta", item_id: "a1", delta: "Hi" });
    expect(c.version).toBeGreaterThan(v0);
  });

  it("warns when the speaker's transcription fails, without adding a turn", () => {
    const { c } = setup();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    c.handle(item("u1", "user"));
    c.handle({ type: "conversation.item.input_audio_transcription.failed", item_id: "u1", error: { message: "Input transcription failed" } });
    expect(warn).toHaveBeenCalledWith(expect.stringContaining("transcription of the speaker failed"), "Input transcription failed");
    expect(c.turns()).toEqual([]);
    warn.mockRestore();
  });

  it("never stores the app's system cue as a turn", () => {
    const { c } = setup();
    c.handle({ type: "conversation.item.added", item: { id: "s1", type: "message", role: "system", content: [{ type: "input_text", text: "[Greet Mia]" }] } });
    c.handle(item("a1", "assistant", "s1"));
    c.handle({ type: "response.output_audio_transcript.done", item_id: "a1", transcript: "Hi Mia!" });
    expect(c.turns().map((t) => [t.role, t.text])).toEqual([["companion", "Hi Mia!"]]);
  });

  it("caps very long turns", () => {
    const { c } = setup();
    c.handle({ type: "response.output_audio_transcript.done", item_id: "a1", transcript: "x".repeat(9000) });
    expect(c.turns()[0].text).toHaveLength(4000);
  });
});
