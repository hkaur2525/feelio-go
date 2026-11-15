import { AlertTriangle } from "lucide-react";

import { RiskBadge } from "@/components/calls/risk-badge";
import type { CallSummary } from "@/lib/call/protocol";

function List({ title, items }: { title: string; items: string[] }) {
  if (!items?.length) return null;
  return (
    <section>
      <h3 className="text-sm font-semibold">{title}</h3>
      <ul className="mt-1.5 list-disc space-y-1 pl-5 text-sm text-muted-foreground">
        {items.map((t) => (
          <li key={t}>{t}</li>
        ))}
      </ul>
    </section>
  );
}

export function SummaryView({ summary, memberName }: { summary: CallSummary; memberName: string }) {
  const flagged = summary.risk_level !== "none";
  return (
    <div className="space-y-5">
      {summary.risk_level === "urgent" && (
        <div role="alert" className="flex gap-3 rounded-xl border border-destructive/50 bg-destructive/10 p-4 text-sm">
          <AlertTriangle className="mt-0.5 size-5 shrink-0 text-destructive" aria-hidden />
          <div className="space-y-2">
            <p className="font-semibold">Please check in with {memberName} soon.</p>
            {summary.risk_flags.map((f) => (
              <p key={f.reason}>{f.reason}</p>
            ))}
            <p className="text-muted-foreground">
              If anyone is in immediate danger, contact your local emergency number. In the US you can call or text 988 for crisis support.
            </p>
          </div>
        </div>
      )}
      {summary.risk_level === "watch" && summary.risk_flags.length > 0 && (
        <div className="rounded-xl border bg-accent/50 p-4 text-sm">
          <p className="font-semibold">Worth keeping an eye on</p>
          <ul className="mt-1 list-disc space-y-1 pl-5">
            {summary.risk_flags.map((f) => (
              <li key={f.reason}>{f.reason}</li>
            ))}
          </ul>
        </div>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <RiskBadge level={summary.risk_level} />
        {summary.mood_observed && (
          <span className="rounded-full bg-muted px-2.5 py-1 text-xs text-muted-foreground">Mood: {summary.mood_observed}</span>
        )}
      </div>

      <p className="text-pretty leading-relaxed">{summary.summary}</p>

      <List title="Topics" items={summary.topics} />
      <List title={flagged ? "Things to follow up on" : "Things you might notice"} items={summary.concerns} />
      <List title="Ideas for your next chat" items={summary.suggested_followups} />

      <p className="text-xs text-muted-foreground">
        This summary is written by AI from the conversation. It can be wrong and is not a diagnosis or professional advice.
      </p>
    </div>
  );
}
