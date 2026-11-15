"use client";

import { useState } from "react";
import { toast } from "sonner";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import { useClearMemory, useForgetNode } from "@/lib/insights";

/** Removes one remembered thing and stops it being learned again. */
export function ForgetButton({ member, nodeId, name }: { member: string; nodeId: string; name: string }) {
  const [open, setOpen] = useState(false);
  const forget = useForgetNode(member);
  return (
    <>
      <Button variant="ghost" size="sm" aria-label={`Forget ${name}`} onClick={() => setOpen(true)}>
        Forget
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title={`Forget “${name}”?`}
        description="Feelio will remove this and anything linked to it from what it remembers, and won't pick it up again from later conversations. Your saved calls and summaries are not changed."
        confirmLabel="Forget"
        destructive
        pending={forget.isPending}
        onConfirm={() =>
          forget.mutate(nodeId, {
            onSuccess: () => {
              setOpen(false);
              toast.success("Forgotten.");
            },
            onError: (e) => toast.error(e instanceof ApiError ? e.message : "Couldn't do that. Please try again."),
          })
        }
      />
    </>
  );
}

/** Erases everything remembered about a family member. */
export function ClearMemoryButton({ member, name }: { member: string; name: string }) {
  const [open, setOpen] = useState(false);
  const clear = useClearMemory(member);
  return (
    <>
      <Button variant="outline" onClick={() => setOpen(true)}>
        Clear everything Feelio remembers about {name}
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title={`Clear ${name}'s memory?`}
        description={`Feelio will forget everything it has noticed from ${name}'s conversations, and it won't use past calls to rebuild it. Your saved calls, transcripts and summaries are kept. Memory starts fresh from the next conversation.`}
        confirmLabel="Clear memory"
        destructive
        pending={clear.isPending}
        onConfirm={() =>
          clear.mutate(undefined, {
            onSuccess: () => {
              setOpen(false);
              toast.success("Memory cleared.");
            },
            onError: (e) => toast.error(e instanceof ApiError ? e.message : "Couldn't do that. Please try again."),
          })
        }
      />
    </>
  );
}
