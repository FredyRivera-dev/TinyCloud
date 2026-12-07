"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { ProjectActions } from "@/components/projects/ProjectActions";
import { ProjectNotices } from "@/components/projects/ProjectNotices";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { DeploymentStatusLabel } from "@/components/status/status";
import { DeploymentButtons, useDeploymentActions } from "@/components/deployments/DeploymentActions";
import { Skeleton } from "@/components/ui/skeleton";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { getProjectDeployments, type Deployment, type DeploymentStatus } from "@/lib/api";
import { formatDuration, shortSha, timeAgo } from "@/lib/format";
import { usePolling } from "@/hooks/usePolling";

const FILTERS: { value: string; label: string; match: (s: DeploymentStatus) => boolean }[] = [
  { value: "all", label: "All statuses", match: () => true },
  { value: "ready", label: "Ready", match: (s) => s === "succeeded" },
  { value: "building", label: "Building", match: (s) => s === "queued" || s === "running" || s === "awaiting_confirmation" },
  { value: "failed", label: "Failed", match: (s) => s === "failed" },
  { value: "cancelled", label: "Cancelled", match: (s) => s === "cancelled" },
];

function ProductionBadge() {
  return (
    <span className="inline-flex items-center rounded-full border border-border px-2 py-0.5 text-[11px] text-muted-foreground">
      Production
    </span>
  );
}

function Row({ deployment, isCurrent }: { deployment: Deployment; isCurrent: boolean }) {
  const router = useRouter();
  const { overview, canManage, refresh } = useLoadedProject();
  const paused = overview.project.runtime_state === "paused";
  const { available, open, dialogs } = useDeploymentActions(deployment, canManage, paused, () => void refresh());
  const href = `/projects/${deployment.project_id}/deployments/${deployment.id}`;

  return (
    <div
      role="link"
      tabIndex={0}
      onClick={() => router.push(href)}
      onKeyDown={(e) => {
        if (e.key === "Enter") router.push(href);
      }}
      className="grid cursor-pointer grid-cols-1 gap-2 px-4 py-3 outline-none transition-colors hover:bg-muted/30 focus-visible:bg-muted/40 md:grid-cols-[minmax(0,2fr)_minmax(0,0.9fr)_auto_auto_auto] md:items-center md:gap-4"
    >
      <div className="min-w-0 space-y-1">
        <div className="flex items-center gap-2">
          <p className="truncate text-sm font-medium">
            {deployment.commit_message || `Deployment ${shortSha(deployment.commit_sha)}`}
          </p>
          {isCurrent && (
            <span className="shrink-0 rounded-md bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400">
              Current
            </span>
          )}
          {deployment.trigger === "rollback" && (
            <span className="shrink-0 rounded-md bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground">
              Rollback
            </span>
          )}
        </div>
        <p className="truncate font-mono text-xs text-muted-foreground">
          {shortSha(deployment.commit_sha)}
          <span className="px-1.5">·</span>
          {deployment.branch}
        </p>
      </div>

      <div className="flex items-center gap-2 md:block md:space-y-0.5">
        <DeploymentStatusLabel status={deployment.status} />
        <p className="text-xs text-muted-foreground">
          {formatDuration(deployment.started_at ?? deployment.created_at, deployment.finished_at)}
        </p>
      </div>

      <div className="hidden md:block">
        <ProductionBadge />
      </div>

      <p className="text-xs text-muted-foreground">{timeAgo(deployment.created_at)}</p>

      <div className="flex justify-end" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
        <DeploymentButtons available={available} open={open} />
      </div>
      {dialogs}
    </div>
  );
}

export default function DeploymentsPage() {
  const { overview } = useLoadedProject();
  const projectId = overview.project.id;
  const [list, setList] = useState<Deployment[] | null>(null);
  const [currentId, setCurrentId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [filter, setFilter] = useState("all");

  const load = useCallback(async () => {
    try {
      const data = await getProjectDeployments(projectId, 50);
      setList(data.deployments);
      setCurrentId(data.current?.id ?? null);
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Could not load deployments";
      if (!message.includes("Invalid or expired token")) setError(message);
    }
  }, [projectId]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  const active = list?.some((d) => d.status === "queued" || d.status === "running") ?? false;
  usePolling(load, active ? 3000 : 15000);

  const visible = useMemo(() => {
    const match = FILTERS.find((f) => f.value === filter)?.match ?? (() => true);
    return (list ?? []).filter((d) => match(d.status));
  }, [list, filter]);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight">Deployments</h1>
          <p className="text-sm text-muted-foreground">Every build and release of this project, newest first.</p>
        </div>
        <ProjectActions />
      </div>

      <ProjectNotices showEnv={false} />

      <div className="flex items-center justify-between gap-3">
        <Select
          value={filter}
          onValueChange={(v) => setFilter(v ?? "all")}
          items={FILTERS.map((f) => ({ value: f.value, label: f.label }))}
        >
          <SelectTrigger className="w-[160px]">
            <SelectValue placeholder="Status" />
          </SelectTrigger>
          <SelectContent>
            {FILTERS.map((f) => (
              <SelectItem key={f.value} value={f.value}>
                {f.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <span className="text-xs text-muted-foreground">
          {list === null ? "Loading..." : `${visible.length} deployment${visible.length === 1 ? "" : "s"}`}
        </span>
      </div>

      {error && (
        <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</div>
      )}

      <div className="border-y border-border">
        {list === null ? (
          <div className="space-y-px p-4">
            {[1, 2, 3].map((i) => (
              <Skeleton key={i} className="h-12 w-full" />
            ))}
          </div>
        ) : visible.length === 0 ? (
          <div className="px-6 py-14 text-center">
            <p className="text-sm font-medium">{list.length === 0 ? "No deployments yet" : "No deployments match this filter"}</p>
            <p className="mx-auto mt-1 max-w-sm text-xs text-muted-foreground">
              {list.length === 0 ? (
                <>
                  The first deployment builds the Compose services and creates the routes from{" "}
                  <span className="font-mono">tinycloud.json</span>.{" "}
                  <Link href={`/projects/${projectId}/settings`} className="underline underline-offset-2">
                    Check the linked repository
                  </Link>
                  .
                </>
              ) : (
                "Try another status."
              )}
            </p>
          </div>
        ) : (
          <div className="divide-y divide-border">
            {visible.map((deployment) => (
              <Row key={deployment.id} deployment={deployment} isCurrent={deployment.id === currentId} />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
