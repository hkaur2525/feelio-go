"use client";

import { useEffect } from "react";
import { usePathname, useRouter } from "next/navigation";
import { Loader2 } from "lucide-react";

import { BottomNav, SideNav } from "@/components/dashboard-nav";
import { Logo } from "@/components/logo";
import { ThemeToggle } from "@/components/theme-toggle";
import { UserMenu } from "@/components/user-menu";
import { useAuth } from "@/lib/auth";

export default function DashboardLayout({ children }: { children: React.ReactNode }) {
  const { status } = useAuth();
  const router = useRouter();
  const pathname = usePathname();
  // The call screen is full-bleed (no chrome).
  const fullBleed = pathname.startsWith("/dashboard/talk");

  // Client-side route guard (static export has no middleware).
  useEffect(() => {
    if (status === "anon") {
      const here = window.location.pathname + window.location.search;
      router.replace(`/signin/?next=${encodeURIComponent(here)}`);
    }
  }, [status, router]);

  if (status !== "authed") {
    return (
      <div className="flex min-h-dvh items-center justify-center" role="status" aria-live="polite">
        <Loader2 className="size-6 animate-spin text-muted-foreground" aria-hidden />
        <span className="sr-only">Loading your account</span>
      </div>
    );
  }

  if (fullBleed) return <>{children}</>;

  return (
    <div className="flex min-h-dvh flex-col">
      <header className="sticky top-0 z-30 border-b bg-background/85 pt-safe backdrop-blur">
        <div className="flex h-16 items-center justify-between gap-2 px-4">
          <Logo href="/dashboard/" />
          <div className="flex items-center gap-1">
            <ThemeToggle />
            <UserMenu />
          </div>
        </div>
      </header>
      <div className="flex flex-1">
        <SideNav />
        <main id="main" className="min-w-0 flex-1 p-4 pb-24 sm:p-6 md:pb-6">
          <div className="mx-auto w-full max-w-5xl">{children}</div>
        </main>
      </div>
      <BottomNav />
    </div>
  );
}
