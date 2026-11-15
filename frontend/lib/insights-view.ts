/**
 * Which Insights page to show: the original list view ("classic") or the
 * chart-based view ("charts"). Both live on /dashboard/insights/.
 *
 * To switch for everyone, change DEFAULT_INSIGHTS_VIEW below (or set
 * NEXT_PUBLIC_INSIGHTS_VIEW when running `next build`). To look at either view
 * without a rebuild, add ?view=classic or ?view=charts to the URL.
 * See docs/INSIGHTS_QUERIES.md, "Switching between Insights views".
 */
export type InsightsView = "classic" | "charts";

/** What people get when neither the URL nor the build says otherwise. */
export const DEFAULT_INSIGHTS_VIEW: InsightsView = "classic";

// Read in one place with a literal name: Next.js inlines NEXT_PUBLIC_* values at
// build time only when the variable is spelled out like this.
const BUILD_VIEW = process.env.NEXT_PUBLIC_INSIGHTS_VIEW;

/** Returns the view for a known value, or null for anything else. */
export function parseInsightsView(value: string | null | undefined): InsightsView | null {
  return value === "classic" || value === "charts" ? value : null;
}

/** ?view= wins over the build setting, which wins over the code default. Unknown values are skipped. */
export function resolveInsightsView(
  searchParam: string | null | undefined,
  buildValue: string | null | undefined = BUILD_VIEW,
): InsightsView {
  return parseInsightsView(searchParam) ?? parseInsightsView(buildValue) ?? DEFAULT_INSIGHTS_VIEW;
}
