import { describe, expect, it } from "vitest";

import { buildNarrative, describeChange } from "@/lib/insights-summary-text";
import type { SummaryHeadline } from "@/lib/insights";

const base: SummaryHeadline = {
  conversations: 12,
  prior_conversations: 8,
  analyzed: 12,
  top_group: "worried",
  top_group_label: "Worried or anxious",
  top_group_sessions: 6,
  top_group_share: 0.5,
  new_themes: 3,
  surge_count: 2,
};

const sum = (h: Partial<SummaryHeadline>, days = 90) => ({ window_days: days, headline: { ...base, ...h } });

describe("buildNarrative", () => {
  it("writes the full story", () => {
    expect(buildNarrative(sum({}))).toEqual([
      "In the last 90 days there were 12 conversations (8 in the 90 days before).",
      "Worried or anxious feelings came up most often, in 6 of 12 conversations.",
      "3 new topics appeared.",
      "2 things came up more often in the past week than usual.",
    ]);
  });

  it("handles no conversations", () => {
    expect(buildNarrative(sum({ conversations: 0 }, 30))).toEqual(["There were no conversations in the last 30 days."]);
  });

  it("uses singular forms", () => {
    const out = buildNarrative(sum({ conversations: 1, prior_conversations: 0, top_group_sessions: 1, new_themes: 1, surge_count: 1 }, 30));
    expect(out[0]).toBe("In the last 30 days there was 1 conversation.");
    expect(out[1]).toBe("Worried or anxious feelings came up most often, in 1 of 1 conversation.");
    expect(out[2]).toBe("1 new topic appeared.");
    expect(out[3]).toBe("1 thing came up more often in the past week than usual.");
  });

  it("omits the comparison when there was nothing before", () => {
    expect(buildNarrative(sum({ prior_conversations: 0 }))[0]).toBe("In the last 90 days there were 12 conversations.");
  });

  it("says so when nothing has been analysed or nothing stood out", () => {
    const notAnalysed = buildNarrative(sum({ top_group: "", top_group_sessions: 0, analyzed: 0, new_themes: 0, surge_count: 0 }));
    expect(notAnalysed).toHaveLength(2);
    expect(notAnalysed[1]).toMatch(/not been looked at yet/);
    const quiet = buildNarrative(sum({ top_group: "", top_group_sessions: 0, new_themes: 0, surge_count: 0 }));
    expect(quiet[1]).toMatch(/No particular feelings/);
  });

  it("never uses diagnostic wording", () => {
    const text = buildNarrative(sum({})).join(" ").toLowerCase();
    for (const word of ["disorder", "depress", "diagnos", "anxiety disorder", "symptom"]) expect(text).not.toContain(word);
  });
});

describe("describeChange", () => {
  it("compares with the window before", () => {
    expect(describeChange(12, 8, 90)).toBe("up from 8 in the 90 days before");
    expect(describeChange(3, 8, 30)).toBe("down from 8 in the 30 days before");
    expect(describeChange(8, 8, 30)).toBe("same as the 30 days before");
    expect(describeChange(4, 0, 90)).toBe("none in the 90 days before");
    expect(describeChange(0, 0, 90)).toBe("none in the days before either");
  });
});
