"use client";

import Link from "next/link";
import { useState } from "react";
import { Button } from "@/components/ui/button";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { createProjectDeployment, runProjectCommand } from "@/lib/api";
import { cn } from "@/lib/utils";
import { InfoCircle, Pause, RefreshDouble, WarningTriangle } from "iconoir-react";

function Notice({
  tone,
  icon,
  children,
  action,
}: {
  tone: "amber" | "red" | "muted";
  icon: React.ReactNode;
  children: React.ReactNode;
  action?: React.ReactNode;
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-3 rounded-lg border px-3 py-2.5 text-sm",
        tone === "amber" && "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
        tone === "red" && "border-destructive/30 bg-destructive/10 text-destructive",
        tone === "muted" && "border-border bg-muted/30 text-muted-foreground",
      )}
    >
      <div className="flex min-w-0 items-start gap-2">
        <span className="mt-0.5 shrink-0">{icon}</span>
        <div className="min-w-0">{children}</div>
      </div>
      {action}
    </div>
  );
}

export function ProjectNotices({ showEnv = true }: { showEnv?: boolean }) {
  const { overview, canManage, refresh } = useLoadedProject();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const paused = overview.project.runtime_state === "paused";
  const command = overview.command;
  const commandActive = command?.status === "queued" || command?.status === "running";
  const pausing = paused && command?.action === "pause" && commandActive;
  const restarting = commandActive && command?.action === "restart";
  const resuming = commandActive && command?.action === "resume";
  const failedCommand = command?.status === "failed" ? command : null;
  const canRedeploy = canManage && !paused && overview.source?.status === "active" && overview.status !== "deploying";

  async function redeploy() {
    setBusy(true);
    setError(null);
    try {
      await createProjectDeployment(overview.project.id);
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not queue the deployment");
    } finally {
      setBusy(false);
    }
  }

  async function retry(action: "pause" | "resume" | "restart") {
    setBusy(true);
    setError(null);
    try {
      await runProjectCommand(overview.project.id, action);
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not retry the command");
    } finally {
      setBusy(false);
    }
  }

  const notices: React.ReactNode[] = [];

  if (!overview.deployer_online) {
    notices.push(
      <Notice key="deployer" tone="amber" icon={<WarningTriangle className="h-4 w-4" />}>
        The deployer is offline. Deployments and runtime commands wait until it comes back.
      </Notice>,
    );
  }
  if (paused) {
    notices.push(
      <Notice
        key="paused"
        tone={pausing ? "amber" : "muted"}
        icon={pausing ? <RefreshDouble className="h-4 w-4 animate-spin" /> : <Pause className="h-4 w-4" />}
      >
        {pausing
          ? "Pausing this project. Its containers are stopping gracefully; this can take up to 30 seconds."
          : "This project is paused. Its containers are stopped and deployments are blocked until you resume it."}
      </Notice>,
    );
  }
  if (restarting) {
    notices.push(
      <Notice key="restarting" tone="amber" icon={<RefreshDouble className="h-4 w-4 animate-spin" />}>
        Restarting this project. Containers restart in place; this can take up to 30 seconds.
      </Notice>,
    );
  }
  if (resuming) {
    notices.push(
      <Notice key="resuming" tone="amber" icon={<RefreshDouble className="h-4 w-4 animate-spin" />}>
        Resuming this project. Containers are starting again; this can take a few seconds.
      </Notice>,
    );
  }
  if (failedCommand) {
    notices.push(
      <Notice
        key="command"
        tone="red"
        icon={<WarningTriangle className="h-4 w-4" />}
        action={
          canManage && failedCommand.action !== "teardown" ? (
            <Button
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => void retry(failedCommand.action as "pause" | "resume" | "restart")}
            >
              Retry
            </Button>
          ) : undefined
        }
      >
        <p className="font-medium capitalize">{failedCommand.action} failed</p>
        {failedCommand.error && <p className="mt-0.5 break-words text-xs opacity-90">{failedCommand.error}</p>}
      </Notice>,
    );
  }
  if (showEnv && overview.env.pending_redeploy) {
    notices.push(
      <Notice
        key="env"
        tone="amber"
        icon={<InfoCircle className="h-4 w-4" />}
        action={
          canRedeploy ? (
            <Button size="sm" variant="outline" disabled={busy} onClick={() => void redeploy()} className="gap-1.5">
              {busy && <RefreshDouble className="h-3.5 w-3.5 animate-spin" />}
              Redeploy
            </Button>
          ) : undefined
        }
      >
        Environment variables changed since the last deployment.{" "}
        <Link href={`/projects/${overview.project.id}/environment-variables`} className="underline underline-offset-2">
          Review them
        </Link>{" "}
        and redeploy to apply the changes.
      </Notice>,
    );
  }
  if (error) {
    notices.push(
      <Notice key="error" tone="red" icon={<WarningTriangle className="h-4 w-4" />}>
        {error}
      </Notice>,
    );
  }

  if (notices.length === 0) return null;
  return <div className="space-y-2">{notices}</div>;
}
