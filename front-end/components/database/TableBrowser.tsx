"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import {
  Check,
  Filter,
  NavArrowLeft,
  NavArrowRight,
  Plus,
  RefreshDouble,
  Table,
  WarningTriangle,
  Xmark,
} from "iconoir-react";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/common/ConfirmDialog";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { DatabaseError, DatabaseLoading, useDatabase } from "./DatabaseShell";
import { RowEditorDialog } from "./RowEditorDialog";
import { TableGrid } from "./TableGrid";
import {
  deleteDatabaseRow,
  getDatabaseRows,
  insertDatabaseRow,
  updateDatabaseRow,
  type DatabaseJob,
  type DatabaseTable,
  type TableRow,
} from "@/lib/api";
import { primaryKeyColumns, waitForDatabaseJob } from "@/lib/database";
import { cn } from "@/lib/utils";

const PAGE_SIZE = 100;

type EditorState = { mode: "insert" | "edit"; row: TableRow | null };

export function TableBrowser({
  table,
  foreignColumns = [],
}: {
  table: DatabaseTable;
  foreignColumns?: string[];
}) {
  const { projectId, service, canWrite } = useDatabase();
  const primary = useMemo(() => primaryKeyColumns(table), [table]);
  const defaultOrder = useMemo(() => {
    const sortable = table.columns.filter(
      (column) => !column.type.toLowerCase().includes("json") && column.type !== "xml",
    );
    return primary[0]?.name ?? sortable[0]?.name ?? "";
  }, [primary, table.columns]);

  const [order, setOrder] = useState(defaultOrder);
  const [direction, setDirection] = useState<"asc" | "desc">("asc");
  const [offset, setOffset] = useState(0);
  const [filterColumn, setFilterColumn] = useState(table.columns[0]?.name ?? "");
  const [filterValue, setFilterValue] = useState("");
  const [appliedFilter, setAppliedFilter] = useState<{ column: string; value: string } | null>(null);

  const [rows, setRows] = useState<TableRow[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [notice, setNotice] = useState<string | null>(null);

  const [editor, setEditor] = useState<EditorState | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<TableRow | null>(null);

  const canEdit = canWrite && primary.length > 0;
  const canDelete = canWrite && primary.length > 0;

  useEffect(() => {
    let cancelled = false;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setLoading(true);
    setError(null);
    getDatabaseRows(projectId, table.schema, table.name, {
      service,
      order: order || undefined,
      direction,
      column: appliedFilter?.column,
      value: appliedFilter?.value,
      limit: PAGE_SIZE,
      offset,
    })
      .then((job) => waitForDatabaseJob(projectId, job, 30_000))
      .then((job) => {
        if (cancelled) return;
        if (job.status === "failed") {
          throw new Error(job.error || "The database rejected the rows query.");
        }
        if (job.status !== "succeeded" || !job.result) {
          throw new Error("The deployer is not responding. Check that it is running and try again.");
        }
        setHasMore(job.result.length > PAGE_SIZE);
        setRows(job.result.slice(0, PAGE_SIZE));
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load table rows");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [projectId, service, table.schema, table.name, order, direction, offset, appliedFilter, reloadKey]);

  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(null), 4000);
    return () => window.clearTimeout(timer);
  }, [notice]);

  function refreshRows() {
    setReloadKey((key) => key + 1);
  }

  function handleSort(column: string) {
    if (order === column) {
      setDirection((current) => (current === "asc" ? "desc" : "asc"));
    } else {
      setOrder(column);
      setDirection("asc");
    }
    setOffset(0);
  }

  function applyFilter() {
    const value = filterValue.trim();
    if (!filterColumn || !value) {
      setAppliedFilter(null);
      setOffset(0);
      return;
    }
    setAppliedFilter({ column: filterColumn, value });
    setOffset(0);
  }

  function clearFilter() {
    setAppliedFilter(null);
    setFilterValue("");
    setOffset(0);
  }

  function rowKey(row: TableRow): Record<string, unknown> {
    const where: Record<string, unknown> = {};
    for (const column of primary) {
      where[column.name] = row[column.name] ?? null;
    }
    return where;
  }

  async function finishMutation<T>(request: Promise<DatabaseJob<T>>): Promise<T> {
    const job = await waitForDatabaseJob(projectId, await request, 30_000);
    if (job.status === "failed") {
      throw new Error(job.error || "The database rejected the change.");
    }
    if (job.status !== "succeeded" || job.result === undefined) {
      throw new Error("The deployer is not responding. Check that it is running and try again.");
    }
    return job.result;
  }

  async function submitRow(values: Record<string, unknown>) {
    if (!editor) return;
    if (editor.mode === "insert") {
      await finishMutation(insertDatabaseRow(projectId, table.schema, table.name, values, service));
      setNotice("Row inserted.");
    } else if (editor.row) {
      await finishMutation(
        updateDatabaseRow(projectId, table.schema, table.name, values, rowKey(editor.row), service),
      );
      setNotice("Row updated.");
    }
    refreshRows();
  }

  async function confirmDelete() {
    if (!deleteTarget) return;
    await finishMutation(
      deleteDatabaseRow(projectId, table.schema, table.name, rowKey(deleteTarget), service),
    );
    setNotice("Row deleted.");
    refreshRows();
  }

  const start = rows.length === 0 ? 0 : offset + 1;
  const end = offset + rows.length;

  return (
    <div className="flex h-full min-h-0 flex-col gap-4 bg-black">
      <div className="shrink-0 overflow-hidden rounded-lg border border-border bg-black">
      <div className="flex h-11 shrink-0 items-center gap-2 overflow-x-auto border-b border-border px-4">
        <Link
          href={`/projects/${projectId}/database/tables`}
          className="hidden shrink-0 text-[11px] text-muted-foreground hover:text-foreground sm:block"
        >
          Tables
        </Link>
        <NavArrowRight className="hidden h-3 w-3 shrink-0 text-muted-foreground sm:block" />
        <span className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md border border-border bg-black px-2.5 text-xs font-medium text-foreground">
          <Table className="h-3.5 w-3.5 text-muted-foreground" />
          {table.name}
        </span>
        <span className="hidden shrink-0 text-[11px] text-muted-foreground md:block">
          {table.schema} · {table.columns.length} column{table.columns.length === 1 ? "" : "s"}
          {primary.length > 0
            ? ` · primary key (${primary.map((column) => column.name).join(", ")})`
            : " · no primary key"}
        </span>
        {table.kind === "partitioned_table" && (
          <span className="shrink-0 rounded bg-white/5 px-1.5 py-0.5 text-[10px] text-muted-foreground">
            partitioned
          </span>
        )}
        <h2 className="sr-only">
          {table.schema}.{table.name}
        </h2>
      </div>

      {canWrite && primary.length === 0 && (
        <div className="mx-4 mb-3 mt-3 flex items-start gap-2 rounded-lg border border-amber-500/20 bg-amber-500/[0.06] px-4 py-3 text-xs text-amber-300">
          <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            This table has no primary key, so rows cannot be edited or deleted from the table editor. You can
            still insert rows, or change them from the SQL editor.
          </span>
        </div>
      )}

      {notice && (
        <div className="mx-4 mb-3 mt-3 flex items-center gap-2 rounded-lg border border-emerald-500/20 bg-emerald-500/[0.06] px-4 py-3 text-xs text-emerald-300">
          <Check className="h-3.5 w-3.5 shrink-0" />
          {notice}
          <button
            type="button"
            onClick={() => setNotice(null)}
            className="ms-auto rounded p-0.5 hover:bg-green-500/10"
            aria-label="Dismiss"
          >
            <Xmark className="h-3 w-3" />
          </button>
        </div>
      )}

      <div className="flex shrink-0 flex-wrap items-center gap-2 px-4 py-2">
        <Filter className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        <Select value={filterColumn} onValueChange={(value) => setFilterColumn(value ?? "")}>
          <SelectTrigger aria-label="Filter column" className="h-8 w-[160px] border-border/70 bg-transparent text-xs">
            <SelectValue placeholder="Column" />
          </SelectTrigger>
          <SelectContent>
            {table.columns.map((column) => (
              <SelectItem key={column.name} value={column.name}>
                {column.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Input
          aria-label="Filter value"
          value={filterValue}
          onChange={(event) => setFilterValue(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter") {
              event.preventDefault();
              applyFilter();
            }
          }}
          placeholder={filterColumn ? `Filter by ${filterColumn} contains...` : "Filter rows..."}
          className="h-8 min-w-[180px] flex-1 border-border/70 bg-transparent font-mono text-xs"
        />
        <Button variant="outline" size="sm" className="bg-transparent" onClick={applyFilter}>
          Apply
        </Button>
        {appliedFilter && (
          <>
            <span className="inline-flex items-center gap-1.5 rounded bg-muted/60 px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-foreground/90">
              {appliedFilter.column} contains &quot;{appliedFilter.value}&quot;
              <button type="button" onClick={clearFilter} aria-label="Clear filter" className="rounded p-0.5 hover:bg-muted">
                <Xmark className="h-3 w-3" />
              </button>
            </span>
          </>
        )}
        <span className="hidden text-[11px] text-muted-foreground xl:block">Sort by clicking a column</span>
        <div className="ms-auto flex items-center gap-2">
          <Button variant="outline" size="sm" className="bg-transparent" onClick={refreshRows} disabled={loading}>
            <RefreshDouble className={cn("h-3.5 w-3.5", loading && "animate-spin")} />
            <span className="hidden sm:inline">Refresh</span>
          </Button>
          {canWrite && (
            <Button
              size="sm"
              onClick={() => setEditor({ mode: "insert", row: null })}
            >
              <Plus className="h-3.5 w-3.5" />
              Insert
            </Button>
          )}
        </div>
      </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-black">
        <div className="min-h-0 flex-1 bg-black">
        {error ? (
          <div className="p-3">
            <DatabaseError message={error} onRetry={refreshRows} />
          </div>
        ) : loading && rows.length === 0 ? (
          <div className="p-3">
            <DatabaseLoading label="Reading rows from the deployer..." />
          </div>
        ) : (
          <TableGrid
            table={table}
            foreignColumns={foreignColumns}
            rows={rows}
            order={order}
            direction={direction}
            onSort={handleSort}
            canEdit={canEdit}
            canDelete={canDelete}
            onEdit={(row) => setEditor({ mode: "edit", row })}
            onDelete={(row) => setDeleteTarget(row)}
            emptyMessage={
              appliedFilter ? "No rows match the current filter." : "This table has no rows yet."
            }
          />
        )}
      </div>

      <div className="flex h-11 shrink-0 flex-wrap items-center gap-2 border-t border-border bg-black px-4 text-[11px] text-muted-foreground">
        <span>
          {loading && rows.length > 0
            ? "Updating rows..."
            : rows.length === 0
              ? "No rows"
              : `Rows ${start}-${end}${hasMore ? " (more available)" : ""}`}
        </span>
        <div className="ms-auto flex items-center gap-2">
          <span className="hidden sm:inline">Page {Math.floor(offset / PAGE_SIZE) + 1}</span>
          <span className="hidden md:inline">{PAGE_SIZE} rows per page</span>
          <Button
            variant="outline"
            size="sm"
            className="bg-transparent"
            onClick={() => setOffset((current) => Math.max(0, current - PAGE_SIZE))}
            disabled={offset === 0 || loading}
          >
            <NavArrowLeft className="h-3.5 w-3.5" />
            Previous
          </Button>
          <Button
            variant="outline"
            size="sm"
            className="bg-transparent"
            onClick={() => setOffset((current) => current + PAGE_SIZE)}
            disabled={!hasMore || loading}
          >
            Next
            <NavArrowRight className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>
      </div>

      <RowEditorDialog
        open={editor !== null}
        onOpenChange={(open) => {
          if (!open) setEditor(null);
        }}
        mode={editor?.mode ?? "insert"}
        table={table}
        row={editor?.row ?? null}
        onSubmit={submitRow}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title="Delete row"
        description={
          <>
            This removes the row from{" "}
            <span className="font-medium text-foreground">
              {table.schema}.{table.name}
            </span>
            . Related rows may be removed or blocked by foreign keys.
          </>
        }
        confirmLabel="Delete row"
        destructive
        onConfirm={confirmDelete}
      />
    </div>
  );
}
