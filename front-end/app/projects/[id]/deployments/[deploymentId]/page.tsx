"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { ChangePlan } from "@/components/deployments/ChangePlan";
import { BuildLogsPanel } from "@/components/deployments/BuildLogsPanel";
import { DeploymentButtons, useDeploymentActions } from "@/components/deployments/DeploymentActions";
import { LogsPanel } from "@/components/deployments/LogsPanel";
import { InstancesTable } from "@/components/projects/InstancesTable";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { DeploymentStatusLabel } from "@/components/status/status";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { getDeployment, getDeploymentInstances, type Deployment, type ProjectInstance } from "@/lib/api";
import { formatDateTime, formatDuration, shortSha } from "@/lib/format";
import { usePolling } from "@/hooks/usePolling";
import { cn } from "@/lib/utils";
import { ArrowLeft, WarningTriangle } from "iconoir-react";

type Tab = "logs" | "build" | "instances" | "changes";

function Meta({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0 space-y-1">
      <p className="text-xs text-muted-foreground">{label}</p>
      <div className="truncate text-sm">{children}</div>
    </div>
  );
}

function InstancesTab({ deploymentId, live, paused }: { deploymentId: string; live: boolean; paused: boolean }) {
  const [instances, setInstances] = useState<ProjectInstance[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setInstances(await getDeploymentInstances(deploymentId));
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Could not load instances";
      if (!message.includes("Invalid or expired token")) setError(message);
    }
  }, [deploymentId]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);
  usePolling(load, 8000, live);

  if (error) return <p className="text-sm text-destructive">{error}</p>;
  if (instances === null) return <Skeleton className="h-24 w-full" />;
  return (
    <InstancesTable
      instances={instances}
      paused={paused}
      showSeenAt
      emptyMessage="No instances were recorded for this deployment. They appear once its containers start."
    />
  );
}

export default function DeploymentDetailPage() {
  const params = useParams<{ id: string; deploymentId: string }>();
  const { overview, canManage, refresh } = useLoadedProject();
  const [deployment, setDeployment] = useState<Deployment | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [tab, setTab] = useState<Tab>("logs");
  const projectId = overview.project.id;
  const paused = overview.project.runtime_state === "paused";

  const load = useCallback(async () => {
    try {
      setDeployment(await getDeployment(params.deploymentId));
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Could not load the deployment";
      if (!message.includes("Invalid or expired token")) setError(message);
    }
  }, [params.deploymentId]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  const inFlight =
    deployment?.status === "queued" ||
    deployment?.status === "running" ||
    deployment?.status === "awaiting_confirmation";
  usePolling(load, 2500, inFlight || deployment === null);

  const onDone = useCallback(() => {
    void load();
    void refresh();
  }, [load, refresh]);

  const placeholder: Deployment = deployment ?? ({
    id: params.deploymentId,
    status: "cancelled",
    commit_sha: "",
    cancel_requested: false,
  } as Deployment);
  const { available, open, dialogs } = useDeploymentActions(placeholder, canManage, paused, onDone);

  if (error && !deployment) {
    return (
      <Card className="border-destructive/30 bg-destructive/5">
        <CardContent className="py-8 text-center text-sm text-destructive">{error}</CardContent>
      </Card>
    );
  }
  if (!deployment) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-8 w-64" />
        <Skeleton className="h-28 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  const isCurrent = overview.current_deployment?.id === deployment.id;
  const hasPlan =
    !!deployment.change_plan &&
    ((deployment.change_plan.changes ?? []).length > 0 ||
      deployment.change_plan.requires_confirmation ||
      deployment.change_plan.blocked);
  const tabs: { id: Tab; label: string; show: boolean }[] = [
    { id: "logs", label: "Logs", show: true },
    { id: "build", label: "Build logs", show: true },
    { id: "instances", label: "Instances", show: true },
    { id: "changes", label: "Changes", show: hasPlan || (deployment.routes ?? []).length > 0 },
  ];

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <Link
          href={`/projects/${projectId}/deployments`}
          className="inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          Deployments
        </Link>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="min-w-0 space-y-1.5">
            <h1 className="truncate text-2xl font-semibold tracking-tight">
              {deployment.commit_message || `Deployment ${shortSha(deployment.commit_sha)}`}
            </h1>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <DeploymentStatusLabel status={deployment.status} />
              <span className="font-mono">{shortSha(deployment.commit_sha)}</span>
              <span>{deployment.branch}</span>
              {isCurrent && (
                <span className="rounded-md bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-medium text-emerald-600 dark:text-emerald-400">
                  Current
                </span>
              )}
            </div>
          </div>
          <DeploymentButtons available={available} open={open} />
        </div>
      </div>

      {deployment.error && (
        <div className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <span className="break-words">{deployment.error}</span>
        </div>
      )}
      {deployment.cancel_requested && inFlight && (
        <p className="text-xs font-medium text-amber-600 dark:text-amber-400">Cancellation requested</p>
      )}

      <div className="grid grid-cols-2 gap-5 border-y border-border py-4 md:grid-cols-4">
        <Meta label="Duration">{formatDuration(deployment.started_at ?? deployment.created_at, deployment.finished_at)}</Meta>
        <Meta label="Trigger">
          <span className="capitalize">{deployment.trigger}</span>
        </Meta>
        <Meta label="Phase">
          <span className="capitalize">{deployment.phase}</span>
        </Meta>
        <Meta label="Created">{formatDateTime(deployment.created_at)}</Meta>
        <Meta label="Repository">{deployment.repo_full_name || "-"}</Meta>
        <Meta label="Environment">
          <span className="font-mono">{deployment.env_revision ? deployment.env_revision.slice(0, 8) : "-"}</span>
        </Meta>
        <Meta label="Based on">
          {deployment.base_deployment_id ? (
            <Link
              href={`/projects/${projectId}/deployments/${deployment.base_deployment_id}`}
              className="font-mono underline underline-offset-2"
            >
              {deployment.base_deployment_id.slice(0, 8)}
            </Link>
          ) : (
            "-"
          )}
        </Meta>
        <Meta label="Rollback of">
          {deployment.rollback_of ? (
            <Link
              href={`/projects/${projectId}/deployments/${deployment.rollback_of}`}
              className="font-mono underline underline-offset-2"
            >
              {deployment.rollback_of.slice(0, 8)}
            </Link>
          ) : (
            "-"
          )}
        </Meta>
      </div>

      <div className="space-y-4">
        <div className="flex gap-1 border-b border-border">
          {tabs
            .filter((t) => t.show)
            .map((t) => (
              <button
                key={t.id}
                type="button"
                onClick={() => setTab(t.id)}
                className={cn(
                  "-mb-px border-b-2 px-3 py-2 text-sm outline-none transition-colors",
                  tab === t.id
                    ? "border-foreground font-medium text-foreground"
                    : "border-transparent text-muted-foreground hover:text-foreground",
                )}
              >
                {t.label}
              </button>
            ))}
        </div>

        {tab === "logs" && <LogsPanel key={deployment.id} deploymentId={deployment.id} follow={!!inFlight} />}
        {tab === "build" && <BuildLogsPanel key={deployment.id} deploymentId={deployment.id} follow={!!inFlight} />}
        {tab === "instances" && <InstancesTab deploymentId={deployment.id} live={isCurrent || !!inFlight} paused={paused} />}
        {tab === "changes" && (
          <div className="space-y-4">
            <ChangePlan plan={deployment.change_plan} />
            {(deployment.routes ?? []).length > 0 && (
              <div className="space-y-2">
                <p className="text-xs font-medium text-muted-foreground">Routes</p>
                <div className="divide-y divide-border rounded-lg border border-border">
                  {(deployment.routes ?? []).map((route) => (
                    <div key={route.hostname} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-sm">
                      <span className="truncate">{route.hostname}</span>
                      <span className="font-mono text-xs text-muted-foreground">
                        {route.service}:{route.port}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )}
      </div>
      {dialogs}
    </div>
  );
}
