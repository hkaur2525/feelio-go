import { render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ThemeProvider } from "next-themes";
import { describe, it, vi } from "vitest";

import { SummaryView } from "@/components/calls/summary-view";
import { PasswordInput } from "@/components/password-input";
import { MemberForm } from "@/components/profile/member-form";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { emptyFormValues } from "@/lib/family";
import { expectNoA11yViolations } from "@/test/a11y";

describe("accessibility smoke tests (structural)", () => {
  it("form fields: label, hint and error wiring", async () => {
    const { container } = render(
      <div>
        <FormField id="email" label="Email" error="Enter a valid email address.">
          {(a) => <Input {...a} type="email" />}
        </FormField>
        <FormField id="pw" label="Password" hint="At least 8 characters.">
          {(a) => <PasswordInput {...a} />}
        </FormField>
      </div>,
    );
    await expectNoA11yViolations(container);
  });

  it("every step of the family member wizard", async () => {
    const user = userEvent.setup();
    const { container } = render(
      <ThemeProvider attribute="class">
        <MemberForm initial={emptyFormValues()} submitLabel="Save" onSubmit={vi.fn()} onCancel={() => {}} />
      </ThemeProvider>,
    );
    await user.type(container.querySelector<HTMLInputElement>("#name")!, "Mia");
    await user.type(container.querySelector<HTMLInputElement>("#date_of_birth")!, "2016-04-12");
    for (let step = 0; step < 6; step++) {
      await expectNoA11yViolations(container);
      const next = Array.from(container.querySelectorAll("button")).find((b) => /next/i.test(b.textContent ?? ""));
      if (!next) break;
      await user.click(next);
    }
  });

  it("call summary with an urgent alert", async () => {
    const { container } = render(
      <SummaryView
        memberName="Mia"
        summary={{
          summary: "Talked about school.", mood_observed: "low", topics: ["school"], concerns: ["Feels left out"],
          risk_level: "urgent", risk_flags: [{ level: "urgent", reason: "Mentioned wanting to die." }], suggested_followups: ["Check in tonight"],
        }}
      />,
    );
    await expectNoA11yViolations(container);
  });
});
