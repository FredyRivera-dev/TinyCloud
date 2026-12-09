"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { useAuthStore } from "@/lib/auth-store";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { ProjectAvatar } from "@/components/projects/ProjectAvatar";
import {
  getProjectAnalytics,
  type ProjectAnalytics,
  type ProjectAnalyticsBreakdown,
  type ProjectAnalyticsStatus,
} from "@/lib/api";
import { StatsAreaChart, type StatsChartSeries } from "@/components/stats/StatsAreaChart";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { usePolling } from "@/hooks/usePolling";
import { formatBytes } from "@/lib/format";
import { cn } from "@/lib/utils";
import {
  Calendar,
  Copy,
  GraphUp,
  MoreHoriz,
  OpenInWindow,
  Refresh,
  WarningTriangle,
} from "iconoir-react";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { RANGE_OPTIONS, formatBucket, formatNumber } from "./utils";

const ACCENT = "#8b5cf6";

type Props = {
  projectId: string;
};

type Tone = "neutral" | "success" | "warning" | "danger" | "info";

const CHIP_TONES: Record<Tone, string> = {
  neutral: "bg-muted/60 text-muted-foreground",
  success: "bg-emerald-500/15 text-emerald-400",
  warning: "bg-amber-500/15 text-amber-400",
  danger: "bg-red-500/15 text-red-400",
  info: "bg-sky-500/15 text-sky-400",
};

const REGION_NAMES =
  typeof Intl !== "undefined" && "DisplayNames" in Intl
    ? new Intl.DisplayNames(["en"], { type: "region" })
    : null;

function Chip({ children, tone = "neutral" }: { children: React.ReactNode; tone?: Tone }) {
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

function Metric({
  label,
  value,
  chip,
  tone,
}: {
  label: string;
  value: string;
  chip?: React.ReactNode;
  tone?: Tone;
}) {
  return (
    <div className="px-4 py-4 sm:px-5">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <div className="mt-1.5 flex items-baseline gap-2">
        <p className="text-2xl font-semibold tracking-tight tabular-nums sm:text-[28px]">{value}</p>
        {chip ? <Chip tone={tone}>{chip}</Chip> : null}
      </div>
    </div>
  );
}

function TabButton({
  active,
  onClick,
  children,
}: {
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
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

function Panel({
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
  rightLabel: string;
  children: React.ReactNode;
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
          <h3 className="pb-2.5 text-xs font-medium">{title}</h3>
        )}
        <span className="shrink-0 pb-2.5 text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
          {rightLabel}
        </span>
      </div>
      <div className="flex-1 p-2">{children}</div>
    </section>
  );
}

function EmptyRows({ children }: { children: React.ReactNode }) {
  return (
    <p className="flex min-h-[150px] items-center justify-center px-4 text-center text-xs text-muted-foreground">
      {children}
    </p>
  );
}

function ShareRows({
  items,
  total,
  percent,
  renderName,
  href,
  empty,
}: {
  items: ProjectAnalyticsBreakdown[];
  total: number;
  percent?: boolean;
  renderName?: (item: ProjectAnalyticsBreakdown) => React.ReactNode;
  href?: boolean;
  empty: string;
}) {
  if (items.length === 0) return <EmptyRows>{empty}</EmptyRows>;
  const denominator = total > 0 ? total : 1;
  return (
    <ul>
      {items.map((item) => {
        const share = Math.min(100, (item.requests / denominator) * 100);
        const name = renderName ? (
          renderName(item)
        ) : (
          <span className="truncate font-mono text-xs" title={item.name}>
            {item.name}
          </span>
        );
        return (
          <li
            key={item.name}
            className="flex items-center gap-3 rounded-md px-2.5 py-[7px] transition-colors hover:bg-muted/50"
            title={`${formatNumber(item.requests)} requests`}
          >
            <div className="min-w-0 flex-1 truncate text-[13px]">
              {href ? (
                <a
                  href={`https://${item.name}`}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex max-w-full items-center gap-1 hover:underline"
                >
                  <span className="truncate">{item.name}</span>
                  <OpenInWindow className="h-3 w-3 shrink-0 text-muted-foreground" />
                </a>
              ) : (
                name
              )}
            </div>
            {percent ? (
              <span className="shrink-0 rounded bg-muted/50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-foreground/80">
                {share.toFixed(0)}%
              </span>
            ) : (
              <span className="shrink-0 text-xs font-medium tabular-nums">
                {formatNumber(item.requests)}
              </span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function statusDotClass(status: number): string {
  if (status >= 500) return "bg-red-400";
  if (status >= 400) return "bg-amber-400";
  if (status >= 300) return "bg-sky-400";
  if (status >= 200) return "bg-emerald-400";
  return "bg-muted-foreground";
}

function StatusRows({ items, total }: { items: ProjectAnalyticsStatus[]; total: number }) {
  if (items.length === 0) return <EmptyRows>No status data in this range.</EmptyRows>;
  const denominator = total > 0 ? total : 1;
  return (
    <ul>
      {items.map((item) => {
        const share = Math.min(100, (item.requests / denominator) * 100);
        return (
          <li
            key={item.status}
            className="flex items-center gap-3 rounded-md px-2.5 py-[7px] transition-colors hover:bg-muted/50"
            title={`${formatNumber(item.requests)} requests`}
          >
            <span className={cn("size-1.5 shrink-0 rounded-full", statusDotClass(item.status))} />
            <span className="min-w-0 flex-1 font-mono text-xs">{item.status}</span>
            <span className="shrink-0 text-[10px] font-medium tabular-nums text-muted-foreground">
              {share.toFixed(0)}%
            </span>
            <span className="w-14 shrink-0 text-right text-xs font-medium tabular-nums">
              {formatNumber(item.requests)}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function cacheDotClass(value: string): string {
  switch (value.toLowerCase()) {
    case "hit":
      return "bg-emerald-400";
    case "miss":
      return "bg-amber-400";
    case "expired":
    case "stale":
      return "bg-orange-400";
    case "dynamic":
    case "bypass":
    case "revalidated":
      return "bg-sky-400";
    default:
      return "bg-muted-foreground";
  }
}

function cacheLabel(value: string): string {
  if (!value) return "Unknown";
  return value.charAt(0).toUpperCase() + value.slice(1).toLowerCase();
}

function CacheRows({ items, total }: { items: ProjectAnalyticsBreakdown[]; total: number }) {
  if (items.length === 0) return <EmptyRows>No cache data in this range.</EmptyRows>;
  const denominator = total > 0 ? total : 1;
  return (
    <ul>
      {items.map((item) => {
        const share = Math.min(100, (item.requests / denominator) * 100);
        return (
          <li
            key={item.name}
            className="flex items-center gap-3 rounded-md px-2.5 py-[7px] transition-colors hover:bg-muted/50"
            title={`${formatNumber(item.requests)} requests`}
          >
            <span className={cn("size-1.5 shrink-0 rounded-full", cacheDotClass(item.name))} />
            <span className="min-w-0 flex-1 truncate text-[13px]">{cacheLabel(item.name)}</span>
            <span className="shrink-0 rounded bg-muted/50 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-foreground/80">
              {share.toFixed(0)}%
            </span>
          </li>
        );
      })}
    </ul>
  );
}

function countryName(code: string): string {
  const value = code.trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(value)) return code || "Unknown";
  try {
    return REGION_NAMES?.of(value) ?? value;
  } catch {
    return value;
  }
}

function countryFlag(code: string): string {
  const value = code.trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(value)) return "🌐";
  return String.fromCodePoint(
    ...Array.from(value).map((char) => 0x1f1e6 + char.charCodeAt(0) - 65),
  );
}

function countryLabel(item: ProjectAnalyticsBreakdown): React.ReactNode {
  return (
    <span className="flex min-w-0 items-center gap-2">
      <span className="text-sm leading-none" aria-hidden>
        {countryFlag(item.name)}
      </span>
      <span className="truncate">{countryName(item.name)}</span>
    </span>
  );
}

function simpleLabel(item: ProjectAnalyticsBreakdown): React.ReactNode {
  return <span className="truncate">{item.name || "Unknown"}</span>;
}

function deviceLabel(item: ProjectAnalyticsBreakdown): React.ReactNode {
  return <span className="truncate capitalize">{item.name || "Unknown"}</span>;
}

export function ProjectAnalyticsPanel({ projectId }: Props) {
  const { overview } = useLoadedProject();
  const token = useAuthStore((state) => state.token);
  const [days, setDays] = useState("7");
  const [analytics, setAnalytics] = useState<ProjectAnalytics | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [mainTab, setMainTab] = useState("paths");
  const [secondaryTab, setSecondaryTab] = useState("status");
  const [clientTab, setClientTab] = useState("devices");

  const load = useCallback(async () => {
    try {
      const next = await getProjectAnalytics(projectId, Number(days));
      setAnalytics(next);
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Could not load analytics";
      if (!message.includes("Invalid or expired token")) setError(message);
    } finally {
      setLoading(false);
    }
  }, [projectId, days]);

  useEffect(() => {
    if (!token) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setLoading(true);
    setAnalytics(null);
    void load();
  }, [token, load]);

  usePolling(load, 60_000, !!token);

  const hosts = useMemo(
    () => Array.from(new Set(overview.domains.map((domain) => domain.hostname))).sort(),
    [overview.domains],
  );

  const primaryHost = analytics?.hosts[0]?.name ?? hosts[0] ?? null;

  const chartData = useMemo(
    () =>
      (analytics?.series ?? []).map((point) => ({
        time: point.time,
        requests: point.requests,
      })),
    [analytics],
  );

  const chartSeries = useMemo<StatsChartSeries[]>(
    () => [
      {
        key: "requests",
        label: "Requests",
        color: ACCENT,
        latest: analytics?.totals.requests ?? 0,
      },
    ],
    [analytics],
  );

  const totals = analytics?.totals;
  const errorCount = (totals?.errors_4xx ?? 0) + (totals?.errors_5xx ?? 0);
  const errorRate = totals && totals.requests > 0 ? (errorCount / totals.requests) * 100 : 0;
  const hasTraffic = (totals?.requests ?? 0) > 0;
  const rangeLabel =
    RANGE_OPTIONS.find((option) => option.value === days)?.label ?? "Selected range";
  const errorTone: Tone = errorRate >= 5 ? "danger" : errorRate >= 1 ? "warning" : "success";

  if (hosts.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
        <GraphUp className="h-6 w-6 text-muted-foreground" />
        <p className="mt-3 text-sm font-medium">No domains linked yet</p>
        <p className="mt-1 max-w-md text-xs text-muted-foreground">
          Analytics appears after the first deployment creates a public route for this project.
        </p>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2">
          <div className="relative shrink-0">
            <ProjectAvatar seed={overview.project.id} size={28} />
            <span className="absolute -right-0.5 -bottom-0.5 size-2.5 rounded-full border-2 border-black bg-emerald-400" />
          </div>
          {primaryHost ? (
            <a
              href={`https://${primaryHost}`}
              target="_blank"
              rel="noreferrer"
              className="inline-flex min-w-0 items-center gap-1.5 text-sm font-medium hover:underline"
            >
              <span className="truncate">{primaryHost}</span>
              <OpenInWindow className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
            </a>
          ) : (
            <span className="text-sm font-medium">All hostnames</span>
          )}
          <span className="text-xs text-muted-foreground">·</span>
          <span className="whitespace-nowrap text-xs text-muted-foreground">
            {hosts.length} hostname{hosts.length === 1 ? "" : "s"}
          </span>
        </div>

        <div className="flex items-center gap-2">
          <span className="hidden items-center gap-1.5 rounded-md border border-border bg-muted/30 px-2 py-1 text-[11px] font-medium text-muted-foreground sm:inline-flex">
            <span className="size-1.5 rounded-full bg-emerald-400" />
            Production
          </span>
          <Select value={days} onValueChange={(value) => setDays(value ?? "7")}>
            <SelectTrigger className="h-8 gap-1.5 border-border bg-transparent text-xs">
              <Calendar className="h-3.5 w-3.5 text-muted-foreground" />
              <SelectValue placeholder="Range" />
            </SelectTrigger>
            <SelectContent align="end">
              {RANGE_OPTIONS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button
            type="button"
            variant="outline"
            size="icon-sm"
            aria-label="Refresh analytics"
            onClick={() => void load()}
            disabled={loading}
          >
            <Refresh className={cn("h-3.5 w-3.5", loading && "animate-spin")} />
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger
              className="flex h-8 w-8 items-center justify-center rounded-md border border-border text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
              aria-label="Analytics actions"
            >
              <MoreHoriz className="h-3.5 w-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-44">
              <DropdownMenuItem onClick={() => void load()}>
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
                <GraphUp className="h-3.5 w-3.5" />
                Adaptive dataset
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>

      {(analytics?.warnings ?? []).length > 0 && (
        <div className="space-y-2 rounded-lg border border-amber-500/20 bg-amber-500/[0.06] px-4 py-3 text-xs text-amber-300">
          {(analytics?.warnings ?? []).map((warning) => (
            <p key={warning} className="flex items-start gap-2">
              <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span className="break-words">{warning}</span>
            </p>
          ))}
        </div>
      )}

      {error ? (
        <div className="rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {error}
        </div>
      ) : loading && !analytics ? (
        <div className="space-y-4">
          <Skeleton className="h-[430px] w-full rounded-lg" />
          <div className="grid gap-4 lg:grid-cols-2">
            <Skeleton className="h-64 w-full rounded-lg" />
            <Skeleton className="h-64 w-full rounded-lg" />
          </div>
        </div>
      ) : analytics ? (
        <>
          <section className="overflow-hidden rounded-lg border border-border bg-black">
            <div className="grid grid-cols-2 divide-x divide-y divide-border lg:grid-cols-4 lg:divide-y-0">
              <Metric
                label="Visits"
                value={formatNumber(analytics.totals.visits)}
                chip="approx. sessions"
              />
              <Metric
                label="Requests"
                value={formatNumber(analytics.totals.requests)}
                chip={rangeLabel}
              />
              <Metric
                label="Error rate"
                value={`${errorRate.toFixed(errorRate >= 10 ? 0 : 1)}%`}
                chip={errorCount > 0 ? `${formatNumber(errorCount)} errors` : "no errors"}
                tone={errorCount > 0 ? errorTone : "success"}
              />
              <Metric
                label="Data transferred"
                value={formatBytes(analytics.totals.bytes)}
                chip="edge bytes"
              />
            </div>

            <div className="border-t border-border px-3 py-3 sm:px-5 sm:py-4">
              {hasTraffic ? (
                <StatsAreaChart
                  hideHeader
                  series={chartSeries}
                  data={chartData}
                  xKey="time"
                  xTickFormatter={(value) => formatBucket(value, analytics.days)}
                  yTickFormatter={(value) => formatNumber(value)}
                  className="h-[280px] sm:h-[320px]"
                />
              ) : (
                <div className="flex h-[280px] flex-col items-center justify-center text-center sm:h-[320px]">
                  <GraphUp className="h-5 w-5 text-muted-foreground" />
                  <p className="mt-2 text-sm font-medium">No traffic in this range</p>
                  <p className="mt-1 max-w-sm text-xs text-muted-foreground">
                    Cloudflare starts reporting requests after the domain receives its first
                    visitors.
                  </p>
                </div>
              )}
            </div>
          </section>

          <div className="grid gap-4 lg:grid-cols-2">
            <Panel
              tabs={[
                { id: "paths", label: "Paths" },
                { id: "hosts", label: "Hostnames" },
              ]}
              active={mainTab}
              onTabChange={setMainTab}
              rightLabel="Requests"
            >
              {mainTab === "paths" ? (
                <ShareRows
                  items={analytics.top_paths}
                  total={analytics.totals.requests}
                  empty="No request paths in this range."
                />
              ) : (
                <ShareRows
                  items={analytics.hosts}
                  total={analytics.totals.requests}
                  href
                  empty="No hostnames have received traffic in this range."
                />
              )}
            </Panel>

            <Panel
              tabs={[
                { id: "status", label: "Status" },
                { id: "cache", label: "Cache" },
              ]}
              active={secondaryTab}
              onTabChange={setSecondaryTab}
              rightLabel="Requests"
            >
              {secondaryTab === "status" ? (
                <StatusRows items={analytics.statuses} total={analytics.totals.requests} />
              ) : (
                <CacheRows items={analytics.cache} total={analytics.totals.requests} />
              )}
            </Panel>
          </div>

          <div className="grid gap-4 md:grid-cols-3">
            <Panel title="Countries" rightLabel="Requests">
              <ShareRows
                items={analytics.countries}
                total={analytics.totals.requests}
                percent
                renderName={countryLabel}
                empty="No country data in this range."
              />
            </Panel>

            <Panel
              tabs={[
                { id: "devices", label: "Devices" },
                { id: "browsers", label: "Browsers" },
              ]}
              active={clientTab}
              onTabChange={setClientTab}
              rightLabel="Requests"
            >
              {clientTab === "devices" ? (
                <ShareRows
                  items={analytics.devices}
                  total={analytics.totals.requests}
                  percent
                  renderName={deviceLabel}
                  empty="No device data in this range."
                />
              ) : (
                <ShareRows
                  items={analytics.browsers}
                  total={analytics.totals.requests}
                  percent
                  renderName={simpleLabel}
                  empty="No browser data in this range."
                />
              )}
            </Panel>

            <Panel title="Operating Systems" rightLabel="Requests">
              <ShareRows
                items={analytics.operating_systems}
                total={analytics.totals.requests}
                percent
                renderName={simpleLabel}
                empty="No operating system data in this range."
              />
            </Panel>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 pt-1 text-[11px] text-muted-foreground">
            <span>
              Updated{" "}
              {new Date(analytics.generated_at).toLocaleString("en-US", {
                month: "short",
                day: "numeric",
                hour: "numeric",
                minute: "2-digit",
              })}
              . Cached for one minute.
            </span>
            <span>Sampled estimates from Cloudflare</span>
          </div>
        </>
      ) : null}
    </div>
  );
}
