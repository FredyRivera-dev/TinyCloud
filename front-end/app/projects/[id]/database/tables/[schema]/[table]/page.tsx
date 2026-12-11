"use client";

import { useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { Search, Table } from "iconoir-react";
import { Button } from "@/components/ui/button";
import {
  DatabaseError,
  DatabaseLoading,
  DatabaseShell,
  useDatabase,
} from "@/components/database/DatabaseShell";
import { TableBrowser } from "@/components/database/TableBrowser";
import { useDatabaseSchema } from "@/hooks/useDatabaseSchema";
import type { DatabaseSchema } from "@/lib/api";
import { cn } from "@/lib/utils";

export default function ProjectTablePage() {
  const params = useParams<{ schema: string; table: string }>();

  return (
    <DatabaseShell>
      <TablePanel schemaName={params.schema} tableName={params.table} />
    </DatabaseShell>
  );
}

function TablePanel({ schemaName, tableName }: { schemaName: string; tableName: string }) {
  const { projectId, service } = useDatabase();
  const { schema, error, loading, reload } = useDatabaseSchema(projectId, service);

  if (error) return <DatabaseError message={error} onRetry={reload} />;
  if (loading || !schema) return <DatabaseLoading label="Reading table metadata..." />;

  const found = schema.tables.find(
    (table) => table.schema === schemaName && table.name === tableName,
  );

  if (!found) {
    return (
      <div className="rounded-lg border border-border bg-black p-10 text-center">
        <Table className="mx-auto h-7 w-7 text-muted-foreground" />
        <h2 className="mt-3 text-sm font-semibold">
          {schemaName}.{tableName} was not found
        </h2>
        <p className="mx-auto mt-1.5 max-w-md text-xs text-muted-foreground">
          The table may have been dropped or renamed. Refresh the schema from the table list to see the
          current tables.
        </p>
        <Button
          variant="outline"
          size="sm"
          className="mt-4"
          render={<Link href={`/projects/${projectId}/database/tables`} />}
        >
          Back to tables
        </Button>
      </div>
    );
  }

  const foreignColumns = [
    ...new Set(
      schema.relationships
        .filter(
          (relationship) =>
            relationship.source_schema === found.schema && relationship.source_table === found.name,
        )
        .map((relationship) => relationship.source_column),
    ),
  ];

  return (
    <div className="flex h-full min-h-0 gap-4 bg-black">
      <TablesAside
        schema={schema}
        projectId={projectId}
        activeSchema={found.schema}
        activeTable={found.name}
      />
      <div className="min-w-0 flex-1">
        <TableBrowser
          key={`${found.schema}.${found.name}`}
          table={found}
          foreignColumns={foreignColumns}
        />
      </div>
    </div>
  );
}

function TablesAside({
  schema,
  projectId,
  activeSchema,
  activeTable,
}: {
  schema: DatabaseSchema;
  projectId: string;
  activeSchema: string;
  activeTable: string;
}) {
  const [search, setSearch] = useState("");
  const query = search.trim().toLowerCase();
  const filtered = schema.tables.filter(
    (table) => !query || table.name.toLowerCase().includes(query),
  );

  return (
    <aside className="hidden w-[248px] shrink-0 flex-col overflow-hidden rounded-lg border border-border bg-black lg:flex">
      <div className="flex h-11 shrink-0 items-center justify-between border-b border-border px-3">
        <span className="text-xs font-medium text-foreground">Table Editor</span>
        <span className="text-[11px] text-muted-foreground">{filtered.length}</span>
      </div>
      <div className="shrink-0 border-b border-border p-2">
        <div className="relative">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
          <input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Search tables..."
            className="h-8 w-full rounded-md border border-border/70 bg-transparent pl-8 pr-2.5 text-xs outline-none placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40"
          />
        </div>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {filtered.map((table) => {
          const active = table.schema === activeSchema && table.name === activeTable;
          return (
            <Link
              key={`${table.schema}.${table.name}`}
              href={`/projects/${projectId}/database/tables/${encodeURIComponent(table.schema)}/${encodeURIComponent(table.name)}`}
              className={cn(
                "flex items-center gap-2 rounded-md px-2 py-1.5 text-xs",
                active
                  ? "bg-muted font-medium text-foreground"
                  : "text-muted-foreground hover:bg-muted/50 hover:text-foreground",
              )}
            >
              <Table className={cn("h-3.5 w-3.5 shrink-0", active ? "text-muted-foreground" : "text-muted-foreground")} />
              <span className="min-w-0 flex-1 truncate">{table.name}</span>
              <span className="shrink-0 text-[10px] text-muted-foreground/70">{table.columns.length}</span>
            </Link>
          );
        })}
      </div>
    </aside>
  );
}
