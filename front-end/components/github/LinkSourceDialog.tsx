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
import {
  getProfileGitHub,
  getProjectSourceBranches,
  getProjectSourceRepos,
  linkProjectSource,
  type GitHubBranch,
  type GitHubProfileStatus,
  type GitHubRepo,
} from "@/lib/api";
import { RefreshDouble } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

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
  const [repo, setRepo] = useState("");
  const [branches, setBranches] = useState<GitHubBranch[]>([]);
  const [branchesLoading, setBranchesLoading] = useState(false);
  const [branch, setBranch] = useState("");
  const [formError, setFormError] = useState<string | null>(null);
  const [linking, setLinking] = useState(false);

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
        setRepos(data);
        if (data.length === 1) {
          setRepo(data[0].full_name);
          setBranchesLoading(true);
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setRepos([]);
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
    setRepo("");
    setBranches([]);
    setBranch("");
    setReposError(null);
    setBranchesLoading(false);
    setReposLoading(!!value);
  }

  function handleRepoChange(value: string) {
    if (value === repo) return;
    setRepo(value);
    setBranches([]);
    setBranch("");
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
      setRepo("");
      setBranches([]);
      setBranch("");
      setReposError(null);
      setReposLoading(false);
      setBranchesLoading(false);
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

  const selectedRepo = repos.find((r) => r.full_name === repo);
  const installationItems = (profile?.installations ?? []).map((installation) => ({
    value: String(installation.installation_id),
    label: `${installation.account_login} (${installation.account_type})`,
  }));
  const repoItems = repos.map((item) => ({
    value: item.full_name,
    label: `${item.full_name}${item.private ? " (private)" : ""} · ${item.default_branch}`,
  }));
  const branchItems = branches.map((item) => ({
    value: item.name,
    label: `${item.name}${selectedRepo?.default_branch === item.name ? " (default)" : ""}${
      item.protected ? " (protected)" : ""
    }`,
  }));

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-[480px]">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <IoLogoGithub className="h-4 w-4" />
            Link a repository
          </DialogTitle>
          <DialogDescription>
            Only repositories with a valid tinycloud.json on the selected branch are listed.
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
                    No eligible repositories. Add tinycloud.json to a repository and try again.
                  </p>
                ) : (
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
                          {item.private ? " (private)" : ""} · {item.default_branch}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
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

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => handleOpenChange(false)}
            disabled={linking}
          >
            Cancel
          </Button>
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
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
