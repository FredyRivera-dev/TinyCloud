import type {
  DailyInfraSample,
  DailyProjectSample,
  ProjectInstance,
  ProjectVolumeSample,
} from "@/lib/api";

export type SeriesDef = { key: string; label: string; color: string; latest: number };
export type SeriesResult = { series: SeriesDef[]; data: Record<string, string | number>[] };

const PALETTE = [
  "#8b5cf6",
  "#38bdf8",
  "#34d399",
  "#fbbf24",
  "#f472b6",
  "#fb923c",
  "#a3e635",
  "#f87171",
  "#22d3ee",
  "#c084fc",
];
const MAX_POINTS = 150;
const MAX_SERVICES = 6;
const MAX_PROJECTS = 8;
const OTHER_COLOR = "#94a3b8";
const GIB = 1024 * 1024 * 1024;
const MIB = 1024 * 1024;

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

function rounded(value: number, digits = 2): number {
  return Number(value.toFixed(digits));
}

/**
 * Daily series for the platform containers. Services keep their own line so
 * api, db, web and deployer can be compared without summing them together.
 */
export function buildDailyInfraSeries(
  rows: DailyInfraSample[],
  metric: "cpu" | "mem",
): SeriesResult {
  if (rows.length === 0) return { series: [], data: [] };

  const totals = new Map<string, number>();
  const byDay = new Map<string, Map<string, number>>();
  for (const row of rows) {
    const value = metric === "cpu" ? row.avg_cpu_pct : row.avg_mem_used_mb;
    totals.set(row.service, (totals.get(row.service) ?? 0) + value);
    let services = byDay.get(row.day);
    if (!services) {
      services = new Map();
      byDay.set(row.day, services);
    }
    services.set(row.service, value);
  }

  const services = [...totals.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, MAX_SERVICES)
    .map(([name]) => name);
  const keyOf = new Map(services.map((name, index) => [name, `s${index}`]));

  const data = [...byDay.entries()]
    .sort((a, b) => a[0].localeCompare(b[0]))
    .map(([day, values]) => {
      const point: Record<string, string | number> = { day };
      for (const service of services) {
        point[keyOf.get(service)!] = rounded(values.get(service) ?? 0);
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

/**
 * Daily project usage for the admin charts. The top projects keep their own
 * series and the rest are grouped as Other so the chart stays readable.
 */
export function buildDailyProjectSeries(
  rows: DailyProjectSample[],
  metric: "cpu" | "mem" | "volume",
): SeriesResult {
  if (rows.length === 0) return { series: [], data: [] };

  const valueOf = (row: DailyProjectSample): number => {
    if (metric === "cpu") return row.avg_cpu_pct;
    if (metric === "mem") return row.avg_mem_used_mb;
    return row.avg_volume_bytes / GIB;
  };

  const totals = new Map<string, number>();
  const names = new Map<string, string>();
  const byDay = new Map<string, Map<string, number>>();
  for (const row of rows) {
    const value = valueOf(row);
    totals.set(row.project_id, (totals.get(row.project_id) ?? 0) + value);
    names.set(row.project_id, row.project_name || row.project_slug || "Project");
    let projects = byDay.get(row.day);
    if (!projects) {
      projects = new Map();
      byDay.set(row.day, projects);
    }
    projects.set(row.project_id, value);
  }

  // Projects without any usage in the range would only add flat zero series.
  const ranked = [...totals.entries()].filter(([, total]) => total > 0);
  if (ranked.length === 0) return { series: [], data: [] };
  const top = ranked
    .sort((a, b) => b[1] - a[1])
    .slice(0, MAX_PROJECTS)
    .map(([id]) => id);
  const topSet = new Set(top);
  const keyOf = new Map(top.map((id, index) => [id, `p${index}`]));
  const hasOther = top.length < ranked.length;

  const data = [...byDay.entries()]
    .sort((a, b) => a[0].localeCompare(b[0]))
    .map(([day, values]) => {
      const point: Record<string, string | number> = { day };
      // Stacked areas need an explicit zero for every series on every day.
      // A missing key would create gaps where a project had no sample.
      for (const id of top) {
        point[keyOf.get(id)!] = rounded(values.get(id) ?? 0);
      }
      let other = 0;
      for (const [projectID, value] of values) {
        if (!topSet.has(projectID)) other += value;
      }
      if (hasOther) point.other = rounded(other);
      return point;
    });

  const last = data[data.length - 1];
  const series = top.map((id, index) => ({
    key: keyOf.get(id)!,
    label: names.get(id) ?? "Project",
    color: PALETTE[index % PALETTE.length],
    latest: last ? Number(last[keyOf.get(id)!] ?? 0) : 0,
  }));
  if (hasOther) {
    series.push({
      key: "other",
      label: "Other",
      color: OTHER_COLOR,
      latest: last ? Number(last.other ?? 0) : 0,
    });
  }
  return { series, data };
}

/**
 * Project storage history. Every volume sample already contains the project
 * total, so this only needs to bucket the points for the selected range.
 */
export function buildVolumeSeries(
  rows: ProjectVolumeSample[],
  hours: number,
): SeriesResult {
  if (rows.length === 0) return { series: [], data: [] };

  const bucketMs = Math.max(30_000, Math.ceil((hours * 3600_000) / MAX_POINTS));
  type Acc = { sum: number; count: number };
  const buckets = new Map<number, Acc>();

  for (const row of rows) {
    const time = new Date(row.sampled_at).getTime();
    if (Number.isNaN(time)) continue;
    const bucket = Math.floor(time / bucketMs) * bucketMs;
    let acc = buckets.get(bucket);
    if (!acc) {
      acc = { sum: 0, count: 0 };
      buckets.set(bucket, acc);
    }
    acc.sum += row.bytes / MIB;
    acc.count += 1;
  }

  const data = [...buckets.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([bucket, acc]) => ({
      t: new Date(bucket).toISOString(),
      volume: rounded(acc.sum / acc.count),
    }));
  const latest = data.length > 0 ? Number(data[data.length - 1].volume ?? 0) : 0;
  return {
    series: [{ key: "volume", label: "Named volumes", color: "#34d399", latest }],
    data,
  };
}
