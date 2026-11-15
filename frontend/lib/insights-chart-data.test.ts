import { describe, expect, it } from "vitest";

import {
  callWeekRows,
  donutSlices,
  emotionWeekRows,
  percent,
  surgeRows,
  themeRows,
  weekGrid,
  weekStartUTC,
} from "@/lib/insights-chart-data";
import type { EmotionWeek, GroupShare, SurgeItem, ThemeItem } from "@/lib/insights";

// 2026-03-02 is a Monday.
const MON = "2026-03-02T00:00:00Z";

describe("weekGrid", () => {
  it("starts on Monday and covers the window", () => {
    expect(weekStartUTC(new Date("2026-03-05T10:00:00Z").getTime())).toBe(new Date(MON).getTime());
    expect(weekStartUTC(new Date("2026-03-08T23:59:00Z").getTime())).toBe(new Date(MON).getTime()); // Sunday
    const grid = weekGrid("2026-03-05T10:00:00Z", "2026-03-24T10:00:00Z");
    expect(grid).toHaveLength(4);
    expect(grid[0]).toBe(new Date(MON).getTime());
  });

  it("is empty for a reversed window", () => {
    expect(weekGrid("2026-04-01T00:00:00Z", "2026-03-01T00:00:00Z")).toEqual([]);
  });
});

describe("emotionWeekRows", () => {
  const w = (start: string, g: Partial<EmotionWeek["groups"]>): EmotionWeek => ({
    week_start: start,
    groups: { positive: 0, low: 0, frustrated: 0, worried: 0, ...g },
  });

  it("fills missing weeks with zero", () => {
    const rows = emotionWeekRows([w(MON, { worried: 2 }), w("2026-03-16T00:00:00Z", { low: 1, positive: 3 })], "2026-03-03T00:00:00Z", "2026-03-20T00:00:00Z");
    expect(rows).toHaveLength(3);
    expect(rows.map((r) => r.worried)).toEqual([2, 0, 0]);
    expect(rows.map((r) => r.low)).toEqual([0, 0, 1]);
    expect(rows[1]).toMatchObject({ positive: 0, low: 0, frustrated: 0, worried: 0 });
  });

  it("snaps server weeks whose Monday starts a few hours off UTC", () => {
    // A database in UTC+5 starts its Monday at Sunday 19:00 UTC; one in UTC-5 at Monday 05:00 UTC.
    const ahead = emotionWeekRows([w("2026-03-01T19:00:00Z", { low: 1 })], "2026-03-02T00:00:00Z", "2026-03-09T12:00:00Z");
    expect(ahead.map((r) => r.low)).toEqual([1, 0]);
    const behind = emotionWeekRows([w("2026-03-09T05:00:00Z", { low: 1 })], "2026-03-02T00:00:00Z", "2026-03-09T12:00:00Z");
    expect(behind.map((r) => r.low)).toEqual([0, 1]);
  });

  it("returns weeks even when there is no data", () => {
    expect(emotionWeekRows([], "2026-03-02T00:00:00Z", "2026-03-16T12:00:00Z")).toHaveLength(3);
  });
});

describe("callWeekRows", () => {
  it("fills gaps and sums", () => {
    const rows = callWeekRows([{ week_start: MON, count: 2 }, { week_start: "2026-03-16T00:00:00Z", count: 1 }], "2026-03-02T00:00:00Z", "2026-03-18T00:00:00Z");
    expect(rows.map((r) => r.count)).toEqual([2, 0, 1]);
  });
});

describe("donutSlices", () => {
  const g = (group: GroupShare["group"], sessions: number, share: number): GroupShare => ({ group, label: group, sessions, mentions: sessions, share, emotions: [] });
  it("keeps only groups that came up and rounds percentages", () => {
    const slices = donutSlices([g("positive", 0, 0), g("low", 1, 1 / 3), g("frustrated", 0, 0), g("worried", 2, 2 / 3)]);
    expect(slices.map((s) => [s.group, s.sessions, s.percent])).toEqual([["low", 1, 33], ["worried", 2, 67]]);
    expect(slices[0].label).toBe("Low or sad");
  });
  it("is empty when nothing came up", () => {
    expect(donutSlices([])).toEqual([]);
  });
  it("percent rounds", () => {
    expect(percent(0.125)).toBe(13);
  });
});

describe("surgeRows and themeRows", () => {
  it("pairs recent with the usual weekly rate", () => {
    const s = { id: "e1", recent_sessions: 3, weekly_baseline: 0.4667, factor: 6.43 } as SurgeItem;
    expect(surgeRows([s], () => "Worried about school")).toEqual([{ id: "e1", name: "Worried about school", recent: 3, usual: 0.5, factor: 6.4 }]);
  });

  it("sorts themes by sessions then name", () => {
    const t = (id: string, name: string, sessions: number): ThemeItem => ({ id, label: "THEME", key: id, name, sessions, first_seen: MON, last_seen: MON, weight: 1, status: "new" });
    expect(themeRows([t("a", "b", 1), t("b", "a", 1), t("c", "z", 4)]).map((r) => r.id)).toEqual(["c", "b", "a"]);
  });
});
