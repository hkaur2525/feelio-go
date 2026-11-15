"use client";

import { useState } from "react";
import Link from "next/link";
import { MessageCircleHeart, Pencil, Plus, Trash2, Users } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { gradeOf, relationshipOf, type FamilyMember } from "@/lib/family";
import { useDeleteFamilyMember, useFamilyList } from "@/lib/queries";
import { useDocumentTitle } from "@/lib/use-document-title";

const talkHref = (m: FamilyMember) => `/dashboard/talk/?memberId=${encodeURIComponent(m.id)}`;
const editHref = (m: FamilyMember) => `/dashboard/family/edit/?id=${encodeURIComponent(m.id)}`;

function Actions({ m, onDelete }: { m: FamilyMember; onDelete: (m: FamilyMember) => void }) {
  return (
    <div className="flex items-center gap-1.5">
      <Button asChild size="sm">
        <Link href={talkHref(m)} aria-label={`Talk with ${m.name}`}>
          <MessageCircleHeart aria-hidden /> Talk
        </Link>
      </Button>
      <Button asChild size="icon" variant="ghost" className="size-10">
        <Link href={editHref(m)} aria-label={`Edit ${m.name}`}>
          <Pencil aria-hidden />
        </Link>
      </Button>
      <Button size="icon" variant="ghost" className="size-10" onClick={() => onDelete(m)} aria-label={`Delete ${m.name}`}>
        <Trash2 aria-hidden />
      </Button>
    </div>
  );
}

export default function FamilyPage() {
  useDocumentTitle("My Family");
  const { data, isPending, error, refetch } = useFamilyList();
  const del = useDeleteFamilyMember();
  const [toDelete, setToDelete] = useState<FamilyMember | null>(null);

  const members = data?.items ?? [];
  const atLimit = data ? members.length >= data.limit : false;

  const addButton = atLimit ? (
    <Button disabled>
      <Plus aria-hidden /> Add family member
    </Button>
  ) : (
    <Button asChild>
      <Link href="/dashboard/family/edit/">
        <Plus aria-hidden /> Add family member
      </Link>
    </Button>
  );

  return (
    <>
      <PageHeader title="My Family" description="Tap Talk to start a conversation with the Feelio companion." action={addButton} />

      {isPending && (
        <div className="space-y-3" role="status" aria-label="Loading family members">
          <Skeleton className="h-16" />
          <Skeleton className="h-16" />
          <Skeleton className="h-16" />
        </div>
      )}

      {error && (
        <div role="alert" className="rounded-xl border border-destructive/40 bg-destructive/5 p-6 text-center">
          <p className="text-sm">{error instanceof ApiError ? error.message : "Couldn't load your family."}</p>
          <Button className="mt-3" variant="outline" onClick={() => void refetch()}>
            Try again
          </Button>
        </div>
      )}

      {data && members.length === 0 && (
        <div className="rounded-xl border border-dashed p-10 text-center">
          <Users className="mx-auto mb-3 size-8 text-muted-foreground" aria-hidden />
          <h2 className="font-semibold">No family members yet</h2>
          <p className="mx-auto mt-1 max-w-sm text-sm text-muted-foreground">
            Add a profile so the companion knows who it is talking to.
          </p>
          <Button asChild className="mt-4">
            <Link href="/dashboard/family/edit/">
              <Plus aria-hidden /> Add your first family member
            </Link>
          </Button>
        </div>
      )}

      {members.length > 0 && (
        <>
          {/* Phones: cards */}
          <ul className="space-y-3 md:hidden">
            {members.map((m) => (
              <li key={m.id} className="rounded-xl border bg-card p-4 shadow-sm">
                <div className="min-w-0">
                  <p className="truncate font-semibold">{m.name}</p>
                  <p className="text-sm text-muted-foreground">
                    {m.age} years old
                    {relationshipOf(m) ? ` · ${relationshipOf(m)}` : ""}
                    {gradeOf(m) ? ` · Grade ${gradeOf(m)}` : ""}
                  </p>
                </div>
                <div className="mt-3">
                  <Actions m={m} onDelete={setToDelete} />
                </div>
              </li>
            ))}
          </ul>

          {/* Tablets and up: table */}
          <div className="hidden overflow-hidden rounded-xl border bg-card shadow-sm md:block">
            <table className="w-full text-sm">
              <caption className="sr-only">Family members</caption>
              <thead className="bg-muted/60 text-left text-muted-foreground">
                <tr>
                  <th scope="col" className="px-4 py-3 font-medium">Name</th>
                  <th scope="col" className="px-4 py-3 font-medium">Age</th>
                  <th scope="col" className="px-4 py-3 font-medium">Relationship</th>
                  <th scope="col" className="px-4 py-3 font-medium">Grade</th>
                  <th scope="col" className="px-4 py-3 text-right font-medium">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y">
                {members.map((m) => (
                  <tr key={m.id}>
                    <th scope="row" className="px-4 py-3 text-left font-medium">{m.name}</th>
                    <td className="px-4 py-3">{m.age}</td>
                    <td className="px-4 py-3">{relationshipOf(m) ?? "-"}</td>
                    <td className="px-4 py-3">{gradeOf(m) ?? "-"}</td>
                    <td className="px-4 py-3">
                      <div className="flex justify-end">
                        <Actions m={m} onDelete={setToDelete} />
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(o) => !o && setToDelete(null)}
        title={`Delete ${toDelete?.name ?? "this profile"}?`}
        description="This also permanently deletes their call history, transcripts and summaries. This can't be undone."
        confirmLabel="Delete"
        destructive
        pending={del.isPending}
        onConfirm={() => {
          if (!toDelete) return;
          del.mutate(toDelete.id, {
            onSuccess: () => {
              toast.success(`${toDelete.name} was deleted.`);
              setToDelete(null);
            },
            onError: (err) => toast.error(err instanceof ApiError ? err.message : "Couldn't delete. Try again."),
          });
        }}
      />
    </>
  );
}
