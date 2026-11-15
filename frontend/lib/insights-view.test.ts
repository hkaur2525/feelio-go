import { describe, expect, it } from "vitest";

import { DEFAULT_INSIGHTS_VIEW, parseInsightsView, resolveInsightsView } from "@/lib/insights-view";

describe("resolveInsightsView", () => {
  it("prefers the URL over the build setting", () => {
    expect(resolveInsightsView("charts", "classic")).toBe("charts");
    expect(resolveInsightsView("classic", "charts")).toBe("classic");
  });

  it("falls back to the build setting, then to the code default", () => {
    expect(resolveInsightsView(null, "charts")).toBe("charts");
    expect(resolveInsightsView(undefined, undefined)).toBe(DEFAULT_INSIGHTS_VIEW);
    expect(resolveInsightsView(null, null)).toBe(DEFAULT_INSIGHTS_VIEW);
  });

  it("ignores unknown values at each level", () => {
    expect(resolveInsightsView("nope", "charts")).toBe("charts");
    expect(resolveInsightsView("nope", "also-nope")).toBe(DEFAULT_INSIGHTS_VIEW);
    expect(resolveInsightsView("", "")).toBe(DEFAULT_INSIGHTS_VIEW);
  });
});

describe("parseInsightsView", () => {
  it("accepts only the two views", () => {
    expect(parseInsightsView("classic")).toBe("classic");
    expect(parseInsightsView("charts")).toBe("charts");
    expect(parseInsightsView("Charts")).toBeNull();
    expect(parseInsightsView(null)).toBeNull();
  });
});
