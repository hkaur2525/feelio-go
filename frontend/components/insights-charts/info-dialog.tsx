"use client";

import { Info } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";

/**
 * The (i) button next to a chart or table. It opens a short explanation of what
 * is shown, how it is counted and what it cannot tell you.
 */
export function InfoDialog({ title, kind = "chart", children }: { title: string; kind?: "chart" | "table" | "summary"; children: React.ReactNode }) {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="ghost" size="icon" className="size-11 shrink-0 sm:size-10" aria-label={`About this ${kind}: ${title}`}>
          <Info aria-hidden />
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>What this shows and how it is counted.</DialogDescription>
        </DialogHeader>
        <div className="space-y-3 text-sm">{children}</div>
      </DialogContent>
    </Dialog>
  );
}
