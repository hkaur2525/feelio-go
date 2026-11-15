import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { expectNoA11yViolations } from "@/test/a11y";
import type { Summary } from "@/lib/insights";

const replaceMock = vi.fn();
let searchString = "";
vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: replaceMock, push: vi.fn() }),
  usePathname: () => "/dashboard/insights/",
  useSearchParams: () => new URLSearchParams(searchString),
}));

const useSummaryMock = vi.fn();
vi.mock("@/lib/insights", async (orig) => ({ ...(await orig<typeof import("@/lib/insights")>()), useSummary: (...a: unknown[]) => useSummaryMock(...a) }));

import { ChartCard } from "@/components/insights-charts/chart-card";
import { ChartsInsights } from "@/components/insights-charts/charts-insights";
import { DaysSelector } from "@/components/insights-charts/days-selector";

const group = (g: "positive" | "low" | "frustrated" | "worried", sessions: number, share: number, emotions: { key: string; name: string; sessions: number }[] = []) => ({
  group: g,
  label: { positive: "Positive", low: "Low or sad", frustrated: "Frustrated or angry", worried: "Worried or anxious" }[g],
  sessions,
  mentions: sessions,
  share,
  emotions,
});

const link = (id: string, relation: string, source: string, target: string, over = {}) => ({
  id, source_id: "s", target_id: "t", source, source_label: "X", target, target_label: "Y", relation, sessions: 3, mentions: 3,
  first_seen: "2026-02-01T00:00:00Z", last_seen: "2026-03-20T00:00:00Z", weight: 1, inference: "stated" as const, ...over,
});

const summary: Summary = {
  member_id: "m1",
  window_days: 90,
  from: "2025-12-20T00:00:00Z",
  to: "2026-03-20T00:00:00Z",
  headline: {
    conversations: 12, prior_conversations: 8, analyzed: 12, top_group: "worried", top_group_label: "Worried or anxious",
    top_group_sessions: 6, top_group_share: 0.5, new_themes: 3, surge_count: 1,
  },
  emotion_mix: {
    current: [group("positive", 2, 0.1667), group("low", 4, 0.3333), group("frustrated", 0, 0), group("worried", 6, 0.5, [{ key: "worried", name: "worried", sessions: 6 }])],
    prior: [group("positive", 1, 0.25), group("low", 1, 0.25), group("frustrated", 0, 0), group("worried", 2, 0.5)],
  },
  emotion_weekly: [
    { week_start: "2026-03-02T00:00:00Z", groups: { positive: 1, low: 2, frustrated: 0, worried: 3 } },
    { week_start: "2026-03-16T00:00:00Z", groups: { positive: 0, low: 1, frustrated: 0, worried: 2 } },
  ],
  conversations_weekly: [{ week_start: "2026-03-02T00:00:00Z", count: 2 }, { week_start: "2026-03-16T00:00:00Z", count: 1 }],
  surges: [{ ...link("e1", "FEELS_ABOUT", "worried", "school"), recent_sessions: 3, weekly_baseline: 0.5, factor: 6 }],
  themes: [
    { id: "t1", label: "THEME", key: "school", name: "school pressure", sessions: 5, first_seen: "2026-01-02T00:00:00Z", last_seen: "2026-03-18T00:00:00Z", weight: 2, status: "recurring" },
    { id: "t2", label: "THEME", key: "move", name: "moving house", sessions: 1, first_seen: "2026-03-10T00:00:00Z", last_seen: "2026-03-10T00:00:00Z", weight: 1, status: "new" },
  ],
  helps: [{ ...link("h1", "HELPS_WITH", "drawing or art", "worried"), window_sessions: 2 }],
  triggers: [{ ...link("g1", "TRIGGERED_BY", "worried", "tests"), window_sessions: 3 }],
  people_feelings: [{ id: "p1", name: "Sam", groups: { positive: 1, low: 2, frustrated: 0, worried: 0 }, total: 3, last_seen: "2026-03-18T00:00:00Z" }],
};

const ready = (data: Summary, over = {}) => ({ data, isPending: false, isPlaceholderData: false, error: null, refetch: vi.fn(), ...over });

beforeEach(() => {
  replaceMock.mockReset();
  useSummaryMock.mockReset();
  searchString = "";
});

describe("ChartCard", () => {
  it("opens the explanation and closes it with Escape", async () => {
    const user = userEvent.setup();
    render(
      <ChartCard title="Kinds of feelings" info={<p>Counted per conversation.</p>}>
        <p>chart goes here</p>
      </ChartCard>,
    );
    await user.click(screen.getByRole("button", { name: "About this chart: Kinds of feelings" }));
    expect(screen.getByRole("dialog")).toHaveTextContent("Counted per conversation.");
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("offers the same numbers as a table", () => {
    render(
      <ChartCard title="Weekly" info="x" table={{ caption: "Weekly numbers", columns: ["Week", "Count"], rows: [["Mar 2", 4]] }}>
        <p>chart</p>
      </ChartCard>,
    );
    const table = screen.getByRole("table", { name: "Weekly numbers", hidden: true });
    expect(within(table).getByRole("rowheader", { name: "Mar 2", hidden: true })).toBeInTheDocument();
    expect(within(table).getByRole("columnheader", { name: "Count", hidden: true })).toBeInTheDocument();
  });
});

describe("DaysSelector", () => {
  it("reports the chosen period and reflects the current one", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<DaysSelector value={90} onChange={onChange} />);
    expect(screen.getByRole("radio", { name: "Last 90 days" })).toBeChecked();
    await user.click(screen.getByRole("radio", { name: "Last 30 days" }));
    expect(onChange).toHaveBeenCalledWith(30);
  });
});

describe("ChartsInsights", () => {
  it("shows the four sections with text for every number", async () => {
    useSummaryMock.mockReturnValue(ready(summary));
    const { container } = render(<ChartsInsights member="m1" name="Alex" />);

    expect(screen.getByText(/In the last 90 days there were 12 conversations \(8 in the 90 days before\)/)).toBeInTheDocument();
    expect(screen.getByText(/Worried or anxious feelings came up most often, in 6 of 12 conversations/)).toBeInTheDocument();
    for (const t of ["Summary", "Kinds of feelings", "Feelings week by week", "Came up more lately", "Topics", "Conversations per week", "What helps", "How each person comes up"]) {
      expect(screen.getByRole("heading", { name: t })).toBeInTheDocument();
    }
    // Ring legend gives percentages and counts, plus the earlier share.
    expect(screen.getByText(/50% · 6 conversations · was 50% before/)).toBeInTheDocument();
    // Surge details and the per-person mix are readable without the charts.
    expect(screen.getAllByText("Feeling worried about school").length).toBeGreaterThan(0);
    expect(screen.getByText("Positive 1, Low or sad 2")).toBeInTheDocument();
    // Nothing in the summary names a most-mentioned person.
    expect(screen.queryByText(/most mentioned/i)).not.toBeInTheDocument();

    await expectNoA11yViolations(container);
  });

  it("changes the period through the URL and keeps other parameters", async () => {
    searchString = "member=m1&view=charts";
    useSummaryMock.mockReturnValue(ready(summary));
    const user = userEvent.setup();
    render(<ChartsInsights member="m1" name="Alex" />);
    await user.click(screen.getByRole("radio", { name: "Last 30 days" }));
    expect(replaceMock).toHaveBeenCalledTimes(1);
    const url = replaceMock.mock.calls[0][0] as string;
    expect(url).toMatch(/^\/dashboard\/insights\/\?/);
    const params = new URLSearchParams(url.split("?")[1]);
    expect(params.get("days")).toBe("30");
    expect(params.get("member")).toBe("m1");
    expect(params.get("view")).toBe("charts");
  });

  it("requests the period from the URL, defaulting to 90 days", () => {
    useSummaryMock.mockReturnValue(ready(summary));
    render(<ChartsInsights member="m1" name="Alex" />);
    expect(useSummaryMock).toHaveBeenLastCalledWith("m1", 90);
    searchString = "days=30";
    render(<ChartsInsights member="m1" name="Alex" />);
    expect(useSummaryMock).toHaveBeenLastCalledWith("m1", 30);
    searchString = "days=7";
    render(<ChartsInsights member="m1" name="Alex" />);
    expect(useSummaryMock).toHaveBeenLastCalledWith("m1", 90);
  });

  it("dims the charts while the other period loads", () => {
    useSummaryMock.mockReturnValue(ready(summary, { isPlaceholderData: true }));
    const { container } = render(<ChartsInsights member="m1" name="Alex" />);
    expect(container.querySelectorAll('[aria-busy="true"]').length).toBeGreaterThan(0);
  });

  it("shows friendly empty states when a period has nothing", () => {
    const empty: Summary = {
      ...summary,
      headline: { ...summary.headline, conversations: 0, analyzed: 0, top_group: "", top_group_label: "", top_group_sessions: 0, top_group_share: 0, new_themes: 0, surge_count: 0 },
      emotion_mix: { current: summary.emotion_mix.current.map((g) => ({ ...g, sessions: 0, share: 0, emotions: [] })), prior: [] },
      emotion_weekly: [], conversations_weekly: [], surges: [], themes: [], helps: [], triggers: [], people_feelings: [],
    };
    useSummaryMock.mockReturnValue(ready(empty));
    render(<ChartsInsights member="m1" name="Alex" />);
    expect(screen.getByText("There were no conversations in the last 90 days.")).toBeInTheDocument();
    expect(screen.getByText("Nothing stood out this past week.")).toBeInTheDocument();
    expect(screen.getByText("No topics came up in this period yet.")).toBeInTheDocument();
    expect(screen.getByText("Nothing about what helps has come up in this period.")).toBeInTheDocument();
    expect(screen.getByText("No feelings about particular people came up in this period.")).toBeInTheDocument();
  });

  it("shows loading and error states", async () => {
    useSummaryMock.mockReturnValue({ data: undefined, isPending: true, isPlaceholderData: false, error: null, refetch: vi.fn() });
    const { unmount } = render(<ChartsInsights member="m1" name="Alex" />);
    expect(screen.getByRole("status", { name: "Loading insights" })).toBeInTheDocument();
    unmount();

    const refetch = vi.fn();
    useSummaryMock.mockReturnValue({ data: undefined, isPending: false, isPlaceholderData: false, error: new Error("boom"), refetch });
    render(<ChartsInsights member="m1" name="Alex" />);
    expect(screen.getByRole("alert")).toHaveTextContent("Couldn't load insights.");
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    expect(refetch).toHaveBeenCalled();
  });
});
