"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { ChevronLeft, ChevronRight, History } from "lucide-react";

import { RiskBadge } from "@/components/calls/risk-badge";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { PAGE_SIZE, useCalls, type CallItem } from "@/lib/calls";
import { formatDateTime, formatDuration, truncate } from "@/lib/format";
import { useDocumentTitle } from "@/lib/use-document-title";

const detailHref = (c: CallItem) => `/dashboard/calls/detail/?id=${encodeURIComponent(c.id)}`;

function Preview({ c }: { c: CallItem }) {
  if (c.status === "in_progress") return <span className="text-muted-foreground">In progress…</span>;
  if (c.status === "abandoned") return <span className="text-muted-foreground">No conversation</span>;
  if (c.summary_status === "pending") return <span className="text-muted-foreground">Summary on its way…</span>;
  if (c.summary_status === "failed") return <span className="text-muted-foreground">Summary unavailable. Open to retry.</span>;
  if (c.summary) return <>{truncate(c.summary.summary, 140)}</>;
  return <span className="text-muted-foreground">-</span>;
}

function Risk({ c }: { c: CallItem }) {
  return c.summary_status === "ready" && c.summary ? <RiskBadge level={c.summary.risk_level} /> : null;
}

export default function CallsPage() {
  useDocumentTitle("Call History");
  const router = useRouter();
  const [offset, setOffset] = useState(0);
  const { data, isPending, error, refetch, isPlaceholderData } = useCalls(offset);
  const items = data?.items ?? [];
  const total = data?.total ?? 0;

  return (
    <>
      <PageHeader title="Call History" description="Recent conversations with the Feelio companion." />

      {isPending && (
        <div className="space-y-3" role="status" aria-label="Loading calls">
          <Skeleton className="h-20" />
          <Skeleton className="h-20" />
          <Skeleton className="h-20" />
        </div>
      )}

      {error && (
        <div role="alert" className="rounded-xl border border-destructive/40 bg-destructive/5 p-6 text-center">
          <p className="text-sm">{error instanceof ApiError ? error.message : "Couldn't load your calls."}</p>
          <Button className="mt-3" variant="outline" onClick={() => void refetch()}>
            Try again
          </Button>
        </div>
      )}

      {data && total === 0 && (
        <div className="rounded-xl border border-dashed p-10 text-center">
          <History className="mx-auto mb-3 size-8 text-muted-foreground" aria-hidden />
          <h2 className="font-semibold">No calls yet</h2>
          <p className="mx-auto mt-1 max-w-sm text-sm text-muted-foreground">
            When a family member talks with the companion, the conversation and a short summary will appear here.
          </p>
          <Button asChild className="mt-4">
            <Link href="/dashboard/family/">Go to My Family</Link>
          </Button>
        </div>
      )}

      {items.length > 0 && (
        <div className={isPlaceholderData ? "opacity-60" : undefined}>
          {/* Phones: cards */}
          <ul className="space-y-3 md:hidden">
            {items.map((c) => (
              <li key={c.id}>
                <Link href={detailHref(c)} className="block rounded-xl border bg-card p-4 shadow-sm active:bg-muted">
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <p className="truncate font-semibold">{c.member_name}</p>
                      <p className="text-xs text-muted-foreground">
                        {formatDateTime(c.started_at)} · {formatDuration(c.duration_seconds)}
                      </p>
                    </div>
                    <Risk c={c} />
                  </div>
                  <p className="mt-2 text-sm">
                    <Preview c={c} />
                  </p>
                </Link>
              </li>
            ))}
          </ul>

          {/* Tablets and up: table */}
          <div className="hidden overflow-hidden rounded-xl border bg-card shadow-sm md:block">
            <table className="w-full text-sm">
              <caption className="sr-only">Recent calls</caption>
              <thead className="bg-muted/60 text-left text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-3 font-medium">Who</th>
                  <th scope="col" className="px-4 py-3 font-medium">When</th>
                  <th scope="col" className="px-4 py-3 font-medium">Length</th>
                  <th scope="col" className="px-4 py-3 font-medium">Summary</th>
                  <th scope="col" className="px-4 py-3 font-medium">Status</th>
                  <th scope="col" className="px-4 py-3 font-medium">
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {items.map((c) => (
                  <tr
                    key={c.id}
                    className="cursor-pointer hover:bg-muted/40 focus-within:bg-muted/40"
                    onClick={(e) => {
                      // Let real links handle their own clicks (new tab, modifier keys, etc.).
                      if ((e.target as HTMLElement).closest("a")) return;
                      router.push(detailHref(c));
                    }}
                  >
                    <th scope="row" className="px-4 py-3 text-left font-medium">
                      <Link href={detailHref(c)} className="underline-offset-4 hover:underline">
                        {c.member_name}
                      </Link>
                    </th>
                    <td className="whitespace-nowrap px-4 py-3">{formatDateTime(c.started_at)}</td>
                    <td className="whitespace-nowrap px-4 py-3">{formatDuration(c.duration_seconds)}</td>
                    <td className="max-w-md px-4 py-3">
                      <Preview c={c} />
                    </td>
                    <td className="px-4 py-3">
                      <Risk c={c} />
                    </td>
                    <td className="px-4 py-3 text-right">
                      <Button asChild variant="outline" size="sm">
                        <Link href={detailHref(c)} aria-label={`Show details for call with ${c.member_name}`}>
                          Details <ChevronRight aria-hidden />
                        </Link>
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          {total > PAGE_SIZE && (
            <nav aria-label="Pagination" className="mt-4 flex items-center justify-between">
              <Button variant="outline" size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}>
                <ChevronLeft aria-hidden /> Newer
              </Button>
              <p className="text-sm text-muted-foreground" aria-live="polite">
                {offset + 1}-{Math.min(offset + PAGE_SIZE, total)} of {total}
              </p>
              <Button variant="outline" size="sm" disabled={offset + PAGE_SIZE >= total} onClick={() => setOffset(offset + PAGE_SIZE)}>
                Older <ChevronRight aria-hidden />
              </Button>
            </nav>
          )}
        </div>
      )}
    </>
  );
}
