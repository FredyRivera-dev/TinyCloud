"use client";

import type { ReactNode } from "react";
import type { StatsMetrics } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Chip, EmptyRows, Panel } from "@/components/stats/DashboardPanel";
import { InlineStats, SectionHeading, StatCard } from "@/components/stats/StatsLayout";
import { cn } from "@/lib/utils";

type Props = {
  metrics: StatsMetrics | null;
  error: string | null;
  onRetry: () => void;
};

function formatNumber(value: number): string {
  if (!Number.isFinite(value)) return "0";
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

function formatDurationMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "0 ms";
  if (ms < 1000) return `${ms < 10 ? ms.toFixed(2) : ms.toFixed(1)} ms`;
  return `${(ms / 1000).toFixed(2)} s`;
}

function formatDurationSeconds(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "0s";
  if (seconds < 60) return `${seconds < 10 ? seconds.toFixed(1) : Math.round(seconds)}s`;
  const minutes = Math.floor(seconds / 60);
  const rest = Math.round(seconds % 60);
  return `${minutes}m ${rest}s`;
}

function formatUptime(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds || 0));
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

function formatAge(iso: string | null, referenceIso: string): string {
  if (!iso) return "Never";
  const time = new Date(iso).getTime();
  const reference = new Date(referenceIso).getTime();
  if (!Number.isFinite(time)) return "Never";
  const diffSeconds = Math.max(0, (Number.isFinite(reference) ? reference : Date.now()) - time) / 1000;
  if (diffSeconds < 60) return "Just now";
  const minutes = Math.floor(diffSeconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

function formatClock(iso: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleString("en-US", {
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}

function RuntimeRow({
  title,
  version,
  subtitle,
  dotClass,
  values,
  children,
}: {
  title: string;
  version?: string;
  subtitle: ReactNode;
  dotClass: string;
  values: { label: string; value: string }[];
  children?: ReactNode;
}) {
  return (
    <div className="px-2 py-3">
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <span className={cn("size-1.5 shrink-0 rounded-full", dotClass)} />
            <p className="truncate text-[13px] font-medium">{title}</p>
            {version ? <Chip>{version}</Chip> : null}
          </div>
          <div className="mt-0.5 pl-3.5 text-[11px] text-muted-foreground">{subtitle}</div>
        </div>
        {values.length > 0 ? (
          <div className="flex shrink-0 items-start gap-4 pl-3.5 text-right sm:pl-0">
            {values.map((item) => (
              <div key={item.label}>
                <p className="text-[10px] font-medium text-muted-foreground">{item.label}</p>
                <p className="mt-0.5 text-xs font-medium tabular-nums">{item.value}</p>
              </div>
            ))}
          </div>
        ) : null}
      </div>
      {children}
    </div>
  );
}

function QueueRow({
  label,
  detail,
  queued,
  running,
  expired,
  cancelling,
}: {
  label: string;
  detail?: string;
  queued: number;
  running: number;
  expired: number;
  cancelling: number;
}) {
  const issues: string[] = [];
  if (expired > 0) issues.push(`${formatNumber(expired)} expired`);
  if (cancelling > 0) issues.push(`${formatNumber(cancelling)} cancelling`);
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_48px_48px_minmax(64px,auto)] items-center gap-3 py-2.5">
      <div className="min-w-0">
        <p className="truncate text-[13px] font-medium">{label}</p>
        {detail ? <p className="mt-0.5 truncate text-[11px] text-muted-foreground">{detail}</p> : null}
      </div>
      <span className="text-right text-xs tabular-nums">{formatNumber(queued)}</span>
      <span className="text-right text-xs tabular-nums">{formatNumber(running)}</span>
      <span
        className={cn(
          "text-right text-xs tabular-nums",
          issues.length > 0 ? "text-amber-400" : "text-muted-foreground",
        )}
      >
        {issues.length > 0 ? issues.join(" · ") : "—"}
      </span>
    </div>
  );
}

export function MetricsSection({ metrics, error, onRetry }: Props) {
  const api = metrics?.api;
  const deployer = metrics?.deployer;
  const queues = metrics?.queues;
  const backups = metrics?.backups;
  const database = metrics?.database;

  const queuedTotal = queues
    ? queues.deployments.queued + queues.commands.queued + queues.database_jobs.queued
    : 0;
  const runningTotal = queues
    ? queues.deployments.running + queues.commands.running + queues.database_jobs.running
    : 0;
  const expiredTotal = queues
    ? queues.leases_expired.deployments +
      queues.leases_expired.commands +
      queues.leases_expired.database_jobs
    : 0;
  const cancellingTotal = queues
    ? queues.cancellations_pending.deployments + queues.cancellations_pending.commands
    : 0;

  const topRoutes = metrics
    ? [...metrics.http_routes]
        .sort((a, b) => b.requests - a.requests || a.route.localeCompare(b.route))
        .slice(0, 10)
    : [];

  const backupDetail = backups?.last_success_at
    ? `${formatNumber(backups.success_total)} ok · ${formatNumber(backups.failure_total)} failed · took ${formatDurationSeconds(backups.last_duration_seconds)}`
    : backups && backups.failure_total > 0
      ? `${formatNumber(backups.failure_total)} failed attempt${backups.failure_total === 1 ? "" : "s"}`
      : "No backups recorded since API start";

  const deployerConfigured = deployer?.configured ?? false;
  const deployerReachable = deployer?.reachable ?? false;
  const deployerSubtitle = !deployerReachable
    ? deployerConfigured
      ? "Metrics listener unreachable; the deployer may be starting or have metrics disabled."
      : "Deployer metrics endpoint is not configured."
    : `Heartbeat ${formatAge(deployer?.heartbeat_at ?? null, metrics?.captured_at ?? "")}${
        deployer && deployer.heartbeat_failure_total > 0
          ? ` · ${formatNumber(deployer.heartbeat_failure_total)} failed`
          : ""
      }`;

  return (
    <section className="space-y-4">
      <SectionHeading
        title="Metrics"
        description="Live Prometheus runtime metrics from the API, deployer and queues."
        aside={
          metrics ? (
            <InlineStats
              items={[
                {
                  label: "API",
                  value: api?.version ? `v${api.version}` : "Unknown",
                },
                {
                  label: "Deployer",
                  value: deployerReachable
                    ? deployer?.version
                      ? `v${deployer.version}`
                      : "Connected"
                    : deployerConfigured
                      ? "Unreachable"
                      : "Not configured",
                },
                {
                  label: "Deployers online",
                  value: queues?.collection_ok ? formatNumber(queues.deployers_online) : "—",
                },
              ]}
            />
          ) : null
        }
      />

      {error ? (
        <div className="flex items-center justify-between gap-3 rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          <span className="min-w-0 break-words">{error}</span>
          <Button variant="outline" size="xs" className="shrink-0" onClick={onRetry}>
            Retry
          </Button>
        </div>
      ) : null}

      {!metrics && !error ? (
        <div className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            {[1, 2, 3, 4].map((i) => (
              <Skeleton key={i} className="h-[108px] w-full rounded-lg" />
            ))}
          </div>
          <div className="grid gap-4 lg:grid-cols-2">
            <Skeleton className="h-64 w-full rounded-lg" />
            <Skeleton className="h-64 w-full rounded-lg" />
          </div>
          <Skeleton className="h-64 w-full rounded-lg" />
        </div>
      ) : null}

      {metrics && api && deployer && queues && backups && database ? (
        <>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            <StatCard
              label="Requests"
              value={formatNumber(api.requests_total)}
              detail={`${formatNumber(api.server_errors_total)} 5xx · ${formatNumber(api.client_errors_total)} 4xx · ${formatNumber(api.requests_in_flight)} in flight`}
            />
            <StatCard
              label="Average latency"
              value={formatDurationMs(api.avg_request_duration_ms)}
              detail={`${formatNumber(api.requests_total)} requests · up ${formatUptime(api.uptime_seconds)}`}
            />
            <StatCard
              label="Active work"
              value={queues.collection_ok ? formatNumber(runningTotal) : "—"}
              detail={
                queues.collection_ok
                  ? `${formatNumber(queuedTotal)} queued · ${formatNumber(expiredTotal)} expired lease${expiredTotal === 1 ? "" : "s"}`
                  : "Queue metrics unavailable"
              }
            />
            <StatCard
              label="Last backup"
              value={formatAge(backups.last_success_at, metrics.captured_at)}
              detail={backupDetail}
            />
          </div>

          <div className="grid gap-4 lg:grid-cols-2">
            <Panel
              title="Queues"
              rightLabel={queues.collection_ok ? "Live" : "Unavailable"}
            >
              {!queues.collection_ok ? (
                <EmptyRows>Queue metrics are unavailable.</EmptyRows>
              ) : (
                <div className="px-2 pb-1">
                  <div className="grid grid-cols-[minmax(0,1fr)_48px_48px_minmax(64px,auto)] gap-3 border-b border-border py-2 text-[11px] text-muted-foreground">
                    <span>Queue</span>
                    <span className="text-right">Queued</span>
                    <span className="text-right">Running</span>
                    <span className="text-right">Issues</span>
                  </div>
                  <div className="divide-y divide-border">
                    <QueueRow
                      label="Deployments"
                      detail={`${formatNumber(queues.deployments.awaiting_confirmation)} awaiting confirmation`}
                      queued={queues.deployments.queued}
                      running={queues.deployments.running}
                      expired={queues.leases_expired.deployments}
                      cancelling={queues.cancellations_pending.deployments}
                    />
                    <QueueRow
                      label="Project commands"
                      queued={queues.commands.queued}
                      running={queues.commands.running}
                      expired={queues.leases_expired.commands}
                      cancelling={queues.cancellations_pending.commands}
                    />
                    <QueueRow
                      label="Database jobs"
                      queued={queues.database_jobs.queued}
                      running={queues.database_jobs.running}
                      expired={queues.leases_expired.database_jobs}
                      cancelling={0}
                    />
                  </div>
                  {cancellingTotal > 0 ? (
                    <p className="border-t border-border pt-2 text-[11px] text-amber-400">
                      {formatNumber(cancellingTotal)} running item
                      {cancellingTotal === 1 ? "" : "s"} waiting for cancellation.
                    </p>
                  ) : null}
                </div>
              )}
            </Panel>

            <Panel title="Runtime" rightLabel="Process metrics">
              <div className="divide-y divide-border">
                <RuntimeRow
                  title="API"
                  version={api.version ? `v${api.version}` : undefined}
                  subtitle={`Go ${api.go_version || "unknown"} · up ${formatUptime(api.uptime_seconds)}`}
                  dotClass="bg-emerald-400"
                  values={[
                    { label: "Goroutines", value: formatNumber(api.goroutines) },
                    { label: "Memory", value: formatBytes(api.memory_bytes) },
                    { label: "SSE", value: formatNumber(api.sse_streams_active) },
                  ]}
                />
                <RuntimeRow
                  title="Deployer"
                  version={
                    deployerReachable && deployer.version ? `v${deployer.version}` : undefined
                  }
                  subtitle={deployerSubtitle}
                  dotClass={
                    deployerReachable
                      ? "bg-emerald-400"
                      : deployerConfigured
                        ? "bg-amber-400"
                        : "bg-muted-foreground"
                  }
                  values={
                    deployerReachable
                      ? [
                          { label: "Workers", value: formatNumber(deployer.workers) },
                          {
                            label: "Deployments",
                            value: formatNumber(deployer.active_deployments),
                          },
                          { label: "Commands", value: formatNumber(deployer.active_commands) },
                        ]
                      : []
                  }
                >
                  {deployerReachable && deployer.loops.length > 0 ? (
                    <div className="mt-2 flex flex-wrap items-center gap-1.5 pl-3.5">
                      <span className="text-[10px] font-medium text-muted-foreground">Loops</span>
                      {deployer.loops.map((loop) => (
                        <Chip key={loop.action}>
                          {loop.action} {formatNumber(loop.count)}
                        </Chip>
                      ))}
                    </div>
                  ) : null}
                </RuntimeRow>
                <RuntimeRow
                  title="Postgres pool"
                  subtitle={`${formatNumber(database.connections_acquired)} acquired · ${formatNumber(database.connections_idle)} idle`}
                  dotClass={
                    database.connections_total > 0 ? "bg-emerald-400" : "bg-muted-foreground"
                  }
                  values={[
                    { label: "Total", value: formatNumber(database.connections_total) },
                    { label: "Max", value: formatNumber(database.connections_max) },
                  ]}
                />
                <RuntimeRow
                  title="Postgres backups"
                  subtitle={
                    backups.last_success_at
                      ? `Last success ${formatAge(backups.last_success_at, metrics.captured_at)} · ${formatClock(backups.last_success_at)} · took ${formatDurationSeconds(backups.last_duration_seconds)}`
                      : backups.failure_total > 0
                        ? "No successful backup recorded yet."
                        : "No backups recorded since API start."
                  }
                  dotClass={
                    backups.last_success_at
                      ? "bg-emerald-400"
                      : backups.failure_total > 0
                        ? "bg-amber-400"
                        : "bg-muted-foreground"
                  }
                  values={[
                    { label: "Success", value: formatNumber(backups.success_total) },
                    { label: "Failed", value: formatNumber(backups.failure_total) },
                  ]}
                />
              </div>
            </Panel>
          </div>

          <Panel
            title="HTTP routes"
            rightLabel={
              topRoutes.length < metrics.http_routes.length
                ? `Top ${topRoutes.length} of ${metrics.http_routes.length}`
                : `${topRoutes.length} route${topRoutes.length === 1 ? "" : "s"}`
            }
          >
            {topRoutes.length === 0 ? (
              <EmptyRows>No HTTP requests recorded since the API started.</EmptyRows>
            ) : (
              <div className="px-2 pb-1">
                <div className="grid grid-cols-[minmax(0,1fr)_64px_56px_64px] gap-3 border-b border-border py-2 text-[11px] text-muted-foreground">
                  <span>Route</span>
                  <span className="text-right">Requests</span>
                  <span className="text-right">Errors</span>
                  <span className="text-right">Avg</span>
                </div>
                <div className="divide-y divide-border">
                  {topRoutes.map((route) => {
                    const errors = route.client_errors + route.server_errors;
                    return (
                      <div
                        key={`${route.method}-${route.route}`}
                        className="grid grid-cols-[minmax(0,1fr)_64px_56px_64px] items-center gap-3 py-2.5"
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <span className="shrink-0 rounded bg-muted/50 px-1.5 py-0.5 font-mono text-[10px] font-medium text-muted-foreground">
                            {route.method}
                          </span>
                          <span
                            className="truncate font-mono text-[11px]"
                            title={`${route.method} ${route.route}`}
                          >
                            {route.route}
                          </span>
                        </div>
                        <span className="text-right text-xs tabular-nums">
                          {formatNumber(route.requests)}
                        </span>
                        <span
                          className={cn(
                            "text-right text-xs tabular-nums",
                            route.server_errors > 0
                              ? "text-red-400"
                              : route.client_errors > 0
                                ? "text-amber-400"
                                : "text-muted-foreground",
                          )}
                          title={`${formatNumber(route.client_errors)} 4xx · ${formatNumber(route.server_errors)} 5xx`}
                        >
                          {formatNumber(errors)}
                        </span>
                        <span className="text-right text-xs tabular-nums text-muted-foreground">
                          {formatDurationMs(route.avg_duration_ms)}
                        </span>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}
          </Panel>
        </>
      ) : null}
    </section>
  );
}
