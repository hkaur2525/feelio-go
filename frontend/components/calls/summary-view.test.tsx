import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { SummaryView } from "@/components/calls/summary-view";
import type { CallSummary } from "@/lib/call/protocol";

const base: CallSummary = {
  summary: "Mia talked about soccer.",
  mood_observed: "happy",
  topics: ["soccer"],
  concerns: [],
  risk_level: "none",
  risk_flags: [],
  suggested_followups: ["Ask about the game"],
};

describe("SummaryView", () => {
  it("shows a calm summary without alerts", () => {
    render(<SummaryView summary={base} memberName="Mia" />);
    expect(screen.getByText("Mia talked about soccer.")).toBeInTheDocument();
    expect(screen.getByText("No concerns")).toBeInTheDocument();
    expect(screen.getByText("Ask about the game")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByText(/not a diagnosis or professional advice/)).toBeInTheDocument();
  });

  it("raises an alert with the reason and crisis guidance when urgent", () => {
    render(
      <SummaryView
        summary={{ ...base, risk_level: "urgent", risk_flags: [{ level: "urgent", reason: "Mentioned wanting to hurt themselves." }] }}
        memberName="Mia"
      />,
    );
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("Please check in with Mia soon.");
    expect(alert).toHaveTextContent("Mentioned wanting to hurt themselves.");
    expect(alert).toHaveTextContent("988");
    expect(screen.getByText("Needs attention")).toBeInTheDocument(); // text label, not just colour
  });

  it("lists watch-level flags without an alarm", () => {
    render(<SummaryView summary={{ ...base, risk_level: "watch", risk_flags: [{ level: "watch", reason: "Feeling left out at school." }] }} memberName="Mia" />);
    expect(screen.getByText("Feeling left out at school.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
