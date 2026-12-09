"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useAuthStore } from "@/lib/auth-store";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import {
  getProjectRequests,
  type ProjectRequestEntry,
  type ProjectRequests,
} from "@/lib/api";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { usePolling } from "@/hooks/usePolling";
import { formatDateTime } from "@/lib/format";
import { cn } from "@/lib/utils";
import {
  Clock,
  Download,
  Filter,
  Page,
  Refresh,
  Search,
  WarningTriangle,
  Xmark,
} from "iconoir-react";
import { RANGE_OPTIONS, formatNumber } from "./utils";

const METHODS = ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"] as const;
const LIMITS = ["50", "100", "200"] as const;

const STATUS_OPTIONS = [
  { value: "all", label: "All statuses", dot: "bg-muted-foreground/40" },
  { value: "2xx", label: "2xx success", dot: "bg-emerald-400" },
  { value: "3xx", label: "3xx redirect", dot: "bg-sky-400" },
  { value: "4xx", label: "4xx client error", dot: "bg-amber-400" },
  { value: "5xx", label: "5xx server error", dot: "bg-red-400" },
] as const;

type Props = {
  projectId: string;
};

function statusTextClass(status: number): string {
  if (status >= 500) return "text-red-400";
  if (status >= 400) return "text-amber-400";
  if (status >= 300) return "text-sky-400";
  if (status >= 200) return "text-emerald-400";
  return "text-muted-foreground";
}

function cacheTextClass(value: string): string {
  switch (value.toLowerCase()) {
    case "hit":
      return "border-emerald-500/20 bg-emerald-500/10 text-emerald-300";
    case "miss":
      return "border-amber-500/20 bg-amber-500/10 text-amber-300";
    case "expired":
    case "stale":
      return "border-orange-500/20 bg-orange-500/10 text-orange-300";
    case "dynamic":
    case "bypass":
    case "revalidated":
      return "border-sky-500/20 bg-sky-500/10 text-sky-300";
    default:
      return "border-border bg-muted/40 text-muted-foreground";
  }
}

function requestTarget(entry: ProjectRequestEntry): string {
  const query = entry.query.replace(/^\?/, "");
  return query ? `${entry.path}?${query}` : entry.path;
}

function shortTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date
    .toLocaleString("en-US", {
      month: "short",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
    })
    .replace(",", "")
    .toUpperCase();
}

function timelineLabel(value: number, days: number): string {
  const date = new Date(value);
  if (days === 1) {
    return date.toLocaleTimeString("en-US", { hour: "2-digit", minute: "2-digit", hour12: false });
  }
  return date.toLocaleDateString("en-US", { month: "short", day: "numeric" });
}

function buildTimeline(items: ProjectRequestEntry[], start: number, end: number, days: number) {
  const count = days === 1 ? 48 : days === 7 ? 56 : 60;
  const span = Math.max(1, end - start);
  const buckets = Array.from(
    { length: count },
    () => ({ total: 0, clientErrors: 0, serverErrors: 0 }),
  );
  for (const item of items) {
    const time = new Date(item.time).getTime();
    if (Number.isNaN(time) || time < start || time > end) continue;
    const index = Math.min(count - 1, Math.max(0, Math.floor(((time - start) / span) * count)));
    buckets[index].total += 1;
    if (item.status >= 500) buckets[index].serverErrors += 1;
    else if (item.status >= 400) buckets[index].clientErrors += 1;
  }
  return { buckets, max: Math.max(1, ...buckets.map((bucket) => bucket.total)) };
}

function timelineBarClass(bucket: { serverErrors: number; clientErrors: number }): string {
  if (bucket.serverErrors > 0) return "bg-red-400/60";
  if (bucket.clientErrors > 0) return "bg-amber-400/50";
  return "bg-violet-500/40";
}

function Detail({
  label,
  children,
  className,
}: {
  label: string;
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("min-w-0 space-y-1", className)}>
      <p className="text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
        {label}
      </p>
      <div className="break-words text-sm">{children}</div>
    </div>
  );
}

function RequestDialog({
  entry,
  open,
  onOpenChange,
}: {
  entry: ProjectRequestEntry | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle className="break-all pr-6 font-mono text-sm">
            {entry ? requestTarget(entry) : "Request"}
          </DialogTitle>
          <DialogDescription>
            {entry ? `${entry.method} ${entry.host} at ${formatDateTime(entry.time)}` : ""}
          </DialogDescription>
        </DialogHeader>
        {entry && (
          <div className="grid grid-cols-2 gap-4">
            <Detail label="Status">
              <span className={cn("font-mono text-sm font-medium", statusTextClass(entry.status))}>
                {entry.status || "-"}
              </span>
            </Detail>
            <Detail label="Duration">
              {entry.duration_ms > 0 ? `${Math.round(entry.duration_ms)} ms` : "Not reported"}
            </Detail>
            <Detail label="Client IP">
              <span className="font-mono text-xs">{entry.ip || "-"}</span>
            </Detail>
            <Detail label="Country">{entry.country || "Unknown"}</Detail>
            <Detail label="Device">{entry.device || "Unknown"}</Detail>
            <Detail label="Browser">{entry.browser || "Unknown"}</Detail>
            <Detail label="Operating system">{entry.os || "Unknown"}</Detail>
            <Detail label="Cache">{entry.cache_status || "-"}</Detail>
            <Detail label="Method">
              <span className="font-mono text-xs">{entry.method || "-"}</span>
            </Detail>
            <Detail label="Hostname">
              <span className="font-mono text-xs">{entry.host || "-"}</span>
            </Detail>
            <Detail label="User agent" className="col-span-2">
              <span className="break-all text-xs text-muted-foreground">
                {entry.user_agent || "-"}
              </span>
            </Detail>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

type FilterProps = {
  days: string;
  onDaysChange: (value: string) => void;
  hosts: string[];
  host: string;
  onHostChange: (value: string) => void;
  method: string;
  onMethodChange: (value: string) => void;
  status: string;
  onStatusChange: (value: string) => void;
  limit: string;
  onLimitChange: (value: string) => void;
  hasFilters: boolean;
  onClear: () => void;
};

function Filters({
  days,
  onDaysChange,
  hosts,
  host,
  onHostChange,
  method,
  onMethodChange,
  status,
  onStatusChange,
  limit,
  onLimitChange,
  hasFilters,
  onClear,
}: FilterProps) {
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2 px-2.5 py-2">
        <Page className="h-3.5 w-3.5 text-muted-foreground" />
        <span className="text-xs font-medium">Request Logs</span>
      </div>

      <div className="flex items-center justify-between">
        <span className="flex items-center gap-1.5 text-xs font-medium">
          <Filter className="h-3.5 w-3.5 text-muted-foreground" />
          Filters
        </span>
        {hasFilters && (
          <button
            type="button"
            onClick={onClear}
            className="text-[10px] text-muted-foreground transition-colors hover:text-foreground"
          >
            Reset
          </button>
        )}
      </div>

      <div className="space-y-1.5">
        <p className="text-[11px] font-medium text-muted-foreground">Timeline</p>
        <Select value={days} onValueChange={(value) => onDaysChange(value ?? "1")}>
          <SelectTrigger className="h-8 w-full justify-between border-border/70 bg-transparent text-xs">
            <Clock className="h-3.5 w-3.5 text-muted-foreground" />
            <SelectValue placeholder="Range" />
          </SelectTrigger>
          <SelectContent>
            {RANGE_OPTIONS.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="space-y-1.5">
        <p className="text-[11px] font-medium text-muted-foreground">Status</p>
        <div className="space-y-0.5">
          {STATUS_OPTIONS.map((option) => (
            <button
              key={option.value}
              type="button"
              onClick={() => onStatusChange(option.value)}
              className={cn(
                "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs transition-colors",
                status === option.value
                  ? "bg-muted font-medium text-foreground"
                  : "text-muted-foreground hover:bg-muted/40 hover:text-foreground",
              )}
            >
              <span className={cn("size-1.5 shrink-0 rounded-full", option.dot)} />
              {option.label}
            </button>
          ))}
        </div>
      </div>

      <div className="space-y-1.5">
        <p className="text-[11px] font-medium text-muted-foreground">Method</p>
        <Select value={method} onValueChange={(value) => onMethodChange(value ?? "all")}>
          <SelectTrigger className="h-8 w-full justify-between border-border/70 bg-transparent text-xs">
            <SelectValue placeholder="All methods" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All methods</SelectItem>
            {METHODS.map((item) => (
              <SelectItem key={item} value={item}>
                {item}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="space-y-1.5">
        <p className="text-[11px] font-medium text-muted-foreground">Hostname</p>
        <Select value={host} onValueChange={(value) => onHostChange(value ?? "all")}>
          <SelectTrigger className="h-8 w-full justify-between border-border/70 bg-transparent text-xs">
            <SelectValue placeholder="All hostnames" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">All hostnames</SelectItem>
            {hosts.map((hostname) => (
              <SelectItem key={hostname} value={hostname}>
                {hostname}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <div className="space-y-1.5">
        <p className="text-[11px] font-medium text-muted-foreground">Rows</p>
        <Select value={limit} onValueChange={(value) => onLimitChange(value ?? "100")}>
          <SelectTrigger className="h-8 w-full justify-between border-border/70 bg-transparent text-xs">
            <SelectValue placeholder="100" />
          </SelectTrigger>
          <SelectContent>
            {LIMITS.map((item) => (
              <SelectItem key={item} value={item}>
                {item}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  );
}

export function ProjectRequestsPanel({ projectId }: Props) {
  const { overview } = useLoadedProject();
  const token = useAuthStore((state) => state.token);
  const [days, setDays] = useState("1");
  const [host, setHost] = useState("all");
  const [method, setMethod] = useState("all");
  const [status, setStatus] = useState("all");
  const [limit, setLimit] = useState("100");
  const [pathInput, setPathInput] = useState("");
  const [path, setPath] = useState("");
  const [live, setLive] = useState(true);
  const [requests, setRequests] = useState<ProjectRequests | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<ProjectRequestEntry | null>(null);
  const searchTimer = useRef<number | null>(null);

  const hosts = useMemo(
    () => Array.from(new Set(overview.domains.map((domain) => domain.hostname))).sort(),
    [overview.domains],
  );

  const load = useCallback(async () => {
    try {
      const next = await getProjectRequests(projectId, {
        days: Number(days),
        limit: Number(limit),
        host: host === "all" ? undefined : host,
        method: method === "all" ? undefined : method,
        status: status === "all" ? undefined : status,
        path: path || undefined,
      });
      setRequests(next);
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Could not load requests";
      if (!message.includes("Invalid or expired token")) setError(message);
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, [days, host, limit, method, path, projectId, status]);

  useEffect(() => {
    if (!token) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setLoading(true);
    void load();
  }, [token, load]);

  useEffect(() => {
    return () => {
      if (searchTimer.current) window.clearTimeout(searchTimer.current);
    };
  }, []);

  usePolling(load, 30_000, !!token && live);

  function handlePathChange(value: string) {
    setPathInput(value);
    if (searchTimer.current) window.clearTimeout(searchTimer.current);
    searchTimer.current = window.setTimeout(() => setPath(value.trim()), 450);
  }

  function applyPath(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (searchTimer.current) window.clearTimeout(searchTimer.current);
    setPath(pathInput.trim());
  }

  function clearPath() {
    setPathInput("");
    setPath("");
    if (searchTimer.current) window.clearTimeout(searchTimer.current);
  }

  function clearFilters() {
    setHost("all");
    setMethod("all");
    setStatus("all");
    clearPath();
    setLimit("100");
  }

  function downloadCsv() {
    if (!requests || requests.requests.length === 0) return;
    const header = [
      "time",
      "status",
      "method",
      "host",
      "path",
      "query",
      "duration_ms",
      "country",
      "cache_status",
      "ip",
      "user_agent",
    ];
    const escape = (value: unknown) => `"${String(value ?? "").replace(/"/g, '""')}"`;
    const lines = [
      header.join(","),
      ...requests.requests.map((entry) =>
        [
          entry.time,
          entry.status,
          entry.method,
          entry.host,
          entry.path,
          entry.query,
          entry.duration_ms,
          entry.country,
          entry.cache_status,
          entry.ip,
          entry.user_agent,
        ]
          .map(escape)
          .join(","),
      ),
    ];
    const blob = new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8;" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `requests-${days}d.csv`;
    link.click();
    URL.revokeObjectURL(url);
  }

  const hasFilters =
    host !== "all" || method !== "all" || status !== "all" || path !== "" || limit !== "100";
  const hasDomains = hosts.length > 0;
  const rowLimit = Number(limit);

  const timeline = useMemo(() => {
    const end = requests ? new Date(requests.generated_at).getTime() : 0;
    const span = Number(days) * 24 * 60 * 60 * 1000;
    const start = end - span;
    const { buckets, max } = buildTimeline(requests?.requests ?? [], start, end, Number(days));
    return { start, end, buckets, max };
  }, [days, requests]);

  if (!hasDomains) {
    return (
      <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
        <Search className="h-6 w-6 text-muted-foreground" />
        <p className="mt-3 text-sm font-medium">No domains linked yet</p>
        <p className="mt-1 max-w-md text-xs text-muted-foreground">
          Request logs appear after the first deployment creates a public route for this project.
        </p>
      </div>
    );
  }

  const filterProps: FilterProps = {
    days,
    onDaysChange: setDays,
    hosts,
    host,
    onHostChange: setHost,
    method,
    onMethodChange: setMethod,
    status,
    onStatusChange: setStatus,
    limit,
    onLimitChange: setLimit,
    hasFilters,
    onClear: clearFilters,
  };

  return (
    <div className="overflow-hidden">
      <div className="grid lg:grid-cols-[220px_minmax(0,1fr)]">
        <details className="border-b border-border/60 lg:hidden">
          <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-3 text-xs font-medium">
            <Filter className="h-3.5 w-3.5 text-muted-foreground" />
            Filters
            {hasFilters && <span className="size-1.5 rounded-full bg-sky-400" />}
          </summary>
          <div className="border-t border-border/60 p-3">
            <Filters {...filterProps} />
          </div>
        </details>

        <aside className="hidden border-r border-border/60 p-3 pt-0 pb-0 pl-0 lg:block">
          <Filters {...filterProps} />
        </aside>

        <div className="min-w-0" aria-busy={loading}>
          <div className="space-y-3 border-b border-border/60 p-3 pt-0">
            <div className="flex items-center gap-2">
              <form onSubmit={applyPath} className="relative min-w-0 flex-1">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={pathInput}
                  onChange={(event) => handlePathChange(event.target.value)}
                  placeholder="Search request paths..."
                  className="h-8 w-full border-border/70 bg-transparent pr-16 pl-8 font-mono text-xs"
                  aria-label="Search request paths"
                />
                {pathInput ? (
                  <button
                    type="button"
                    onClick={clearPath}
                    aria-label="Clear search"
                    className="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground"
                  >
                    <Xmark className="h-3 w-3" />
                  </button>
                ) : (
                  <span className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 text-[10px] text-muted-foreground">
                    enter
                  </span>
                )}
              </form>

              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setLive((value) => !value)}
                aria-pressed={live}
                className={cn(
                  "gap-1.5 border-border bg-transparent text-xs",
                  live && "border-emerald-500/25 text-emerald-300",
                )}
              >
                <span
                  className={cn(
                    "size-1.5 rounded-full",
                    live ? "animate-pulse bg-emerald-400" : "bg-muted-foreground",
                  )}
                />
                Live
              </Button>

              <Button
                type="button"
                variant="outline"
                size="icon-sm"
                aria-label="Refresh requests"
                onClick={() => {
                  setRefreshing(true);
                  void load();
                }}
                disabled={refreshing}
                className="border-border bg-transparent"
              >
                <Refresh className={cn("h-3.5 w-3.5", refreshing && "animate-spin")} />
              </Button>

              <Button
                type="button"
                variant="outline"
                size="icon-sm"
                aria-label="Download requests as CSV"
                onClick={downloadCsv}
                disabled={!requests || requests.requests.length === 0}
                className="border-border bg-transparent"
              >
                <Download className="h-3.5 w-3.5" />
              </Button>
            </div>

            <div className="flex items-center justify-between gap-2">
              <div
                className="flex flex-1 items-end gap-px overflow-hidden"
                role="img"
                aria-label="Request activity timeline"
              >
                {timeline.buckets.map((bucket, index) => {
                  const errorCount = bucket.clientErrors + bucket.serverErrors;
                  return (
                    <span
                      key={index}
                      title={`${bucket.total} sampled request${bucket.total === 1 ? "" : "s"}${
                        errorCount > 0 ? `, ${errorCount} error${errorCount === 1 ? "" : "s"}` : ""
                      }`}
                      className={cn(
                        "min-w-px flex-1 rounded-[1px]",
                        timelineBarClass(bucket),
                      )}
                      style={{ height: `${Math.max(2, (bucket.total / timeline.max) * 28)}px` }}
                    />
                  );
                })}
              </div>
              <span
                className="shrink-0 text-[10px] text-muted-foreground"
                title="Histogram built from the sampled rows shown below"
              >
                Sampled rows
              </span>
            </div>

            <div className="flex items-center justify-between text-[10px] text-muted-foreground">
              {timeline.end > 0 ? (
                <>
                  <span>{timelineLabel(timeline.start, Number(days))}</span>
                  <span>{timelineLabel(timeline.end, Number(days))}</span>
                </>
              ) : (
                <span>Waiting for logs</span>
              )}
            </div>
          </div>

          {error ? (
            <div className="m-4 rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
              {error}
            </div>
          ) : loading && !requests ? (
            <div className="p-4">
              <Skeleton className="h-80 w-full" />
            </div>
          ) : requests ? (
            <>
              {(requests.warnings ?? []).length > 0 && (
                <div className="m-4 space-y-2 rounded-lg border border-amber-500/20 bg-amber-500/[0.06] px-4 py-3 text-xs text-amber-300">
                  {(requests.warnings ?? []).map((warning) => (
                    <p key={warning} className="flex items-start gap-2">
                      <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span className="break-words">{warning}</span>
                    </p>
                  ))}
                </div>
              )}

              {requests.requests.length === 0 ? (
                <div className="flex min-h-[320px] flex-col items-center justify-center px-6 py-16 text-center">
                  <Search className="h-5 w-5 text-muted-foreground" />
                  <p className="mt-2 text-sm font-medium">No requests in this range</p>
                  <p className="mt-1 max-w-md text-xs text-muted-foreground">
                    Try a wider time range or remove a filter. Cloudflare can take a minute to report
                    new traffic.
                  </p>
                </div>
              ) : (
                <div className={cn("overflow-x-auto transition-opacity", loading && "opacity-60")}>
                  <table className="w-full min-w-[860px] border-collapse text-left">
                    <thead>
                      <tr className="border-b border-border text-[10px] tracking-wider text-muted-foreground uppercase">
                        <th className="px-3 py-2 font-medium">Time</th>
                        <th className="px-3 py-2 font-medium">Status</th>
                        <th className="px-3 py-2 font-medium">Host</th>
                        <th className="px-3 py-2 font-medium">Request</th>
                        <th className="px-3 py-2 font-medium">Messages</th>
                      </tr>
                    </thead>
                    <tbody>
                      {requests.requests.map((entry, index) => (
                        <tr
                          key={`${entry.time}-${index}`}
                          tabIndex={0}
                          aria-selected={selected === entry}
                          onClick={() => setSelected(entry)}
                          onKeyDown={(event) => {
                            if (event.key === "Enter" || event.key === " ") {
                              event.preventDefault();
                              setSelected(entry);
                            }
                          }}
                          className={cn(
                            "cursor-pointer border-b border-border/40 outline-none transition-colors last:border-0 hover:bg-muted/30 focus-visible:bg-muted/30",
                            selected === entry && "bg-muted/30",
                          )}
                        >
                          <td className="whitespace-nowrap px-3 py-2 font-mono text-[11px] text-muted-foreground">
                            {shortTime(entry.time)}
                          </td>
                          <td
                            className={cn(
                              "whitespace-nowrap px-3 py-2 font-mono text-[11px] font-medium",
                              statusTextClass(entry.status),
                            )}
                          >
                            {entry.status || "---"}
                          </td>
                          <td
                            className="max-w-[160px] truncate px-3 py-2 font-mono text-[11px] text-muted-foreground"
                            title={entry.host}
                          >
                            {entry.host}
                          </td>
                          <td className="max-w-[420px] px-3 py-2">
                            <span
                              className="flex min-w-0 items-center gap-1.5 font-mono text-[11px]"
                              title={requestTarget(entry)}
                            >
                              <Page className="h-3 w-3 shrink-0 text-muted-foreground" />
                              <span className="shrink-0 text-[9px] font-medium tracking-wide text-muted-foreground">
                                {entry.method || "-"}
                              </span>
                              <span className="truncate">{requestTarget(entry)}</span>
                            </span>
                          </td>
                          <td className="px-3 py-2">
                            <span className="flex items-center gap-1.5">
                              {entry.cache_status ? (
                                <span
                                  className={cn(
                                    "rounded border px-1 py-0.5 font-mono text-[9px] font-medium tracking-wide uppercase",
                                    cacheTextClass(entry.cache_status),
                                  )}
                                >
                                  {entry.cache_status}
                                </span>
                              ) : null}
                              <span className="whitespace-nowrap font-mono text-[10px] tabular-nums text-muted-foreground">
                                {entry.duration_ms > 0 ? `${Math.round(entry.duration_ms)} ms` : "-"}
                              </span>
                            </span>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}

              <div className="flex flex-col items-center gap-1 border-t border-border px-4 py-5 text-center">
                <p className="text-[11px] text-muted-foreground">
                  No more requests to show within the selected timeline.
                </p>
                <p className="text-[10px] text-muted-foreground/70">
                  {formatNumber(requests.requests.length)} sampled request
                  {requests.requests.length === 1 ? "" : "s"}
                  {requests.requests.length >= rowLimit ? ", increase rows or narrow the filters" : ""}
                </p>
              </div>
            </>
          ) : null}
        </div>
      </div>

      <RequestDialog
        entry={selected}
        open={!!selected}
        onOpenChange={(open) => {
          if (!open) setSelected(null);
        }}
      />
    </div>
  );
}
