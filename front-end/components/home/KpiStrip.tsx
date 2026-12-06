import type { HomeOverview } from "@/lib/api";
import { StatusDot } from "@/components/status/status";

function Cell({ label, children, hint }: { label: string; children: React.ReactNode; hint: string }) {
  return (
    <div className="space-y-2 px-5 py-4">
      <p className="font-mono text-[11px] uppercase tracking-wider text-muted-foreground">{label}</p>
      <div className="flex items-center gap-2 text-3xl font-semibold tracking-tight">{children}</div>
      <p className="truncate text-xs text-muted-foreground" title={hint}>
        {hint}
      </p>
    </div>
  );
}

function names(list: string[]) {
  if (list.length === 0) return "None";
  const head = list.slice(0, 2).join(" · ");
  return list.length > 2 ? `${head} +${list.length - 2}` : head;
}

export function KpiStrip({ data }: { data: HomeOverview }) {
  const { counts, host } = data;
  const memGb = host ? host.mem_used_mb / 1024 : 0;
  const memTotalGb = host ? host.mem_total_mb / 1024 : 0;

  return (
    <div className="grid grid-cols-2 divide-border overflow-hidden rounded-xl border border-border bg-card md:grid-cols-4 md:divide-x [&>*:nth-child(-n+2)]:border-b [&>*:nth-child(-n+2)]:border-border md:[&>*:nth-child(-n+2)]:border-b-0">
      <Cell label="Services" hint={`Across ${counts.projects} project${counts.projects === 1 ? "" : "s"}`}>
        {counts.services}
      </Cell>
      <Cell label="Deploying" hint={names(data.deploying)}>
        {counts.deploying > 0 && <StatusDot tone="amber" pulse className="h-2.5 w-2.5" />}
        {counts.deploying}
      </Cell>
      <Cell label="Failed · 24h" hint={names(data.failed)}>
        {counts.failed_24h > 0 && <StatusDot tone="red" className="h-2.5 w-2.5" />}
        {counts.failed_24h}
      </Cell>
      {host ? (
        <Cell
          label="Host"
          hint={`RAM ${memGb.toFixed(1)} / ${memTotalGb.toFixed(1)} GB · ${data.deployer_online ? "Deployer online" : "Deployer offline"}`}
        >
          <StatusDot tone={data.deployer_online ? "green" : "amber"} className="h-2.5 w-2.5" />
          {host.cpu_usage_pct.toFixed(0)}
          <span className="text-base font-normal text-muted-foreground">% CPU</span>
        </Cell>
      ) : (
        <Cell label="Deployer" hint={data.deployer_online ? "Accepting deployments" : "Deployments are waiting"}>
          <StatusDot tone={data.deployer_online ? "green" : "amber"} className="h-2.5 w-2.5" />
          <span className="text-xl">{data.deployer_online ? "Online" : "Offline"}</span>
        </Cell>
      )}
    </div>
  );
}
