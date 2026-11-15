import { describe, expect, it } from "vitest";

import { formatDateTime, formatDuration, truncate } from "@/lib/format";

describe("format", () => {
  it("formats durations", () => {
    expect(formatDuration(null)).toBe("-");
    expect(formatDuration(-1)).toBe("-");
    expect(formatDuration(45)).toBe("45 sec");
    expect(formatDuration(60)).toBe("1 min");
    expect(formatDuration(125)).toBe("2 min");
    expect(formatDuration(3600)).toBe("1 h");
    expect(formatDuration(3900)).toBe("1 h 5 min");
  });

  it("formats dates and tolerates bad input", () => {
    expect(formatDateTime(null)).toBe("-");
    expect(formatDateTime("not a date")).toBe("-");
    expect(formatDateTime("2026-10-31T22:48:00Z", "en-US")).toMatch(/2026/);
  });

  it("truncates with an ellipsis only when needed", () => {
    expect(truncate("short", 10)).toBe("short");
    expect(truncate("a long sentence here", 10)).toBe("a long se…");
    expect(truncate("   padded   ", 20)).toBe("padded");
  });
});
