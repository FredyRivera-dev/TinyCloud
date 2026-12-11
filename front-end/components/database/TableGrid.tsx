"use client";

import { ArrowDown, ArrowUp, EditPencil, Key, Link, Trash } from "iconoir-react";
import { formatCell } from "@/lib/database";
import type { DatabaseTable, TableRow } from "@/lib/api";
import { cn } from "@/lib/utils";

type Props = {
  table: DatabaseTable;
  foreignColumns?: string[];
  rows: TableRow[];
  order: string;
  direction: "asc" | "desc";
  onSort: (column: string) => void;
  canEdit: boolean;
  canDelete: boolean;
  onEdit: (row: TableRow) => void;
  onDelete: (row: TableRow) => void;
  emptyMessage?: string;
};

export function TableGrid({
  table,
  foreignColumns = [],
  rows,
  order,
  direction,
  onSort,
  canEdit,
  canDelete,
  onEdit,
  onDelete,
  emptyMessage,
}: Props) {
  const foreign = new Set(foreignColumns);

  return (
    <div className="h-full overflow-auto bg-black">
        <table className="w-full min-w-max border-collapse text-left text-xs">
          <thead className="sticky top-0 z-10 bg-black">
            <tr className="border-b border-border text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
              <th className="w-10 border-r border-border/40 px-2 py-2 text-right">#</th>
              {table.columns.map((column) => {
                const active = order === column.name;
                const sortable = !column.type.toLowerCase().includes("json") && column.type !== "xml";
                const content = (
                  <>
                    {column.primary ? (
                      <Key className="h-3 w-3 shrink-0 text-muted-foreground" aria-label="Primary key" />
                    ) : foreign.has(column.name) ? (
                      <Link className="h-3 w-3 shrink-0 text-muted-foreground" aria-label="Foreign key" />
                    ) : null}
                    <span>{column.name}</span>
                    <span className="font-normal normal-case tracking-normal text-muted-foreground/70">
                      {column.type}
                    </span>
                    {active &&
                      (direction === "asc" ? (
                        <ArrowUp className="h-3 w-3 shrink-0 text-foreground" />
                      ) : (
                        <ArrowDown className="h-3 w-3 shrink-0 text-foreground" />
                      ))}
                  </>
                );
                return (
                  <th key={column.name} className="p-0">
                    {sortable ? (
                      <button
                        type="button"
                        onClick={() => onSort(column.name)}
                        className="flex w-full items-center gap-1.5 px-3 py-2 text-left hover:bg-muted/30"
                      >
                        {content}
                      </button>
                    ) : (
                      <div className="flex w-full items-center gap-1.5 px-3 py-2">{content}</div>
                    )}
                  </th>
                );
              })}
              {(canEdit || canDelete) && (
                <th className="w-20 px-2 py-2 text-right">Actions</th>
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((row, rowIndex) => (
              <tr
                key={rowIndex}
                className="group border-b border-border/40 transition-colors last:border-0 hover:bg-muted/30"
              >
                <td className="border-r border-border/40 px-2 py-2 text-right font-mono text-[10px] text-muted-foreground tabular-nums">
                  {rowIndex + 1}
                </td>
                {table.columns.map((column) => {
                  const value = row[column.name];
                  const rendered = formatCell(value);
                  return (
                    <td
                      key={column.name}
                      title={value === null || value === undefined ? "NULL" : rendered}
                      className={cn(
                        "max-w-[360px] truncate px-3 py-2 font-mono text-[11px]",
                        (value === null || value === undefined) && "text-muted-foreground/60",
                      )}
                    >
                      {value === null || value === undefined ? (
                        <span className="italic">NULL</span>
                      ) : value === "" ? (
                        <span className="text-muted-foreground/60">&quot;&quot;</span>
                      ) : (
                        rendered
                      )}
                    </td>
                  );
                })}
                {(canEdit || canDelete) && (
                  <td className="px-2 py-1 text-right">
                    <div className="flex items-center justify-end gap-0.5 opacity-100 transition-opacity focus-within:opacity-100 lg:opacity-0 lg:group-hover:opacity-100">
                      {canEdit && (
                        <button
                          type="button"
                          onClick={() => onEdit(row)}
                          aria-label="Edit row"
                          className="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
                        >
                          <EditPencil className="h-3.5 w-3.5" />
                        </button>
                      )}
                      {canDelete && (
                        <button
                          type="button"
                          onClick={() => onDelete(row)}
                          aria-label="Delete row"
                          className="rounded p-1 text-muted-foreground hover:bg-destructive/10 hover:text-destructive"
                        >
                          <Trash className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </div>
                  </td>
                )}
              </tr>
            ))}
            {rows.length === 0 && (
              <tr>
                <td
                  colSpan={table.columns.length + 1 + (canEdit || canDelete ? 1 : 0)}
                  className="px-3 py-12 text-center text-muted-foreground"
                >
                  {emptyMessage ?? "This table has no rows yet."}
                </td>
              </tr>
            )}
          </tbody>
        </table>
    </div>
  );
}
