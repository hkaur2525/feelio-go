import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ThemeProvider } from "next-themes";
import { describe, expect, it, beforeEach } from "vitest";

import { SiteHeader } from "@/components/site-header";
import { AuthProvider } from "@/lib/auth";

function renderHeader() {
  return render(
    <ThemeProvider attribute="class" defaultTheme="light" enableSystem={false}>
      <AuthProvider>
        <SiteHeader />
      </AuthProvider>
    </ThemeProvider>,
  );
}

describe("SiteHeader (signed out)", () => {
  beforeEach(() => {
    window.localStorage.clear();
    document.documentElement.className = "";
  });

  it("shows Sign In, Sign Up and Get Started; the last two go to the same screen", async () => {
    renderHeader();
    const signIn = await screen.findByRole("link", { name: "Sign In" });
    const signUp = screen.getByRole("link", { name: "Sign Up" });
    const getStarted = screen.getByRole("link", { name: "Get Started" });
    expect(signIn.getAttribute("href")).toMatch(/^\/signin\/?$/);
    expect(signUp.getAttribute("href")).toMatch(/^\/signup\/?$/);
    expect(getStarted.getAttribute("href")).toBe(signUp.getAttribute("href"));
  });

  it("switches to dark mode from the theme menu", async () => {
    const user = userEvent.setup();
    renderHeader();
    await user.click(await screen.findByRole("button", { name: /change color theme/i }));
    await user.click(await screen.findByRole("menuitem", { name: /dark/i }));
    expect(document.documentElement.classList.contains("dark")).toBe(true);
  });
});
