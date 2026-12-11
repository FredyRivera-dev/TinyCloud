"use client";

import { useEffect, useMemo, useState } from "react";
import CodeMirror, { EditorView } from "@uiw/react-codemirror";
import { sql, PostgreSQL } from "@codemirror/lang-sql";
import {
  Code,
  FloppyDisk,
  Lock,
  Play,
  Plus,
  RefreshDouble,
  Search,
  Trash,
} from "iconoir-react";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/common/ConfirmDialog";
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
import { useDatabase } from "./DatabaseShell";
import { SqlResults, SqlResultsChart } from "./SqlResults";
import {
  createSavedDatabaseQuery,
  deleteSavedDatabaseQuery,
  listSavedDatabaseQueries,
  runDatabaseQuery,
  updateSavedDatabaseQuery,
  type DatabaseJob,
  type DatabaseQueryResult,
  type SavedDatabaseQuery,
} from "@/lib/api";
import { waitForDatabaseJob } from "@/lib/database";
import { cn } from "@/lib/utils";

const STARTER_QUERY = "select current_database() as database, current_user as role, now() as time;";

export function SqlEditor() {
  const { projectId, service, canWrite } = useDatabase();
  const [query, setQuery] = useState(STARTER_QUERY);
  const [job, setJob] = useState<DatabaseJob<DatabaseQueryResult> | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [running, setRunning] = useState(false);

  const [saved, setSaved] = useState<SavedDatabaseQuery[]>([]);
  const [savedLoading, setSavedLoading] = useState(true);
  const [savedError, setSavedError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);

  const [saveOpen, setSaveOpen] = useState(false);
  const [saveName, setSaveName] = useState("");
  const [saveError, setSaveError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<SavedDatabaseQuery | null>(null);
  const [savedSearch, setSavedSearch] = useState("");
  const [resultTab, setResultTab] = useState<"results" | "chart">("results");

  const extensions = useMemo(
    () => [
      sql({ dialect: PostgreSQL }),
      EditorView.theme(
        {
          "&": { backgroundColor: "transparent", color: "#e5e5e5" },
          ".cm-content": { caretColor: "#a78bfa", fontFamily: "var(--font-mono, ui-monospace, monospace)" },
          ".cm-gutters": {
            backgroundColor: "transparent",
            color: "#525252",
            border: "none",
          },
          ".cm-activeLine": { backgroundColor: "rgba(139, 92, 246, 0.07)" },
          ".cm-activeLineGutter": {
            backgroundColor: "rgba(139, 92, 246, 0.09)",
            color: "#c4b5fd",
          },
          "&.cm-focused .cm-selectionBackground, ::selection": {
            backgroundColor: "rgba(139, 92, 246, 0.28)",
          },
          ".cm-cursor": { borderLeftColor: "#a78bfa" },
          ".cm-tooltip": {
            backgroundColor: "#111111",
            border: "1px solid rgba(255, 255, 255, 0.1)",
          },
          ".cm-tooltip-autocomplete > ul > li[aria-selected]": {
            backgroundColor: "rgba(139, 92, 246, 0.28)",
            color: "#f5f3ff",
          },
        },
        { dark: true },
      ),
    ],
    [],
  );

  useEffect(() => {
    let cancelled = false;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setSavedLoading(true);
    setSavedError(null);
    listSavedDatabaseQueries(projectId)
      .then((items) => {
        if (!cancelled) setSaved(items);
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setSavedError(err instanceof Error ? err.message : "Failed to load saved queries");
        }
      })
      .finally(() => {
        if (!cancelled) setSavedLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [projectId]);

  const selected = saved.find((item) => item.id === selectedId) ?? null;
  const visibleSaved = useMemo(() => {
    const term = savedSearch.trim().toLowerCase();
    if (!term) return saved;
    return saved.filter((item) => item.name.toLowerCase().includes(term));
  }, [saved, savedSearch]);

  async function runQuery() {
    if (!canWrite || running) return;
    const statement = query.trim();
    if (!statement) {
      setError("Write a SQL statement first.");
      return;
    }
    setRunning(true);
    setError(null);
    setJob(null);
    try {
      const queued = await runDatabaseQuery(projectId, statement, service);
      const final = await waitForDatabaseJob(projectId, queued, 30_000);
      setJob(final);
      if (final.status === "failed") {
        setError(final.error || "The database rejected the statement.");
      } else if (final.status !== "succeeded") {
        setError("The query is still queued. Check that the deployer is online and run it again.");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to run the query");
    } finally {
      setRunning(false);
    }
  }

  function newQuery() {
    // Keep the current SQL so the user can save it as a new query instead of
    // losing work; the next save creates a fresh entry.
    setSelectedId(null);
    setJob(null);
    setError(null);
  }

  function openSave() {
    setSaveName(selected?.name ?? "");
    setSaveError(null);
    setSaveOpen(true);
  }

  async function submitSave(event: React.FormEvent) {
    event.preventDefault();
    const name = saveName.trim();
    if (!name) {
      setSaveError("Give the query a name.");
      return;
    }
    setSaving(true);
    setSaveError(null);
    try {
      if (selected) {
        const updated = await updateSavedDatabaseQuery(projectId, selected.id, name, query);
        setSaved((items) => items.map((item) => (item.id === updated.id ? updated : item)));
      } else {
        const created = await createSavedDatabaseQuery(projectId, name, query);
        setSaved((items) => [created, ...items]);
        setSelectedId(created.id);
      }
      setSaveOpen(false);
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : "Failed to save the query");
    } finally {
      setSaving(false);
    }
  }

  async function deleteSaved() {
    if (!deleteTarget) return;
    await deleteSavedDatabaseQuery(projectId, deleteTarget.id);
    setSaved((items) => items.filter((item) => item.id !== deleteTarget.id));
    if (selectedId === deleteTarget.id) setSelectedId(null);
  }

  if (!canWrite) {
    return (
      <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
        <Lock className="mx-auto h-7 w-7 text-muted-foreground" />
        <h2 className="mt-3 text-sm font-semibold">The SQL editor is owner-only</h2>
        <p className="mx-auto mt-1.5 max-w-md text-xs leading-relaxed text-muted-foreground">
          Project members can inspect the schema and browse table rows. Ask an owner or a global admin to run
          statements, or to make you an owner of this project.
        </p>
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col gap-4 overflow-y-auto bg-black lg:flex-row lg:overflow-hidden">
      <aside className="flex w-full shrink-0 flex-col overflow-hidden rounded-lg border border-border bg-black lg:h-full lg:w-[240px]">
        <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border px-3">
          <span className="text-xs font-medium text-foreground">SQL Editor</span>
          <Button variant="ghost" size="icon-sm" onClick={newQuery} aria-label="New query">
            <Plus className="h-3.5 w-3.5" />
          </Button>
        </div>
        <div className="shrink-0 border-b border-border p-2">
          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <input
              value={savedSearch}
              onChange={(event) => setSavedSearch(event.target.value)}
              placeholder="Search queries..."
              className="h-8 w-full rounded-md border border-border/70 bg-transparent pl-8 pr-2.5 text-xs outline-none placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
            />
          </div>
        </div>
        <p className="shrink-0 px-3 pb-1 pt-3 text-[10px] font-medium uppercase tracking-wider text-muted-foreground">
          Private ({saved.length})
        </p>

        <div className="max-h-56 min-h-0 flex-1 overflow-y-auto p-1.5 pt-0 lg:max-h-none">
          {savedLoading ? (
            <div className="flex items-center justify-center gap-1.5 py-6 text-[11px] text-muted-foreground">
              <RefreshDouble className="h-3 w-3 animate-spin" />
              Loading...
            </div>
          ) : savedError ? (
            <p className="px-2 py-4 text-[11px] text-destructive">{savedError}</p>
          ) : saved.length === 0 ? (
            <p className="px-2 py-6 text-center text-[11px] leading-relaxed text-muted-foreground">
              Save a query to reuse it later. Saved queries are private to your account.
            </p>
          ) : visibleSaved.length === 0 ? (
            <p className="px-2 py-6 text-center text-[11px] text-muted-foreground">No queries match.</p>
          ) : (
            visibleSaved.map((item) => (
              <div
                key={item.id}
                className={cn(
                  "group flex items-center gap-1 rounded-md",
                  selectedId === item.id ? "bg-muted" : "hover:bg-muted/50",
                )}
              >
                <button
                  type="button"
                  onClick={() => {
                    setSelectedId(item.id);
                    setQuery(item.sql);
                    setJob(null);
                    setError(null);
                  }}
                  className="min-w-0 flex-1 px-2 py-1.5 text-left"
                >
                  <span
                    className={cn(
                      "block truncate text-xs",
                      selectedId === item.id ? "font-medium text-foreground" : "text-foreground/90",
                    )}
                  >
                    {item.name}
                  </span>
                  <span className="block text-[10px] text-muted-foreground">
                    {new Date(item.updated_at).toLocaleDateString()}
                  </span>
                </button>
                <button
                  type="button"
                  onClick={() => setDeleteTarget(item)}
                  aria-label={`Delete ${item.name}`}
                  className="mr-1 hidden rounded p-1 text-muted-foreground hover:bg-destructive/10 hover:text-destructive group-hover:block"
                >
                  <Trash className="h-3 w-3" />
                </button>
              </div>
            ))
          )}
        </div>
      </aside>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-black lg:overflow-y-auto">
        <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-2 border-b border-border bg-black px-3 py-1.5">
          <span className="inline-flex h-7 max-w-[260px] items-center gap-1.5 rounded-md border border-border bg-black px-2.5 text-xs text-foreground">
            <Code className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
            <span className="truncate">{selected?.name ?? "Untitled query"}</span>
          </span>
          <div className="ms-auto flex items-center gap-1.5">
            <span className="hidden text-[11px] text-muted-foreground md:block">Ctrl/Cmd + Enter</span>
            <Button
              variant="outline"
              size="sm"
              className="bg-transparent"
              onClick={openSave}
              disabled={!query.trim() || running}
            >
              <FloppyDisk className="h-3.5 w-3.5" />
              Save
            </Button>
            <Button
              size="sm"
              onClick={() => void runQuery()}
              disabled={running || !query.trim()}
            >
              {running ? (
                <RefreshDouble className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Play className="h-3.5 w-3.5" />
              )}
              {running ? "Running" : "Run"}
            </Button>
          </div>
        </div>

        <div className="shrink-0 border-b border-border bg-black">
          <div
            className="database-editor"
            onKeyDown={(event) => {
              if ((event.metaKey || event.ctrlKey) && event.key === "Enter") {
                event.preventDefault();
                void runQuery();
              }
            }}
          >
            <CodeMirror
              value={query}
              onChange={setQuery}
              height="320px"
              theme="dark"
              extensions={extensions}
              basicSetup={{
                lineNumbers: true,
                foldGutter: true,
                highlightActiveLine: true,
                autocompletion: true,
              }}
              placeholder="select * from public.users limit 100;"
            />
          </div>
          <div className="flex items-center gap-2 border-t border-border bg-black px-3 py-1.5 text-[10px] text-muted-foreground">
            <Code className="h-3 w-3" />
            One statement per run. SELECT results are capped at 1000 rows and 15 seconds.
          </div>
        </div>

        <div className="min-h-0 flex-1 bg-black">
          <div className="flex items-center gap-5 border-b border-border bg-black px-4 pt-2.5">
            <button
              type="button"
              onClick={() => setResultTab("results")}
              aria-pressed={resultTab === "results"}
              className={cn(
                "-mb-px border-b-2 px-0.5 pb-2.5 text-xs font-medium transition-colors outline-none",
                resultTab === "results"
                  ? "border-foreground text-foreground"
                  : "border-transparent text-muted-foreground hover:text-foreground",
              )}
            >
              Results
            </button>
            <button
              type="button"
              onClick={() => setResultTab("chart")}
              aria-pressed={resultTab === "chart"}
              className={cn(
                "-mb-px border-b-2 px-0.5 pb-2.5 text-xs font-medium transition-colors outline-none",
                resultTab === "chart"
                  ? "border-foreground text-foreground"
                  : "border-transparent text-muted-foreground hover:text-foreground",
              )}
            >
              Chart
            </button>
          </div>
          <div className="p-3 lg:p-4">
            {resultTab === "chart" ? (
              <SqlResultsChart result={job?.status === "succeeded" ? job.result ?? null : null} />
            ) : (
              <SqlResults
                result={job?.status === "succeeded" ? job.result ?? null : null}
                error={error}
                running={running}
                emptyHint="Run the statement to see rows, command tags or errors here."
              />
            )}
          </div>
        </div>
      </div>

      <Dialog open={saveOpen} onOpenChange={setSaveOpen}>
        <DialogContent className="sm:max-w-[420px]">
          <DialogHeader>
            <DialogTitle>{selected ? "Update saved query" : "Save query"}</DialogTitle>
            <DialogDescription>
              {selected
                ? "Changes overwrite this saved query."
                : "Saved queries are private to your account and available on every device."}
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={submitSave} className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="saved-query-name">Name</Label>
              <Input
                id="saved-query-name"
                value={saveName}
                onChange={(event) => setSaveName(event.target.value)}
                placeholder="Recent signups"
                maxLength={80}
                autoFocus
              />
            </div>
            {saveError && (
              <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                {saveError}
              </div>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setSaveOpen(false)}
                disabled={saving}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={saving}>
                {saving && <RefreshDouble className="h-3.5 w-3.5 animate-spin" />}
                {selected ? "Update" : "Save"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title="Delete saved query"
        description={
          <>
            <span className="font-medium text-foreground">{deleteTarget?.name}</span> will be removed from your
            saved queries. The SQL itself stays in this editor.
          </>
        }
        confirmLabel="Delete"
        destructive
        onConfirm={deleteSaved}
      />
    </div>
  );
}
