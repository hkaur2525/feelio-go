import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "@/lib/api";

// Shapes returned by /api/v1/insights/{member}/... (see internal/insights).

export type Inference = "stated" | "observed" | "inferred";

export interface Item {
  id: string;
  label: string;
  key: string;
  name: string;
  sessions: number;
  mentions: number;
  first_seen: string;
  last_seen: string;
  weight: number;
  new: boolean;
}

export interface Link {
  id: string;
  source_id: string;
  target_id: string;
  source: string;
  source_label: string;
  target: string;
  target_label: string;
  relation: string;
  sessions: number;
  mentions: number;
  first_seen: string;
  last_seen: string;
  weight: number;
  inference: Inference;
  confidence?: number;
}

export interface SurgeItem extends Link {
  recent_sessions: number;
  weekly_baseline: number;
  factor: number;
}

export interface Overview {
  member_id: string;
  sessions: number;
  analyzed_sessions: number;
  pending_sessions: number;
  last_session_at: string | null;
  node_counts: Record<string, number>;
  emotions: Item[];
  people: Item[];
  themes: Item[];
  coping: Item[];
  needs: Item[];
  surges: SurgeItem[];
}

export interface SeriesPoint {
  start: string;
  sessions: number;
  mentions: number;
}

export interface TrendSeries {
  node_id: string;
  key: string;
  name: string;
  points: SeriesPoint[];
}

export interface Trend {
  label: string;
  bucket: string;
  series: TrendSeries[];
}

export interface PersonView extends Item {
  links: Link[];
}

export interface CopingView {
  strategies: Item[];
  helps: Link[];
}

export interface ThemesView {
  new: Item[];
  recurring: Item[];
}

export interface ClaimRef {
  key: string;
  text: string;
  inference: Inference;
  quotes: string[];
}

export interface Occurrence {
  call_id: string;
  at: string;
  inference: Inference;
  confidence?: number;
  snippet?: string;
  claims: ClaimRef[];
}

export interface Explanation {
  link: Link;
  occurrences: Occurrence[];
}

// --- Chart-based summary: GET /insights/{member}/summary?days=30|90 -------------

/** The four families the emotion taxonomy is grouped into (see internal/memory/kg/emotion_groups.go). */
export type EmotionGroup = "positive" | "low" | "frustrated" | "worried";

/** Display order, matching the server. */
export const EMOTION_GROUPS: EmotionGroup[] = ["positive", "low", "frustrated", "worried"];

export type SummaryDays = 30 | 90;
export const SUMMARY_DAYS: SummaryDays[] = [30, 90];
export const DEFAULT_SUMMARY_DAYS: SummaryDays = 90;

/** Reads ?days= and falls back to the default for anything but 30 or 90. */
export function parseSummaryDays(value: string | null | undefined): SummaryDays {
  return value === "30" ? 30 : DEFAULT_SUMMARY_DAYS;
}

export interface SummaryHeadline {
  conversations: number;
  prior_conversations: number;
  analyzed: number;
  /** Empty when no feelings came up. */
  top_group: EmotionGroup | "";
  top_group_label: string;
  top_group_sessions: number;
  /** 0..1 share of all emotion-group sessions. */
  top_group_share: number;
  new_themes: number;
  surge_count: number;
}

export interface EmotionCount {
  key: string;
  name: string;
  sessions: number;
}

export interface GroupShare {
  group: EmotionGroup;
  label: string;
  sessions: number;
  mentions: number;
  /** 0..1 */
  share: number;
  emotions: EmotionCount[];
}

export interface EmotionWeek {
  week_start: string;
  groups: Record<EmotionGroup, number>;
}

export interface WeekCount {
  week_start: string;
  count: number;
}

export type ThemeStatus = "new" | "recurring" | "earlier";

export interface ThemeItem {
  id: string;
  label: string;
  key: string;
  name: string;
  sessions: number;
  first_seen: string;
  last_seen: string;
  weight: number;
  status: ThemeStatus;
}

export interface WindowLink extends Link {
  window_sessions: number;
}

export interface PersonFeelings {
  id: string;
  name: string;
  groups: Record<EmotionGroup, number>;
  total: number;
  last_seen: string;
}

export interface Summary {
  member_id: string;
  window_days: number;
  from: string;
  to: string;
  headline: SummaryHeadline;
  emotion_mix: { current: GroupShare[]; prior: GroupShare[] };
  emotion_weekly: EmotionWeek[];
  conversations_weekly: WeekCount[];
  surges: SurgeItem[];
  themes: ThemeItem[];
  helps: WindowLink[];
  triggers: WindowLink[];
  people_feelings: PersonFeelings[];
}

export const insightKeys = {
  all: (member: string) => ["insights", member] as const,
  summary: (member: string, days: number) => ["insights", member, "summary", days] as const,
  overview: (member: string) => ["insights", member, "overview"] as const,
  trend: (member: string, label: string) => ["insights", member, "trend", label] as const,
  people: (member: string) => ["insights", member, "people"] as const,
  coping: (member: string) => ["insights", member, "coping"] as const,
  themes: (member: string) => ["insights", member, "themes"] as const,
  explain: (member: string, edge: string) => ["insights", member, "explain", edge] as const,
};

const base = (member: string) => `/insights/${encodeURIComponent(member)}`;

/** Which voice engine the server is set to use for calls. */
export type LiveProvider = "gemini" | "openai" | "azure_openai";

/** What this server has switched on (the seed for per-user entitlements later). */
export interface Features {
  memory: boolean;
  live_provider: LiveProvider;
  /** The voice the companion speaks with (set in the server env). */
  live_voice: string;
}

/** Which optional features this server has on, and which voice engine it uses. */
export function useFeatures() {
  return useQuery({
    queryKey: ["features"],
    queryFn: () => api<Features>("/features"),
    staleTime: 5 * 60_000,
  });
}

export function useOverview(member: string | null) {
  return useQuery({
    queryKey: insightKeys.overview(member ?? ""),
    queryFn: () => api<Overview>(`${base(member!)}/`),
    enabled: Boolean(member),
    // Calls still being analysed show up on their own.
    refetchInterval: (q) => ((q.state.data?.pending_sessions ?? 0) > 0 ? 8000 : false),
  });
}

/** The chart-based view's data for the last 30 or 90 days. */
export function useSummary(member: string | null, days: SummaryDays) {
  return useQuery({
    queryKey: insightKeys.summary(member ?? "", days),
    queryFn: () => api<Summary>(`${base(member!)}/summary?days=${days}`),
    enabled: Boolean(member),
    // Keep the previous window's charts on screen while the other one loads.
    placeholderData: (prev) => prev,
  });
}

export function useTrend(member: string | null, label: string) {
  return useQuery({
    queryKey: insightKeys.trend(member ?? "", label),
    queryFn: () => api<Trend>(`${base(member!)}/trend?label=${encodeURIComponent(label)}&bucket=week&days=90&limit=5`),
    enabled: Boolean(member),
  });
}

export function usePeople(member: string | null) {
  return useQuery({
    queryKey: insightKeys.people(member ?? ""),
    queryFn: () => api<{ people: PersonView[] }>(`${base(member!)}/people`),
    enabled: Boolean(member),
  });
}

export function useCoping(member: string | null) {
  return useQuery({
    queryKey: insightKeys.coping(member ?? ""),
    queryFn: () => api<CopingView>(`${base(member!)}/coping`),
    enabled: Boolean(member),
  });
}

export function useThemes(member: string | null) {
  return useQuery({
    queryKey: insightKeys.themes(member ?? ""),
    queryFn: () => api<ThemesView>(`${base(member!)}/themes`),
    enabled: Boolean(member),
  });
}

export function useExplain(member: string, edge: string | null) {
  return useQuery({
    queryKey: insightKeys.explain(member, edge ?? ""),
    queryFn: () => api<Explanation>(`${base(member)}/edges/${encodeURIComponent(edge!)}/explain`),
    enabled: Boolean(edge),
  });
}

/** Removes one remembered thing (and what is linked to it) and stops it being learned again. */
export function useForgetNode(member: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (nodeId: string) => api<void>(`${base(member)}/nodes/${encodeURIComponent(nodeId)}`, { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: insightKeys.all(member) }),
  });
}

/** Erases everything remembered about this family member. Calls and summaries are kept. */
export function useClearMemory(member: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>(`${base(member)}/`, { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: insightKeys.all(member) }),
  });
}

export function useReanalyse(member: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (callId: string) =>
      api<{ queued: boolean }>(`${base(member)}/calls/${encodeURIComponent(callId)}/extract`, { method: "POST" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: insightKeys.all(member) }),
  });
}
