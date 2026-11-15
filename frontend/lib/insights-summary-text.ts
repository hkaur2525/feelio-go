import type { Summary } from "@/lib/insights";
import { conversations } from "@/lib/insights-text";

/**
 * Sentences for the chart-based Insights summary. They are built from templates
 * (no model involved) and describe what came up in conversations, never a
 * condition or an assessment.
 */

/** How a number compares with the window before it, for example "up from 8 in the 90 days before". */
export function describeChange(current: number, prior: number, days: number): string {
  if (prior === 0) return current === 0 ? "none in the days before either" : `none in the ${days} days before`;
  if (current === prior) return `same as the ${days} days before`;
  return `${current > prior ? "up" : "down"} from ${prior} in the ${days} days before`;
}

function was(n: number): string {
  return n === 1 ? "was" : "were";
}

/** Two to five short sentences summarising the window. */
export function buildNarrative(s: Pick<Summary, "window_days" | "headline">): string[] {
  const { window_days: days, headline: h } = s;
  if (h.conversations === 0) return [`There were no conversations in the last ${days} days.`];

  const out: string[] = [];
  const prior = h.prior_conversations > 0 ? ` (${h.prior_conversations} in the ${days} days before)` : "";
  out.push(`In the last ${days} days there ${was(h.conversations)} ${conversations(h.conversations)}${prior}.`);

  if (h.top_group && h.top_group_sessions > 0) {
    out.push(
      `${h.top_group_label} feelings came up most often, in ${h.top_group_sessions} of ${conversations(h.conversations)}.`,
    );
  } else if (h.analyzed === 0) {
    out.push("They have not been looked at yet, so there are no feelings to show.");
  } else {
    out.push("No particular feelings stood out in these conversations.");
  }

  if (h.new_themes > 0) {
    out.push(`${h.new_themes} new ${h.new_themes === 1 ? "topic" : "topics"} appeared.`);
  }
  if (h.surge_count > 0) {
    out.push(
      `${h.surge_count} ${h.surge_count === 1 ? "thing" : "things"} came up more often in the past week than usual.`,
    );
  }
  return out;
}
