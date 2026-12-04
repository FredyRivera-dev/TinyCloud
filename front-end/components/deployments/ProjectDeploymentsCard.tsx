"use client";

import { useCallback, useEffect, useState } from "react";
import {
  cancelDeployment,
  confirmDeployment,
  createProjectDeployment,
  getProjectDeployments,
  rollbackDeployment,
  type Deployment,
  type DeploymentChangePlan,
  type DeploymentStatus,
  type ProjectDeployments,
} from "@/lib/api";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  Check,
  Clock,
  Play,
  RefreshDouble,
  Rocket,
  Undo,
  WarningTriangle,
  Xmark,
} from "iconoir-react";

const STATUS_STYLES: Record<DeploymentStatus, string> = {
  queued: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  running: "bg-sky-500/15 text-sky-600 dark:text-sky-400",
  awaiting_confirmation: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  succeeded: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
  failed: "bg-destructive/15 text-destructive",
  cancelled: "bg-muted text-muted-foreground",
};

const STATUS_LABELS: Record<DeploymentStatus, string> = {
  queued: "queued",
  running: "running",
  awaiting_confirmation: "awaiting confirmation",
  succeeded: "succeeded",
  failed: "failed",
  cancelled: "cancelled",
};

const SEVERITY_STYLES: Record<string, string> = {
  safe: "text-emerald-600 dark:text-emerald-400",
  confirm: "text-amber-600 dark:text-amber-400",
  blocked: "text-destructive",
};

function shortSHA(sha: string) {
  return sha.length > 8 ? sha.slice(0, 8) : sha;
}

function formatDate(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString();
}

function isActive(status: DeploymentStatus | undefined) {
  return status === "queued" || status === "running";
}

function StatusBadge({ status }: { status: DeploymentStatus }) {
  return (
    <span
      className={cn(
        "inline-flex rounded-md px-1.5 py-0.5 text-[11px] font-medium",
        STATUS_STYLES[status],
      )}
    >
      {STATUS_LABELS[status]}
    </span>
  );
}

function ChangePlan({ plan }: { plan?: DeploymentChangePlan | null }) {
  if (!plan) return null;
  const changes = plan.changes ?? [];
  if (changes.length === 0 && !plan.requires_confirmation && !plan.blocked) return null;

  return (
    <div className="space-y-2 rounded-lg border border-border bg-background/60 p-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] font-medium">
        <span className="text-emerald-600 dark:text-emerald-400">
          {plan.change_counts?.safe ?? 0} safe
        </span>
        <span className="text-amber-600 dark:text-amber-400">
          {plan.change_counts?.confirm ?? 0} need confirmation
        </span>
        <span className="text-destructive">
          {plan.change_counts?.blocked ?? 0} blocked
        </span>
        {plan.requires_confirmation && (
          <span className="text-amber-600 dark:text-amber-400">Confirmation required</span>
        )}
        {plan.blocked && <span className="text-destructive">Changes are blocked</span>}
      </div>
      {changes.length > 0 && (
        <ul className="space-y-1">
          {changes.map((change, index) => (
            <li
              key={`${change.code}-${index}`}
              className="flex items-start gap-2 text-xs text-muted-foreground"
            >
              <span
                className={cn(
                  "shrink-0 font-mono text-[10px] uppercase",
                  SEVERITY_STYLES[change.severity] ?? "text-muted-foreground",
                )}
              >
                {change.severity}
              </span>
              <span>{change.message}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function ProjectDeploymentsCard({
  projectId,
  sourceActive,
  canManage,
}: {
  projectId: string;
  sourceActive: boolean;
  canManage: boolean;
}) {
  const [data, setData] = useState<ProjectDeployments | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [action, setAction] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const next = await getProjectDeployments(projectId);
      setData(next);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load deployments");
    }
  }, [projectId]);

  useEffect(() => {
    let cancelled = false;
    async function loadInitial() {
      try {
        const next = await getProjectDeployments(projectId);
        if (cancelled) return;
        setData(next);
        setError(null);
      } catch (err) {
        if (cancelled) return;
        setError(err instanceof Error ? err.message : "Could not load deployments");
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    void loadInitial();
    return () => {
      cancelled = true;
    };
  }, [projectId]);

  const current = data?.current ?? data?.deployments[0] ?? null;
  const currentIsActive = isActive(current?.status);

  useEffect(() => {
    if (!currentIsActive) return;
    const timer = window.setInterval(() => {
      void load();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [currentIsActive, load]);

  async function run(key: string, fn: () => Promise<unknown>) {
    setAction(key);
    setError(null);
    try {
      await fn();
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Deployment action failed");
    } finally {
      setAction(null);
    }
  }

  async function handleDeploy() {
    if (!window.confirm("Queue a deployment for the latest commit of this repository?")) return;
    await run("deploy", () => createProjectDeployment(projectId));
  }

  async function handleCancel(deployment: Deployment) {
    if (!window.confirm("Cancel this deployment?")) return;
    await run(`cancel:${deployment.id}`, () => cancelDeployment(deployment.id));
  }

  async function handleConfirm(deployment: Deployment) {
    if (
      !window.confirm(
        "Apply the changes in this plan? This can replace the running services of this project.",
      )
    ) {
      return;
    }
    await run(`confirm:${deployment.id}`, () =>
      confirmDeployment(deployment.id, deployment.confirmation_token),
    );
  }

  async function handleRollback(deployment: Deployment) {
    if (!window.confirm(`Queue a rollback to ${shortSHA(deployment.commit_sha)}?`)) return;
    await run(`rollback:${deployment.id}`, () => rollbackDeployment(deployment.id));
  }

  const history = (data?.deployments ?? [])
    .filter((deployment) => deployment.id !== current?.id)
    .slice(0, 6);

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1.5">
            <CardTitle className="flex items-center gap-2 text-base font-semibold tracking-tight">
              <Rocket className="h-4 w-4" />
              Deployments
            </CardTitle>
            <CardDescription>
              Build and release the linked repository. The deployer validates{" "}
              <span className="font-mono text-xs">tinycloud.json</span> and Compose before touching
              containers.
            </CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span
              className={cn(
                "inline-flex items-center gap-1.5 text-[11px] font-medium",
                data?.deployer_online
                  ? "text-emerald-600 dark:text-emerald-400"
                  : "text-amber-600 dark:text-amber-400",
              )}
            >
              <span
                className={cn(
                  "h-1.5 w-1.5 rounded-full",
                  data?.deployer_online ? "bg-emerald-500" : "bg-amber-500",
                )}
              />
              {data === null
                ? "Checking deployer"
                : data.deployer_online
                  ? "Deployer online"
                  : "Deployer offline"}
            </span>
            {canManage && (
              <Button
                size="sm"
                className="gap-1.5"
                onClick={() => void handleDeploy()}
                disabled={!sourceActive || action !== null}
                title={sourceActive ? undefined : "Link an active repository before deploying"}
              >
                {action === "deploy" ? (
                  <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Play className="h-3.5 w-3.5" />
                )}
                Deploy
              </Button>
            )}
          </div>
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {!sourceActive && (
          <p className="rounded-lg border border-dashed border-border bg-muted/20 px-3 py-2 text-xs text-muted-foreground">
            Link an active repository before deploying.
          </p>
        )}

        {error && (
          <div className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
            <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        )}

        {loading ? (
          <div className="space-y-2">
            <Skeleton className="h-20 w-full" />
            <Skeleton className="h-10 w-2/3" />
          </div>
        ) : !current ? (
          <div className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-5">
            <p className="text-sm font-medium">No deployments yet</p>
            <p className="mt-1 text-xs text-muted-foreground">
              The first deployment will build the Compose services, start them and create the
              routes from <span className="font-mono">tinycloud.json</span>.
            </p>
          </div>
        ) : (
          <div className="space-y-3 rounded-xl border border-border bg-muted/20 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <StatusBadge status={current.status} />
                <span className="text-xs text-muted-foreground">{current.phase}</span>
                {current.trigger === "rollback" && (
                  <span className="inline-flex items-center gap-1 rounded-md bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">
                    <Undo className="h-3 w-3" />
                    rollback
                  </span>
                )}
              </div>
              <span className="inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                <Clock className="h-3 w-3" />
                {formatDate(current.created_at)}
              </span>
            </div>

            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
              <span className="font-mono text-foreground">{shortSHA(current.commit_sha)}</span>
              <span>{current.repo_full_name}</span>
              <span>{current.branch}</span>
              {current.env_revision && (
                <span className="font-mono">env {current.env_revision.slice(0, 8)}</span>
              )}
            </div>

            {current.error && (
              <div className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>{current.error}</span>
              </div>
            )}

            <ChangePlan plan={current.change_plan} />

            <div className="flex flex-wrap items-center gap-2">
              {current.status === "awaiting_confirmation" && canManage && (
                <Button
                  size="sm"
                  className="gap-1.5"
                  onClick={() => void handleConfirm(current)}
                  disabled={action !== null}
                >
                  {action === `confirm:${current.id}` ? (
                    <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Check className="h-3.5 w-3.5" />
                  )}
                  Confirm changes
                </Button>
              )}
              {isActive(current.status) && canManage && !current.cancel_requested && (
                <Button
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  onClick={() => void handleCancel(current)}
                  disabled={action !== null}
                >
                  {action === `cancel:${current.id}` ? (
                    <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Xmark className="h-3.5 w-3.5" />
                  )}
                  Cancel
                </Button>
              )}
              {current.cancel_requested && (
                <span className="text-[11px] font-medium text-amber-600 dark:text-amber-400">
                  Cancellation requested
                </span>
              )}
            </div>
          </div>
        )}

        {history.length > 0 && (
          <div className="space-y-1">
            <p className="text-xs font-medium text-muted-foreground">Recent deployments</p>
            <div className="divide-y divide-border rounded-lg border border-border">
              {history.map((deployment) => (
                <div key={deployment.id} className="space-y-1 px-3 py-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <StatusBadge status={deployment.status} />
                      <span className="font-mono text-xs">{shortSHA(deployment.commit_sha)}</span>
                      <span className="text-[11px] text-muted-foreground">{deployment.phase}</span>
                      <span className="text-[11px] text-muted-foreground">
                        · {formatDate(deployment.created_at)}
                      </span>
                    </div>
                    {canManage && deployment.status === "succeeded" && (
                      <Button
                        variant="ghost"
                        size="xs"
                        className="gap-1"
                        onClick={() => void handleRollback(deployment)}
                        disabled={action !== null}
                      >
                        {action === `rollback:${deployment.id}` ? (
                          <RefreshDouble className="h-3 w-3 animate-spin" />
                        ) : (
                          <Undo className="h-3 w-3" />
                        )}
                        Rollback
                      </Button>
                    )}
                  </div>
                  {deployment.error && (
                    <p className="line-clamp-2 text-[11px] text-destructive">{deployment.error}</p>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
