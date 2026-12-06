"use client";

import { instanceTone, StatusDot } from "@/components/status/status";
import { formatBytes } from "@/lib/format";
import type { ProjectInstance } from "@/lib/api";

export function InstancesTable({
  instances,
  emptyMessage = "No instances are running yet.",
  showSeenAt = false,
}: {
  instances: ProjectInstance[];
  emptyMessage?: string;
  showSeenAt?: boolean;
}) {
  if (instances.length === 0) {
    return (
      <div className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-6 text-center text-sm text-muted-foreground">
        {emptyMessage}
      </div>
    );
  }

  return (
    <div className="overflow-x-auto rounded-lg border border-border">
      <table className="w-full min-w-[640px] text-left text-sm">
        <thead>
          <tr className="border-b border-border text-[11px] uppercase tracking-wider text-muted-foreground">
            <th className="px-3 py-2 font-medium">Service</th>
            <th className="px-3 py-2 font-medium">Status</th>
            <th className="px-3 py-2 font-medium">CPU</th>
            <th className="px-3 py-2 font-medium">Memory</th>
            <th className="px-3 py-2 font-medium">Restarts</th>
            {showSeenAt && <th className="px-3 py-2 font-medium">Last seen</th>}
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {instances.map((instance) => {
            const tone = instanceTone(instance.status, instance.health);
            const limit = instance.mem_limit_bytes;
            const memPct = limit > 0 ? Math.min(100, (instance.mem_used_bytes / limit) * 100) : 0;
            return (
              <tr key={instance.container_id}>
                <td className="px-3 py-2.5">
                  <p className="font-medium">{instance.service || instance.container_name}</p>
                  <p className="truncate font-mono text-[11px] text-muted-foreground">{instance.container_name}</p>
                </td>
                <td className="px-3 py-2.5">
                  <span className="inline-flex items-center gap-1.5 text-xs">
                    <StatusDot tone={tone.tone} pulse={tone.pulse} />
                    {tone.label}
                  </span>
                </td>
                <td className="px-3 py-2.5 font-mono text-xs">{instance.cpu_pct.toFixed(1)}%</td>
                <td className="px-3 py-2.5">
                  <p className="font-mono text-xs">
                    {formatBytes(instance.mem_used_bytes)}
                    {limit > 0 && <span className="text-muted-foreground"> / {formatBytes(limit)}</span>}
                  </p>
                  {limit > 0 && (
                    <div className="mt-1 h-1 w-24 overflow-hidden rounded-full bg-muted">
                      <div className="h-full rounded-full bg-foreground/60" style={{ width: `${memPct}%` }} />
                    </div>
                  )}
                </td>
                <td className="px-3 py-2.5 font-mono text-xs">{instance.restart_count}</td>
                {showSeenAt && (
                  <td className="px-3 py-2.5 text-xs text-muted-foreground">
                    {new Date(instance.sampled_at).toLocaleString()}
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
