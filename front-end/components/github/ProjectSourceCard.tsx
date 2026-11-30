"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  unlinkProjectSource,
  type ProjectSource,
  type ProjectSourceStatus,
} from "@/lib/api";
import { LinkSourceDialog } from "@/components/github/LinkSourceDialog";
import { CheckCircle, RefreshDouble, WarningTriangle } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

const STATUS_STYLES: Record<ProjectSourceStatus, string> = {
  active: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
  suspended_install: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  repo_removed: "bg-destructive/15 text-destructive",
  branch_gone: "bg-destructive/15 text-destructive",
  needs_reconnect: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
};

const STATUS_LABELS: Record<ProjectSourceStatus, string> = {
  active: "active",
  suspended_install: "suspended install",
  repo_removed: "repo removed",
  branch_gone: "branch gone",
  needs_reconnect: "needs reconnect",
};

const STATUS_ACTIONS: Partial<Record<ProjectSourceStatus, string>> = {
  suspended_install: "Re-grant the GitHub App installation, then link the repository again.",
  repo_removed: "The repository was removed or access was revoked. Unlink it and choose another repository.",
  branch_gone: "The tracked branch no longer exists. Unlink it and choose another branch.",
  needs_reconnect: "The tinycloud.json file is missing or invalid on this branch. Fix it or choose another branch.",
};

function formatDate(value?: string) {
  if (!value) return null;
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

export function ProjectSourceCard({
  projectId,
  source,
  loading,
  canManage,
  onChanged,
}: {
  projectId: string;
  source: ProjectSource | null;
  loading: boolean;
  canManage: boolean;
  onChanged: () => void;
}) {
  const [linkOpen, setLinkOpen] = useState(false);
  const [unlinkOpen, setUnlinkOpen] = useState(false);
  const [unlinking, setUnlinking] = useState(false);
  const [unlinkError, setUnlinkError] = useState<string | null>(null);

  const action = source ? STATUS_ACTIONS[source.status] : undefined;
  const lastChecked = formatDate(source?.last_checked_at);

  async function handleUnlink() {
    setUnlinkError(null);
    setUnlinking(true);
    try {
      await unlinkProjectSource(projectId);
      setUnlinkOpen(false);
      onChanged();
    } catch (err) {
      setUnlinkError(err instanceof Error ? err.message : "Could not unlink the repository");
    } finally {
      setUnlinking(false);
    }
  }

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1.5">
            <CardTitle className="flex items-center gap-2 text-base font-semibold tracking-tight">
              <IoLogoGithub className="h-4 w-4" />
              Repository
            </CardTitle>
            <CardDescription>
              The GitHub source linked to this project. Only repositories with tinycloud.json are
              accepted.
            </CardDescription>
          </div>
          {canManage && source && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => setUnlinkOpen(true)}
              disabled={loading}
            >
              Unlink
            </Button>
          )}
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {loading ? (
          <div className="space-y-2">
            <Skeleton className="h-5 w-56" />
            <Skeleton className="h-4 w-40" />
          </div>
        ) : !source ? (
          <div className="flex flex-col items-start gap-3 rounded-lg border border-dashed border-border bg-muted/20 px-4 py-5">
            <div className="space-y-1">
              <p className="text-sm font-medium">No repository linked</p>
              <p className="text-xs text-muted-foreground">
                Link a repository to make this project deployable in a future release.
              </p>
            </div>
            {canManage ? (
              <Button size="sm" className="gap-1.5" onClick={() => setLinkOpen(true)}>
                <IoLogoGithub className="h-4 w-4" />
                Link repository
              </Button>
            ) : (
              <p className="text-xs text-muted-foreground">
                Only admins and project owners can link a repository.
              </p>
            )}
          </div>
        ) : (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <a
                href={`https://github.com/${source.repo}/tree/${source.branch}`}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1.5 font-mono text-sm text-foreground hover:underline"
              >
                <IoLogoGithub className="h-3.5 w-3.5 shrink-0" />
                {source.repo}
              </a>
              <span className="text-xs text-muted-foreground">·</span>
              <span className="font-mono text-xs text-muted-foreground">{source.branch}</span>
              <span
                className={cn(
                  "inline-flex rounded-md px-1.5 py-0.5 text-[11px] font-medium",
                  STATUS_STYLES[source.status],
                )}
              >
                {STATUS_LABELS[source.status]}
              </span>
            </div>

            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1.5">
                {source.config ? (
                  <CheckCircle className="h-3.5 w-3.5 text-emerald-500" />
                ) : (
                  <WarningTriangle className="h-3.5 w-3.5 text-amber-500" />
                )}
                {source.config ? "tinycloud.json found" : "tinycloud.json missing"}
              </span>
              {lastChecked && <span>Last checked {lastChecked}</span>}
              <span>
                Linked {formatDate(source.created_at) ?? "recently"}
              </span>
            </div>

            {action && (
              <p className="flex items-start gap-1.5 text-xs text-amber-600 dark:text-amber-400">
                <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                {action}
              </p>
            )}

            {canManage && (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  onClick={() => setLinkOpen(true)}
                >
                  <IoLogoGithub className="h-4 w-4" />
                  Change repository
                </Button>
              </div>
            )}

            <div className="flex flex-wrap items-start justify-between gap-3 border-t border-border pt-4">
              <div className="space-y-1">
                <p className="text-sm font-medium">Checks</p>
                <p className="text-xs text-muted-foreground">
                  Commit checks will appear here when deployments are added. They are not
                  implemented yet.
                </p>
              </div>
              <Button
                variant="outline"
                size="sm"
                disabled
                title="Checks are not available until deployments are implemented"
              >
                Run check
              </Button>
            </div>
          </div>
        )}
      </CardContent>

      <LinkSourceDialog
        projectId={projectId}
        open={linkOpen}
        onOpenChange={setLinkOpen}
        onLinked={onChanged}
      />

      <Dialog
        open={unlinkOpen}
        onOpenChange={(open) => {
          setUnlinkOpen(open);
          if (!open) setUnlinkError(null);
        }}
      >
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>Unlink this repository?</DialogTitle>
            <DialogDescription>
              The project will no longer be connected to{" "}
              <span className="font-mono text-foreground">{source?.repo}</span> on{" "}
              <span className="font-mono text-foreground">{source?.branch}</span>. The repository
              on GitHub is not changed.
            </DialogDescription>
          </DialogHeader>
          {unlinkError && (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {unlinkError}
            </div>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setUnlinkOpen(false)}
              disabled={unlinking}
            >
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              onClick={handleUnlink}
              disabled={unlinking}
            >
              {unlinking ? (
                <>
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                  Unlinking...
                </>
              ) : (
                "Unlink repository"
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}
