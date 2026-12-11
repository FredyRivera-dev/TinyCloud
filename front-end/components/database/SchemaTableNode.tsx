"use client";

import { Handle, Position, type Node, type NodeProps } from "@xyflow/react";
import { Hashtag, Key, Link, Table } from "iconoir-react";
import { cn } from "@/lib/utils";
import type { DatabaseColumn, DatabaseTable } from "@/lib/api";

export type SchemaNodeData = {
  table: DatabaseTable;
  foreignColumns: string[];
  dimmed: boolean;
  onOpenTable: (table: DatabaseTable) => void;
};

export type SchemaFlowNode = Node<SchemaNodeData, "schemaTable">;

export function schemaHandleID(table: DatabaseTable, column: string, side: "source" | "target") {
  return `${table.schema}.${table.name}:${column}:${side}`;
}

export function schemaNodeHeight(table: DatabaseTable) {
  return 37 + table.columns.length * 24 + 2;
}

function shortType(type: string) {
  return type
    .replace("timestamp with time zone", "timestamptz")
    .replace("timestamp without time zone", "timestamp")
    .replace("double precision", "float8")
    .replace("character varying", "varchar");
}

function ColumnMarker({ column, foreign }: { column: DatabaseColumn; foreign: boolean }) {
  if (column.primary) {
    return (
      <span title="Primary key" className="flex w-4 shrink-0 items-center justify-center">
        <Key className="h-3 w-3 text-foreground/70" />
      </span>
    );
  }
  if (column.identity) {
    return (
      <span title="Identity" className="flex w-4 shrink-0 items-center justify-center text-muted-foreground">
        <Hashtag className="h-3 w-3" />
      </span>
    );
  }
  if (foreign) {
    return (
      <span title="Foreign key" className="flex w-4 shrink-0 items-center justify-center">
        <Link className="h-3 w-3 text-muted-foreground" />
      </span>
    );
  }
  return (
    <span
      title={column.nullable ? "Nullable" : "Non-nullable"}
      className="flex w-4 shrink-0 items-center justify-center"
    >
      <span
        className={cn(
          "h-[7px] w-[7px] rotate-45 border border-muted-foreground/80",
          !column.nullable && "bg-muted-foreground/80",
        )}
      />
    </span>
  );
}

export function SchemaTableNode({ data }: NodeProps<SchemaFlowNode>) {
  const { table, foreignColumns, dimmed, onOpenTable } = data;
  const foreign = new Set(foreignColumns);

  return (
    <div
      className={cn(
        "w-[280px] overflow-hidden rounded-lg border border-border bg-black text-xs shadow-[0_12px_32px_rgba(0,0,0,0.55)] transition-opacity",
        dimmed && "opacity-25",
      )}
    >
      <button
        type="button"
        onClick={() => onOpenTable(table)}
        className="flex w-full items-center gap-2 border-b border-border bg-black px-3 py-2 text-left hover:bg-muted/30"
      >
        <Table className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-foreground">{table.name}</span>
        <span className="shrink-0 text-[10px] text-muted-foreground">{table.schema}</span>
      </button>
      <div>
        {table.columns.map((column) => (
          <div key={column.name} className="relative flex h-6 items-center gap-1.5 px-3">
            <Handle
              type="target"
              position={Position.Left}
              id={schemaHandleID(table, column.name, "target")}
              isConnectable={false}
              className="!h-2 !w-2 !border-0 !bg-transparent opacity-0"
            />
            <ColumnMarker column={column} foreign={foreign.has(column.name)} />
            <span className="min-w-0 flex-1 truncate text-[11px] text-foreground/90">{column.name}</span>
            <span className="flex shrink-0 items-center gap-1 text-[10px] text-muted-foreground">
              {column.unique && !column.primary && (
                <span
                  title="Unique"
                  className="rounded bg-muted/50 px-1.5 py-0.5 font-medium text-foreground/80"
                >
                  U
                </span>
              )}
              <span className="max-w-[118px] truncate" title={column.type}>
                {shortType(column.type)}
              </span>
            </span>
            <Handle
              type="source"
              position={Position.Right}
              id={schemaHandleID(table, column.name, "source")}
              isConnectable={false}
              className="!h-2 !w-2 !border-0 !bg-transparent opacity-0"
            />
          </div>
        ))}
      </div>
    </div>
  );
}
