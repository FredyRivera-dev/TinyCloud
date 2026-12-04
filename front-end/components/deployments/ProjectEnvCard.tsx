"use client";

import { useCallback, useEffect, useState } from "react";
import {
  deleteProjectEnv,
  getProjectEnv,
  setProjectEnv,
  type ProjectEnv,
  type ProjectEnvVar,
} from "@/lib/api";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { CheckCircle, Key, RefreshDouble, Trash, WarningTriangle } from "iconoir-react";

const ENV_NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

function formatDate(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString();
}

export function ProjectEnvCard({
  projectId,
  canManage,
}: {
  projectId: string;
  canManage: boolean;
}) {
  const [data, setData] = useState<ProjectEnv | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const next = await getProjectEnv(projectId);
      setData(next);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not load environment variables");
    }
  }, [projectId]);

  useEffect(() => {
    let cancelled = false;
    async function loadInitial() {
      try {
        const next = await getProjectEnv(projectId);
        if (cancelled) return;
        setData(next);
        setError(null);
      } catch (err) {
        if (cancelled) return;
        setError(err instanceof Error ? err.message : "Could not load environment variables");
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    void loadInitial();
    return () => {
      cancelled = true;
    };
  }, [projectId]);

  const variables = data?.variables ?? [];
  const trimmedName = name.trim();
  const exists = variables.some((variable) => variable.name === trimmedName);

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    setError(null);
    setNotice(null);
    if (!ENV_NAME_PATTERN.test(trimmedName)) {
      setError("Names must start with a letter or underscore and contain only letters, numbers and underscores.");
      return;
    }
    setSaving(true);
    try {
      await setProjectEnv(projectId, trimmedName, value);
      setNotice(`${trimmedName} saved. Values are encrypted and never shown again.`);
      setName("");
      setValue("");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save the environment variable");
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete(variable: ProjectEnvVar) {
    if (!window.confirm(`Delete the environment variable ${variable.name}?`)) return;
    setDeleting(variable.name);
    setError(null);
    setNotice(null);
    try {
      await deleteProjectEnv(projectId, variable.name);
      await load();
      setNotice(`${variable.name} deleted.`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not delete the environment variable");
    } finally {
      setDeleting(null);
    }
  }

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1.5">
            <CardTitle className="flex items-center gap-2 text-base font-semibold tracking-tight">
              <Key className="h-4 w-4" />
              Environment variables
            </CardTitle>
            <CardDescription>
              Values are stored encrypted and never shown again. The deployer injects them at
              deployment time; repository <span className="font-mono text-xs">.env</span> and{" "}
              <span className="font-mono text-xs">env_file</span> values are ignored.
            </CardDescription>
          </div>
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
        </div>
      </CardHeader>
      <CardContent className="space-y-4">
        {canManage && (
          <form onSubmit={handleSubmit} className="space-y-3 rounded-lg border border-border p-3">
            <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_auto] sm:items-end">
              <div className="space-y-1.5">
                <Label htmlFor="env-name">Name</Label>
                <Input
                  id="env-name"
                  value={name}
                  onChange={(event) => {
                    setName(event.target.value);
                    setNotice(null);
                  }}
                  placeholder="RESEND_KEY"
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono"
                  disabled={saving}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="env-value">Value</Label>
                <Input
                  id="env-value"
                  type="password"
                  value={value}
                  onChange={(event) => {
                    setValue(event.target.value);
                    setNotice(null);
                  }}
                  placeholder={exists ? "Enter the new value" : "Enter the value"}
                  autoComplete="new-password"
                  disabled={saving}
                />
              </div>
              <Button type="submit" size="sm" className="gap-1.5" disabled={saving}>
                {saving ? (
                  <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
                ) : exists ? (
                  <CheckCircle className="h-3.5 w-3.5" />
                ) : null}
                {saving ? "Saving..." : exists ? "Update value" : "Add variable"}
              </Button>
            </div>
            <p className="text-[11px] text-muted-foreground">
              Existing names are updated in place. Changes take effect on the next deployment.
            </p>
          </form>
        )}

        {error && (
          <div className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
            <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{error}</span>
          </div>
        )}
        {notice && (
          <div className="flex items-start gap-2 rounded-md border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-400">
            <CheckCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{notice}</span>
          </div>
        )}

        {loading ? (
          <div className="space-y-2">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : variables.length === 0 ? (
          <div className="rounded-lg border border-dashed border-border bg-muted/20 px-4 py-5">
            <p className="text-sm font-medium">No environment variables yet</p>
            <p className="mt-1 text-xs text-muted-foreground">
              Add every variable the Compose file needs before deploying.
            </p>
          </div>
        ) : (
          <div className="divide-y divide-border rounded-lg border border-border">
            {variables.map((variable) => (
              <div
                key={variable.name}
                className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5"
              >
                <div className="min-w-0 space-y-0.5">
                  <p className="truncate font-mono text-xs font-medium">{variable.name}</p>
                  <p className="text-[11px] text-muted-foreground">
                    Updated {formatDate(variable.updated_at)}
                  </p>
                </div>
                {canManage && (
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    onClick={() => void handleDelete(variable)}
                    disabled={deleting !== null}
                    title={`Delete ${variable.name}`}
                  >
                    {deleting === variable.name ? (
                      <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Trash className="h-3.5 w-3.5" />
                    )}
                  </Button>
                )}
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
