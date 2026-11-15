"use client";

import { usePathname, useRouter, useSearchParams } from "next/navigation";

import { ChangesSection } from "@/components/insights-charts/changes-section";
import { FeelingsSection } from "@/components/insights-charts/feelings-section";
import { ErrorBox, Loading } from "@/components/insights-charts/states";
import { SummarySection } from "@/components/insights-charts/summary-section";
import { TablesSection } from "@/components/insights-charts/tables-section";
import { ApiError } from "@/lib/api";
import { parseSummaryDays, useSummary, type SummaryDays } from "@/lib/insights";

/**
 * The chart-based Insights view for one family member: a summary, charts and
 * tables for the last 30 or 90 days (kept in ?days=). It is the alternative to
 * the original list view; see lib/insights-view.ts for how the two are switched.
 */
export function ChartsInsights({ member, name }: { member: string; name: string }) {
  const router = useRouter();
  const pathname = usePathname();
  const search = useSearchParams();
  const days = parseSummaryDays(search.get("days"));

  const { data, isPending, isPlaceholderData, error, refetch } = useSummary(member, days);

  const setDays = (d: SummaryDays) => {
    const params = new URLSearchParams(search.toString());
    params.set("days", String(d));
    router.replace(`${pathname}?${params.toString()}`, { scroll: false });
  };

  if (isPending) return <Loading label="Loading insights" />;
  if (error || !data) {
    return <ErrorBox message={error instanceof ApiError ? error.message : "Couldn't load insights."} onRetry={() => void refetch()} />;
  }

  // While the other period loads, the old charts stay up but dimmed.
  const busy = isPlaceholderData;
  return (
    <div className="space-y-6">
      <SummarySection summary={data} name={name} days={days} onDaysChange={setDays} busy={busy} />
      <FeelingsSection summary={data} busy={busy} />
      <ChangesSection summary={data} member={member} busy={busy} />
      <TablesSection summary={data} member={member} name={name} busy={busy} />
    </div>
  );
}
