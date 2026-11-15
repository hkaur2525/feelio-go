"use client";

import { Suspense } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { ArrowLeft, Loader2, RefreshCw } from "lucide-react";
import { toast } from "sonner";

import { SummaryView } from "@/components/calls/summary-view";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { useCall, useRetrySummary, type CallDetail } from "@/lib/calls";
import { formatDateTime, formatDuration } from "@/lib/format";
import { useDocumentTitle } from "@/lib/use-document-title";

function SummarySection({ call }: { call: CallDetail }) {
  const retry = useRetrySummary(call.id);

  if (call.status === "in_progress") {
    return <p className="text-sm text-muted-foreground">This call is still in progress. The summary appears when it ends.</p>;
  }
  if (call.status === "abandoned" || call.summary_status === "skipped") {
    return <p className="text-sm text-muted-foreground">There wasn&apos;t any conversation to summarise.</p>;
  }
  if (call.summary_status === "pending") {
    return (
      <p className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
        <Loader2 className="size-4 animate-spin" aria-hidden /> Writing the summary…
      </p>
    );
  }
  if (call.summary_status === "failed" || !call.summary) {
    return (
      <div className="space-y-3">
        <p className="text-sm text-muted-foreground">We couldn&apos;t create a summary for this call.</p>
        <Button
          variant="outline"
          disabled={retry.isPending}
          onClick={() =>
            retry.mutate(undefined, {
              onSuccess: () => toast.success("Summary created."),
              onError: (e) => toast.error(e instanceof ApiError ? e.message : "Couldn't create the summary. Try again."),
            })
          }
        >
          {retry.isPending ? <Loader2 className="animate-spin" aria-hidden /> : <RefreshCw aria-hidden />}
          Try again
        </Button>
      </div>
    );
  }
  return <SummaryView summary={call.summary} memberName={call.member_name} />;
}

function Detail() {
  useDocumentTitle("Call details");
  const id = useSearchParams().get("id");
  const { data: call, isPending, error } = useCall(id);

  const back = (
    <Button asChild variant="ghost" size="sm" className="-ml-2 mb-2">
      <Link href="/dashboard/calls/">
        <ArrowLeft aria-hidden /> All calls
      </Link>
    </Button>
  );

  if (!id || error) {
    return (
      <>
        {back}
        <div role="alert" className="rounded-xl border border-destructive/40 bg-destructive/5 p-6 text-center text-sm">
          {error instanceof ApiError && error.status !== 404 ? error.message : "We couldn't find that call."}
        </div>
      </>
    );
  }
  if (isPending || !call) {
    return (
      <>
        {back}
        <div className="space-y-3" role="status" aria-label="Loading call">
          <Skeleton className="h-10 w-2/3" />
          <Skeleton className="h-40" />
          <Skeleton className="h-60" />
        </div>
      </>
    );
  }

  return (
    <>
      {back}
      <PageHeader
        title={`Call with ${call.member_name}`}
        description={`${formatDateTime(call.started_at)} · ${formatDuration(call.duration_seconds)}`}
      />
      <div className="grid gap-6">
        <Card>
          <CardHeader>
            <CardTitle>Summary</CardTitle>
          </CardHeader>
          <CardContent>
            <SummarySection call={call} />
          </CardContent>
        </Card>
      </div>
    </>
  );
}

export default function CallDetailPage() {
  return (
    <Suspense>
      <Detail />
    </Suspense>
  );
}
