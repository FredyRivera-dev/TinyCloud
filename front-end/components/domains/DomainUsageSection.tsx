"use client";

import { useMemo } from "react";
import type { DomainUsage } from "@/lib/api";
import { StatsAreaChart, type StatsChartSeries } from "@/components/stats/StatsAreaChart";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { GraphUp, OpenInWindow, WarningTriangle } from "iconoir-react";

const PURPLE = "#8b5cf6";
const PURPLE_LIGHT = "#c4b5fd";

type Props = {
  usage: DomainUsage | null;
  loading: boolean;
  error: string | null;
  days: string;
  onDaysChange: (days: string) => void;
  hasDomains: boolean;
};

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

function Kpi({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      <span className="text-2xl font-semibold tracking-tight">{value}</span>
      {sub && <span className="text-xs text-muted-foreground">{sub}</span>}
    </div>
  );
}

export function DomainUsageSection({
  usage,
  loading,
  error,
  days,
  onDaysChange,
  hasDomains,
}: Props) {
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

  return (
    <section className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="space-y-1">
          <h3 className="flex items-center gap-2 text-base font-semibold tracking-tight">
            <GraphUp className="h-4 w-4" />
            Usage
          </h3>
          <p className="text-xs text-muted-foreground">
            Traffic through Cloudflare for every linked hostname. Values are estimates from
            Cloudflare&apos;s sampled HTTP analytics.
          </p>
        </div>
        <Select value={days} onValueChange={(value) => onDaysChange(value ?? "7")}>
          <SelectTrigger className="w-[130px]">
            <SelectValue placeholder="Range" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="7">Last 7 days</SelectItem>
            <SelectItem value="14">Last 14 days</SelectItem>
            <SelectItem value="30">Last 30 days</SelectItem>
          </SelectContent>
        </Select>
      </div>

      {!hasDomains ? (
        <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-border bg-card px-6 py-12 text-center">
          <GraphUp className="h-5 w-5" />
          <p className="mt-2 text-sm font-medium">No domains linked yet</p>
          <p className="text-xs text-muted-foreground">
            Link a domain to start collecting request, bandwidth and visit stats.
          </p>
        </div>
      ) : error ? (
        <div className="rounded-xl border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {error}
        </div>
      ) : loading && !usage ? (
        <div className="space-y-4">
          <Skeleton className="h-20 w-full" />
          <Skeleton className="h-64 w-full" />
          <Skeleton className="h-40 w-full" />
        </div>
      ) : usage ? (
        <>
          {(usage.warnings ?? []).length > 0 && (
            <div className="space-y-2 rounded-xl border border-amber-500/30 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-300">
              {(usage.warnings ?? []).map((warning) => (
                <p key={warning} className="flex items-start gap-2">
                  <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                  <span className="break-words">{warning}</span>
                </p>
              ))}
            </div>
          )}

          <div className="rounded-xl border border-border bg-card p-5">
            <div className="grid grid-cols-2 gap-x-4 gap-y-6 sm:grid-cols-3">
              <Kpi
                label="Requests"
                value={formatNumber(usage.totals.requests)}
                sub={`last ${usage.days} day${usage.days === 1 ? "" : "s"}`}
              />
              <Kpi
                label="Data transferred"
                value={formatBytes(usage.totals.bytes)}
                sub="edge response bytes"
              />
              <Kpi
                label="Visits"
                value={formatNumber(usage.totals.visits)}
                sub="unique-ish sessions"
              />
            </div>
            <p className="mt-5 border-t border-border pt-4 text-xs text-muted-foreground">
              Updated{" "}
              {new Date(usage.generated_at).toLocaleString("en-US", {
                month: "short",
                day: "numeric",
                hour: "numeric",
                minute: "2-digit",
              })}
              . Cached for one minute.
            </p>
          </div>

          {hasTraffic ? (
            <div className="rounded-xl border border-border bg-card p-5">
              <h4 className="mb-2 text-xs font-medium text-muted-foreground">
                Requests and visits per day
              </h4>
              <StatsAreaChart
                series={series}
                data={chartData}
                xKey="day"
                xTickFormatter={(value) => formatDay(value)}
                yTickFormatter={(value) => formatNumber(value)}
                className="h-64 sm:h-72"
              />
            </div>
          ) : (
            <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-border bg-card px-6 py-12 text-center">
              <GraphUp className="h-5 w-5" />
              <p className="mt-2 text-sm font-medium">No traffic in this range</p>
              <p className="text-xs text-muted-foreground">
                Cloudflare will report requests here after the domain receives its first
                visitors.
              </p>
            </div>
          )}

          <div className="overflow-x-auto rounded-xl border border-border bg-card">
            <table className="w-full min-w-[620px] text-sm">
              <thead className="border-b border-border text-left text-xs text-muted-foreground">
                <tr>
                  <th className="px-4 py-3 font-medium">Hostname</th>
                  <th className="px-4 py-3 font-medium">Domain</th>
                  <th className="px-4 py-3 text-right font-medium">Requests</th>
                  <th className="px-4 py-3 text-right font-medium">Data</th>
                  <th className="px-4 py-3 text-right font-medium">Visits</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {usage.routes.map((route) => (
                  <tr key={`${route.domain_id}-${route.hostname}`}>
                    <td className="px-4 py-3">
                      <a
                        href={`https://${route.hostname}`}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 font-medium hover:underline"
                      >
                        {route.hostname}
                        <OpenInWindow className="h-3 w-3 text-muted-foreground" />
                      </a>
                      {route.kind === "main" && (
                        <span className="ml-2 rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase tracking-wide text-muted-foreground">
                          main
                        </span>
                      )}
                    </td>
                    <td className="px-4 py-3 text-muted-foreground">{route.domain_name}</td>
                    <td className="px-4 py-3 text-right tabular-nums">
                      {formatNumber(route.requests)}
                    </td>
                    <td className="px-4 py-3 text-right tabular-nums">
                      {formatBytes(route.bytes)}
                    </td>
                    <td className="px-4 py-3 text-right tabular-nums">
                      {formatNumber(route.visits)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      ) : null}
    </section>
  );
}
