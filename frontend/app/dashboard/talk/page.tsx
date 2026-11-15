"use client";

import { Suspense } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Loader2 } from "lucide-react";

import { CallScreen } from "@/components/call/call-screen";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import { useFeatures } from "@/lib/insights";
import { useFamilyMember } from "@/lib/queries";
import { useDocumentTitle } from "@/lib/use-document-title";

function Talk() {
  useDocumentTitle("Talk with Feelio");
  const memberId = useSearchParams().get("memberId");
  const { data, isPending, error } = useFamilyMember(memberId);
  // The server decides which voice engine calls use.
  const features = useFeatures();

  if (!memberId || error) {
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
        <p role="alert">
          {error instanceof ApiError && error.status !== 404
            ? error.message
            : "We couldn't find that family member."}
        </p>
        <Button asChild>
          <Link href="/dashboard/family/">Back to My Family</Link>
        </Button>
      </div>
    );
  }
  if (features.error) {
    return (
      <div className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
        <p role="alert">We couldn&apos;t get ready for the call. Please try again.</p>
        <Button onClick={() => void features.refetch()}>Try again</Button>
      </div>
    );
  }
  if (isPending || !data || !features.data) {
    return (
      <div className="flex min-h-dvh items-center justify-center" role="status">
        <Loader2 className="size-6 animate-spin text-muted-foreground" aria-hidden />
        <span className="sr-only">Loading</span>
      </div>
    );
  }
  return <CallScreen member={data} provider={features.data.live_provider} />;
}

export default function TalkPage() {
  return (
    <Suspense>
      <Talk />
    </Suspense>
  );
}
