"use client";

import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";

import { ChartCard, LegendItem } from "@/components/insights-charts/chart-card";
import { ExplainDialog } from "@/components/insights/explain-dialog";
import { EmptyNote } from "@/components/insights-charts/states";
import { callWeekRows, surgeRows, themeRows, THEME_STATUS_COLORS, THEME_STATUS_TEXT } from "@/lib/insights-chart-data";
import { describeLink, describeSurge } from "@/lib/insights-text";
import { truncate } from "@/lib/format";
import type { Summary, ThemeStatus } from "@/lib/insights";

const RECENT_COLOR = "#4c78c9";
const USUAL_COLOR = "#a9b1bf";
const STATUSES: ThemeStatus[] = ["new", "recurring", "earlier"];

/** Height that gives each horizontal bar group room to breathe. */
const rowsHeight = (rows: number, per: number) => Math.max(120, rows * per + 48);

/** Section 3: what is up lately, which topics keep coming, and how often the child talked. */
export function ChangesSection({ summary, member, busy }: { summary: Summary; member: string; busy: boolean }) {
  const days = summary.window_days;
  const surges = surgeRows(summary.surges, (s) => describeLink(s));
  const themes = themeRows(summary.themes);
  const themeData = themes.map((t) => ({ name: t.name, new: 0, recurring: 0, earlier: 0, [t.status]: t.sessions }));
  const weeks = callWeekRows(summary.conversations_weekly, summary.from, summary.to);

  return (
    <div className="space-y-6">
      <ChartCard
        title="Came up more lately"
        description="Things mentioned more often this past week than usual."
        busy={busy}
        info={
          <>
            <p>
              Each pair of bars is one thing that came up. The blue bar is the number of conversations in the past 7 days. The grey bar is its usual
              rate: how many conversations per week it came up in during the 30 days before that.
            </p>
            <p>
              It is listed when it came up in at least 2 conversations this past week, and more than twice as often as usual. Something new that has
              no history counts as well.
            </p>
            <p>This always looks at the past 7 days, whichever time period you chose. More often does not mean something is wrong. It can be a good thing too.</p>
          </>
        }
        table={{
          caption: "Things that came up more often in the past week",
          columns: ["What", "This week", "Usual per week", "Times usual"],
          rows: surges.map((s) => [s.name, s.recent, s.usual, s.factor]),
        }}
      >
        {surges.length === 0 ? (
          <EmptyNote>Nothing stood out this past week.</EmptyNote>
        ) : (
          <>
            <div role="img" aria-label="Paired bar chart: conversations this past week compared with the usual weekly rate. The list below has the details." className="w-full">
              <ResponsiveContainer width="100%" height={rowsHeight(surges.length, 56)} initialDimension={{ width: 480, height: rowsHeight(surges.length, 56) }}>
                <BarChart data={surges} layout="vertical" margin={{ top: 4, right: 12, bottom: 0, left: 0 }}>
                  <CartesianGrid strokeDasharray="3 3" horizontal={false} />
                  <XAxis type="number" allowDecimals={false} tick={{ fontSize: 11 }} />
                  <YAxis type="category" dataKey="name" width={150} tick={{ fontSize: 11 }} tickFormatter={(v: string) => truncate(v, 26)} />
                  <Tooltip />
                  <Bar dataKey="recent" name="This week" fill={RECENT_COLOR} isAnimationActive={false} />
                  <Bar dataKey="usual" name="Usual per week" fill={USUAL_COLOR} isAnimationActive={false} />
                </BarChart>
              </ResponsiveContainer>
            </div>
            <ul className="flex flex-wrap gap-x-4 gap-y-1">
              <LegendItem color={RECENT_COLOR} label="This week" detail="" />
              <LegendItem color={USUAL_COLOR} label="Usual per week" detail="" />
            </ul>
            <ul className="space-y-2">
              {summary.surges.map((s, i) => (
                <li key={s.id} className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0">
                    <p className="text-sm font-medium">{describeLink(s)}</p>
                    <p className="text-xs text-muted-foreground">
                      {describeSurge(s.recent_sessions, s.weekly_baseline)} {surges[i].factor > 0 && `About ${surges[i].factor} times as often as usual.`}
                    </p>
                  </div>
                  <ExplainDialog member={member} link={s} />
                </li>
              ))}
            </ul>
          </>
        )}
      </ChartCard>

      <div className="grid gap-6 lg:grid-cols-2">
        <ChartCard
          title="Topics"
          description={`Themes, situations and triggers over the last ${days} days.`}
          busy={busy}
          info={
            <>
              <p>Each bar is a topic, and its length is the number of conversations in the last {days} days where it came up.</p>
              <p>
                &ldquo;New&rdquo; means it came up for the first time in this period. &ldquo;Keeps coming back&rdquo; means it was around before and came up
                in two or more conversations in this period. &ldquo;Earlier&rdquo; means it was around before and came up once.
              </p>
            </>
          }
          table={{
            caption: `Topics over the last ${days} days`,
            columns: ["Topic", "Conversations", "Status"],
            rows: themes.map((t) => [t.name, t.sessions, THEME_STATUS_TEXT[t.status]]),
          }}
        >
          {themes.length === 0 ? (
            <EmptyNote>No topics came up in this period yet.</EmptyNote>
          ) : (
            <>
              <div role="img" aria-label="Bar chart of topics by number of conversations, coloured by new, keeps coming back or earlier. The table below has the numbers." className="w-full">
                <ResponsiveContainer width="100%" height={rowsHeight(themes.length, 32)} initialDimension={{ width: 480, height: rowsHeight(themes.length, 32) }}>
                  <BarChart data={themeData} layout="vertical" margin={{ top: 4, right: 12, bottom: 0, left: 0 }}>
                    <CartesianGrid strokeDasharray="3 3" horizontal={false} />
                    <XAxis type="number" allowDecimals={false} tick={{ fontSize: 11 }} />
                    <YAxis type="category" dataKey="name" width={130} tick={{ fontSize: 11 }} tickFormatter={(v: string) => truncate(v, 22)} />
                    <Tooltip />
                    {STATUSES.map((s) => (
                      <Bar key={s} dataKey={s} name={THEME_STATUS_TEXT[s]} stackId="themes" fill={THEME_STATUS_COLORS[s]} isAnimationActive={false} />
                    ))}
                  </BarChart>
                </ResponsiveContainer>
              </div>
              <ul className="flex flex-wrap gap-x-4 gap-y-1">
                {STATUSES.map((s) => (
                  <LegendItem key={s} color={THEME_STATUS_COLORS[s]} label={THEME_STATUS_TEXT[s]} detail="" />
                ))}
              </ul>
            </>
          )}
        </ChartCard>

        <ChartCard
          title="Conversations per week"
          description="How often there was a conversation."
          busy={busy}
          info={
            <>
              <p>Each bar is a week and shows how many conversations took place. Weeks with none show as empty.</p>
              <p>It helps to read the other charts: with only a few conversations, a pattern can come from just one or two of them.</p>
            </>
          }
          table={{
            caption: "Conversations per week",
            columns: ["Week of", "Conversations"],
            rows: weeks.map((w) => [w.label, w.count]),
          }}
        >
          {weeks.every((w) => w.count === 0) ? (
            <EmptyNote>There were no conversations in this period.</EmptyNote>
          ) : (
            <div role="img" aria-label="Bar chart of conversations per week. The table below has the numbers." className="w-full">
              <ResponsiveContainer width="100%" height={240} initialDimension={{ width: 480, height: 240 }}>
                <BarChart data={weeks} margin={{ top: 8, right: 8, bottom: 0, left: -16 }}>
                  <CartesianGrid strokeDasharray="3 3" vertical={false} />
                  <XAxis dataKey="label" tick={{ fontSize: 11 }} interval="preserveStartEnd" />
                  <YAxis allowDecimals={false} tick={{ fontSize: 11 }} />
                  <Tooltip />
                  <Bar dataKey="count" name="Conversations" fill={RECENT_COLOR} isAnimationActive={false} />
                </BarChart>
              </ResponsiveContainer>
            </div>
          )}
        </ChartCard>
      </div>
    </div>
  );
}
