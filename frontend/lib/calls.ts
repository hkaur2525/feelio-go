import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "@/lib/api";
import type { CallSummary } from "@/lib/call/protocol";

export type CallStatus = "in_progress" | "completed" | "failed" | "abandoned";
export type SummaryStatus = "pending" | "ready" | "failed" | "skipped";

export interface CallItem {
  id: string;
  member_id: string;
  member_name: string;
  status: CallStatus;
  started_at: string;
  ended_at: string | null;
  duration_seconds: number | null;
  summary_status: SummaryStatus;
  summary: CallSummary | null;
}

export interface CallList {
  items: CallItem[];
  total: number;
  limit: number;
  offset: number;
}

export interface TranscriptTurn {
  role: "member" | "companion";
  text: string;
  ts: string;
}

export interface CallDetail extends CallItem {
  transcript: TranscriptTurn[];
}

export const PAGE_SIZE = 20;

export const callKeys = {
  list: (offset: number) => ["calls", "list", offset] as const,
  detail: (id: string) => ["calls", "detail", id] as const,
};

/** Calls still being finalised should refresh on their own. */
function isSettling(c: Pick<CallItem, "status" | "summary_status">): boolean {
  return c.status === "in_progress" || c.summary_status === "pending";
}

export function useCalls(offset: number) {
  return useQuery({
    queryKey: callKeys.list(offset),
    queryFn: () => api<CallList>(`/calls/?limit=${PAGE_SIZE}&offset=${offset}`),
    placeholderData: keepPreviousData,
    refetchInterval: (q) => (q.state.data?.items.some(isSettling) ? 5000 : false),
  });
}

export function useCall(id: string | null) {
  return useQuery({
    queryKey: callKeys.detail(id ?? ""),
    queryFn: () => api<CallDetail>(`/calls/${id}`),
    enabled: Boolean(id),
    refetchInterval: (q) => (q.state.data && isSettling(q.state.data) ? 4000 : false),
  });
}

export function useRetrySummary(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<{ summary: CallSummary }>(`/calls/${id}/summary`, { method: "POST" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["calls"] }),
  });
}
