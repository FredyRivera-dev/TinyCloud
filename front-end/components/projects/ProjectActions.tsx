"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/common/ConfirmDialog";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { createProjectDeployment, runProjectCommand } from "@/lib/api";
import { Pause, Play, Refresh, RefreshDouble, Rocket, WarningTriangle } from "iconoir-react";

type Pending = "pause" | "restart" | null;

export function ProjectActions({ redirectOnDeploy = true }: { redirectOnDeploy?: boolean }) {
  const router = useRouter();
  const { overview, canManage, refresh } = useLoadedProject();
  const [confirm, setConfirm] = useState<Pending>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  if (!canManage) return null;

  const paused = overview.project.runtime_state === "paused";
  const command = overview.command;
  const commandActive = command?.status === "queued" || command?.status === "running";
  const deploying = overview.status === "deploying";
  const sourceActive = overview.source?.status === "active";
  const locked = busy !== null || commandActive;

  async function command_(action: "pause" | "resume" | "restart") {
    setBusy(action);
    setError(null);
    try {
      await runProjectCommand(overview.project.id, action);
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : `Could not ${action} the project`);
      throw err;
    } finally {
      setBusy(null);
    }
  }

  async function deploy() {
    setBusy("deploy");
    setError(null);
    try {
      const deployment = await createProjectDeployment(overview.project.id);
      await refresh();
      if (redirectOnDeploy) router.push(`/projects/${overview.project.id}/deployments/${deployment.id}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not queue the deployment");
    } finally {
      setBusy(null);
    }
  }

  const pendingLabel =
    commandActive && command
      ? command.action === "pause"
        ? "Pausing..."
        : command.action === "resume"
          ? "Resuming..."
          : "Restarting..."
      : null;

  return (
    <div className="flex flex-col items-end gap-2">
      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button
          size="sm"
          className="gap-1.5"
          onClick={() => void deploy()}
          disabled={locked || paused || deploying || !sourceActive}
          title={
            paused
              ? "Resume the project before deploying"
              : sourceActive
                ? undefined
                : "Link an active repository before deploying"
          }
        >
          {busy === "deploy" ? <RefreshDouble className="h-3.5 w-3.5 animate-spin" /> : <Rocket className="h-3.5 w-3.5" />}
          Deploy
        </Button>
        <Button
          variant="outline"
          size="sm"
          className="gap-1.5"
          onClick={() => setConfirm("restart")}
          disabled={locked || paused || deploying}
          title={paused ? "Resume the project first" : undefined}
        >
          {pendingLabel && command?.action === "restart" ? (
            <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Refresh className="h-3.5 w-3.5" />
          )}
          {command?.action === "restart" && pendingLabel ? pendingLabel : "Restart"}
        </Button>
        {paused ? (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            onClick={() => void command_("resume").catch(() => undefined)}
            disabled={locked}
          >
            {busy === "resume" || command?.action === "resume" && commandActive ? (
              <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Play className="h-3.5 w-3.5" />
            )}
            {command?.action === "resume" && pendingLabel ? pendingLabel : "Resume"}
          </Button>
        ) : (
          <Button
            variant="outline"
            size="sm"
            className="gap-1.5"
            onClick={() => setConfirm("pause")}
            disabled={locked || deploying}
          >
            {command?.action === "pause" && commandActive ? (
              <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Pause className="h-3.5 w-3.5" />
            )}
            {command?.action === "pause" && pendingLabel ? pendingLabel : "Pause"}
          </Button>
        )}
      </div>
      {error && (
        <p className="flex items-center gap-1.5 text-xs text-destructive">
          <WarningTriangle className="h-3.5 w-3.5 shrink-0" />
          {error}
        </p>
      )}

      <ConfirmDialog
        open={confirm === "pause"}
        onOpenChange={(open) => !open && setConfirm(null)}
        title="Pause project?"
        description="All containers are stopped gracefully, which can take up to 30 seconds. The project stops serving traffic and deployments are blocked until you resume it. Data in volumes is kept."
        confirmLabel="Pause"
        onConfirm={() => command_("pause")}
      />
      <ConfirmDialog
        open={confirm === "restart"}
        onOpenChange={(open) => !open && setConfirm(null)}
        title="Restart project?"
        description="Every container is restarted in place. This can take up to 30 seconds and does not rebuild images or apply new environment variables; deploy again for that."
        confirmLabel="Restart"
        onConfirm={() => command_("restart")}
      />
    </div>
  );
}
