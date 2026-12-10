"use client";

import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

export type Tone = "neutral" | "success" | "warning" | "danger" | "info";

const CHIP_TONES: Record<Tone, string> = {
  neutral: "bg-muted/60 text-muted-foreground",
  success: "bg-emerald-500/15 text-emerald-400",
  warning: "bg-amber-500/15 text-amber-400",
  danger: "bg-red-500/15 text-red-400",
  info: "bg-sky-500/15 text-sky-400",
};

export function Chip({ children, tone = "neutral" }: { children: ReactNode; tone?: Tone }) {
  return (
    <span
      className={cn(
        "inline-flex items-center rounded px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap",
        CHIP_TONES[tone],
      )}
    >
      {children}
    </span>
  );
}

export function Metric({
  label,
  value,
  chip,
  tone,
}: {
  label: string;
  value: string;
  chip?: ReactNode;
  tone?: Tone;
}) {
  return (
    <div className="px-4 py-4 sm:px-5">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <div className="mt-1.5 flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <p className="text-2xl font-semibold tracking-tight tabular-nums sm:text-[28px]">{value}</p>
        {chip ? <Chip tone={tone}>{chip}</Chip> : null}
      </div>
    </div>
  );
}

export function MetricBand({
  children,
  footer,
  columns = 4,
  className,
}: {
  children: ReactNode;
  footer?: ReactNode;
  columns?: 2 | 3 | 4;
  className?: string;
}) {
  const columnsClass =
    columns === 2 ? "lg:grid-cols-2" : columns === 3 ? "lg:grid-cols-3" : "lg:grid-cols-4";

  return (
    <section className={cn("overflow-hidden rounded-lg border border-border bg-black", className)}>
      <div
        className={cn(
          "grid grid-cols-2 divide-x divide-y divide-border lg:divide-y-0",
          columnsClass,
        )}
      >
        {children}
      </div>
      {footer ? (
        <div className="border-t border-border px-3 py-3 sm:px-5 sm:py-4">{footer}</div>
      ) : null}
    </section>
  );
}

function TabButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "-mb-px border-b-2 px-0.5 pb-2.5 text-xs font-medium transition-colors outline-none",
        active
          ? "border-foreground text-foreground"
          : "border-transparent text-muted-foreground hover:text-foreground",
      )}
    >
      {children}
    </button>
  );
}

export function Panel({
  tabs,
  active,
  onTabChange,
  title,
  rightLabel,
  children,
  className,
}: {
  tabs?: { id: string; label: string }[];
  active?: string;
  onTabChange?: (id: string) => void;
  title?: string;
  rightLabel?: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <section
      className={cn(
        "flex min-w-0 flex-col overflow-hidden rounded-lg border border-border bg-black",
        className,
      )}
    >
      <div className="flex items-center justify-between gap-4 border-b border-border px-4 pt-2.5">
        {tabs && active && onTabChange ? (
          <div className="flex gap-5">
            {tabs.map((tab) => (
              <TabButton key={tab.id} active={tab.id === active} onClick={() => onTabChange(tab.id)}>
                {tab.label}
              </TabButton>
            ))}
          </div>
        ) : (
          <h3 className="min-w-0 truncate pb-2.5 text-xs font-medium">{title}</h3>
        )}
        {rightLabel ? (
          <span className="shrink-0 pb-2.5 text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
            {rightLabel}
          </span>
        ) : null}
      </div>
      <div className="flex-1 p-2">{children}</div>
    </section>
  );
}

export function EmptyRows({ children }: { children: ReactNode }) {
  return (
    <p className="flex min-h-[150px] items-center justify-center px-4 text-center text-xs text-muted-foreground">
      {children}
    </p>
  );
}
