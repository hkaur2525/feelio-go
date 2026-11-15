import { Eye, HelpCircle, MessageCircle } from "lucide-react";

import { formatDate } from "@/lib/format";
import type { Item, TrendSeries } from "@/lib/insights";
import { conversations, describeSeries, inferenceText } from "@/lib/insights-text";
import { cn } from "@/lib/utils";

const ICONS = { stated: MessageCircle, observed: Eye, inferred: HelpCircle } as const;
const TONES = {
  stated: "bg-secondary text-secondary-foreground",
  observed: "bg-secondary text-secondary-foreground",
  inferred: "border border-dashed bg-background text-muted-foreground",
} as const;

/** How directly something was said. An icon and words carry the meaning, not just colour. */
export function InferenceBadge({ level, className }: { level: string; className?: string }) {
  const key = (level in ICONS ? level : "inferred") as keyof typeof ICONS;
  const Icon = ICONS[key];
  const { label, hint } = inferenceText(key);
  return (
    <span title={hint} className={cn("inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium", TONES[key], className)}>
      <Icon className="size-3" aria-hidden /> {label}
    </span>
  );
}

/**
 * A ranked list with a proportional bar behind each row. The numbers are also
 * written out as text, so the bar is decoration.
 */
export function Bars({
  items,
  empty,
  action,
}: {
  items: Item[];
  empty: string;
  /** Rendered at the end of each row, for example a "Forget" button. */
  action?: (item: Item) => React.ReactNode;
}) {
  if (items.length === 0) return <p className="text-sm text-muted-foreground">{empty}</p>;
  const max = Math.max(...items.map((i) => i.weight), 0.0001);
  return (
    <ul className="space-y-2">
      {items.map((i) => (
        <li key={i.id} className="flex items-center gap-2">
          <div className="relative min-w-0 flex-1 overflow-hidden rounded-md bg-muted/50 px-3 py-2">
            <span aria-hidden className="absolute inset-y-0 left-0 bg-primary/15" style={{ width: `${Math.max(6, (i.weight / max) * 100)}%` }} />
            <div className="relative flex flex-wrap items-baseline justify-between gap-x-3">
              <span className="truncate font-medium">
                {i.name}
                {i.new && <span className="ml-2 rounded-full bg-accent px-1.5 py-0.5 text-[11px] font-medium text-accent-foreground">New</span>}
              </span>
              <span className="text-xs text-muted-foreground">
                {conversations(i.sessions)} · last {formatDate(i.last_seen)}
              </span>
            </div>
          </div>
          {action?.(i)}
        </li>
      ))}
    </ul>
  );
}

const W = 120;
const H = 28;

/**
 * A tiny weekly trend. `weeks` is the shared, sorted list of week starts so
 * several lines line up. The text alternative states the same facts.
 */
export function Sparkline({ series, weeks }: { series: TrendSeries; weeks: string[] }) {
  const byWeek = new Map(series.points.map((p) => [new Date(p.start).getTime(), p.sessions]));
  const ys = weeks.map((w) => byWeek.get(new Date(w).getTime()) ?? 0);
  const max = Math.max(...ys, 1);
  const step = ys.length > 1 ? (W - 8) / (ys.length - 1) : 0;
  const pts = ys.map((y, i) => `${4 + i * step},${H - 4 - (y / max) * (H - 8)}`).join(" ");
  return (
    <svg role="img" aria-label={describeSeries(series)} viewBox={`0 0 ${W} ${H}`} className="h-7 w-28 shrink-0 text-primary">
      {ys.length > 1 ? (
        <polyline points={pts} fill="none" stroke="currentColor" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />
      ) : (
        <circle cx={W / 2} cy={H / 2} r="3" fill="currentColor" />
      )}
    </svg>
  );
}

/** All distinct week starts across series, oldest first. */
export function sharedWeeks(series: TrendSeries[]): string[] {
  const set = new Map<number, string>();
  for (const s of series) for (const p of s.points) set.set(new Date(p.start).getTime(), p.start);
  return [...set.entries()].sort((a, b) => a[0] - b[0]).map(([, v]) => v);
}
