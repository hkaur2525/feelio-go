import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { MemberForm } from "@/components/profile/member-form";
import { ApiError } from "@/lib/api";
import { emptyFormValues } from "@/lib/family";
import { questions } from "@/lib/profile-questions";

beforeEach(() => window.sessionStorage.clear());

function setup(onSubmit = vi.fn().mockResolvedValue(undefined)) {
  const user = userEvent.setup();
  render(<MemberForm initial={emptyFormValues()} submitLabel="Add family member" onSubmit={onSubmit} onCancel={() => {}} />);
  return { user, onSubmit };
}

async function fillBasics(user: ReturnType<typeof userEvent.setup>) {
  await user.type(screen.getByLabelText("First name"), "Mia");
  await user.type(screen.getByLabelText("Date of birth"), "2016-04-12");
}

describe("MemberForm", () => {
  it("requires name and date of birth before moving on", async () => {
    const { user } = setup();
    await user.click(screen.getByRole("button", { name: /next/i }));
    expect(await screen.findByText("Enter a first name.")).toBeInTheDocument();
    expect(screen.getByText("Enter a date of birth.")).toBeInTheDocument();
    expect(screen.getByText(`Step 1 of ${questions.sections.length}`)).toBeInTheDocument();
  });

  it("shows the grade question only for students", async () => {
    const { user } = setup();
    expect(screen.queryByLabelText(/which grade/i)).not.toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "Yes" }));
    expect(await screen.findByLabelText(/which grade/i)).toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: "No" }));
    await waitFor(() => expect(screen.queryByLabelText(/which grade/i)).not.toBeInTheDocument());
  });

  it("walks every step and submits a pruned payload", async () => {
    const { user, onSubmit } = setup();
    await fillBasics(user);
    await user.click(screen.getByRole("radio", { name: "Yes" }));
    await user.type(await screen.findByLabelText(/which grade/i), "4th");

    const total = questions.sections.length;
    for (let i = 1; i < total; i++) {
      await user.click(screen.getByRole("button", { name: /next/i }));
      expect(await screen.findByText(`Step ${i + 1} of ${total}`)).toBeInTheDocument();
    }
    // Rate one scale question on the (temperament) step: pick 4 for the first scale.
    await user.click(screen.getByRole("button", { name: "Add family member" }));

    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    const payload = onSubmit.mock.calls[0][0];
    expect(payload.name).toBe("Mia");
    expect(payload.date_of_birth).toBe("2016-04-12");
    expect(payload.profile).toEqual({ is_student: true, grade: "4th" });
    expect(payload.interests).toEqual({});
  });

  it("records a scale answer and lets the user clear it", async () => {
    const { user, onSubmit } = setup();
    await fillBasics(user);
    await user.click(screen.getByRole("button", { name: /next/i })); // interests
    await user.click(screen.getByRole("button", { name: /next/i })); // temperament
    const group = screen.getByRole("radiogroup", { name: /gets angry or irritable/i });
    const four = Array.from(group.querySelectorAll("input")).find((i) => i.value === "4")!;
    await user.click(four);
    expect(four).toBeChecked();
    await user.click(four); // clicking the selected value clears it
    expect(four).not.toBeChecked();
    await user.click(four);

    for (let i = 0; i < questions.sections.length - 3; i++) await user.click(screen.getByRole("button", { name: /next/i }));
    await user.click(screen.getByRole("button", { name: "Add family member" }));
    await waitFor(() => expect(onSubmit).toHaveBeenCalled());
    expect(onSubmit.mock.calls[0][0].psychological_profile).toEqual({ temperament: { anger_frequency: 4 } });
  });

  it("maps server field errors back onto the right step", async () => {
    const onSubmit = vi.fn().mockRejectedValue(
      new ApiError(422, "validation_failed", "bad", { "interests.hobbies": "at most 20 items" }),
    );
    const { user } = setup(onSubmit);
    await fillBasics(user);
    for (let i = 1; i < questions.sections.length; i++) await user.click(screen.getByRole("button", { name: /next/i }));
    await user.click(screen.getByRole("button", { name: "Add family member" }));
    expect(await screen.findByText("Step 2 of " + questions.sections.length)).toBeInTheDocument();
    expect(screen.getByText("at most 20 items")).toBeInTheDocument();
    expect(screen.getByText("Please fix the highlighted answers.")).toBeInTheDocument();
  });

  it("keeps a draft in sessionStorage only when asked", async () => {
    const user = userEvent.setup();
    render(<MemberForm initial={emptyFormValues()} draftKey="draft-test" submitLabel="x" onSubmit={vi.fn()} onCancel={() => {}} />);
    await user.type(screen.getByLabelText("First name"), "Zed");
    await waitFor(() => expect(window.sessionStorage.getItem("draft-test")).toContain("Zed"), { timeout: 2000 });
    expect(window.localStorage.length).toBe(0);
  });
});
