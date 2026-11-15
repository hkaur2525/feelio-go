import type { Inference, Link, TrendSeries } from "@/lib/insights";

/**
 * Plain-language wording for the dashboard. Everything here describes what came
 * up in conversations ("felt", "mentioned"), never a condition or a diagnosis.
 */

/** A sentence for an edge, for example "Alex enjoys drawing dragons". */
export function describeLink(l: Pick<Link, "relation" | "source" | "target">): string {
  const { source: s, target: t } = l;
  switch (l.relation) {
    case "EXPERIENCES":
      return `${s} felt ${t}`;
    case "FEELS_ABOUT":
      return `Feeling ${s} about ${t}`;
    case "TRIGGERED_BY":
      return `Feeling ${s} came up around ${t}`;
    case "CONFLICT_WITH":
      return `${s} has had disagreements with ${t}`;
    case "ENJOYS":
      return `${s} enjoys ${t}`;
    case "DISLIKES":
      return `${s} does not like ${t}`;
    case "COPES_WITH":
      return `${s} copes by ${t}`;
    case "HELPS_WITH":
      return `${s} helped with ${t}`;
    case "WORRIES_ABOUT":
      return `${s} has worried about ${t}`;
    case "SUPPORTED_BY":
      return `${s} is supported by ${t}`;
    case "HAS_NEED":
      return `${s} seems to need ${t}`;
    case "INVOLVES":
      return `${s} involved ${t}`;
    case "HAPPENED_AT":
      return `${s} happened at ${t}`;
    default:
      return `${s} ${l.relation.toLowerCase().replaceAll("_", " ")} ${t}`;
  }
}

/** How directly something was said, in words a parent can use. */
export const INFERENCE_TEXT: Record<Inference, { label: string; hint: string }> = {
  stated: { label: "Said directly", hint: "They said this in their own words." },
  observed: { label: "Seemed clear", hint: "Clear from how they spoke, though not put in those words." },
  inferred: { label: "Our interpretation", hint: "A pattern we noticed. It may be wrong, so treat it as a question, not a fact." },
};

export function inferenceText(level: string): { label: string; hint: string } {
  return INFERENCE_TEXT[level as Inference] ?? INFERENCE_TEXT.inferred;
}

/** "1 conversation" / "4 conversations". */
export function conversations(n: number): string {
  return `${n} ${n === 1 ? "conversation" : "conversations"}`;
}

/** Sentence for a surge, for example "Came up in 3 conversations this week (usually under 1)". */
export function describeSurge(recent: number, weeklyBaseline: number): string {
  const usual = weeklyBaseline < 0.5 ? "it hadn't come up much before" : `usually about ${Math.round(weeklyBaseline)} a week`;
  return `Came up in ${conversations(recent)} recently; ${usual}.`;
}

/** Text alternative for a small trend line. */
export function describeSeries(s: Pick<TrendSeries, "name" | "points">): string {
  const total = s.points.reduce((n, p) => n + p.sessions, 0);
  if (s.points.length === 0) return `${s.name}: no conversations in this period.`;
  const last = s.points[s.points.length - 1];
  return `${s.name}: ${conversations(total)} over ${s.points.length} ${s.points.length === 1 ? "week" : "weeks"} with activity; ${last.sessions} in the latest.`;
}

/** Turns a stored key such as "one_on_one" into "one on one". */
export function humanize(key: string): string {
  return key.replaceAll("_", " ");
}

/**
 * Social needs the parent rated as important (4 or 5 of 5), from the family
 * member's reported answers, for the "reported vs. noticed" comparison.
 */
export function reportedNeeds(socialNeeds: Record<string, unknown> | undefined | null): string[] {
  if (!socialNeeds) return [];
  return Object.entries(socialNeeds)
    .filter(([k, v]) => k !== "schema_version" && typeof v === "number" && v >= 4)
    .sort((a, b) => (b[1] as number) - (a[1] as number))
    .map(([k]) => humanize(k));
}
