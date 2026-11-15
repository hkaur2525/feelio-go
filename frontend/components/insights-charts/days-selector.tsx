"use client";

import { SUMMARY_DAYS, type SummaryDays } from "@/lib/insights";
import { cn } from "@/lib/utils";

/** Last 30 days / last 90 days. Native radio inputs, so arrow keys and screen readers work. */
export function DaysSelector({ value, onChange }: { value: SummaryDays; onChange: (days: SummaryDays) => void }) {
  return (
    <fieldset className="inline-flex flex-wrap items-center gap-2">
      <legend className="sr-only">Time period</legend>
      {SUMMARY_DAYS.map((d) => (
        <span key={d} className="relative">
          <input
            type="radio"
            name="insights-days"
            id={`insights-days-${d}`}
            value={d}
            checked={value === d}
            onChange={() => onChange(d)}
            className="peer sr-only"
          />
          <label
            htmlFor={`insights-days-${d}`}
            className={cn(
              "inline-flex min-h-11 cursor-pointer items-center rounded-full border px-4 text-sm font-medium text-muted-foreground hover:bg-muted",
              "peer-checked:bg-secondary peer-checked:text-secondary-foreground peer-focus-visible:ring-2 peer-focus-visible:ring-ring",
            )}
          >
            Last {d} days
          </label>
        </span>
      ))}
    </fieldset>
  );
}
