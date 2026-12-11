"use client";

import { Check, RefreshDouble, WarningTriangle } from "iconoir-react";
import type { DatabaseQueryResult } from "@/lib/api";
import { cn } from "@/lib/utils";

type Props = {
  result: DatabaseQueryResult | null;
  error: string | null;
  running: boolean;
  emptyHint?: string;
};

export function SqlResults({ result, error, running, emptyHint }: Props) {
  if (running) {
    return (
      <div className="flex items-center justify-center gap-2 rounded-lg border border-border bg-black py-12 text-sm text-muted-foreground">
        <RefreshDouble className="h-4 w-4 animate-spin" />
        Running on the deployer...
      </div>
    );
  }

  if (error) {
    return (
      <div className="rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3">
        <div className="flex items-start gap-2.5">
          <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
          <div className="min-w-0">
            <p className="text-sm font-medium text-destructive">The statement failed</p>
            <pre className="mt-1.5 max-h-52 overflow-auto whitespace-pre-wrap break-words text-xs text-muted-foreground">
              {error}
            </pre>
          </div>
        </div>
      </div>
    );
  }

  if (!result) {
    return (
      <div className="flex min-h-[150px] items-center justify-center rounded-lg border border-border bg-black px-4 text-center text-xs text-muted-foreground">
        {emptyHint ?? "Run a statement to see the result here."}
      </div>
    );
  }

  if (result.columns.length === 0) {
    return (
      <div className="rounded-lg border border-border bg-black px-4 py-3">
        <div className="flex items-center gap-2 text-sm font-medium">
          <Check className="h-4 w-4 text-green-500" />
          Statement executed
        </div>
        <p className="mt-1 text-xs text-muted-foreground">
          {result.command ? result.command : "The database accepted the statement."}
          {result.duration_ms !== undefined ? ` · ${result.duration_ms} ms` : ""}
        </p>
      </div>
    );
  }

  return (
    <div className="overflow-hidden rounded-lg border border-border bg-black">
      <div className="max-h-[440px] overflow-auto">
        <table className="w-full min-w-max border-collapse text-left text-xs">
          <thead className="sticky top-0 z-10 bg-black">
            <tr className="border-b border-border text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
              <th className="w-12 border-r border-border/40 px-2 py-2 text-right">#</th>
              {result.columns.map((column, columnIndex) => (
                <th key={`${column}-${columnIndex}`} className="px-3 py-2">
                  {column}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {result.rows.map((row, rowIndex) => (
              <tr
                key={rowIndex}
                className="border-b border-border/40 transition-colors last:border-0 hover:bg-muted/30"
              >
                <td className="border-r border-border/40 px-2 py-2 text-right font-mono text-[10px] text-muted-foreground tabular-nums">
                  {rowIndex + 1}
                </td>
                {result.columns.map((column, columnIndex) => {
                  const value = row[columnIndex];
                  return (
                    <td
                      key={`${column}-${columnIndex}`}
                      title={value ?? "NULL"}
                      className={cn(
                        "max-w-[420px] truncate px-3 py-2 font-mono text-[11px]",
                        value === null && "text-muted-foreground/60",
                      )}
                    >
                      {value === null ? (
                        <span className="italic">NULL</span>
                      ) : value === "" ? (
                        <span className="text-muted-foreground/60">&quot;&quot;</span>
                      ) : (
                        value
                      )}
                    </td>
                  );
                })}
              </tr>
            ))}
            {result.rows.length === 0 && (
              <tr>
                <td
                  colSpan={result.columns.length + 1}
                  className="px-3 py-8 text-center text-muted-foreground"
                >
                  The statement returned no rows.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border bg-black px-3 py-2 text-[11px] text-muted-foreground">
        <span className="tabular-nums">
          {result.row_count} row{result.row_count === 1 ? "" : "s"}
          {result.duration_ms !== undefined ? ` · ${result.duration_ms} ms` : ""}
        </span>
        {result.truncated && (
          <span className="inline-flex items-center gap-1.5 rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-amber-400">
            <WarningTriangle className="h-3 w-3" />
            Results were capped at 1000 rows
          </span>
        )}
      </div>
    </div>
  );
}

/**
 * Minimal bar chart for result sets with a numeric column, in the spirit of
 * the Supabase Chart tab: first column as label, first numeric column as
 * value. Rows without a parseable number are skipped.
 */
export function SqlResultsChart({ result }: { result: DatabaseQueryResult | null }) {
  const chart = (() => {
    if (!result || result.columns.length === 0 || result.rows.length === 0) return null;
    for (let columnIndex = 0; columnIndex < result.columns.length; columnIndex++) {
      const points = result.rows
        .map((row) => ({ label: row[0] ?? "", value: Number(row[columnIndex]) }))
        .filter((point) => Number.isFinite(point.value));
      if (points.length > 0) {
        const max = Math.max(...points.map((point) => Math.abs(point.value)));
        return { column: result.columns[columnIndex], points, max: max === 0 ? 1 : max };
      }
    }
    return null;
  })();

  if (!chart) {
    return (
      <div className="flex min-h-[150px] items-center justify-center rounded-lg border border-border bg-black px-4 text-center text-xs text-muted-foreground">
        Run a statement that returns a numeric column to chart it here.
      </div>
    );
  }

  return (
    <div className="overflow-hidden rounded-lg border border-border bg-black">
      <div className="flex items-center justify-between gap-4 border-b border-border px-4 pt-2.5">
        <h3 className="pb-2.5 text-xs font-medium">{chart.column}</h3>
        <span className="shrink-0 pb-2.5 text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
          Rows
        </span>
      </div>
      <div className="max-h-[440px] space-y-1 overflow-y-auto p-2">
        {chart.points.slice(0, 100).map((point, index) => (
          <div
            key={index}
            className="flex items-center gap-3 rounded-md px-2.5 py-[7px] text-[11px] transition-colors hover:bg-muted/50"
          >
            <span className="w-36 shrink-0 truncate font-mono text-xs text-muted-foreground" title={point.label}>
              {point.label || "NULL"}
            </span>
            <span className="h-4 min-w-0 flex-1 overflow-hidden rounded-sm bg-muted/40">
              <span
                className="block h-full bg-violet-500/40"
                style={{ width: `${Math.max(1.5, (Math.abs(point.value) / chart.max) * 100)}%` }}
              />
            </span>
            <span className="w-20 shrink-0 text-right font-mono text-xs font-medium tabular-nums">
              {point.value}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}
