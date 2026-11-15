"use client";

import { Bar, BarChart, CartesianGrid, Pie, PieChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";

import { ChartCard, LegendItem } from "@/components/insights-charts/chart-card";
import { EmptyNote } from "@/components/insights-charts/states";
import { EMOTION_GROUPS, type Summary } from "@/lib/insights";
import { donutSlices, emotionWeekRows, GROUP_COLORS, GROUP_LABELS, percent } from "@/lib/insights-chart-data";
import { conversations } from "@/lib/insights-text";

const DONUT_HEIGHT = 220;
const BAR_HEIGHT = 260;

/** Section 2: how feelings divide into four groups, and how that changed week by week. */
export function FeelingsSection({ summary, busy }: { summary: Summary; busy: boolean }) {
  const days = summary.window_days;
  const mix = summary.emotion_mix.current;
  const prior = summary.emotion_mix.prior;
  const slices = donutSlices(mix);
  const priorTotal = prior.reduce((n, g) => n + g.sessions, 0);
  const priorShare = new Map(prior.map((g) => [g.group, g.share]));
  const weekRows = emotionWeekRows(summary.emotion_weekly, summary.from, summary.to);
  const hasWeekly = weekRows.some((r) => EMOTION_GROUPS.some((g) => r[g] > 0));

  const ringSummary = slices.map((s) => `${s.label} ${s.percent} percent`).join(", ");

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <ChartCard
        title="Kinds of feelings"
        description={`How feelings divided up over the last ${days} days.`}
        busy={busy}
        info={
          <>
            <p>
              Each feeling that came up is placed in one of four groups: positive, low or sad, frustrated or angry, and worried or anxious. A slice is the
              share of conversations in which that group came up, out of all the group-conversations counted.
            </p>
            <p>
              A conversation can include more than one group, so the slices add up to more than the number of conversations. Two feelings from the
              same group in one conversation count once.
            </p>
            <p>This shows what was talked about, not how a child is doing overall. Some feelings are our interpretation of what was said.</p>
          </>
        }
        table={{
          caption: `Feeling groups over the last ${days} days`,
          columns: ["Group", "Conversations", "Share", "Feelings in the group"],
          rows: mix.map((g) => [
            GROUP_LABELS[g.group],
            g.sessions,
            `${percent(g.share)}%`,
            g.emotions.length ? g.emotions.map((e) => `${e.name} (${e.sessions})`).join(", ") : "-",
          ]),
        }}
      >
        {slices.length === 0 ? (
          <EmptyNote>No feelings came up in this period yet.</EmptyNote>
        ) : (
          <div className="flex flex-col items-center gap-4 sm:flex-row">
            <div role="img" aria-label={`Ring chart of feeling groups: ${ringSummary}.`} className="h-[220px] w-full max-w-[240px] shrink-0">
              <ResponsiveContainer width="100%" height={DONUT_HEIGHT} initialDimension={{ width: 240, height: DONUT_HEIGHT }}>
                <PieChart>
                  <Pie
                    data={slices.map((s) => ({ name: s.label, value: s.sessions, fill: s.color }))}
                    dataKey="value"
                    nameKey="name"
                    innerRadius={55}
                    outerRadius={95}
                    paddingAngle={2}
                    isAnimationActive={false}
                  />
                  <Tooltip />
                </PieChart>
              </ResponsiveContainer>
            </div>
            <ul className="w-full space-y-2">
              {mix.map((g) => {
                const before = priorShare.get(g.group) ?? 0;
                const change = priorTotal > 0 ? ` · was ${percent(before)}% before` : "";
                return (
                  <LegendItem
                    key={g.group}
                    color={GROUP_COLORS[g.group]}
                    label={GROUP_LABELS[g.group]}
                    detail={`${percent(g.share)}% · ${conversations(g.sessions)}${change}`}
                  />
                );
              })}
            </ul>
          </div>
        )}
      </ChartCard>

      <ChartCard
        title="Feelings week by week"
        description="Conversations each week in which a kind of feeling came up."
        busy={busy}
        info={
          <>
            <p>Each bar is one week. The coloured parts show in how many conversations that week a group of feelings came up.</p>
            <p>
              A conversation can include several groups, so a bar can be taller than the number of conversations that week. Weeks without
              conversations show as empty.
            </p>
          </>
        }
        table={{
          caption: "Conversations per week by group of feelings",
          columns: ["Week of", ...EMOTION_GROUPS.map((g) => GROUP_LABELS[g])],
          rows: weekRows.map((r) => [r.label, ...EMOTION_GROUPS.map((g) => r[g])]),
        }}
      >
        {!hasWeekly ? (
          <EmptyNote>No feelings came up in this period yet.</EmptyNote>
        ) : (
          <>
            <div role="img" aria-label="Stacked bar chart of conversations per week by group of feelings. The table below has the numbers." className="w-full">
              <ResponsiveContainer width="100%" height={BAR_HEIGHT} initialDimension={{ width: 480, height: BAR_HEIGHT }}>
                <BarChart data={weekRows} margin={{ top: 8, right: 8, bottom: 0, left: -16 }}>
                  <CartesianGrid strokeDasharray="3 3" vertical={false} />
                  <XAxis dataKey="label" tick={{ fontSize: 11 }} interval="preserveStartEnd" />
                  <YAxis allowDecimals={false} tick={{ fontSize: 11 }} />
                  <Tooltip />
                  {EMOTION_GROUPS.map((g) => (
                    <Bar key={g} dataKey={g} name={GROUP_LABELS[g]} stackId="feelings" fill={GROUP_COLORS[g]} isAnimationActive={false} />
                  ))}
                </BarChart>
              </ResponsiveContainer>
            </div>
            <ul className="flex flex-wrap gap-x-4 gap-y-1">
              {EMOTION_GROUPS.map((g) => (
                <LegendItem key={g} color={GROUP_COLORS[g]} label={GROUP_LABELS[g]} detail="" />
              ))}
            </ul>
          </>
        )}
      </ChartCard>
    </div>
  );
}
