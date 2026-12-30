"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useRouter } from "next/navigation";
import { useAuthStore } from "@/lib/auth-store";
import { usePolling } from "@/hooks/usePolling";
import {
  getStatsHistory,
  getStatsMetrics,
  getStatsOverview,
  type StatsHistory,
  type StatsMetrics,
  type StatsOverview,
} from "@/lib/api";
import { AppSidebar } from "@/components/layout/AppSidebar";
import { AppHeader } from "@/components/layout/AppHeader";
import { StatsAreaChart, type StatsChartSeries } from "@/components/stats/StatsAreaChart";
import { EmptyRows, Panel } from "@/components/stats/DashboardPanel";
import {
  InlineStats,
  SectionHeading,
  StatCard,
} from "@/components/stats/StatsLayout";
import { MetricsSection } from "@/components/stats/MetricsSection";
import { buildDailyInfraSeries, buildDailyProjectSeries } from "@/lib/stats";
import { Skeleton } from "@/components/ui/skeleton";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";
import {
  Clock,
  Copy,
  MoreHoriz,
  Refresh,
  RefreshDouble,
} from "iconoir-react";

const PURPLE = "#8b5cf6";
const PURPLE_LIGHT = "#c4b5fd";
const MIB = 1024 * 1024;
const GIB = 1024 * 1024 * 1024;

function formatDay(day: string): string {
  const d = new Date(day.includes("T") ? day : `${day}T12:00:00`);
  if (Number.isNaN(d.getTime())) return day;
  return d.toLocaleDateString("en-US", { month: "short", day: "numeric" });
}

function formatUptime(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds));
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

function fmtMb(value: number): string {
  return `${Math.round(value).toLocaleString()} MB`;
}

function fmtGb(value: number): string {
  return `${value.toFixed(1)} GB`;
}

function fmtPct(part: number, total: number): string {
  if (!total) return "0%";
  return `${Math.round((part / total) * 100)}%`;
}

function latestOf(rows: Record<string, unknown>[], key: string): number {
  const last = rows[rows.length - 1];
  return last ? Number(last[key]) || 0 : 0;
}

function serviceDotClass(status: string): string {
  const value = status.toLowerCase();
  if (value.startsWith("running")) return "bg-emerald-400";
  if (value.startsWith("restarting")) return "bg-amber-400";
  return "bg-muted-foreground";
}

export default function StatsPage() {
  const router = useRouter();
  const token = useAuthStore((s) => s.token);
  const role = useAuthStore((s) => s.role);

  const [overview, setOverview] = useState<StatsOverview | null | undefined>(undefined);
  const [history, setHistory] = useState<StatsHistory | null>(null);
  const [metrics, setMetrics] = useState<StatsMetrics | null>(null);
  const [metricsError, setMetricsError] = useState<string | null>(null);
  const [days, setDays] = useState("7");
  const [fetchError, setFetchError] = useState<string | null>(null);
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [hostTab, setHostTab] = useState("cpu");
  const [infraTab, setInfraTab] = useState("cpu");
  const [projectTab, setProjectTab] = useState("cpu");

  useEffect(() => {
    if (token === null) {
      const timer = setTimeout(() => {
        const s = useAuthStore.getState();
        if (!s.token) router.replace("/login");
        else if (s.role !== "admin") router.replace("/home");
      }, 100);
      return () => clearTimeout(timer);
    }
    if (!token) router.replace("/login");
    else if (role !== "admin") router.replace("/home");
  }, [token, role, router]);

  const loadSnapshot = useCallback(async () => {
    try {
      const ov = await getStatsOverview();
      setOverview(ov);
      setFetchError(null);
      setLastUpdated(new Date());
    } catch (e) {
      const status = (e as unknown as { status?: number }).status;
      if (status === 503) {
        // The collector has not written its first sample yet.
        setOverview(null);
        setFetchError(null);
        return;
      }
      setFetchError(e instanceof Error ? e.message : "Failed to load stats");
    }
  }, []);

  const loadHistory = useCallback(async () => {
    try {
      const tz = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
      const h = await getStatsHistory({ days: Number(days), tz });
      setHistory(h);
      setLastUpdated(new Date());
    } catch (e) {
      setFetchError(e instanceof Error ? e.message : "Failed to load history");
    }
  }, [days]);

  const loadMetrics = useCallback(async () => {
    try {
      const m = await getStatsMetrics();
      setMetrics(m);
      setMetricsError(null);
    } catch (e) {
      setMetricsError(e instanceof Error ? e.message : "Failed to load metrics");
    }
  }, []);

  async function handleRefresh() {
    setRefreshing(true);
    try {
      await Promise.all([loadSnapshot(), loadHistory(), loadMetrics()]);
    } finally {
      setRefreshing(false);
    }
  }

  useEffect(() => {
    if (!token || role !== "admin") return;
    let cancelled = false;
    async function poll() {
      try {
        const ov = await getStatsOverview();
        if (cancelled) return;
        setOverview(ov);
        setFetchError(null);
        setLastUpdated(new Date());
      } catch (e) {
        if (cancelled) return;
        const status = (e as unknown as { status?: number }).status;
        if (status === 503) {
          // The collector has not written its first sample yet.
          setOverview(null);
          setFetchError(null);
          return;
        }
        setFetchError(e instanceof Error ? e.message : "Failed to load stats");
      }
    }
    void poll();
    const timer = setInterval(() => {
      void poll();
    }, 60_000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [token, role]);

  useEffect(() => {
    if (!token || role !== "admin") return;
    let cancelled = false;
    async function load() {
      try {
        const tz = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
        const h = await getStatsHistory({ days: Number(days), tz });
        if (cancelled) return;
        setHistory(h);
        setLastUpdated(new Date());
      } catch (e) {
        if (!cancelled) setFetchError(e instanceof Error ? e.message : "Failed to load history");
      }
    }
    void load();
    return () => {
      cancelled = true;
    };
  }, [token, role, days]);

  const metricsEnabled = Boolean(token && role === "admin");
  useEffect(() => {
    if (!metricsEnabled) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void loadMetrics();
  }, [metricsEnabled, loadMetrics]);
  usePolling(loadMetrics, 60_000, metricsEnabled);

  const chartData = useMemo(() => {
    return (history?.host ?? []).map((row) => ({
      day: row.day,
      avg_cpu: Math.round(row.avg_cpu_pct * 10) / 10,
      max_cpu: Math.round(row.max_cpu_pct * 10) / 10,
      avg_mem: Math.round(row.avg_mem_used_mb),
      max_mem: Math.round(row.max_mem_used_mb),
      avg_disk: Math.round(row.avg_disk_used_gb * 10) / 10,
      max_disk: Math.round(row.max_disk_used_gb * 10) / 10,
    }));
  }, [history]);

  const cpuSeries = useMemo<StatsChartSeries[]>(
    () => [
      { key: "avg_cpu", label: "Average", color: PURPLE, latest: latestOf(chartData, "avg_cpu") },
      { key: "max_cpu", label: "Peak", color: PURPLE_LIGHT, latest: latestOf(chartData, "max_cpu") },
    ],
    [chartData]
  );
  const memSeries = useMemo<StatsChartSeries[]>(
    () => [
      { key: "avg_mem", label: "Average", color: PURPLE, latest: latestOf(chartData, "avg_mem") },
      { key: "max_mem", label: "Peak", color: PURPLE_LIGHT, latest: latestOf(chartData, "max_mem") },
    ],
    [chartData]
  );
  const diskSeries = useMemo<StatsChartSeries[]>(
    () => [
      { key: "avg_disk", label: "Average", color: PURPLE, latest: latestOf(chartData, "avg_disk") },
      { key: "max_disk", label: "Peak", color: PURPLE_LIGHT, latest: latestOf(chartData, "max_disk") },
    ],
    [chartData]
  );

  const hostChart =
    hostTab === "mem"
      ? { series: memSeries, data: chartData, unit: "MB" }
      : hostTab === "disk"
        ? { series: diskSeries, data: chartData, unit: "GB" }
        : { series: cpuSeries, data: chartData, unit: "%" };

  const infraCpu = useMemo(
    () => buildDailyInfraSeries(history?.infra ?? [], "cpu"),
    [history],
  );
  const infraMem = useMemo(
    () => buildDailyInfraSeries(history?.infra ?? [], "mem"),
    [history],
  );
  const projectCpu = useMemo(
    () => buildDailyProjectSeries(history?.projects ?? [], "cpu"),
    [history],
  );
  const projectMem = useMemo(
    () => buildDailyProjectSeries(history?.projects ?? [], "mem"),
    [history],
  );
  const projectVolume = useMemo(
    () => buildDailyProjectSeries(history?.projects ?? [], "volume"),
    [history],
  );

  const infraChart =
    infraTab === "mem"
      ? { series: infraMem.series, data: infraMem.data, unit: "MB" }
      : { series: infraCpu.series, data: infraCpu.data, unit: "%" };

  const projectChart =
    projectTab === "mem"
      ? { series: projectMem.series, data: projectMem.data, unit: "MB" }
      : projectTab === "volume"
        ? { series: projectVolume.series, data: projectVolume.data, unit: "GB" }
        : { series: projectCpu.series, data: projectCpu.data, unit: "%" };

  const projectTotals = useMemo(() => {
    const rows = overview?.projects ?? [];
    let cpu = 0;
    let mem = 0;
    let volume = 0;
    let containers = 0;
    let running = 0;
    for (const row of rows) {
      cpu += row.cpu_pct;
      mem += row.mem_used_bytes;
      volume += row.volume_bytes;
      containers += row.containers;
      running += row.running;
    }
    return { cpu, mem, volume, containers, running, projects: rows.length };
  }, [overview]);

  const infraServices = useMemo(() => {
    return [...(overview?.infra ?? [])].sort((a, b) =>
      (a.service || a.container_name).localeCompare(b.service || b.container_name),
    );
  }, [overview]);

  const infraTotals = useMemo(() => {
    let cpu = 0;
    let mem = 0;
    for (const service of infraServices) {
      cpu += service.cpu_pct;
      mem += service.mem_used_bytes;
    }
    return { cpu, mem };
  }, [infraServices]);

  if (token === null && overview === undefined) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <RefreshDouble className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  if (role !== "admin") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <RefreshDouble className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  const warmingUp = overview === null;
  const host = overview?.host;
  const memPct = host && host.mem_total_mb > 0 ? (host.mem_used_mb / host.mem_total_mb) * 100 : 0;
  const diskPct =
    host && host.disk_total_gb > 0 ? (host.disk_used_gb / host.disk_total_gb) * 100 : 0;
  const statusDot = !host
    ? "bg-muted-foreground"
    : overview?.deployer_online
      ? "bg-emerald-400"
      : "bg-amber-400";
  const statusLabel =
    overview === undefined
      ? "Loading stats"
      : warmingUp
        ? "Waiting for samples"
        : overview?.deployer_online
          ? "Deployer online"
          : "Deployer offline";
  const updatedLabel = lastUpdated
    ? lastUpdated.toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit" })
    : null;

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <AppSidebar active="stats" />
      <div className="flex min-h-screen min-w-0 flex-1 flex-col">
        <AppHeader title="Stats" description="Host, infrastructure and project resource usage." />
        <main className="flex-1 bg-background">
          <div className="mx-auto w-full max-w-6xl space-y-8 px-4 py-6 lg:px-6">
            {fetchError && (
              <div className="flex items-center justify-between gap-3 rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
                <span className="min-w-0 break-words">{fetchError}</span>
                <Button
                  variant="outline"
                  size="xs"
                  className="shrink-0"
                  onClick={() => void handleRefresh()}
                >
                  Retry
                </Button>
              </div>
            )}

            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="min-w-0">
                <div className="flex min-w-0 items-center gap-2">
                  <span className={cn("size-2 shrink-0 rounded-full", statusDot)} />
                  <h2 className="min-w-0 truncate text-sm font-medium">
                    {host?.hostname ?? "Host machine"}
                  </h2>
                </div>
                <p className="mt-1 text-xs text-muted-foreground">
                  <span className={cn(overview && !overview.deployer_online && "text-amber-400")}>
                    {statusLabel}
                  </span>
                  {overview ? (
                    <>
                      <span aria-hidden> · </span>
                      {overview.counts.projects} project{overview.counts.projects === 1 ? "" : "s"}
                      <span aria-hidden> · </span>
                      {overview.counts.users} user{overview.counts.users === 1 ? "" : "s"}
                    </>
                  ) : null}
                  {updatedLabel ? (
                    <>
                      <span aria-hidden> · </span>
                      Updated {updatedLabel}
                    </>
                  ) : null}
                </p>
              </div>

              <div className="flex items-center gap-2">
                <Select value={days} onValueChange={(value) => setDays(value ?? "7")}>
                  <SelectTrigger className="h-8 gap-1.5 border-border bg-transparent text-xs">
                    <SelectValue placeholder="Range" />
                  </SelectTrigger>
                  <SelectContent align="end">
                    <SelectItem value="7">Last 7 days</SelectItem>
                    <SelectItem value="14">Last 14 days</SelectItem>
                    <SelectItem value="30">Last 30 days</SelectItem>
                    <SelectItem value="90">Last 90 days</SelectItem>
                  </SelectContent>
                </Select>
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  aria-label="Refresh stats"
                  onClick={() => void handleRefresh()}
                  disabled={refreshing}
                >
                  <Refresh className={cn("h-3.5 w-3.5", refreshing && "animate-spin")} />
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    className="flex h-8 w-8 items-center justify-center rounded-md border border-border text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                    aria-label="Stats actions"
                  >
                    <MoreHoriz className="h-3.5 w-3.5" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="min-w-44">
                    <DropdownMenuItem onClick={() => void handleRefresh()}>
                      <Refresh className="h-3.5 w-3.5" />
                      Refresh data
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onClick={() => {
                        if (typeof navigator !== "undefined" && navigator.clipboard) {
                          void navigator.clipboard.writeText(window.location.href);
                        }
                      }}
                    >
                      <Copy className="h-3.5 w-3.5" />
                      Copy page URL
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem disabled>
                      <Clock className="h-3.5 w-3.5" />
                      Live sampling
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            </div>

            {warmingUp ? (
              <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center sm:py-28">
                <Clock className="h-6 w-6 text-muted-foreground" />
                <h3 className="mt-3 text-sm font-medium">Collecting samples</h3>
                <p className="mt-1 max-w-md text-xs text-muted-foreground">
                  The host collector records a sample every minute. This page will populate
                  automatically.
                </p>
              </div>
            ) : !overview || !host ? (
              <div className="space-y-4">
                <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
                  {[1, 2, 3, 4].map((i) => (
                    <Skeleton key={i} className="h-[108px] w-full rounded-lg" />
                  ))}
                </div>
                <Skeleton className="h-[380px] w-full rounded-lg" />
                <Skeleton className="h-[380px] w-full rounded-lg" />
              </div>
            ) : (
              <>
                <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
                  <StatCard
                    label="CPU"
                    value={`${host.cpu_usage_pct.toFixed(1)}%`}
                    progress={host.cpu_usage_pct}
                    detail={`Load ${host.cpu_load_1.toFixed(2)} · ${host.ncpu} cores`}
                  />
                  <StatCard
                    label="Memory"
                    value={fmtMb(host.mem_used_mb)}
                    progress={memPct}
                    detail={`${fmtPct(host.mem_used_mb, host.mem_total_mb)} of ${fmtMb(host.mem_total_mb)}`}
                  />
                  <StatCard
                    label="Disk"
                    value={fmtGb(host.disk_used_gb)}
                    progress={diskPct}
                    detail={`${fmtPct(host.disk_used_gb, host.disk_total_gb)} of ${fmtGb(host.disk_total_gb)}`}
                  />
                  <StatCard
                    label="Uptime"
                    value={formatUptime(host.uptime_seconds)}
                    detail="Since last boot"
                  />
                </div>

                <Panel
                  tabs={[
                    { id: "cpu", label: "CPU" },
                    { id: "mem", label: "Memory" },
                    { id: "disk", label: "Disk" },
                  ]}
                  active={hostTab}
                  onTabChange={setHostTab}
                  rightLabel={`Last ${days} days`}
                >
                  {!history ? (
                    <Skeleton className="h-[300px] w-full rounded-md" />
                  ) : hostChart.data.length === 0 ? (
                    <EmptyRows>No host samples in this range.</EmptyRows>
                  ) : (
                    <StatsAreaChart
                      series={hostChart.series}
                      data={hostChart.data}
                      xKey="day"
                      unit={hostChart.unit}
                      className="h-[300px]"
                      xTickFormatter={(v) => formatDay(v)}
                      yTickFormatter={(v) => `${v}`}
                    />
                  )}
                </Panel>

                <section className="space-y-4">
                  <SectionHeading
                    title="Projects"
                    description="Daily usage across project containers and named volumes."
                    aside={
                      <InlineStats
                        items={[
                          { label: "Projects", value: `${projectTotals.projects}` },
                          {
                            label: "Running",
                            value: `${projectTotals.running}/${projectTotals.containers}`,
                          },
                          { label: "CPU", value: `${projectTotals.cpu.toFixed(1)}%` },
                          { label: "Memory", value: fmtMb(projectTotals.mem / MIB) },
                          { label: "Storage", value: fmtGb(projectTotals.volume / GIB) },
                        ]}
                      />
                    }
                  />

                  <Panel
                    tabs={[
                      { id: "cpu", label: "CPU" },
                      { id: "mem", label: "Memory" },
                      { id: "volume", label: "Storage" },
                    ]}
                    active={projectTab}
                    onTabChange={setProjectTab}
                    rightLabel="By project"
                  >
                    {!history ? (
                      <Skeleton className="h-[300px] w-full rounded-md" />
                    ) : projectChart.data.length === 0 ? (
                      <EmptyRows>No project samples in this range.</EmptyRows>
                    ) : (
                      <StatsAreaChart
                        series={projectChart.series}
                        data={projectChart.data}
                        xKey="day"
                        unit={projectChart.unit}
                        stackType="stacked"
                        className="h-[300px]"
                        xTickFormatter={(v) => formatDay(v)}
                        yTickFormatter={(v) => `${v}`}
                      />
                    )}
                  </Panel>
                </section>

                <section className="space-y-4">
                  <SectionHeading
                    title="Infrastructure"
                    description={
                      overview.deployer_online
                        ? "TinyCloud services sampled every 30 seconds."
                        : "The deployer is offline; service values may be stale."
                    }
                    aside={
                      <InlineStats
                        items={[
                          { label: "Services", value: `${infraServices.length}` },
                          { label: "CPU", value: `${infraTotals.cpu.toFixed(1)}%` },
                          { label: "Memory", value: fmtMb(infraTotals.mem / MIB) },
                          {
                            label: "Storage",
                            value: fmtGb((overview.infra_volumes.bytes ?? 0) / GIB),
                          },
                        ]}
                      />
                    }
                  />

                  {infraServices.length === 0 ? (
                    <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-12 text-center">
                      <Clock className="h-5 w-5 text-muted-foreground" />
                      <p className="mt-2 text-sm font-medium">No infrastructure samples yet</p>
                      <p className="text-xs text-muted-foreground">
                        The deployer records them on its next sampling cycle.
                      </p>
                    </div>
                  ) : (
                    <>
                      <Panel
                        tabs={[
                          { id: "cpu", label: "CPU" },
                          { id: "mem", label: "Memory" },
                        ]}
                        active={infraTab}
                        onTabChange={setInfraTab}
                        rightLabel="By service"
                      >
                        {!history ? (
                          <Skeleton className="h-[300px] w-full rounded-md" />
                        ) : infraChart.data.length === 0 ? (
                          <EmptyRows>No infrastructure history in this range.</EmptyRows>
                        ) : (
                          <StatsAreaChart
                            series={infraChart.series}
                            data={infraChart.data}
                            xKey="day"
                            unit={infraChart.unit}
                            className="h-[300px]"
                            xTickFormatter={(v) => formatDay(v)}
                            yTickFormatter={(v) => `${v}`}
                          />
                        )}
                      </Panel>

                      <Panel
                        title="Services"
                        rightLabel={`${infraServices.length} container${infraServices.length === 1 ? "" : "s"}`}
                      >
                        <div className="px-2 pb-1">
                          <div className="grid grid-cols-[minmax(0,1fr)_72px_84px] gap-3 border-b border-border py-2 text-[11px] text-muted-foreground">
                            <span>Service</span>
                            <span className="text-right">CPU</span>
                            <span className="text-right">Memory</span>
                          </div>
                          <div className="divide-y divide-border">
                            {infraServices.map((container) => (
                              <div
                                key={container.container_id}
                                className="grid grid-cols-[minmax(0,1fr)_72px_84px] items-center gap-3 py-2.5"
                              >
                                <div className="min-w-0">
                                  <div className="flex min-w-0 items-center gap-2">
                                    <span
                                      className={cn(
                                        "size-1.5 shrink-0 rounded-full",
                                        serviceDotClass(container.status),
                                      )}
                                    />
                                    <p className="truncate text-[13px] font-medium">
                                      {container.service || container.container_name}
                                    </p>
                                  </div>
                                  <p className="mt-0.5 truncate pl-3.5 text-[11px] text-muted-foreground">
                                    {container.health
                                      ? `${container.status} · ${container.health}`
                                      : container.status}
                                  </p>
                                </div>
                                <span className="text-right text-xs tabular-nums">
                                  {container.cpu_pct.toFixed(1)}%
                                </span>
                                <span className="text-right text-xs tabular-nums text-muted-foreground">
                                  {fmtMb(container.mem_used_bytes / MIB)}
                                </span>
                              </div>
                            ))}
                          </div>
                        </div>
                      </Panel>
                    </>
                  )}
                </section>

                <MetricsSection
                  metrics={metrics}
                  error={metricsError}
                  onRetry={() => void loadMetrics()}
                />

                <p className="border-t border-border pt-4 text-[11px] text-muted-foreground">
                  Host samples every 60 seconds, services every 30 seconds. History is retained for
                  90 days. Runtime metrics are live and refresh with this page.
                </p>
              </>
            )}
          </div>
        </main>
      </div>
    </div>
  );
}
