"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { GenerateConfigDialog } from "@/components/github/GenerateConfigDialog";
import { cn } from "@/lib/utils";
import {
  getProfileGitHub,
  getProjectSourceBranches,
  getProjectSourceRepos,
  linkProjectSource,
  type GitHubBranch,
  type GitHubProfileStatus,
  type GitHubRepo,
  type GitHubRepoConfigStatus,
} from "@/lib/api";
import { Plus, RefreshDouble } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

const CONFIG_STATUS_LABELS: Record<GitHubRepoConfigStatus, string> = {
  ready: "tinycloud.json found",
  missing_config: "needs tinycloud.json",
  invalid_config: "invalid tinycloud.json",
};

const CONFIG_STATUS_STYLES: Record<GitHubRepoConfigStatus, string> = {
  ready: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-400",
  missing_config: "bg-amber-500/15 text-amber-600 dark:text-amber-400",
  invalid_config: "bg-destructive/15 text-destructive",
};

type Props = {
  projectId: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onLinked: () => void;
};

export function LinkSourceDialog({ projectId, open, onOpenChange, onLinked }: Props) {
  const [profile, setProfile] = useState<GitHubProfileStatus | null>(null);
  const [profileLoading, setProfileLoading] = useState(true);
  const [profileError, setProfileError] = useState<string | null>(null);
  const [installationId, setInstallationId] = useState("");
  const [repos, setRepos] = useState<GitHubRepo[]>([]);
  const [reposLoading, setReposLoading] = useState(false);
  const [reposError, setReposError] = useState<string | null>(null);
  const [canWriteContents, setCanWriteContents] = useState(false);
  const [repo, setRepo] = useState("");
  const [branches, setBranches] = useState<GitHubBranch[]>([]);
  const [branchesLoading, setBranchesLoading] = useState(false);
  const [branch, setBranch] = useState("");
  const [formError, setFormError] = useState<string | null>(null);
  const [linking, setLinking] = useState(false);
  const [generateOpen, setGenerateOpen] = useState(false);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    getProfileGitHub()
      .then((data) => {
        if (cancelled) return;
        setProfile(data);
        if (data.installations.length === 1) {
          setInstallationId(String(data.installations[0].installation_id));
          setReposLoading(true);
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setProfileError(err instanceof Error ? err.message : "Could not load GitHub accounts");
      })
      .finally(() => {
        if (!cancelled) setProfileLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open]);

  useEffect(() => {
    if (!installationId) return;
    let cancelled = false;
    getProjectSourceRepos(projectId, Number(installationId))
      .then((data) => {
        if (cancelled) return;
        setRepos(data.repositories);
        setCanWriteContents(data.can_write_contents);
        if (data.repositories.length === 1) {
          setRepo(data.repositories[0].full_name);
          setBranchesLoading(true);
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setRepos([]);
        setCanWriteContents(false);
        setReposError(err instanceof Error ? err.message : "Could not load repositories");
      })
      .finally(() => {
        if (!cancelled) setReposLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [installationId, projectId]);

  useEffect(() => {
    if (!repo || !installationId) return;
    let cancelled = false;
    getProjectSourceBranches(projectId, Number(installationId), repo)
      .then((data) => {
        if (cancelled) return;
        setBranches(data);
        const selected = repos.find((r) => r.full_name === repo);
        const preferred = selected?.default_branch;
        if (preferred && data.some((b) => b.name === preferred)) setBranch(preferred);
        else if (data.length > 0) setBranch(data[0].name);
      })
      .catch(() => {
        if (cancelled) return;
        setBranches([]);
        setBranch("");
      })
      .finally(() => {
        if (!cancelled) setBranchesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repo, installationId, projectId, repos]);

  function handleInstallationChange(value: string) {
    if (value === installationId) return;
    setInstallationId(value);
    setRepos([]);
    setCanWriteContents(false);
    setRepo("");
    setBranches([]);
    setBranch("");
    setReposError(null);
    setFormError(null);
    setBranchesLoading(false);
    setReposLoading(!!value);
    setGenerateOpen(false);
  }

  function handleRepoChange(value: string) {
    if (value === repo) return;
    setRepo(value);
    setBranches([]);
    setBranch("");
    setFormError(null);
    setBranchesLoading(!!value);
  }

  function handleOpenChange(next: boolean) {
    onOpenChange(next);
    if (!next) {
      setFormError(null);
      setProfileError(null);
      setProfile(null);
      setProfileLoading(true);
      setInstallationId("");
      setRepos([]);
      setCanWriteContents(false);
      setRepo("");
      setBranches([]);
      setBranch("");
      setReposError(null);
      setReposLoading(false);
      setBranchesLoading(false);
      setGenerateOpen(false);
    }
  }

  async function handleLink() {
    if (!installationId) {
      setFormError("Select a GitHub account");
      return;
    }
    if (!repo) {
      setFormError("Select a repository");
      return;
    }
    if (!branch) {
      setFormError("Select a branch");
      return;
    }
    setFormError(null);
    setLinking(true);
    try {
      await linkProjectSource(projectId, {
        installation_id: Number(installationId),
        repo,
        branch,
      });
      handleOpenChange(false);
      onLinked();
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Could not link the repository");
    } finally {
      setLinking(false);
    }
  }

  function handleGenerate() {
    if (!installationId) {
      setFormError("Select a GitHub account");
      return;
    }
    if (!repo) {
      setFormError("Select a repository");
      return;
    }
    if (!branch) {
      setFormError("Select a branch");
      return;
    }
    setFormError(null);
    setGenerateOpen(true);
  }

  const selectedRepo = repos.find((r) => r.full_name === repo);
  const configStatus = selectedRepo?.config_status;
  const needsGeneration = !!selectedRepo && configStatus !== "ready";
  const generationReady =
    !!installationId && !!repo && !!branch && !reposLoading && !branchesLoading;
  const installationItems = (profile?.installations ?? []).map((installation) => ({
    value: String(installation.installation_id),
    label: `${installation.account_login} (${installation.account_type})`,
  }));
  const repoItems = repos.map((item) => ({
    value: item.full_name,
    label: `${item.full_name}${item.private ? " (private)" : ""} · ${item.default_branch} · ${
      CONFIG_STATUS_LABELS[item.config_status]
    }`,
  }));
  const branchItems = branches.map((item) => ({
    value: item.name,
    label: `${item.name}${selectedRepo?.default_branch === item.name ? " (default)" : ""}${
      item.protected ? " (protected)" : ""
    }`,
  }));

  return (
    <>
      <Dialog open={open && !generateOpen} onOpenChange={handleOpenChange}>
        <DialogContent className="sm:max-w-[520px]">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <IoLogoGithub className="h-4 w-4" />
              Link a repository
            </DialogTitle>
            <DialogDescription>
              All repositories in the installation are listed. Repositories with tinycloud.json
              can be linked directly; repositories without a valid config can generate one from
              their Docker Compose file.
            </DialogDescription>
          </DialogHeader>

          {profileLoading ? (
            <div className="space-y-3">
              <Skeleton className="h-9 w-full" />
              <Skeleton className="h-9 w-full" />
              <Skeleton className="h-9 w-full" />
            </div>
          ) : profileError ? (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {profileError}
            </div>
          ) : !profile?.app_configured ? (
            <div className="rounded-md border border-border bg-muted/20 px-3 py-2 text-sm text-muted-foreground">
              GitHub is not configured on this instance. Ask an administrator to create the GitHub
              App first.
            </div>
          ) : profile.installations.length === 0 ? (
            <div className="space-y-2 rounded-md border border-border bg-muted/20 px-3 py-2 text-sm text-muted-foreground">
              <p>Connect your GitHub account from your profile to list repositories.</p>
              <Link
                href="/profile"
                className="inline-flex text-xs text-violet-600 hover:underline dark:text-violet-400"
              >
                Open profile
              </Link>
            </div>
          ) : (
            <div className="space-y-3">
              <div className="space-y-2">
                <Label>GitHub account</Label>
                <Select
                  items={installationItems}
                  value={installationId}
                  onValueChange={(value) => handleInstallationChange(value ?? "")}
                  disabled={linking}
                >
                  <SelectTrigger className="h-9 w-full text-xs">
                    <SelectValue placeholder="Select GitHub account" />
                  </SelectTrigger>
                  <SelectContent>
                    {profile.installations.map((installation) => (
                      <SelectItem
                        key={installation.installation_id}
                        value={String(installation.installation_id)}
                      >
                        {installation.account_login} ({installation.account_type})
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              {installationId && (
                <div className="space-y-2">
                  <Label>Repository</Label>
                  {reposLoading ? (
                    <Skeleton className="h-9 w-full" />
                  ) : reposError ? (
                    <p className="text-xs text-destructive">{reposError}</p>
                  ) : repos.length === 0 ? (
                    <p className="text-xs text-muted-foreground">
                      No repositories are available in this installation. Grant access to a
                      repository in GitHub and try again.
                    </p>
                  ) : (
                    <>
                      <Select
                        items={repoItems}
                        value={repo}
                        onValueChange={(value) => handleRepoChange(value ?? "")}
                        disabled={linking}
                      >
                        <SelectTrigger className="h-9 w-full text-xs">
                          <SelectValue placeholder="Select repository" />
                        </SelectTrigger>
                        <SelectContent>
                          {repos.map((item) => (
                            <SelectItem key={item.repo_id} value={item.full_name}>
                              {item.full_name}
                              {item.private ? " (private)" : ""} · {item.default_branch} ·{" "}
                              {CONFIG_STATUS_LABELS[item.config_status]}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      {selectedRepo && configStatus && (
                        <div className="flex flex-wrap items-center gap-2 text-xs">
                          <span
                            className={cn(
                              "inline-flex rounded-md px-1.5 py-0.5 text-[11px] font-medium",
                              CONFIG_STATUS_STYLES[configStatus],
                            )}
                          >
                            {CONFIG_STATUS_LABELS[configStatus]}
                          </span>
                          {configStatus !== "ready" && (
                            <span className="text-muted-foreground">
                              Generate a config from the Compose file or link anyway.
                            </span>
                          )}
                        </div>
                      )}
                    </>
                  )}
                </div>
              )}

              {repo && (
                <div className="space-y-2">
                  <Label>Branch</Label>
                  {branchesLoading ? (
                    <Skeleton className="h-9 w-full" />
                  ) : branches.length === 0 ? (
                    <p className="text-xs text-muted-foreground">No branches found.</p>
                  ) : (
                    <Select
                      items={branchItems}
                      value={branch}
                      onValueChange={(value) => setBranch(value ?? "")}
                      disabled={linking}
                    >
                      <SelectTrigger className="h-9 w-full text-xs">
                        <SelectValue placeholder="Select branch" />
                      </SelectTrigger>
                      <SelectContent>
                        {branches.map((item) => (
                          <SelectItem key={item.name} value={item.name}>
                            {item.name}
                            {selectedRepo?.default_branch === item.name ? " (default)" : ""}
                            {item.protected ? " (protected)" : ""}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                </div>
              )}
            </div>
          )}

          {formError && (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {formError}
            </div>
          )}

          <DialogFooter className="sm:flex-wrap">
            <Button
              type="button"
              variant="outline"
              onClick={() => handleOpenChange(false)}
              disabled={linking}
            >
              Cancel
            </Button>
            {needsGeneration && (
              <Button
                type="button"
                variant="outline"
                onClick={handleLink}
                disabled={
                  linking ||
                  !profile?.app_configured ||
                  profile.installations.length === 0 ||
                  !installationId ||
                  !repo ||
                  !branch
                }
                className="gap-1.5"
              >
                {linking ? (
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                ) : (
                  <IoLogoGithub className="h-4 w-4" />
                )}
                Link repository
              </Button>
            )}
            {needsGeneration ? (
              <Button
                type="button"
                onClick={handleGenerate}
                disabled={linking || !generationReady}
                className="gap-1.5"
              >
                <Plus className="h-4 w-4" />
                Generate tinycloud.json
              </Button>
            ) : (
              <Button
                type="button"
                onClick={handleLink}
                disabled={
                  linking ||
                  !profile?.app_configured ||
                  profile.installations.length === 0 ||
                  !installationId ||
                  !repo ||
                  !branch
                }
                className="gap-1.5"
              >
                {linking ? (
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                ) : (
                  <IoLogoGithub className="h-4 w-4" />
                )}
                {linking ? "Linking..." : "Link repository"}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {open && generateOpen && (
        <GenerateConfigDialog
          projectId={projectId}
          installationId={Number(installationId) || 0}
          repo={repo}
          branch={branch}
          canWriteContents={canWriteContents}
          open={open && generateOpen}
          onOpenChange={(next) => setGenerateOpen(next)}
          onCommitted={() => {
            setGenerateOpen(false);
            handleOpenChange(false);
            onLinked();
          }}
        />
      )}
    </>
  );
}
