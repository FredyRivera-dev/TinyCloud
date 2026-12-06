import type { ProjectInstance } from "@/lib/api";

export type SeriesDef = { key: string; label: string; color: string; latest: number };
export type SeriesResult = { series: SeriesDef[]; data: Record<string, string | number>[] };

const PALETTE = ["#8b5cf6", "#38bdf8", "#34d399", "#fbbf24", "#f472b6", "#fb923c"];
const MAX_POINTS = 150;
const MAX_SERVICES = 6;

type Metric = "cpu" | "mem";

function valueOf(row: ProjectInstance, metric: Metric): number {
  return metric === "cpu" ? row.cpu_pct : row.mem_used_bytes / (1024 * 1024);
}

/**
 * Turns raw container samples into one series per service. Replicas of a
 * service are summed per sample, then samples are averaged into time buckets
 * so a 24 hour range stays a few hundred points.
 */
export function buildServiceSeries(history: ProjectInstance[], hours: number, metric: Metric): SeriesResult {
  if (history.length === 0) return { series: [], data: [] };

  const perSample = new Map<string, Map<string, number>>();
  for (const row of history) {
    const service = row.service || row.container_name;
    let bySvc = perSample.get(row.sampled_at);
    if (!bySvc) {
      bySvc = new Map();
      perSample.set(row.sampled_at, bySvc);
    }
    bySvc.set(service, (bySvc.get(service) ?? 0) + valueOf(row, metric));
  }

  const bucketMs = Math.max(30_000, Math.ceil((hours * 3600_000) / MAX_POINTS));
  type Acc = { sum: Map<string, number>; count: Map<string, number> };
  const buckets = new Map<number, Acc>();
  const totals = new Map<string, number>();

  for (const [sampledAt, bySvc] of perSample) {
    const time = new Date(sampledAt).getTime();
    if (Number.isNaN(time)) continue;
    const bucket = Math.floor(time / bucketMs) * bucketMs;
    let acc = buckets.get(bucket);
    if (!acc) {
      acc = { sum: new Map(), count: new Map() };
      buckets.set(bucket, acc);
    }
    for (const [service, value] of bySvc) {
      acc.sum.set(service, (acc.sum.get(service) ?? 0) + value);
      acc.count.set(service, (acc.count.get(service) ?? 0) + 1);
      totals.set(service, (totals.get(service) ?? 0) + value);
    }
  }

  const services = [...totals.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, MAX_SERVICES)
    .map(([name]) => name)
    .sort();
  const keyOf = new Map(services.map((name, index) => [name, `s${index}`]));

  const data = [...buckets.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([bucket, acc]) => {
      const point: Record<string, string | number> = { t: new Date(bucket).toISOString() };
      for (const name of services) {
        const count = acc.count.get(name) ?? 0;
        point[keyOf.get(name)!] = count ? Number(((acc.sum.get(name) ?? 0) / count).toFixed(2)) : 0;
      }
      return point;
    });

  const last = data[data.length - 1];
  const series = services.map((name, index) => ({
    key: keyOf.get(name)!,
    label: name,
    color: PALETTE[index % PALETTE.length],
    latest: last ? Number(last[keyOf.get(name)!] ?? 0) : 0,
  }));
  return { series, data };
}

export function formatClock(value: string, hours: number): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const time = date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
  if (hours <= 24) return time;
  return `${date.toLocaleDateString(undefined, { month: "short", day: "numeric" })} ${time}`;
}
