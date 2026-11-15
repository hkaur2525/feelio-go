"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { Brain, History, Users } from "lucide-react";

import { useFeatures } from "@/lib/insights";
import { cn } from "@/lib/utils";

export const NAV_ITEMS = [
  { href: "/dashboard/family/", label: "My Family", icon: Users },
  { href: "/dashboard/calls/", label: "Call History", icon: History },
] as const;

const INSIGHTS_ITEM = { href: "/dashboard/insights/", label: "Insights", icon: Brain } as const;

/** The memory page appears only when this server has the feature on. */
function useNavItems() {
  const { data } = useFeatures();
  return data?.memory ? ([...NAV_ITEMS, INSIGHTS_ITEM] as const) : NAV_ITEMS;
}

function useIsActive() {
  const pathname = usePathname();
  return (href: string) => pathname === href || pathname.startsWith(href);
}

/** Desktop/tablet sidebar. */
export function SideNav() {
  const isActive = useIsActive();
  const items = useNavItems();
  return (
    <nav aria-label="Main" className="hidden w-60 shrink-0 border-r p-4 md:block">
      <ul className="space-y-1">
        {items.map(({ href, label, icon: Icon }) => {
          const active = isActive(href);
          return (
            <li key={href}>
              <Link
                href={href}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "flex min-h-11 items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors",
                  active ? "bg-secondary text-secondary-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground",
                )}
              >
                <Icon className="size-5" aria-hidden />
                {label}
              </Link>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

/** Mobile bottom tab bar (thumb-reachable). */
export function BottomNav() {
  const isActive = useIsActive();
  const items = useNavItems();
  return (
    <nav aria-label="Main" className="fixed inset-x-0 bottom-0 z-40 border-t bg-background/95 pb-safe backdrop-blur md:hidden">
      <ul className="grid" style={{ gridTemplateColumns: `repeat(${items.length}, minmax(0, 1fr))` }}>
        {items.map(({ href, label, icon: Icon }) => {
          const active = isActive(href);
          return (
            <li key={href}>
              <Link
                href={href}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "flex min-h-14 flex-col items-center justify-center gap-0.5 text-xs font-medium",
                  active ? "text-primary" : "text-muted-foreground",
                )}
              >
                <Icon className="size-5" aria-hidden />
                {label}
              </Link>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}
