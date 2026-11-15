import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { expectNoA11yViolations } from "@/test/a11y";
import type { Overview } from "@/lib/insights";

const hooks = vi.hoisted(() => ({
  useFeatures: vi.fn(),
  useOverview: vi.fn(),
  useTrend: vi.fn(),
  usePeople: vi.fn(),
  useCoping: vi.fn(),
  useThemes: vi.fn(),
  useFamilyList: vi.fn(),
  forget: vi.fn(),
  clear: vi.fn(),
}));
let memberParam: string | null = null;
// Other URL parameters (view, days) for the view-switch tests.
let otherParams: Record<string, string> = {};

vi.mock("next/navigation", () => ({
  useSearchParams: () => ({ get: (k: string) => (k === "member" ? memberParam : (otherParams[k] ?? null)) }),
}));
vi.mock("@/components/insights-charts/charts-insights", () => ({
  ChartsInsights: ({ member, name }: { member: string; name: string }) => <p>charts view for {name} ({member})</p>,
}));
vi.mock("@/lib/queries", () => ({ useFamilyList: () => hooks.useFamilyList() }));
vi.mock("@/lib/insights", async (orig) => ({
  ...(await orig<typeof import("@/lib/insights")>()),
  useFeatures: () => hooks.useFeatures(),
  useOverview: (...a: unknown[]) => hooks.useOverview(...a),
  useTrend: () => hooks.useTrend(),
  usePeople: () => hooks.usePeople(),
  useCoping: () => hooks.useCoping(),
  useThemes: () => hooks.useThemes(),
  useExplain: () => ({ data: undefined, isPending: true }),
  useForgetNode: () => ({ mutate: hooks.forget, isPending: false }),
  useClearMemory: () => ({ mutate: hooks.clear, isPending: false }),
}));

import InsightsPage from "@/app/dashboard/insights/page";

const item = (over: Record<string, unknown> = {}) => ({
  id: "n1", label: "PERSON", key: "sam", name: "Sam", sessions: 3, mentions: 5,
  first_seen: "2026-03-01T10:00:00Z", last_seen: "2026-03-20T10:00:00Z", weight: 2, new: false, ...over,
});
const link = (over: Record<string, unknown> = {}) => ({
  id: "e1", source_id: "s", target_id: "t", source: "Alex", source_label: "SELF", target: "Sam", target_label: "PERSON",
  relation: "SUPPORTED_BY", sessions: 3, mentions: 3, first_seen: "2026-03-01T10:00:00Z", last_seen: "2026-03-20T10:00:00Z",
  weight: 2, inference: "stated", ...over,
});
const overview = (over: Partial<Overview> = {}): Overview => ({
  member_id: "m1", sessions: 4, analyzed_sessions: 3, pending_sessions: 1, last_session_at: "2026-03-20T10:00:00Z", node_counts: {},
  emotions: [item({ id: "emo", label: "EMOTION", key: "left_out", name: "left out" })], people: [], themes: [], coping: [],
  needs: [item({ id: "need", label: "NEED", key: "friendship", name: "friendship" })],
  surges: [{ ...link({ id: "sg", relation: "WORRIES_ABOUT", target: "school pressure" }), recent_sessions: 3, weekly_baseline: 0, factor: 4 }],
  ...over,
} as Overview);

const members = [
  { id: "m1", name: "Alex", social_needs: { belonging: 5, autonomy: 1 } },
  { id: "m2", name: "Bea", social_needs: {} },
];

function ready() {
  hooks.useFeatures.mockReturnValue({ data: { memory: true }, isPending: false });
  hooks.useFamilyList.mockReturnValue({ data: { items: members }, isPending: false });
  hooks.useOverview.mockReturnValue({ data: overview(), isPending: false });
  hooks.useTrend.mockReturnValue({ data: { label: "EMOTION", bucket: "week", series: [{ node_id: "emo", key: "left_out", name: "left out", points: [{ start: "2026-03-02T00:00:00Z", sessions: 2, mentions: 2 }] }] } });
  hooks.usePeople.mockReturnValue({ data: { people: [{ ...item(), links: [link()] }] }, isPending: false });
  hooks.useCoping.mockReturnValue({ data: { strategies: [item({ id: "c1", label: "COPING_STRATEGY", name: "deep breathing" })], helps: [] }, isPending: false });
  hooks.useThemes.mockReturnValue({ data: { recurring: [item({ id: "t1", label: "THEME", name: "school pressure" })], new: [] }, isPending: false });
}

beforeEach(() => {
  Object.values(hooks).forEach((f) => f.mockReset());
  memberParam = null;
  otherParams = {};
  ready();
});

describe("InsightsPage", () => {
  it("explains when memory is switched off", () => {
    hooks.useFeatures.mockReturnValue({ data: { memory: false }, isPending: false });
    render(<InsightsPage />);
    expect(screen.getByText("Memory isn't turned on")).toBeInTheDocument();
    expect(hooks.useOverview).not.toHaveBeenCalled();
  });

  it("points to My Family when there are no members", () => {
    hooks.useFamilyList.mockReturnValue({ data: { items: [] }, isPending: false });
    render(<InsightsPage />);
    expect(screen.getByRole("link", { name: "Go to My Family" })).toBeInTheDocument();
  });

  it("shows an error with retry when loading fails", () => {
    hooks.useFeatures.mockReturnValue({ data: undefined, isPending: false, error: new Error("x"), refetch: vi.fn() });
    render(<InsightsPage />);
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("selects the first member by default and lets you switch with links", () => {
    render(<InsightsPage />);
    expect(hooks.useOverview).toHaveBeenCalledWith("m1");
    const nav = screen.getByRole("navigation", { name: "Family members" });
    expect(within(nav).getByRole("link", { name: "Alex" })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: "Bea" }).getAttribute("href")).toMatch(/^\/dashboard\/insights\/?\?member=m2$/);
  });

  it("uses the member from the URL, ignoring an unknown id", () => {
    memberParam = "m2";
    render(<InsightsPage />);
    expect(hooks.useOverview).toHaveBeenCalledWith("m2");
    hooks.useOverview.mockClear();
    memberParam = "someone-else";
    render(<InsightsPage />);
    expect(hooks.useOverview).toHaveBeenCalledWith("m1");
  });

  it("says nothing yet while calls are still being looked at", () => {
    hooks.useOverview.mockReturnValue({ data: overview({ analyzed_sessions: 0, pending_sessions: 2 }), isPending: false });
    render(<InsightsPage />);
    expect(screen.getByText("Nothing to show yet")).toBeInTheDocument();
    expect(screen.getByText(/2 conversations are being looked at/)).toBeInTheDocument();
  });

  it("shows observations in plain words, with the not-a-diagnosis notice", () => {
    render(<InsightsPage />);
    expect(screen.getByText(/not a diagnosis or an assessment/)).toBeInTheDocument();
    expect(screen.getByText("Alex is supported by Sam")).toBeInTheDocument();
    expect(screen.getAllByText("Said directly").length).toBeGreaterThan(0);
    expect(screen.getByText(/Came up in 3 conversations recently/)).toBeInTheDocument();
    expect(screen.getAllByText("left out").length).toBeGreaterThan(0);
  });

  it("compares what the parent reported with what came up", () => {
    render(<InsightsPage />);
    const section = screen.getByRole("heading", { name: "What you told us and what came up" }).closest("div")!.parentElement!;
    expect(within(section).getByText("belonging")).toBeInTheDocument();
    expect(within(section).queryByText("autonomy")).not.toBeInTheDocument(); // rated 1: not important
    expect(within(section).getByText("friendship")).toBeInTheDocument();
  });

  it("marks an interpretation as such", () => {
    hooks.usePeople.mockReturnValue({ data: { people: [{ ...item(), links: [link({ inference: "inferred" })] }] }, isPending: false });
    render(<InsightsPage />);
    expect(screen.getAllByText("Our interpretation").length).toBeGreaterThan(0);
  });

  it("asks before forgetting and forgets the chosen item", async () => {
    const user = userEvent.setup();
    render(<InsightsPage />);
    await user.click(screen.getAllByRole("button", { name: "Forget Sam" })[0]);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/won't pick it up again/)).toBeInTheDocument();
    expect(hooks.forget).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Forget" }));
    expect(hooks.forget).toHaveBeenCalledWith("n1", expect.anything());
  });

  it("asks before clearing all memory", async () => {
    const user = userEvent.setup();
    render(<InsightsPage />);
    await user.click(screen.getByRole("button", { name: /Clear everything Feelio remembers about Alex/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/calls, transcripts and summaries are kept/i)).toBeInTheDocument();
    expect(hooks.clear).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Clear memory" }));
    expect(hooks.clear).toHaveBeenCalled();
  });

  it("has no structural accessibility violations", async () => {
    const { container } = render(<InsightsPage />);
    await expectNoA11yViolations(container);
  });
});

describe("InsightsPage view switch", () => {
  it("shows the classic view by default", () => {
    render(<InsightsPage />);
    expect(hooks.useOverview).toHaveBeenCalledWith("m1");
    expect(screen.queryByText(/charts view for/)).not.toBeInTheDocument();
  });

  it("shows the chart view with ?view=charts, for the selected member", () => {
    otherParams = { view: "charts" };
    memberParam = "m2";
    render(<InsightsPage />);
    expect(screen.getByText("charts view for Bea (m2)")).toBeInTheDocument();
    expect(hooks.useOverview).not.toHaveBeenCalled();
  });

  it("shows the classic view with ?view=classic and ignores unknown values", () => {
    otherParams = { view: "classic" };
    const { unmount } = render(<InsightsPage />);
    expect(hooks.useOverview).toHaveBeenCalledWith("m1");
    unmount();
    hooks.useOverview.mockClear();
    otherParams = { view: "wat" };
    render(<InsightsPage />);
    expect(hooks.useOverview).toHaveBeenCalledWith("m1");
    expect(screen.queryByText(/charts view for/)).not.toBeInTheDocument();
  });

  it("keeps the view and period when switching family member", () => {
    otherParams = { view: "charts", days: "30" };
    memberParam = "m1";
    render(<InsightsPage />);
    const nav = screen.getByRole("navigation", { name: "Family members" });
    const href = within(nav).getByRole("link", { name: "Bea" }).getAttribute("href") ?? "";
    // (Next's Link adds the trailing slash from next.config at build time, not in tests.)
    expect(href).toMatch(/^\/dashboard\/insights\/?\?/);
    const params = new URLSearchParams(href.split("?")[1]);
    expect(params.get("member")).toBe("m2");
    expect(params.get("view")).toBe("charts");
    expect(params.get("days")).toBe("30");
  });
});
