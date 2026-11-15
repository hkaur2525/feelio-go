import { describe, expect, it } from "vitest";

import { conversations, describeLink, describeSeries, describeSurge, inferenceText, reportedNeeds } from "@/lib/insights-text";

describe("describeLink", () => {
  it("writes plain sentences, never labels or diagnoses", () => {
    expect(describeLink({ relation: "ENJOYS", source: "Alex", target: "drawing dragons" })).toBe("Alex enjoys drawing dragons");
    expect(describeLink({ relation: "EXPERIENCES", source: "Alex", target: "left out" })).toBe("Alex felt left out");
    expect(describeLink({ relation: "FEELS_ABOUT", source: "left out", target: "eating alone" })).toBe("Feeling left out about eating alone");
    expect(describeLink({ relation: "SUPPORTED_BY", source: "Alex", target: "Sam" })).toBe("Alex is supported by Sam");
  });

  it("covers every relation the server can send", () => {
    const relations = [
      "FEELS_ABOUT", "EXPERIENCES", "TRIGGERED_BY", "CONFLICT_WITH", "ENJOYS", "DISLIKES", "COPES_WITH",
      "WORRIES_ABOUT", "SUPPORTED_BY", "HAS_NEED", "INVOLVES", "HAPPENED_AT", "HELPS_WITH",
    ];
    for (const relation of relations) {
      const text = describeLink({ relation, source: "A", target: "B" });
      expect(text, relation).toMatch(/A/);
      expect(text, relation).toMatch(/B/);
      expect(text, relation).not.toMatch(/_/); // a missing case would fall through to the raw key
    }
  });

  it("falls back readably for an unknown relation", () => {
    expect(describeLink({ relation: "SOMETHING_NEW", source: "A", target: "B" })).toBe("A something new B");
  });
});

describe("inferenceText", () => {
  it("warns that interpretations may be wrong", () => {
    expect(inferenceText("inferred").label).toBe("Our interpretation");
    expect(inferenceText("inferred").hint).toMatch(/may be wrong/);
    expect(inferenceText("stated").label).toBe("Said directly");
  });
  it("treats an unknown level as the least certain", () => {
    expect(inferenceText("whatever").label).toBe("Our interpretation");
  });
});

describe("counts and surges", () => {
  it("pluralises", () => {
    expect(conversations(1)).toBe("1 conversation");
    expect(conversations(3)).toBe("3 conversations");
  });
  it("describes a surge against its baseline", () => {
    expect(describeSurge(3, 0)).toBe("Came up in 3 conversations recently; it hadn't come up much before.");
    expect(describeSurge(4, 1.6)).toBe("Came up in 4 conversations recently; usually about 2 a week.");
  });
  it("gives a trend line a text alternative", () => {
    expect(describeSeries({ name: "sad", points: [] })).toBe("sad: no conversations in this period.");
    const text = describeSeries({ name: "sad", points: [{ start: "a", sessions: 1, mentions: 1 }, { start: "b", sessions: 2, mentions: 3 }] });
    expect(text).toBe("sad: 3 conversations over 2 weeks with activity; 2 in the latest.");
  });
});

describe("reportedNeeds", () => {
  it("lists the needs rated 4 or 5, highest first, in words", () => {
    expect(reportedNeeds({ schema_version: 1, belonging: 5, one_on_one: 4, autonomy: 2, note: "x" })).toEqual(["belonging", "one on one"]);
  });
  it("handles missing answers", () => {
    expect(reportedNeeds(undefined)).toEqual([]);
    expect(reportedNeeds({})).toEqual([]);
  });
});
