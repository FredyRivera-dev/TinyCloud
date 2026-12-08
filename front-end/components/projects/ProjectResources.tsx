"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { StatsAreaChart } from "@/components/stats/StatsAreaChart";
import { Button } from "@/components/ui/button";
import {
  getProjectStats,
  type ProjectInstance,
  type ProjectVolumeSample,
} from "@/lib/api";
import { buildServiceSeries, buildVolumeSeries, formatClock } from "@/lib/stats";
import { usePolling } from "@/hooks/usePolling";
import { cn } from "@/lib/utils";

const RANGES = [
  { hours: 1, label: "1h" },
  { hours: 6, label: "6h" },
  { hours: 24, label: "24h" },
] as const;

export function ProjectResources({ projectId }: { projectId: string }) {
  const [hours, setHours] = useState<number>(1);
  const [history, setHistory] = useState<ProjectInstance[] | null>(null);
  const [volumes, setVolumes] = useState<ProjectVolumeSample[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const stats = await getProjectStats(projectId, hours);
      setHistory(stats.history);
      setVolumes(stats.volumes ?? []);
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Failed to load stats";
      if (!message.includes("Invalid or expired token")) setError(message);
    }
  }, [projectId, hours]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);
  usePolling(load, 30000);

  const cpu = useMemo(() => buildServiceSeries(history ?? [], hours, "cpu"), [history, hours]);
  const mem = useMemo(() => buildServiceSeries(history ?? [], hours, "mem"), [history, hours]);
  const volume = useMemo(() => buildVolumeSeries(volumes ?? [], hours), [volumes, hours]);
  const tick = useCallback((value: string) => formatClock(value, hours), [hours]);

  return (
    <section className="border-t border-border pt-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1">
          <h2 className="text-sm font-medium">Resource usage</h2>
          <p className="text-xs text-muted-foreground">
            CPU and memory per service every 30 seconds. Named volumes every 5 minutes.
          </p>
        </div>
        <div className="flex items-center gap-1 rounded-md border border-border p-1">
          {RANGES.map((range) => (
            <Button
              key={range.hours}
              variant={hours === range.hours ? "secondary" : "ghost"}
              size="xs"
              onClick={() => setHours(range.hours)}
              className={cn("min-w-9")}
            >
              {range.label}
            </Button>
          ))}
        </div>
      </div>
      <div className="mt-4 space-y-8">
        {error && <p className="text-sm text-destructive">{error}</p>}
        {history === null || volumes === null ? (
          <div className="h-64 animate-pulse rounded-lg bg-muted/30" />
        ) : cpu.data.length === 0 && volume.data.length === 0 ? (
          <div className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-8 text-center text-sm text-muted-foreground">
            No samples in this range yet. Metrics appear once the deployer has seen the containers
            or volumes.
          </div>
        ) : (
          <>
            {cpu.data.length > 0 && (
              <>
                <div>
                  <h4 className="mb-2 text-xs font-medium text-muted-foreground">CPU usage (%)</h4>
                  <StatsAreaChart
                    series={cpu.series}
                    data={cpu.data}
                    xKey="t"
                    unit="%"
                    className="h-60"
                    xTickFormatter={tick}
                    yTickFormatter={(v) => `${v}`}
                  />
                </div>
                <div>
                  <h4 className="mb-2 text-xs font-medium text-muted-foreground">Memory (MB)</h4>
                  <StatsAreaChart
                    series={mem.series}
                    data={mem.data}
                    xKey="t"
                    unit="MB"
                    className="h-60"
                    xTickFormatter={tick}
                    yTickFormatter={(v) => `${v}`}
                  />
                </div>
              </>
            )}
            {volume.data.length > 0 && (
              <div>
                <h4 className="mb-2 text-xs font-medium text-muted-foreground">Storage (MB)</h4>
                <StatsAreaChart
                  series={volume.series}
                  data={volume.data}
                  xKey="t"
                  unit="MB"
                  className="h-60"
                  xTickFormatter={tick}
                  yTickFormatter={(v) => `${v}`}
                />
              </div>
            )}
          </>
        )}
      </div>
    </section>
  );
}
