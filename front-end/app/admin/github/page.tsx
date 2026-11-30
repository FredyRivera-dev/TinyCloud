"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useAuthStore } from "@/lib/auth-store";
import {
  createGitHubManifest,
  deleteGitHubApp,
  getAdminGitHub,
  syncGitHub,
  type GitHubAdminOverview,
  type GitHubInstallation,
  type ProjectSourceStatus,
} from "@/lib/api";
import { AppSidebar } from "@/components/layout/AppSidebar";
import { AppHeader } from "@/components/layout/AppHeader";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  CheckCircle,
  Globe,
  OpenNewWindow,
  RefreshDouble,
  Trash,
  WarningTriangle,
  Xmark,
} from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

type Notice = {
  kind: "success" | "warning" | "error";
  message: string;
};

const SOURCE_STATUS_STYLES: Record<ProjectSourceStatus, string> = {
  active: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
  suspended_install: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  repo_removed: "bg-destructive/15 text-destructive",
  branch_gone: "bg-destructive/15 text-destructive",
  needs_reconnect: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
};

const SOURCE_STATUS_LABELS: Record<ProjectSourceStatus, string> = {
  active: "active",
  suspended_install: "suspended install",
  repo_removed: "repo removed",
  branch_gone: "branch gone",
  needs_reconnect: "needs reconnect",
};

function installationState(installation: GitHubInstallation) {
  if (installation.deleted_at) return "removed";
  if (installation.suspended_at) return "suspended";
  return "active";
}

function appSettingsURL(slug: string, ownerType: string, ownerLogin: string) {
  if (ownerType === "Organization" && ownerLogin) {
    return `https://github.com/organizations/${ownerLogin}/settings/apps/${slug}`;
  }
  return `https://github.com/settings/apps/${slug}`;
}

function NoticeBanner({ notice, onDismiss }: { notice: Notice; onDismiss: () => void }) {
  return (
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
        onClick={onDismiss}
        aria-label="Dismiss message"
        className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
      >
        <Xmark className="h-4 w-4" />
      </button>
    </div>
  );
}

export default function AdminGitHubPage() {
  const router = useRouter();
  const token = useAuthStore((s) => s.token);
  const role = useAuthStore((s) => s.role);

  const [overview, setOverview] = useState<GitHubAdminOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [fetchError, setFetchError] = useState<string | null>(null);
  const [notice, setNotice] = useState<Notice | null>(null);

  const [domainId, setDomainId] = useState("");
  const [ownerType, setOwnerType] = useState<"User" | "Organization">("User");
  const [ownerLogin, setOwnerLogin] = useState("");
  const [appName, setAppName] = useState("");
  const [creating, setCreating] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);

  const [syncing, setSyncing] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  useEffect(() => {
    if (token === null) {
      const timer = setTimeout(() => {
        const current = useAuthStore.getState();
        if (!current.token) router.replace("/login");
        else if (current.role !== "admin") router.replace("/home");
      }, 100);
      return () => clearTimeout(timer);
    }
    if (!token) router.replace("/login");
    else if (role !== "admin") router.replace("/home");
  }, [token, role, router]);

  const applyOverview = useCallback((data: GitHubAdminOverview) => {
    setOverview(data);
    setFetchError(null);
    setDomainId((current) => current || (data.domains.length === 1 ? data.domains[0].id : ""));
  }, []);

  const load = useCallback(async () => {
    try {
      const data = await getAdminGitHub();
      applyOverview(data);
    } catch (err) {
      setFetchError(err instanceof Error ? err.message : "Failed to load GitHub settings");
    } finally {
      setLoading(false);
    }
  }, [applyOverview]);

  useEffect(() => {
    if (!token || role !== "admin") return;
    let cancelled = false;
    async function loadOverview() {
      try {
        const data = await getAdminGitHub();
        if (cancelled) return;
        setOverview(data);
        setFetchError(null);
        setDomainId((current) => current || (data.domains.length === 1 ? data.domains[0].id : ""));
      } catch (err) {
        if (!cancelled) {
          setFetchError(err instanceof Error ? err.message : "Failed to load GitHub settings");
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    void loadOverview();
    return () => {
      cancelled = true;
    };
  }, [token, role]);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const state = params.get("github");
    if (!state) return;
    window.history.replaceState({}, "", "/admin/github");
    const timer = setTimeout(() => {
      if (state === "created") {
        setNotice({
          kind: "success",
          message:
            "GitHub App created. Install it on your account or organization to list repositories.",
        });
      } else if (state === "manifest_failed") {
        setNotice({
          kind: "error",
          message: "GitHub App creation did not finish. Try again from this page.",
        });
      }
    }, 0);
    return () => clearTimeout(timer);
  }, []);

  async function handleCreateManifest(e: React.FormEvent) {
    e.preventDefault();
    if (!domainId) {
      setFormError("Select a linked domain");
      return;
    }
    if (ownerType === "Organization" && !ownerLogin.trim()) {
      setFormError("Enter the GitHub organization login");
      return;
    }
    setFormError(null);
    setCreating(true);
    try {
      const manifest = await createGitHubManifest({
        domain_id: domainId,
        owner_type: ownerType,
        owner_login: ownerLogin.trim(),
        app_name: appName.trim(),
        public: false,
      });
      const form = document.createElement("form");
      form.method = "POST";
      form.action = manifest.action_url;
      form.style.display = "none";
      const input = document.createElement("input");
      input.type = "hidden";
      input.name = "manifest";
      input.value = manifest.manifest;
      form.appendChild(input);
      document.body.appendChild(form);
      form.submit();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Could not start GitHub App creation");
      setCreating(false);
    }
  }

  async function handleSync() {
    setSyncing(true);
    setNotice(null);
    try {
      const data = await syncGitHub();
      setOverview(data);
      setNotice({ kind: "success", message: "GitHub installations synced." });
    } catch (err) {
      setNotice({
        kind: "error",
        message: err instanceof Error ? err.message : "Could not sync GitHub installations",
      });
    } finally {
      setSyncing(false);
    }
  }

  async function handleDelete() {
    setDeleteError(null);
    setDeleting(true);
    try {
      await deleteGitHubApp();
      setDeleteOpen(false);
      setNotice({
        kind: "success",
        message:
          "GitHub App configuration removed. The App itself still exists on GitHub and can be deleted there.",
      });
      setOverview(null);
      setLoading(true);
      setDomainId("");
      setOwnerType("User");
      setOwnerLogin("");
      setAppName("");
      await load();
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : "Could not remove the GitHub App");
    } finally {
      setDeleting(false);
    }
  }

  if (loading || token === null) {
    return (
      <div className="flex min-h-screen bg-background text-foreground">
        <AppSidebar active="github" />
        <div className="flex flex-1 flex-col">
          <AppHeader title="GitHub" description="Loading GitHub App settings" />
          <main className="flex-1 bg-background">
            <div className="mx-auto w-full max-w-5xl space-y-4 px-4 py-6 lg:px-6">
              <Skeleton className="h-8 w-48" />
              <Skeleton className="h-40 w-full" />
              <Skeleton className="h-40 w-full" />
            </div>
          </main>
        </div>
      </div>
    );
  }

  const app = overview?.status.app;
  const domains = overview?.domains ?? [];
  const installations = overview?.installations ?? [];
  const sources = overview?.sources ?? [];
  const domainItems = domains.map((domain) => ({
    value: domain.id,
    label: `${domain.hostname} (${domain.name})`,
  }));
  const ownerItems = [
    { value: "User", label: "Your GitHub account" },
    { value: "Organization", label: "An organization" },
  ];

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <AppSidebar active="github" />
      <div className="flex min-h-screen min-w-0 flex-1 flex-col">
        <AppHeader title="GitHub" description="GitHub App and repository links" />
        <main className="flex-1 bg-background">
          <div className="mx-auto w-full max-w-5xl space-y-6 px-4 py-6 lg:px-6">
            {notice && <NoticeBanner notice={notice} onDismiss={() => setNotice(null)} />}
            {fetchError && (
              <div className="flex items-center justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
                <span className="min-w-0 break-words">{fetchError}</span>
                <Button variant="outline" size="xs" className="shrink-0" onClick={() => void load()}>
                  Retry
                </Button>
              </div>
            )}

            {!overview ? (
              <Card>
                <CardContent className="flex flex-col items-start gap-3 py-8">
                  <p className="text-sm text-destructive">
                    {fetchError ?? "Could not load GitHub settings."}
                  </p>
                  <Button variant="outline" size="sm" onClick={() => void load()}>
                    Retry
                  </Button>
                </CardContent>
              </Card>
            ) : !app ? (
              <>
                <Card>
                  <CardHeader>
                    <CardTitle className="flex items-center gap-2">
                      <IoLogoGithub className="h-4 w-4" />
                      Create the GitHub App
                    </CardTitle>
                    <CardDescription>
                      TinyCloud uses one GitHub App per instance to list repositories and, later,
                      publish commit checks. The App is created through GitHub&apos;s manifest flow.
                    </CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    {domains.length === 0 ? (
                      <div className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
                        <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                        <span>
                          A public domain with a main route is required. Link one in{" "}
                          <Link href="/admin/domains" className="font-medium underline">
                            Domains
                          </Link>{" "}
                          first.
                        </span>
                      </div>
                    ) : (
                      <div className="flex items-start gap-2 rounded-md border border-border bg-muted/20 px-3 py-2 text-sm text-muted-foreground">
                        <Globe className="mt-0.5 h-4 w-4 shrink-0" />
                        <span>
                          The selected domain becomes the App&apos;s public URL and cannot be
                          unlinked until the App configuration is removed.
                        </span>
                      </div>
                    )}

                    <form onSubmit={handleCreateManifest} className="space-y-4">
                      <div className="space-y-2">
                        <Label>Domain</Label>
                        <Select
                          items={domainItems}
                          value={domainId}
                          onValueChange={(value) => setDomainId(value ?? "")}
                          disabled={creating || domains.length === 0}
                        >
                          <SelectTrigger className="h-9 w-full text-xs">
                            <SelectValue placeholder="Select a linked domain" />
                          </SelectTrigger>
                          <SelectContent>
                            {domains.map((domain) => (
                              <SelectItem key={domain.id} value={domain.id}>
                                {domain.hostname} ({domain.name})
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>

                      <div className="grid gap-4 sm:grid-cols-2">
                        <div className="space-y-2">
                          <Label>Owner</Label>
                          <Select
                            items={ownerItems}
                            value={ownerType}
                            onValueChange={(value) =>
                              setOwnerType(value === "Organization" ? "Organization" : "User")
                            }
                            disabled={creating}
                          >
                            <SelectTrigger className="h-9 w-full text-xs">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value="User">Your GitHub account</SelectItem>
                              <SelectItem value="Organization">An organization</SelectItem>
                            </SelectContent>
                          </Select>
                        </div>
                        <div className="space-y-2">
                          <Label htmlFor="github-owner-login">
                            Organization login{ownerType === "User" ? " (optional)" : ""}
                          </Label>
                          <Input
                            id="github-owner-login"
                            value={ownerLogin}
                            onChange={(e) => setOwnerLogin(e.target.value)}
                            placeholder={ownerType === "User" ? "Not needed" : "my-organization"}
                            disabled={creating || ownerType === "User"}
                          />
                        </div>
                      </div>

                      <div className="space-y-2">
                        <Label htmlFor="github-app-name">App name (optional)</Label>
                        <Input
                          id="github-app-name"
                          value={appName}
                          onChange={(e) => setAppName(e.target.value)}
                          placeholder="TinyCloud"
                          maxLength={34}
                          disabled={creating}
                        />
                        <p className="text-xs text-muted-foreground">
                          GitHub appends a unique suffix if the name is taken. Maximum 34 characters.
                        </p>
                      </div>

                      {formError && (
                        <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
                          {formError}
                        </div>
                      )}

                      <Button
                        type="submit"
                        disabled={creating || domains.length === 0 || !domainId}
                        className="gap-1.5"
                      >
                        {creating ? (
                          <RefreshDouble className="h-4 w-4 animate-spin" />
                        ) : (
                          <IoLogoGithub className="h-4 w-4" />
                        )}
                        {creating ? "Opening GitHub..." : "Continue to GitHub"}
                      </Button>
                    </form>
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>How it works</CardTitle>
                    <CardDescription>What happens after you continue.</CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-2 text-sm text-muted-foreground">
                    <p>1. GitHub shows the App manifest. Review it and create the App.</p>
                    <p>
                      2. GitHub returns the App credentials to TinyCloud. They are encrypted with
                      the instance encryption key.
                    </p>
                    <p>
                      3. Install the App on your account or organization. Only repositories with
                      tinycloud.json can be linked to a project.
                    </p>
                  </CardContent>
                </Card>
              </>
            ) : (
              <>
                <Card>
                  <CardHeader>
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="min-w-0 space-y-1.5">
                        <CardTitle className="flex items-center gap-2">
                          <IoLogoGithub className="h-4 w-4" />
                          {app.name}
                        </CardTitle>
                        <CardDescription>
                          One App per TinyCloud instance. Credentials are stored encrypted.
                        </CardDescription>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <Button
                          variant="outline"
                          size="sm"
                          className="gap-1.5"
                          onClick={handleSync}
                          disabled={syncing}
                        >
                          <RefreshDouble className={cn("h-4 w-4", syncing && "animate-spin")} />
                          Sync
                        </Button>
                        <a
                          href={appSettingsURL(app.slug, app.owner_type, app.owner_login)}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex h-7 items-center gap-1.5 rounded-lg border border-border bg-background px-2.5 text-[0.8rem] font-medium hover:bg-muted"
                        >
                          <OpenNewWindow className="h-3.5 w-3.5" />
                          Open on GitHub
                        </a>
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <dl className="grid gap-3 text-sm sm:grid-cols-2">
                      <div>
                        <dt className="text-xs text-muted-foreground">App slug</dt>
                        <dd className="font-mono">{app.slug}</dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted-foreground">App ID</dt>
                        <dd className="font-mono">{app.app_id}</dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted-foreground">Owner</dt>
                        <dd>
                          {app.owner_login} ({app.owner_type})
                        </dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted-foreground">Public URL</dt>
                        <dd className="break-all font-mono text-xs">{app.public_url}</dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted-foreground">Webhook</dt>
                        <dd className="inline-flex items-center gap-1.5">
                          {app.webhook_verified_at ? (
                            <>
                              <CheckCircle className="h-3.5 w-3.5 text-emerald-500" />
                              Verified
                            </>
                          ) : (
                            <>
                              <WarningTriangle className="h-3.5 w-3.5 text-amber-500" />
                              Waiting for the first delivery
                            </>
                          )}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-xs text-muted-foreground">Webhook URL</dt>
                        <dd className="break-all font-mono text-xs">{app.public_url}/api/webhooks/github</dd>
                      </div>
                    </dl>

                    {overview?.status.warnings && overview.status.warnings.length > 0 && (
                      <div className="space-y-2">
                        {overview.status.warnings.map((warning) => (
                          <div
                            key={warning}
                            className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300"
                          >
                            <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                            <span>{warning}</span>
                          </div>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="space-y-1.5">
                        <CardTitle>Installations</CardTitle>
                        <CardDescription>
                          Accounts where the App is installed. Users connect their own account from
                          their profile.
                        </CardDescription>
                      </div>
                      <Button
                        variant="outline"
                        size="sm"
                        className="gap-1.5"
                        render={<Link href="/profile" />}
                      >
                        <IoLogoGithub className="h-4 w-4" />
                        Connect from profile
                      </Button>
                    </div>
                  </CardHeader>
                  <CardContent>
                    {installations.length === 0 ? (
                      <p className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-5 text-sm text-muted-foreground">
                        The App is not installed on any account yet. Install it to start listing
                        repositories.
                      </p>
                    ) : (
                      <div className="divide-y divide-border rounded-lg border border-border">
                        {installations.map((installation) => {
                          const state = installationState(installation);
                          return (
                            <div
                              key={installation.installation_id}
                              className="flex flex-wrap items-center justify-between gap-3 px-3 py-2.5"
                            >
                              <div className="min-w-0">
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
                                <p className="text-xs text-muted-foreground">
                                  Installation {installation.installation_id} ·{" "}
                                  {installation.repository_selection} repositories
                                </p>
                              </div>
                              <a
                                href={`https://github.com/settings/installations/${installation.installation_id}`}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="text-xs text-violet-600 hover:underline dark:text-violet-400"
                              >
                                Manage
                              </a>
                            </div>
                          );
                        })}
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>Linked projects</CardTitle>
                    <CardDescription>
                      Project repositories linked to this App. Only admins and project owners can
                      link or unlink a repository.
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    {sources.length === 0 ? (
                      <p className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-5 text-sm text-muted-foreground">
                        No project has a linked repository yet.
                      </p>
                    ) : (
                      <div className="divide-y divide-border rounded-lg border border-border">
                        {sources.map((source) => (
                          <div
                            key={source.project_id}
                            className="flex flex-wrap items-center justify-between gap-3 px-3 py-2.5"
                          >
                            <div className="min-w-0">
                              <Link
                                href={`/projects/${source.project_id}`}
                                className="truncate text-sm font-medium hover:underline"
                              >
                                {source.project_name || source.project_id}
                              </Link>
                              <p className="truncate font-mono text-xs text-muted-foreground">
                                {source.repo} · {source.branch}
                              </p>
                            </div>
                            <span
                              className={cn(
                                "inline-flex rounded-md px-1.5 py-0.5 text-[11px] font-medium",
                                SOURCE_STATUS_STYLES[source.status],
                              )}
                            >
                              {SOURCE_STATUS_LABELS[source.status]}
                            </span>
                          </div>
                        ))}
                      </div>
                    )}
                  </CardContent>
                </Card>

                <section className="space-y-3">
                  <div>
                    <h2 className="text-base font-semibold tracking-tight">Danger zone</h2>
                    <p className="text-xs text-muted-foreground">
                      Remove the GitHub App configuration from this instance.
                    </p>
                  </div>
                  <div className="flex flex-col gap-3 rounded-xl border border-destructive/30 bg-destructive/5 p-4 sm:flex-row sm:items-center sm:justify-between">
                    <div className="space-y-0.5">
                      <p className="text-sm font-medium">Remove GitHub App configuration</p>
                      <p className="text-xs text-muted-foreground">
                        Deletes the encrypted credentials and unlinks every project repository.
                        The App on GitHub is not deleted.
                      </p>
                    </div>
                    <Button
                      variant="destructive"
                      size="sm"
                      className="shrink-0 gap-1.5"
                      onClick={() => setDeleteOpen(true)}
                    >
                      <Trash className="h-4 w-4" />
                      Remove configuration
                    </Button>
                  </div>
                </section>
              </>
            )}
          </div>
        </main>
      </div>

      <Dialog
        open={deleteOpen}
        onOpenChange={(open) => {
          setDeleteOpen(open);
          if (!open) setDeleteError(null);
        }}
      >
        <DialogContent className="sm:max-w-[460px]">
          <DialogHeader>
            <DialogTitle>Remove the GitHub App configuration?</DialogTitle>
            <DialogDescription>
              This deletes the encrypted App credentials, installations, and repository links from
              TinyCloud. It does not delete the App on GitHub. Remove the App there as well if you
              do not plan to use it again.
            </DialogDescription>
          </DialogHeader>
          {deleteError && (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {deleteError}
            </div>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setDeleteOpen(false)}
              disabled={deleting}
            >
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              onClick={handleDelete}
              disabled={deleting}
            >
              {deleting ? (
                <>
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                  Removing...
                </>
              ) : (
                "Remove configuration"
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
