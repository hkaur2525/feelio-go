"use client";

import Link from "next/link";

import { Logo } from "@/components/logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { Button } from "@/components/ui/button";
import { UserMenu } from "@/components/user-menu";
import { useAuth } from "@/lib/auth";

/**
 * Public header. Signed-out: Sign In / Sign Up / Get Started at the top right.
 * (Sign Up and Get Started lead to the same screen; on narrow screens Sign Up is
 * folded into Get Started to save space.) Signed-in: Dashboard + account menu.
 */
export function SiteHeader() {
  const { status } = useAuth();

  return (
    <header className="sticky top-0 z-40 border-b bg-background/85 pt-safe backdrop-blur">
      <div className="mx-auto flex h-16 max-w-6xl items-center justify-between gap-2 px-4">
        <Logo />
        <nav aria-label="Account" className="flex items-center gap-1 sm:gap-2">
          <ThemeToggle />
          {status === "authed" ? (
            <>
              <Button asChild size="sm">
                <Link href="/dashboard/">Dashboard</Link>
              </Button>
              <UserMenu />
            </>
          ) : (
            <>
              <Button asChild variant="ghost" size="sm">
                <Link href="/signin/">Sign In</Link>
              </Button>
              <Button asChild variant="outline" size="sm" className="hidden sm:inline-flex">
                <Link href="/signup/">Sign Up</Link>
              </Button>
              <Button asChild size="sm">
                <Link href="/signup/">Get Started</Link>
              </Button>
            </>
          )}
        </nav>
      </div>
    </header>
  );
}
