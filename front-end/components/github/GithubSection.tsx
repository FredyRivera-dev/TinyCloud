"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  getGitHubConnectURL,
  type GitHubInstallation,
  type GitHubProfileStatus,
} from "@/lib/api";
import { CheckCircle, RefreshDouble, WarningTriangle, Xmark } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

type Notice = {
  kind: "success" | "warning" | "error";
  message: string;
};

function installationStatus(installation: GitHubInstallation) {
  if (installation.deleted_at) return "removed";
  if (installation.suspended_at) return "suspended";
  return "active";
}

export function GithubSection({
  status,
  loading,
}: {
  status: GitHubProfileStatus | null;
  loading: boolean;
}) {
  const [notice, setNotice] = useState<Notice | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [connectError, setConnectError] = useState<string | null>(null);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const state = params.get("github");
    const connected = params.get("connected");
    if (!state && !connected) return;
    window.history.replaceState({}, "", "/profile");
    const timer = setTimeout(() => {
      if (state === "connected" || connected === "1") {
        setNotice({
          kind: "success",
          message: "GitHub connected. The repositories with tinycloud.json are available when linking a project.",
        });
      } else if (state === "request-pending") {
        setNotice({
          kind: "warning",
          message: "The installation request was sent. An organization owner must approve it before repositories appear.",
        });
      } else if (state === "cancelled") {
        setNotice({
          kind: "warning",
          message: "The GitHub installation was cancelled.",
        });
      } else if (state === "error") {
        setNotice({
          kind: "error",
          message: "GitHub could not be connected. Try again from this page.",
        });
      }
    }, 0);
    return () => clearTimeout(timer);
  }, []);

  async function handleConnect() {
    setConnecting(true);
    setConnectError(null);
    try {
      const url = await getGitHubConnectURL();
      window.location.href = url;
    } catch (err) {
      setConnectError(err instanceof Error ? err.message : "Could not start the GitHub connection");
      setConnecting(false);
    }
  }

  return (
    <section className="mx-auto w-full max-w-md space-y-4">
      <div className="space-y-1">
        <h3 className="flex items-center gap-2 text-base font-semibold tracking-tight">
          <IoLogoGithub className="h-4 w-4" />
          GitHub
        </h3>
        <p className="text-xs text-muted-foreground">
          Link your GitHub account to list repositories for project sources. This is not a sign-in
          method.
        </p>
      </div>

      {notice && (
        <div
          className={cn(
            "flex items-start justify-between gap-3 rounded-md border px-3 py-2 text-sm",
            notice.kind === "success" &&
              "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
            notice.kind === "warning" &&
              "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
            notice.kind === "error" &&
              "border-destructive/30 bg-destructive/10 text-destructive",
          )}
        >
          <span className="flex min-w-0 items-start gap-2">
            {notice.kind === "success" ? (
              <CheckCircle className="mt-0.5 h-4 w-4 shrink-0" />
            ) : (
              <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            )}
            <span className="break-words">{notice.message}</span>
          </span>
          <button
            type="button"
            onClick={() => setNotice(null)}
            aria-label="Dismiss message"
            className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
          >
            <Xmark className="h-4 w-4" />
          </button>
        </div>
      )}

      {loading ? (
        <div className="space-y-2">
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
        </div>
      ) : !status ? (
        <div className="rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-5 text-sm text-destructive">
          Could not load GitHub settings. Refresh the page to try again.
        </div>
      ) : !status.app_configured ? (
        <div className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-5 text-sm text-muted-foreground">
          GitHub is not configured on this TinyCloud instance. Ask an administrator to create the
          GitHub App from the admin settings.
        </div>
      ) : (
        <div className="space-y-2">
          {status.installations.length === 0 ? (
            <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-muted/20 px-6 py-8 text-center">
              <IoLogoGithub className="h-5 w-5" />
              <p className="mt-2 text-sm font-medium">No GitHub account connected</p>
              <p className="text-xs text-muted-foreground">
                Install the App on your account or organization. The App only sees the repositories
                you grant.
              </p>
              <Button
                size="sm"
                variant="outline"
                className="mt-3 gap-1.5"
                onClick={handleConnect}
                disabled={connecting}
              >
                {connecting ? (
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                ) : (
                  <IoLogoGithub className="h-4 w-4" />
                )}
                Connect GitHub
              </Button>
            </div>
          ) : (
            <>
              {status.installations.map((installation) => {
                const state = installationStatus(installation);
                return (
                  <div
                    key={installation.installation_id}
                    className="flex items-center gap-3 rounded-lg border border-border bg-muted/20 px-3 py-2.5"
                  >
                    <IoLogoGithub className="h-4 w-4 shrink-0" />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-sm font-medium">
                          {installation.account_login}
                        </span>
                        <span className="text-xs text-muted-foreground">
                          {installation.account_type}
                        </span>
                        <span
                          className={cn(
                            "inline-flex rounded-md px-1.5 py-0.5 text-[11px] font-medium",
                            state === "active"
                              ? "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400"
                              : "bg-amber-500/15 text-amber-600 dark:text-amber-400",
                          )}
                        >
                          {state}
                        </span>
                      </div>
                      <div className="truncate text-xs text-muted-foreground">
                        The App can access {installation.repository_selection} repositories.
                      </div>
                    </div>
                    <a
                      href={`https://github.com/settings/installations/${installation.installation_id}`}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="shrink-0 text-xs text-violet-600 hover:underline dark:text-violet-400"
                    >
                      Manage
                    </a>
                  </div>
                );
              })}
              <Button
                size="sm"
                variant="outline"
                className="gap-1.5"
                onClick={handleConnect}
                disabled={connecting}
              >
                {connecting ? (
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                ) : (
                  <IoLogoGithub className="h-4 w-4" />
                )}
                Connect another account
              </Button>
            </>
          )}
          {status.connected && status.user && (
            <p className="text-xs text-muted-foreground">
              Linked as{" "}
              <a
                href={`https://github.com/${status.user.login}`}
                target="_blank"
                rel="noopener noreferrer"
                className="font-mono text-foreground hover:underline"
              >
                {status.user.login}
              </a>
              .
            </p>
          )}
          {connectError && <p className="text-xs text-destructive">{connectError}</p>}
        </div>
      )}
    </section>
  );
}
