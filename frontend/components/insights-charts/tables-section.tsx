"use client";

import { ChartCard } from "@/components/insights-charts/chart-card";
import { EmptyNote } from "@/components/insights-charts/states";
import { ExplainDialog } from "@/components/insights/explain-dialog";
import { formatDate } from "@/lib/format";
import { EMOTION_GROUPS, type PersonFeelings, type Summary, type WindowLink } from "@/lib/insights";
import { GROUP_COLORS, GROUP_LABELS } from "@/lib/insights-chart-data";
import { describeLink } from "@/lib/insights-text";

/** A table of edges: the sentence, how many conversations, when last, and "Why?". */
function LinkTable({ links, member, caption, firstColumn }: { links: WindowLink[]; member: string; caption: string; firstColumn: string }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-sm">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr className="border-b text-xs text-muted-foreground">
            <th scope="col" className="py-1.5 pr-4 font-medium">
              {firstColumn}
            </th>
            <th scope="col" className="py-1.5 pr-4 font-medium">
              Conversations
            </th>
            <th scope="col" className="py-1.5 pr-4 font-medium">
              Last time
            </th>
            <th scope="col" className="py-1.5 font-medium">
              <span className="sr-only">Details</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {links.map((l) => (
            <tr key={l.id} className="border-b last:border-0">
              <th scope="row" className="py-2 pr-4 font-normal">
                {describeLink(l)}
              </th>
              <td className="py-2 pr-4">{l.window_sessions}</td>
              <td className="py-2 pr-4 whitespace-nowrap">{formatDate(l.last_seen)}</td>
              <td className="py-2 text-right">
                <ExplainDialog member={member} link={l} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** A thin stacked bar of a person's feeling groups. The numbers are written next to it. */
function MixBar({ p }: { p: PersonFeelings }) {
  const total = Math.max(p.total, 1);
  return (
    <div aria-hidden className="flex h-2.5 w-32 overflow-hidden rounded-full bg-muted">
      {EMOTION_GROUPS.map((g) =>
        p.groups[g] > 0 ? <span key={g} style={{ width: `${(p.groups[g] / total) * 100}%`, backgroundColor: GROUP_COLORS[g] }} /> : null,
      )}
    </div>
  );
}

function mixText(p: PersonFeelings): string {
  const parts = EMOTION_GROUPS.filter((g) => p.groups[g] > 0).map((g) => `${GROUP_LABELS[g]} ${p.groups[g]}`);
  return parts.length ? parts.join(", ") : "-";
}

/** Section 4: tables for what helps, what feelings come up around, and how each person comes up. */
export function TablesSection({ summary, member, name, busy }: { summary: Summary; member: string; name: string; busy: boolean }) {
  const days = summary.window_days;
  return (
    <div className="space-y-6">
      <div className="grid gap-6 lg:grid-cols-2">
        <ChartCard
          title="What helps"
          description={`Ways ${name} has talked about handling hard moments, over the last ${days} days.`}
          infoKind="table"
          busy={busy}
          info={
            <>
              <p>Each row is something that was said to help with a feeling or a situation. The number is the conversations in this period where it came up.</p>
              <p>Use &ldquo;Why?&rdquo; to see which conversations it came from.</p>
            </>
          }
        >
          {summary.helps.length === 0 ? (
            <EmptyNote>Nothing about what helps has come up in this period.</EmptyNote>
          ) : (
            <LinkTable links={summary.helps} member={member} caption={`What helps, last ${days} days`} firstColumn="What helped" />
          )}
        </ChartCard>

        <ChartCard
          title="What feelings came up around"
          description={`Things that went along with a feeling, over the last ${days} days.`}
          infoKind="table"
          busy={busy}
          info={
            <>
              <p>Each row is a feeling that came up around a situation, a person, a place or an activity. The number is the conversations in this period.</p>
              <p>&ldquo;Came up around&rdquo; does not mean it caused the feeling. It is what was said together.</p>
            </>
          }
        >
          {summary.triggers.length === 0 ? (
            <EmptyNote>Nothing like this has come up in this period.</EmptyNote>
          ) : (
            <LinkTable links={summary.triggers} member={member} caption={`What feelings came up around, last ${days} days`} firstColumn="What came up" />
          )}
        </ChartCard>
      </div>

      <ChartCard
        title="How each person comes up"
        description={`The kinds of feelings ${name} has talked about in connection with each person, over the last ${days} days.`}
        infoKind="table"
        busy={busy}
        info={
          <>
            <p>
              Each row is a person. The bar and the numbers show in how many conversations each kind of feeling was talked about in connection with them.
            </p>
            <p>
              This is about what was said, not about the person. A conversation can include several kinds of feeling about the same person, so the numbers can
              add up to more than the conversations.
            </p>
          </>
        }
      >
        {summary.people_feelings.length === 0 ? (
          <EmptyNote>No feelings about particular people came up in this period.</EmptyNote>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <caption className="sr-only">Feelings talked about in connection with each person, last {days} days</caption>
              <thead>
                <tr className="border-b text-xs text-muted-foreground">
                  <th scope="col" className="py-1.5 pr-4 font-medium">
                    Person
                  </th>
                  <th scope="col" className="py-1.5 pr-4 font-medium">
                    Mix
                  </th>
                  <th scope="col" className="py-1.5 pr-4 font-medium">
                    Kinds of feelings (conversations)
                  </th>
                  <th scope="col" className="py-1.5 font-medium">
                    Last time
                  </th>
                </tr>
              </thead>
              <tbody>
                {summary.people_feelings.map((p) => (
                  <tr key={p.id} className="border-b last:border-0">
                    <th scope="row" className="py-2 pr-4 font-medium">
                      {p.name}
                    </th>
                    <td className="py-2 pr-4">
                      <MixBar p={p} />
                    </td>
                    <td className="py-2 pr-4">
                      {mixText(p)}
                    </td>
                    <td className="py-2 whitespace-nowrap">{formatDate(p.last_seen)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </ChartCard>
    </div>
  );
}
