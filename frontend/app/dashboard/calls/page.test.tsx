import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { CallItem } from "@/lib/calls";

const pushMock = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ push: pushMock }) }));
const useCallsMock = vi.fn();
vi.mock("@/lib/calls", async (orig) => ({ ...(await orig<typeof import("@/lib/calls")>()), useCalls: (...a: unknown[]) => useCallsMock(...a) }));

import CallsPage from "@/app/dashboard/calls/page";

const summary = { summary: "Talked about soccer and lunch.", mood_observed: "happy", topics: [], concerns: [], risk_level: "none" as const, risk_flags: [], suggested_followups: [] };
const call = (over: Partial<CallItem>): CallItem => ({
  id: "c1", member_id: "m1", member_name: "Mia", status: "completed", started_at: "2026-10-31T22:00:00Z",
  ended_at: "2026-10-31T22:05:00Z", duration_seconds: 300, summary_status: "ready", summary, ...over,
});

beforeEach(() => useCallsMock.mockReset());

describe("CallsPage", () => {
  it("shows an empty state that points to My Family", () => {
    useCallsMock.mockReturnValue({ data: { items: [], total: 0, limit: 20, offset: 0 }, isPending: false });
    render(<CallsPage />);
    expect(screen.getByText("No calls yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to My Family" })).toBeInTheDocument();
  });

  it("lists calls with links to the detail page and per-state previews", () => {
    useCallsMock.mockReturnValue({
      data: {
        total: 4, limit: 20, offset: 0,
        items: [
          call({ id: "a" }),
          call({ id: "b", member_name: "Leo", summary_status: "pending", summary: null }),
          call({ id: "c", member_name: "Zed", status: "in_progress", summary_status: "pending", summary: null, duration_seconds: null }),
          call({ id: "d", member_name: "Amy", summary_status: "failed", summary: null }),
        ],
      },
      isPending: false,
    });
    render(<CallsPage />);
    // Both the mobile card list and desktop table render in the DOM (CSS hides one).
    expect(screen.getAllByText("Talked about soccer and lunch.").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Summary on its way…").length).toBeGreaterThan(0);
    expect(screen.getAllByText("In progress…").length).toBeGreaterThan(0);
    expect(screen.getAllByText(/Summary unavailable/).length).toBeGreaterThan(0);
    const hrefs = screen.getAllByRole("link").map((a) => a.getAttribute("href"));
    expect(hrefs.some((h) => /^\/dashboard\/calls\/detail\/?\?id=a$/.test(h ?? ""))).toBe(true);
  });

  it("shows an error with retry", () => {
    const refetch = vi.fn();
    useCallsMock.mockReturnValue({ data: undefined, isPending: false, error: new Error("boom"), refetch });
    render(<CallsPage />);
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});
