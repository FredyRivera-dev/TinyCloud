"use client";

import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/**
 * A single number that matters at a glance. The optional progress bar shows
 * how much of the resource is in use without adding another chart.
 */
export function StatCard({
  label,
  value,
  detail,
  progress,
}: {
  label: string;
  value: string;
  detail?: ReactNode;
  /** Percentage from 0 to 100. Omit for values that are not a share of a total. */
  progress?: number;
}) {
  const clamped =
    progress === undefined ? null : Math.min(100, Math.max(0, Number.isFinite(progress) ? progress : 0));
  const barTone =
    clamped === null
      ? ""
      : clamped >= 90
        ? "bg-red-400"
        : clamped >= 75
          ? "bg-amber-400"
          : "bg-foreground/60";

  return (
    <div className="flex flex-col rounded-lg border border-border bg-black p-4">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <p className="mt-2 text-2xl font-semibold tracking-tight tabular-nums">{value}</p>
      <div className="mt-auto pt-3">
        {clamped !== null ? (
          <div className="h-1 w-full overflow-hidden rounded-full bg-muted" aria-hidden>
            <div
              className={cn("h-full rounded-full transition-[width]", barTone)}
              style={{ width: `${clamped}%` }}
            />
          </div>
        ) : null}
        {detail ? (
          <p className={cn("text-xs text-muted-foreground", clamped !== null && "mt-2")}>{detail}</p>
        ) : null}
      </div>
    </div>
  );
}

export function InlineStats({ items }: { items: { label: string; value: string }[] }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
      {items.map((item) => (
        <span key={item.label} className="whitespace-nowrap text-muted-foreground">
          {item.label}{" "}
          <span className="font-medium text-foreground tabular-nums">{item.value}</span>
        </span>
      ))}
    </div>
  );
}

export function SectionHeading({
  title,
  description,
  aside,
}: {
  title: string;
  description?: string;
  aside?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
      <div className="min-w-0">
        <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
        {description ? <p className="mt-1 text-xs text-muted-foreground">{description}</p> : null}
      </div>
      {aside ? <div className="shrink-0">{aside}</div> : null}
    </div>
  );
}
