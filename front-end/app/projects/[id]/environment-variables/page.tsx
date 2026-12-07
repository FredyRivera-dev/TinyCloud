"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ProjectNotices } from "@/components/projects/ProjectNotices";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { EnvVarDialog } from "@/components/deployments/EnvVarDialog";
import { ConfirmDialog } from "@/components/common/ConfirmDialog";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { deleteProjectEnv, getProjectEnv, revealProjectEnv, type ProjectEnv, type ProjectEnvVar } from "@/lib/api";
import { ENV_NAME_PATTERN, parseDotenv, type EnvPair } from "@/lib/env";
import { timeAgo } from "@/lib/format";
import { CheckCircle, EditPencil, Eye, EyeClosed, Lock, MoreVert, Plus, Search, Trash, Upload } from "iconoir-react";

const MASK = "••••••••••••";

export default function EnvironmentVariablesPage() {
  const { overview, canManage, refresh } = useLoadedProject();
  const projectId = overview.project.id;
  const [data, setData] = useState<ProjectEnv | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<ProjectEnvVar | null>(null);
  const [revealed, setRevealed] = useState<Record<string, string>>({});
  const [revealing, setRevealing] = useState<string | null>(null);
  const [importedRows, setImportedRows] = useState<EnvPair[] | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const load = useCallback(async () => {
    try {
      setData(await getProjectEnv(projectId));
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Could not load environment variables";
      if (!message.includes("Invalid or expired token")) setError(message);
    }
  }, [projectId]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  const variables = useMemo(() => {
    const q = search.trim().toLowerCase();
    return (data?.variables ?? []).filter((v) => !q || v.name.toLowerCase().includes(q));
  }, [data, search]);

  async function toggleReveal(name: string) {
    if (revealed[name] !== undefined) {
      setRevealed((prev) => {
        const next = { ...prev };
        delete next[name];
        return next;
      });
      return;
    }
    setRevealing(name);
    setError(null);
    try {
      const res = await revealProjectEnv(projectId, name);
      setRevealed((prev) => ({ ...prev, [name]: res.value }));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not reveal the value");
    } finally {
      setRevealing(null);
    }
  }

  async function afterChange(message: string) {
    setNotice(message);
    setRevealed({});
    await Promise.all([load(), refresh()]);
  }

  async function handleEnvFile(file: File) {
    setError(null);
    setNotice(null);
    if (file.size > 256 * 1024) {
      setError("The .env file must be 256 KiB or smaller.");
      return;
    }
    try {
      const text = await file.text();
      const pairs = parseDotenv(text);
      if (pairs.length === 0) {
        setError("No variables were found in that file.");
        return;
      }
      const byName = new Map<string, EnvPair>();
      for (const pair of pairs) {
        if (ENV_NAME_PATTERN.test(pair.name)) byName.set(pair.name, pair);
      }
      if (byName.size === 0) {
        setError("No valid variable names were found in that file.");
        return;
      }
      if (byName.size > 200) {
        setError("A .env file can contain at most 200 variables.");
        return;
      }
      setImportedRows([...byName.values()]);
      setEditing(null);
      setDialogOpen(true);
    } catch {
      setError("Could not read that file.");
    }
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="space-y-1">
          <h1 className="text-2xl font-semibold tracking-tight">Environment variables</h1>
          <p className="max-w-2xl text-sm text-muted-foreground">
            Values are encrypted at rest and injected by the deployer at deployment time. Variables from the repository{" "}
            <span className="font-mono text-xs">.env</span> and <span className="font-mono text-xs">env_file</span> are
            ignored.
          </p>
        </div>
        {canManage && (
          <div className="flex flex-wrap items-center gap-2">
            <input
              ref={fileInputRef}
              type="file"
              accept=".env,text/plain"
              className="hidden"
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = "";
                if (file) void handleEnvFile(file);
              }}
            />
            <Button variant="outline" size="sm" className="gap-1.5" onClick={() => fileInputRef.current?.click()}>
              <Upload className="h-3.5 w-3.5" />
              Import .env
            </Button>
            <Button
              size="sm"
              className="gap-1.5"
              onClick={() => {
                setImportedRows(null);
                setEditing(null);
                setDialogOpen(true);
              }}
            >
              <Plus className="h-3.5 w-3.5" />
              Add variable
            </Button>
          </div>
        )}
      </div>

      <ProjectNotices />

      {notice && (
        <div className="flex items-start gap-2 rounded-md border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-400">
          <CheckCircle className="mt-0.5 h-4 w-4 shrink-0" />
          <span>{notice}</span>
        </div>
      )}
      {error && (
        <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</div>
      )}

      <div className="relative w-full sm:max-w-[320px]">
        <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2" />
        <Input placeholder="Search variables" value={search} onChange={(e) => setSearch(e.target.value)} className="bg-card pl-8" />
      </div>

      <div className="border-y border-border">
        {data === null ? (
          <div className="space-y-px p-4">
            {[1, 2, 3].map((i) => (
              <Skeleton key={i} className="h-11 w-full" />
            ))}
          </div>
        ) : variables.length === 0 ? (
          <div className="flex flex-col items-center px-6 py-14 text-center">
            <div className="flex h-10 w-10 items-center justify-center rounded-full bg-muted">
              <Lock className="h-5 w-5" />
            </div>
            <p className="mt-3 text-sm font-medium">
              {data.variables.length === 0 ? "No environment variables yet" : "No variables match your search"}
            </p>
            <p className="mt-1 max-w-sm text-xs text-muted-foreground">
              {data.variables.length === 0
                ? "Add every variable your Compose file needs, or import them from a .env file."
                : "Try a different name."}
            </p>
          </div>
        ) : (
          <div className="divide-y divide-border">
            {variables.map((variable) => (
              <div
                key={variable.name}
                className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-3 px-4 py-3 md:grid-cols-[minmax(0,1.2fr)_minmax(0,1.6fr)_minmax(0,0.8fr)_auto]"
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <Lock className="h-4 w-4 shrink-0 text-muted-foreground" />
                  <p className="truncate font-mono text-sm font-medium">{variable.name}</p>
                </div>
                <div className="col-span-2 order-last flex min-w-0 items-center gap-2 md:order-none md:col-span-1">
                  <p className="min-w-0 truncate font-mono text-xs text-muted-foreground">
                    {revealed[variable.name] !== undefined ? revealed[variable.name] || "(empty)" : MASK}
                  </p>
                  {canManage && (
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => void toggleReveal(variable.name)}
                      disabled={revealing === variable.name}
                      aria-label={revealed[variable.name] !== undefined ? "Hide value" : "Reveal value"}
                    >
                      {revealed[variable.name] !== undefined ? <EyeClosed className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                    </Button>
                  )}
                </div>
                <p className="hidden text-xs text-muted-foreground md:block">Updated {timeAgo(variable.updated_at)}</p>
                <div className="flex justify-end">
                  {canManage && (
                    <DropdownMenu>
                      <DropdownMenuTrigger
                        className="flex h-8 w-8 items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-muted hover:text-foreground"
                        aria-label={`Actions for ${variable.name}`}
                      >
                        <MoreVert className="h-4 w-4" />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end" className="w-40">
                        <DropdownMenuItem
                          className="gap-2"
                          onClick={() => {
                            setEditing(variable.name);
                            setDialogOpen(true);
                          }}
                        >
                          <EditPencil className="h-4 w-4" />
                          Edit
                        </DropdownMenuItem>
                        <DropdownMenuItem variant="destructive" className="gap-2" onClick={() => setDeleting(variable)}>
                          <Trash className="h-4 w-4" />
                          Delete
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      <EnvVarDialog
        open={dialogOpen}
        onOpenChange={(open) => {
          setDialogOpen(open);
          if (!open) setImportedRows(null);
        }}
        projectId={projectId}
        existing={(data?.variables ?? []).map((v) => v.name)}
        editing={editing}
        initialRows={importedRows ?? undefined}
        canReveal={canManage}
        onSaved={(count) => void afterChange(`${count} variable${count === 1 ? "" : "s"} saved. Redeploy to apply the changes.`)}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title="Delete variable?"
        description={
          <>
            <span className="font-mono text-foreground">{deleting?.name}</span> is removed from the project. Running
            services keep their current value until the next deployment.
          </>
        }
        confirmLabel="Delete"
        destructive
        onConfirm={async () => {
          if (!deleting) return;
          await deleteProjectEnv(projectId, deleting.name);
          await afterChange(`${deleting.name} deleted. Redeploy to apply the change.`);
        }}
      />
    </div>
  );
}
