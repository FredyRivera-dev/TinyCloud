import type { HomeOverview } from "@/lib/api";
import { StatusDot } from "@/components/status/status";

export function KpiStrip({ data }: { data: HomeOverview }) {
  const { counts, host } = data;
  const memUsed = host ? host.mem_used_mb / 1024 : 0;
  const memTotal = host ? host.mem_total_mb / 1024 : 0;

  return (
    <div className="flex flex-wrap items-center gap-x-5 gap-y-2 border-b border-border pb-5 text-xs text-muted-foreground">
      <span>
        <span className="font-medium text-foreground">{counts.projects}</span> project{counts.projects === 1 ? "" : "s"}
      </span>
      <span>
        <span className="font-medium text-foreground">{counts.services}</span> service{counts.services === 1 ? "" : "s"}
      </span>
      {counts.deploying > 0 && (
        <span className="inline-flex items-center gap-1.5 text-amber-600 dark:text-amber-400">
          <StatusDot tone="amber" pulse />
          {counts.deploying} deploying
        </span>
      )}
      {counts.failed_24h > 0 && (
        <span className="inline-flex items-center gap-1.5 text-red-600 dark:text-red-400">
          <StatusDot tone="red" />
          {counts.failed_24h} failed in 24h
        </span>
      )}
      {counts.paused > 0 && <span>{counts.paused} paused</span>}
      {host && (
        <span className="ml-auto font-mono text-[11px]">
          {host.cpu_usage_pct.toFixed(0)}% CPU
          <span className="px-1.5 text-muted-foreground/50">·</span>
          {memUsed.toFixed(1)} / {memTotal.toFixed(1)} GB
        </span>
      )}
    </div>
  );
}
