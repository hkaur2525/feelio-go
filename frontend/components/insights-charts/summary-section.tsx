"use client";

import { ChartCard } from "@/components/insights-charts/chart-card";
import { DaysSelector } from "@/components/insights-charts/days-selector";
import { buildNarrative, describeChange } from "@/lib/insights-summary-text";
import { conversations } from "@/lib/insights-text";
import type { Summary, SummaryDays } from "@/lib/insights";

function Tile({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="rounded-xl border bg-card p-4">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="mt-1 text-lg font-semibold">{value}</dd>
      {note && <dd className="mt-0.5 text-xs text-muted-foreground">{note}</dd>}
    </div>
  );
}

/** Section 1: the window selector, headline numbers and a few plain sentences. */
export function SummarySection({
  summary,
  name,
  days,
  onDaysChange,
  busy,
}: {
  summary: Summary;
  name: string;
  days: SummaryDays;
  onDaysChange: (d: SummaryDays) => void;
  busy: boolean;
}) {
  const h = summary.headline;
  const narrative = buildNarrative(summary);
  return (
    <ChartCard
      title="Summary"
      description={`What came up in ${name}'s conversations.`}
      infoKind="summary"
      busy={busy}
      info={
        <>
          <p>
            The numbers cover the last {summary.window_days} days and are compared with the {summary.window_days} days before that. The sentences are
            written from those numbers, so they never say more than the numbers do.
          </p>
          <p>
            &ldquo;Most common feelings&rdquo; is the group of feelings that came up in the most conversations. A conversation can include several
            groups, so the groups add up to more than the number of conversations.
          </p>
          <p>&ldquo;Came up more lately&rdquo; counts things mentioned in at least two conversations in the past 7 days, and more than twice as often as in the weeks before.</p>
        </>
      }
    >
      <DaysSelector value={days} onChange={onDaysChange} />
      <dl className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Tile label="Conversations" value={String(h.conversations)} note={describeChange(h.conversations, h.prior_conversations, summary.window_days)} />
        <Tile
          label="Most common feelings"
          value={h.top_group ? h.top_group_label : "None yet"}
          note={h.top_group ? `In ${h.top_group_sessions} of ${conversations(h.conversations)}` : undefined}
        />
        <Tile label="New topics" value={String(h.new_themes)} note="First time they came up" />
        <Tile label="Came up more lately" value={String(h.surge_count)} note="Past week compared with usual" />
      </dl>
      <div className="space-y-1.5" aria-live="polite">
        {narrative.map((line) => (
          <p key={line} className="text-sm">
            {line}
          </p>
        ))}
      </div>
      <p className="rounded-lg bg-muted/60 p-3 text-xs text-muted-foreground">
        This page shows patterns in what {name} said. It is not a diagnosis or an assessment, and some items are our interpretation, so they may be
        wrong.
      </p>
    </ChartCard>
  );
}
