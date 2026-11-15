import { describe, expect, it } from "vitest";

import { addCaption, closeTurn, type CaptionLine } from "@/components/call/captions";

describe("captions", () => {
  it("joins fragments from the same speaker into one line", () => {
    let lines: CaptionLine[] = [];
    lines = addCaption(lines, "companion", "Hello ");
    lines = addCaption(lines, "companion", "there!");
    expect(lines).toHaveLength(1);
    expect(lines[0].text).toBe("Hello there!");
  });

  it("starts a new line when the speaker changes and closes the previous one", () => {
    let lines: CaptionLine[] = [];
    lines = addCaption(lines, "companion", "How are you?");
    lines = addCaption(lines, "member", "Good");
    expect(lines.map((l) => [l.role, l.text, l.closed])).toEqual([
      ["companion", "How are you?", true],
      ["member", "Good", false],
    ]);
  });

  it("starts a new line after the turn is closed", () => {
    let lines: CaptionLine[] = [];
    lines = addCaption(lines, "companion", "One.");
    lines = closeTurn(lines);
    lines = addCaption(lines, "companion", "Two.");
    expect(lines.map((l) => l.text)).toEqual(["One.", "Two."]);
    expect(new Set(lines.map((l) => l.id)).size).toBe(2); // stable unique keys
  });

  it("keeps only the latest three lines", () => {
    let lines: CaptionLine[] = [];
    for (const t of ["a", "b", "c", "d", "e"]) {
      lines = addCaption(lines, "companion", t);
      lines = closeTurn(lines);
    }
    expect(lines.map((l) => l.text)).toEqual(["c", "d", "e"]);
  });

  it("closeTurn is a no-op when nothing is open", () => {
    expect(closeTurn([])).toEqual([]);
  });
});
