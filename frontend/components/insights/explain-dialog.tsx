"use client";

import { Loader2 } from "lucide-react";
import Link from "next/link";

import { InferenceBadge } from "@/components/insights/charts";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { formatDate } from "@/lib/format";
import { useExplain, type Link as GraphLink } from "@/lib/insights";
import { conversations, describeLink } from "@/lib/insights-text";

function Body({ member, edgeId }: { member: string; edgeId: string }) {
  const { data, isPending, error } = useExplain(member, edgeId);
  if (isPending) {
    return (
      <p className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
        <Loader2 className="size-4 animate-spin" aria-hidden /> Loading…
      </p>
    );
  }
  if (error || !data) return <p role="alert" className="text-sm">We couldn&apos;t load the details. Please try again.</p>;
  if (data.occurrences.length === 0) return <p className="text-sm text-muted-foreground">Nothing is stored for this any more.</p>;
  return (
    <ol className="space-y-4" aria-label="Conversations where this came up">
      {data.occurrences.map((o) => (
        <li key={o.call_id} className="rounded-lg border p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Link href={`/dashboard/calls/detail/?id=${encodeURIComponent(o.call_id)}`} className="text-sm font-medium underline-offset-4 hover:underline">
              Conversation on {formatDate(o.at)}
            </Link>
            <InferenceBadge level={o.inference} />
          </div>
          {o.claims.length > 0 ? (
            <ul className="mt-2 space-y-2">
              {o.claims.map((c) => (
                <li key={c.key} className="text-sm">
                  <p>{c.text}</p>
                  {c.quotes.map((q) => (
                    <blockquote key={q} className="mt-1 border-l-2 pl-3 text-muted-foreground">
                      &ldquo;{q}&rdquo;
                    </blockquote>
                  ))}
                </li>
              ))}
            </ul>
          ) : (
            o.snippet && <p className="mt-2 text-sm text-muted-foreground">&ldquo;{o.snippet}&rdquo;</p>
          )}
        </li>
      ))}
    </ol>
  );
}

/**
 * "Why this?" for one relationship: the conversations it came from, what was
 * understood from them, and the short quotes behind it (while they are kept).
 */
export function ExplainDialog({ member, link }: { member: string; link: GraphLink }) {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="ghost" size="sm" aria-label={`Why: ${describeLink(link)}`}>
          Why?
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{describeLink(link)}</DialogTitle>
          <DialogDescription>
            Came up in {conversations(link.sessions)}. This is a pattern in what was said, not an assessment.
          </DialogDescription>
        </DialogHeader>
        <Body member={member} edgeId={link.id} />
      </DialogContent>
    </Dialog>
  );
}
