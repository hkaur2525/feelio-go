"use client";

import { Suspense } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Brain } from "lucide-react";

import { Bars, InferenceBadge, Sparkline, sharedWeeks } from "@/components/insights/charts";
import { ExplainDialog } from "@/components/insights/explain-dialog";
import { ClearMemoryButton, ForgetButton } from "@/components/insights/forget-button";
import { ChartsInsights } from "@/components/insights-charts/charts-insights";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import type { FamilyMember } from "@/lib/family";
import { formatDate } from "@/lib/format";
import {
  useCoping,
  useFeatures,
  useOverview,
  usePeople,
  useThemes,
  useTrend,
  type Item,
  type Overview,
} from "@/lib/insights";
import { conversations, describeLink, describeSurge, reportedNeeds } from "@/lib/insights-text";
import { resolveInsightsView } from "@/lib/insights-view";
import { useFamilyList } from "@/lib/queries";
import { cn } from "@/lib/utils";
import { useDocumentTitle } from "@/lib/use-document-title";

function Loading({ label }: { label: string }) {
  return (
    <div className="space-y-3" role="status" aria-label={label}>
      <Skeleton className="h-24" />
      <Skeleton className="h-48" />
    </div>
  );
}

function ErrorBox({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div role="alert" className="rounded-xl border border-destructive/40 bg-destructive/5 p-6 text-center">
      <p className="text-sm">{message}</p>
      {onRetry && (
        <Button className="mt-3" variant="outline" onClick={onRetry}>
          Try again
        </Button>
      )}
    </div>
  );
}

function Section({ title, description, children }: { title: string; description?: string; children: React.ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {description && <CardDescription>{description}</CardDescription>}
      </CardHeader>
      <CardContent className="space-y-4">{children}</CardContent>
    </Card>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-xl border bg-card p-4">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="mt-1 text-lg font-semibold">{value}</dd>
    </div>
  );
}

function Feelings({ member, name, overview }: { member: string; name: string; overview: Overview }) {
  const trend = useTrend(member, "EMOTION");
  const series = trend.data?.series ?? [];
  const weeks = sharedWeeks(series);
  return (
    <Section title="Feelings that came up" description={`The feelings ${name} talked about most, weighted towards recent conversations.`}>
      <Bars items={overview.emotions} empty="No feelings have come up yet." action={(i) => <ForgetButton member={member} nodeId={i.id} name={i.name} />} />
      {series.length > 0 && (
        <div>
          <h3 className="mb-2 text-sm font-medium">Week by week (last 3 months)</h3>
          <ul className="space-y-1">
            {series.map((s) => (
              <li key={s.node_id} className="flex items-center justify-between gap-3 text-sm">
                <span>{s.name}</span>
                <Sparkline series={s} weeks={weeks} />
              </li>
            ))}
          </ul>
        </div>
      )}
    </Section>
  );
}

function People({ member, name }: { member: string; name: string }) {
  const { data, isPending, error, refetch } = usePeople(member);
  return (
    <Section title="People" description={`People ${name} has talked about, and how.`}>
      {isPending && <Skeleton className="h-24" />}
      {error && <ErrorBox message="Couldn't load this." onRetry={() => void refetch()} />}
      {data && data.people.length === 0 && <p className="text-sm text-muted-foreground">No one has come up yet.</p>}
      {data?.people.map((p) => (
        <div key={p.id} className="rounded-lg border p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="font-medium">{p.name}</h3>
              <p className="text-xs text-muted-foreground">
                {conversations(p.sessions)} · last {formatDate(p.last_seen)}
              </p>
            </div>
            <ForgetButton member={member} nodeId={p.id} name={p.name} />
          </div>
          {p.links.length > 0 && (
            <ul className="mt-2 space-y-1.5">
              {p.links.map((l) => (
                <li key={l.id} className="flex flex-wrap items-center justify-between gap-2 text-sm">
                  <span className="flex flex-wrap items-center gap-2">
                    {describeLink(l)} <InferenceBadge level={l.inference} />
                  </span>
                  <ExplainDialog member={member} link={l} />
                </li>
              ))}
            </ul>
          )}
        </div>
      ))}
    </Section>
  );
}

function Themes({ member, name }: { member: string; name: string }) {
  const { data, isPending, error, refetch } = useThemes(member);
  const forget = (i: Item) => <ForgetButton member={member} nodeId={i.id} name={i.name} />;
  return (
    <Section title="Topics and situations" description={`What keeps coming back, and what is new, in ${name}'s conversations.`}>
      {isPending && <Skeleton className="h-24" />}
      {error && <ErrorBox message="Couldn't load this." onRetry={() => void refetch()} />}
      {data && (
        <>
          <div>
            <h3 className="mb-2 text-sm font-medium">Keeps coming up</h3>
            <Bars items={data.recurring} empty="Nothing has come up more than once yet." action={forget} />
          </div>
          <div>
            <h3 className="mb-2 text-sm font-medium">New recently</h3>
            <Bars items={data.new} empty="Nothing new in the last two weeks." action={forget} />
          </div>
        </>
      )}
    </Section>
  );
}

function Coping({ member, name }: { member: string; name: string }) {
  const { data, isPending, error, refetch } = useCoping(member);
  return (
    <Section title="What helps" description={`Ways ${name} has talked about handling hard moments.`}>
      {isPending && <Skeleton className="h-24" />}
      {error && <ErrorBox message="Couldn't load this." onRetry={() => void refetch()} />}
      {data && (
        <>
          <Bars items={data.strategies} empty="No coping ideas have come up yet." action={(i) => <ForgetButton member={member} nodeId={i.id} name={i.name} />} />
          {data.helps.length > 0 && (
            <ul className="space-y-1.5">
              {data.helps.map((l) => (
                <li key={l.id} className="flex flex-wrap items-center justify-between gap-2 text-sm">
                  <span className="flex flex-wrap items-center gap-2">
                    {describeLink(l)} <InferenceBadge level={l.inference} />
                  </span>
                  <ExplainDialog member={member} link={l} />
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </Section>
  );
}

function Needs({ member, overview }: { member: string; overview: Overview }) {
  const { data } = useFamilyList();
  const m: FamilyMember | undefined = data?.items.find((x) => x.id === member);
  const reported = reportedNeeds(m?.social_needs);
  return (
    <Section
      title="What you told us and what came up"
      description="Compare the social needs you rated as important with what came up in conversations. They can differ, and that is normal."
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <div>
          <h3 className="mb-2 text-sm font-medium">You rated as important</h3>
          {reported.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nothing rated 4 or 5 yet.</p>
          ) : (
            <ul className="list-disc space-y-1 pl-5 text-sm">
              {reported.map((r) => (
                <li key={r}>{r}</li>
              ))}
            </ul>
          )}
        </div>
        <div>
          <h3 className="mb-2 text-sm font-medium">Came up in conversations</h3>
          {overview.needs.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nothing yet.</p>
          ) : (
            <ul className="list-disc space-y-1 pl-5 text-sm">
              {overview.needs.map((n) => (
                <li key={n.id}>
                  {n.name} <span className="text-muted-foreground">({conversations(n.sessions)})</span>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </Section>
  );
}

function MemberInsights({ member, name }: { member: string; name: string }) {
  const { data: o, isPending, error, refetch } = useOverview(member);
  if (isPending) return <Loading label="Loading insights" />;
  if (error || !o) {
    return <ErrorBox message={error instanceof ApiError ? error.message : "Couldn't load insights."} onRetry={() => void refetch()} />;
  }

  if (o.analyzed_sessions === 0) {
    return (
      <div className="rounded-xl border border-dashed p-10 text-center">
        <Brain className="mx-auto mb-3 size-8 text-muted-foreground" aria-hidden />
        <h2 className="font-semibold">Nothing to show yet</h2>
        <p className="mx-auto mt-1 max-w-sm text-sm text-muted-foreground">
          {o.pending_sessions > 0
            ? `${conversations(o.pending_sessions)} ${o.pending_sessions === 1 ? "is" : "are"} being looked at. This page updates by itself.`
            : `After ${name} talks with the companion, what came up in the conversation will start to appear here.`}
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat label="Conversations" value={String(o.sessions)} />
        <Stat label="Looked at so far" value={String(o.analyzed_sessions)} />
        <Stat label="Waiting" value={String(o.pending_sessions)} />
        <Stat label="Most recent" value={formatDate(o.last_session_at)} />
      </dl>

      <p className="rounded-lg bg-muted/60 p-3 text-sm text-muted-foreground">
        This page shows patterns in what {name} said. It is not a diagnosis or an assessment. Items marked &ldquo;Our interpretation&rdquo; are
        guesses and may be wrong. Use &ldquo;Why?&rdquo; to see what they came from, and &ldquo;Forget&rdquo; to remove anything.
      </p>

      {o.surges.length > 0 && (
        <Section title="Came up more lately" description="Things mentioned noticeably more in the last week than before.">
          <ul className="space-y-3">
            {o.surges.map((s) => (
              <li key={s.id} className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                  <p className="font-medium">{describeLink(s)}</p>
                  <p className="text-sm text-muted-foreground">{describeSurge(s.recent_sessions, s.weekly_baseline)}</p>
                </div>
                <ExplainDialog member={member} link={s} />
              </li>
            ))}
          </ul>
        </Section>
      )}

      <div className="grid gap-6 lg:grid-cols-2">
        <Feelings member={member} name={name} overview={o} />
        <People member={member} name={name} />
        <Themes member={member} name={name} />
        <Coping member={member} name={name} />
      </div>

      <Needs member={member} overview={o} />

      <Section title="Memory" description="You are in control of what Feelio remembers.">
        <p className="text-sm text-muted-foreground">
          Feelio uses what {name} has said directly, or what was clearly meant, to start conversations more warmly. It never uses its own guesses
          for that. Short quotes behind each item are erased after a while; the rest stays until you remove it.
        </p>
        <ClearMemoryButton member={member} name={name} />
      </Section>
    </div>
  );
}

/** Link to another family member that keeps the chosen view and time period. */
function memberHref(current: URLSearchParams | { get(name: string): string | null }, memberId: string): string {
  const next = new URLSearchParams({ member: memberId });
  for (const key of ["view", "days"]) {
    const v = current.get(key);
    if (v) next.set(key, v);
  }
  return `/dashboard/insights/?${next.toString()}`;
}

function Insights() {
  useDocumentTitle("Insights");
  const params = useSearchParams();
  const requested = params.get("member");
  // Which of the two Insights pages to show: see lib/insights-view.ts.
  const view = resolveInsightsView(params.get("view"));
  const features = useFeatures();
  const family = useFamilyList();

  const header = <PageHeader title="Insights" description="What has come up in conversations, and how it changes over time." />;

  if (features.isPending || family.isPending) return <>{header}<Loading label="Loading" /></>;
  if (features.error || family.error) {
    return <>{header}<ErrorBox message="Couldn't load this page." onRetry={() => { void features.refetch(); void family.refetch(); }} /></>;
  }
  if (!features.data?.memory) {
    return (
      <>
        {header}
        <div className="rounded-xl border border-dashed p-10 text-center">
          <Brain className="mx-auto mb-3 size-8 text-muted-foreground" aria-hidden />
          <h2 className="font-semibold">Memory isn&apos;t turned on</h2>
          <p className="mx-auto mt-1 max-w-sm text-sm text-muted-foreground">Insights appear here once the memory feature is enabled for this Feelio service.</p>
        </div>
      </>
    );
  }
  const members = family.data?.items ?? [];
  if (members.length === 0) {
    return (
      <>
        {header}
        <div className="rounded-xl border border-dashed p-10 text-center">
          <h2 className="font-semibold">No family members yet</h2>
          <Button asChild className="mt-4">
            <Link href="/dashboard/family/">Go to My Family</Link>
          </Button>
        </div>
      </>
    );
  }

  const current = members.find((m) => m.id === requested) ?? members[0];
  return (
    <>
      {header}
      {members.length > 1 && (
        <nav aria-label="Family members" className="mb-6">
          <ul className="flex flex-wrap gap-2">
            {members.map((m) => {
              const active = m.id === current.id;
              return (
                <li key={m.id}>
                  <Link
                    href={memberHref(params, m.id)}
                    aria-current={active ? "page" : undefined}
                    className={cn(
                      "inline-flex min-h-11 items-center rounded-full border px-4 text-sm font-medium",
                      active ? "bg-secondary text-secondary-foreground" : "text-muted-foreground hover:bg-muted",
                    )}
                  >
                    {m.name}
                  </Link>
                </li>
              );
            })}
          </ul>
        </nav>
      )}
      {view === "charts" ? (
        <ChartsInsights key={current.id} member={current.id} name={current.name} />
      ) : (
        <MemberInsights key={current.id} member={current.id} name={current.name} />
      )}
    </>
  );
}

export default function InsightsPage() {
  return (
    <Suspense>
      <Insights />
    </Suspense>
  );
}
