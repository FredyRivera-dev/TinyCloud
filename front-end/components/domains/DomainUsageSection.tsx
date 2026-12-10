"use client";

import { useMemo, useState } from "react";
import type { DomainUsage } from "@/lib/api";
import { StatsAreaChart, type StatsChartSeries } from "@/components/stats/StatsAreaChart";
import {
  Chip,
  EmptyRows,
  Metric,
  MetricBand,
  Panel,
} from "@/components/stats/DashboardPanel";
import { Skeleton } from "@/components/ui/skeleton";
import { GraphUp, OpenInWindow, WarningTriangle } from "iconoir-react";

const PURPLE = "#8b5cf6";
const PURPLE_LIGHT = "#c4b5fd";

type Props = {
  usage: DomainUsage | null;
  loading: boolean;
  error: string | null;
  hasDomains: boolean;
};

type RouteMetric = "requests" | "bytes" | "visits";

const ROUTE_TABS = [
  { id: "requests", label: "Requests" },
  { id: "bytes", label: "Data" },
  { id: "visits", label: "Visits" },
] as const;

function formatDay(day: string): string {
  const d = new Date(day.includes("T") ? day : `${day}T12:00:00`);
  if (Number.isNaN(d.getTime())) return day;
  return d.toLocaleDateString("en-US", { month: "short", day: "numeric" });
}

function formatNumber(value: number): string {
  return Math.round(value).toLocaleString("en-US");
}

function formatBytes(bytes: number): string {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / 1024 ** index;
  const formatted = index === 0 || value >= 10 ? Math.round(value) : value.toFixed(1);
  return `${formatted} ${units[index]}`;
}

export function DomainUsageSection({ usage, loading, error, hasDomains }: Props) {
  const [metric, setMetric] = useState<RouteMetric>("requests");

  const chartData = useMemo(
    () =>
      (usage?.series ?? []).map((point) => ({
        day: point.day,
        requests: point.requests,
        visits: point.visits,
      })),
    [usage],
  );

  const series = useMemo<StatsChartSeries[]>(
    () => [
      {
        key: "requests",
        label: "Requests",
        color: PURPLE,
        latest: usage?.totals.requests ?? 0,
      },
      {
        key: "visits",
        label: "Visits",
        color: PURPLE_LIGHT,
        latest: usage?.totals.visits ?? 0,
      },
    ],
    [usage],
  );

  const hasTraffic = (usage?.totals.requests ?? 0) > 0 || (usage?.totals.visits ?? 0) > 0;

  const metricTotal = usage
    ? metric === "bytes"
      ? usage.totals.bytes
      : metric === "visits"
        ? usage.totals.visits
        : usage.totals.requests
    : 0;
  const denominator = metricTotal > 0 ? metricTotal : 1;

  if (!hasDomains) {
    return (
      <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
        <GraphUp className="h-6 w-6 text-muted-foreground" />
        <p className="mt-3 text-sm font-medium">No domains linked yet</p>
        <p className="mt-1 max-w-md text-xs text-muted-foreground">
          Link a domain to start collecting request, bandwidth and visit stats.
        </p>
      </div>
    );
  }

  if (error) {
    return (
      <div className="rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
        {error}
      </div>
    );
  }

  if (loading && !usage) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-[430px] w-full rounded-lg" />
        <Skeleton className="h-44 w-full rounded-lg" />
      </div>
    );
  }

  if (!usage) return null;

  return (
    <div className="space-y-4">
      {(usage.warnings ?? []).length > 0 && (
        <div className="space-y-2 rounded-lg border border-amber-500/20 bg-amber-500/[0.06] px-4 py-3 text-xs text-amber-300">
          {(usage.warnings ?? []).map((warning) => (
            <p key={warning} className="flex items-start gap-2">
              <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span className="break-words">{warning}</span>
            </p>
          ))}
        </div>
      )}

      <MetricBand
        columns={3}
        footer={
          hasTraffic ? (
            <StatsAreaChart
              hideHeader
              series={series}
              data={chartData}
              xKey="day"
              xTickFormatter={(value) => formatDay(value)}
              yTickFormatter={(value) => formatNumber(value)}
              className="h-[280px] sm:h-[320px]"
            />
          ) : (
            <div className="flex h-[280px] flex-col items-center justify-center text-center sm:h-[320px]">
              <GraphUp className="h-5 w-5 text-muted-foreground" />
              <p className="mt-2 text-sm font-medium">No traffic in this range</p>
              <p className="mt-1 max-w-sm text-xs text-muted-foreground">
                Cloudflare will report requests here after the domain receives its first visitors.
              </p>
            </div>
          )
        }
      >
        <Metric
          label="Requests"
          value={formatNumber(usage.totals.requests)}
          chip={`last ${usage.days} day${usage.days === 1 ? "" : "s"}`}
        />
        <Metric
          label="Data transferred"
          value={formatBytes(usage.totals.bytes)}
          chip="edge bytes"
        />
        <Metric
          label="Visits"
          value={formatNumber(usage.totals.visits)}
          chip="approx. sessions"
        />
      </MetricBand>

      <Panel
        tabs={[...ROUTE_TABS]}
        active={metric}
        onTabChange={(id) => setMetric(id as RouteMetric)}
        rightLabel="Share"
      >
        {usage.routes.length === 0 ? (
          <EmptyRows>No hostnames have received traffic in this range.</EmptyRows>
        ) : (
          <ul>
            {usage.routes.map((route) => {
              const value =
                metric === "bytes"
                  ? route.bytes
                  : metric === "visits"
                    ? route.visits
                    : route.requests;
              const share = Math.min(100, (value / denominator) * 100);
              const display = metric === "bytes" ? formatBytes(value) : formatNumber(value);
              return (
                <li
                  key={`${route.domain_id}-${route.hostname}`}
                  className="flex items-center gap-3 rounded-md px-2.5 py-[7px] transition-colors hover:bg-muted/50"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex min-w-0 items-center gap-2">
                      <a
                        href={`https://${route.hostname}`}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex min-w-0 items-center gap-1 text-[13px] font-medium hover:underline"
                      >
                        <span className="truncate">{route.hostname}</span>
                        <OpenInWindow className="h-3 w-3 shrink-0 text-muted-foreground" />
                      </a>
                      <Chip tone={route.kind === "main" ? "info" : "neutral"}>
                        {route.kind === "main" ? "main" : "service"}
                      </Chip>
                    </div>
                    <p className="truncate text-[11px] text-muted-foreground">{route.domain_name}</p>
                  </div>
                  <span className="shrink-0 rounded bg-muted/50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-foreground/80">
                    {share.toFixed(0)}%
                  </span>
                  <span className="w-16 shrink-0 text-right text-xs font-medium tabular-nums">
                    {display}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </Panel>

      <div className="flex flex-wrap items-center justify-between gap-2 pt-1 text-[11px] text-muted-foreground">
        <span>
          Updated{" "}
          {new Date(usage.generated_at).toLocaleString("en-US", {
            month: "short",
            day: "numeric",
            hour: "numeric",
            minute: "2-digit",
          })}
          . Cached for one minute.
        </span>
        <span>Sampled estimates from Cloudflare</span>
      </div>
    </div>
  );
}
