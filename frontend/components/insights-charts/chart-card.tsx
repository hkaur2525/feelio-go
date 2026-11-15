"use client";

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { InfoDialog } from "@/components/insights-charts/info-dialog";
import { cn } from "@/lib/utils";

/** The same numbers a chart draws, as a table. */
export interface ChartTableData {
  caption: string;
  columns: string[];
  rows: (string | number)[][];
}

/** Text alternative to a chart: a real table, opened on request. */
export function ChartTable({ data }: { data: ChartTableData }) {
  return (
    <div className="overflow-x-auto">
      <table className="mt-2 w-full text-left text-sm">
        <caption className="sr-only">{data.caption}</caption>
        <thead>
          <tr className="border-b text-xs text-muted-foreground">
            {data.columns.map((c) => (
              <th key={c} scope="col" className="py-1.5 pr-4 font-medium">
                {c}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {data.rows.map((r, i) => (
            <tr key={i} className="border-b last:border-0">
              {r.map((cell, j) =>
                j === 0 ? (
                  <th key={j} scope="row" className="py-1.5 pr-4 font-normal">
                    {cell}
                  </th>
                ) : (
                  <td key={j} className="py-1.5 pr-4">
                    {cell}
                  </td>
                ),
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/**
 * A titled card for one chart (or table) with an (i) explanation and, for charts,
 * a "View as a table" text alternative. Colour is never the only way to read it.
 */
export function ChartCard({
  title,
  description,
  info,
  infoKind = "chart",
  table,
  busy,
  className,
  children,
}: {
  title: string;
  description?: string;
  /** Body of the (i) dialog. */
  info: React.ReactNode;
  infoKind?: "chart" | "table" | "summary";
  table?: ChartTableData;
  /** True while the numbers are for a different window than the one selected. */
  busy?: boolean;
  className?: string;
  children: React.ReactNode;
}) {
  return (
    <Card className={className}>
      <CardHeader className="flex-row items-start justify-between gap-2 space-y-0">
        <div className="min-w-0 space-y-1.5">
          <CardTitle className="text-lg">{title}</CardTitle>
          {description && <CardDescription>{description}</CardDescription>}
        </div>
        <InfoDialog title={title} kind={infoKind}>
          {info}
        </InfoDialog>
      </CardHeader>
      <CardContent aria-busy={busy || undefined} className={cn("space-y-3 transition-opacity", busy && "opacity-60")}>
        {children}
        {table && (
          <details className="text-sm">
            <summary className="flex min-h-11 cursor-pointer items-center text-muted-foreground underline-offset-4 hover:underline">View as a table</summary>
            <ChartTable data={table} />
          </details>
        )}
      </CardContent>
    </Card>
  );
}

/** A legend entry: swatch, name and the numbers as text. */
export function LegendItem({ color, label, detail }: { color: string; label: string; detail: string }) {
  return (
    <li className="flex items-baseline gap-2 text-sm">
      <span aria-hidden className="mt-1 inline-block size-3 shrink-0 rounded-sm" style={{ backgroundColor: color }} />
      <span className="font-medium">{label}</span>
      <span className="text-muted-foreground">{detail}</span>
    </li>
  );
}
