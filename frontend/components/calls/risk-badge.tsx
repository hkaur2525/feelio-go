import { AlertTriangle, CheckCircle2, Eye } from "lucide-react";

import type { CallSummary } from "@/lib/call/protocol";
import { cn } from "@/lib/utils";

const STYLES = {
  none: { label: "No concerns", icon: CheckCircle2, cls: "bg-secondary text-secondary-foreground" },
  watch: { label: "Worth a look", icon: Eye, cls: "bg-accent text-accent-foreground" },
  urgent: { label: "Needs attention", icon: AlertTriangle, cls: "bg-destructive text-white" },
} as const;

/** Colour is never the only signal: each level also has an icon and a text label. */
export function RiskBadge({ level, className }: { level: CallSummary["risk_level"]; className?: string }) {
  const s = STYLES[level] ?? STYLES.none;
  const Icon = s.icon;
  return (
    <span className={cn("inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium", s.cls, className)}>
      <Icon className="size-3.5" aria-hidden /> {s.label}
    </span>
  );
}
