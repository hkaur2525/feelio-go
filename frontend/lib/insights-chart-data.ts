import {
  EMOTION_GROUPS,
  type EmotionGroup,
  type EmotionWeek,
  type GroupShare,
  type SurgeItem,
  type ThemeItem,
  type WeekCount,
} from "@/lib/insights";

/** Pure helpers that shape the summary response into what the charts draw. */

const DAY = 24 * 60 * 60 * 1000;

/** Short names for the emotion groups, used in legends and chart labels. */
export const GROUP_LABELS: Record<EmotionGroup, string> = {
  positive: "Positive",
  low: "Low or sad",
  frustrated: "Frustrated or angry",
  worried: "Worried or anxious",
};

/**
 * Group colours. They are chosen to stay apart in light and dark mode, and every
 * chart also gives the numbers as text, so colour is never the only signal.
 */
export const GROUP_COLORS: Record<EmotionGroup, string> = {
  positive: "#2f9e6e",
  low: "#4c78c9",
  frustrated: "#e07b39",
  worried: "#8e63c9",
};

/** Monday 00:00 UTC of the week containing t (matches the server's week buckets for UTC databases). */
export function weekStartUTC(t: number): number {
  const d = new Date(t);
  const day = (d.getUTCDay() + 6) % 7; // Monday = 0
  return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()) - day * DAY;
}

/** Every week start (ms) from the week of `from` to the week of `to`, oldest first. */
export function weekGrid(from: string, to: string): number[] {
  const start = weekStartUTC(new Date(from).getTime());
  const end = weekStartUTC(new Date(to).getTime());
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return [];
  const out: number[] = [];
  for (let t = start; t <= end; t += 7 * DAY) out.push(t);
  return out;
}

/**
 * Index of the grid slot a server week belongs to: the nearest slot, if it is
 * within half a week. That keeps charts right even if the database buckets weeks
 * in a different time zone than UTC (its Monday then starts a few hours off).
 */
function slotFor(grid: number[], t: number): number {
  let best = -1;
  let bestDiff = 3.5 * DAY;
  for (let i = 0; i < grid.length; i++) {
    const diff = Math.abs(grid[i] - t);
    if (diff < bestDiff) {
      best = i;
      bestDiff = diff;
    }
  }
  return best;
}

/** "Mar 2" for a week start. */
export function weekLabel(t: number): string {
  return new Date(t).toLocaleDateString(undefined, { month: "short", day: "numeric", timeZone: "UTC" });
}

export type EmotionWeekRow = { start: number; label: string } & Record<EmotionGroup, number>;

/** One row per week of the window, with missing weeks filled with zero. */
export function emotionWeekRows(weeks: EmotionWeek[], from: string, to: string): EmotionWeekRow[] {
  const grid = weekGrid(from, to);
  const rows: EmotionWeekRow[] = grid.map((start) => ({ start, label: weekLabel(start), positive: 0, low: 0, frustrated: 0, worried: 0 }));
  for (const w of weeks) {
    const i = slotFor(grid, new Date(w.week_start).getTime());
    if (i < 0) continue;
    for (const g of EMOTION_GROUPS) rows[i][g] += w.groups[g] ?? 0;
  }
  return rows;
}

export interface CallWeekRow {
  start: number;
  label: string;
  count: number;
}

/** One row per week of the window, with missing weeks filled with zero. */
export function callWeekRows(weeks: WeekCount[], from: string, to: string): CallWeekRow[] {
  const grid = weekGrid(from, to);
  const rows = grid.map((start) => ({ start, label: weekLabel(start), count: 0 }));
  for (const w of weeks) {
    const i = slotFor(grid, new Date(w.week_start).getTime());
    if (i >= 0) rows[i].count += w.count;
  }
  return rows;
}

/** Whole-number percentage of a 0..1 share. */
export function percent(share: number): number {
  return Math.round(share * 100);
}

export interface DonutSlice {
  group: EmotionGroup;
  label: string;
  sessions: number;
  percent: number;
  color: string;
}

/** Slices for the ring chart: only groups that came up. */
export function donutSlices(mix: GroupShare[]): DonutSlice[] {
  return mix
    .filter((g) => g.sessions > 0)
    .map((g) => ({ group: g.group, label: GROUP_LABELS[g.group] ?? g.label, sessions: g.sessions, percent: percent(g.share), color: GROUP_COLORS[g.group] }));
}

export interface SurgeRow {
  id: string;
  name: string;
  recent: number;
  usual: number;
  factor: number;
}

/** Rounds to one decimal place. */
export function oneDecimal(n: number): number {
  return Math.round(n * 10) / 10;
}

/** Paired values for the surge chart: this week against the usual weekly rate. */
export function surgeRows(surges: SurgeItem[], name: (s: SurgeItem) => string): SurgeRow[] {
  return surges.map((s) => ({ id: s.id, name: name(s), recent: s.recent_sessions, usual: oneDecimal(s.weekly_baseline), factor: oneDecimal(s.factor) }));
}

export interface ThemeRow {
  id: string;
  name: string;
  sessions: number;
  status: ThemeItem["status"];
}

/** Themes as bars, busiest first. */
export function themeRows(themes: ThemeItem[]): ThemeRow[] {
  return [...themes].sort((a, b) => b.sessions - a.sessions || a.name.localeCompare(b.name)).map((t) => ({ id: t.id, name: t.name, sessions: t.sessions, status: t.status }));
}

export const THEME_STATUS_TEXT: Record<ThemeItem["status"], string> = {
  new: "New",
  recurring: "Keeps coming back",
  earlier: "Earlier",
};

export const THEME_STATUS_COLORS: Record<ThemeItem["status"], string> = {
  new: "#e0a030",
  recurring: "#4c78c9",
  earlier: "#8b95a5",
};
