"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { NavArrowRight, Search, Table } from "iconoir-react";
import type { DatabaseSchema, DatabaseTable } from "@/lib/api";

type Props = {
  schema: DatabaseSchema;
  projectId: string;
};

function tableHref(projectId: string, table: DatabaseTable) {
  return `/projects/${projectId}/database/tables/${encodeURIComponent(table.schema)}/${encodeURIComponent(table.name)}`;
}

export function TableExplorer({ schema, projectId }: Props) {
  const [search, setSearch] = useState("");
  const query = search.trim().toLowerCase();

  const filtered = useMemo(
    () =>
      schema.tables
        .filter((table) => {
          if (!query) return true;
          return (
            table.name.toLowerCase().includes(query) ||
            table.columns.some((column) => column.name.toLowerCase().includes(query))
          );
        })
        .sort((a, b) => `${a.schema}.${a.name}`.localeCompare(`${b.schema}.${b.name}`)),
    [schema.tables, query],
  );

  const relationshipsFor = (table: DatabaseTable) =>
    schema.relationships.filter(
      (relationship) =>
        (relationship.source_schema === table.schema && relationship.source_table === table.name) ||
        (relationship.target_schema === table.schema && relationship.target_table === table.name),
    ).length;

  return (
    <div className="flex h-full min-h-0 flex-col bg-black">
      <section className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-black">
        <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-2 border-b border-border bg-black px-3 py-1.5">
          <span className="text-xs font-medium text-foreground">Tables</span>
          <div className="relative w-full max-w-[260px] flex-1 sm:flex-none">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Search tables or columns"
              className="h-8 w-full rounded-md border border-border/70 bg-transparent pl-8 pr-2.5 text-xs outline-none placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40 sm:w-[240px]"
            />
          </div>
          <span className="ms-auto text-[11px] text-muted-foreground">
            {filtered.length} table{filtered.length === 1 ? "" : "s"}
          </span>
        </div>

        <div className="min-h-0 flex-1 overflow-auto">
          {filtered.length === 0 ? (
            <div className="m-3 flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
              <Table className="h-6 w-6 text-muted-foreground" />
              <h2 className="mt-3 text-sm font-medium">No tables found</h2>
              <p className="mt-1 text-xs text-muted-foreground">
                {query
                  ? "Try a different search term."
                  : "Create a table in the SQL editor and it will appear here."}
              </p>
            </div>
          ) : (
            <table className="w-full min-w-[720px] border-collapse text-left">
              <thead className="sticky top-0 z-10 bg-black">
                <tr className="border-b border-border text-[10px] font-medium tracking-wider text-muted-foreground uppercase">
                  <th className="px-3 py-2">Table</th>
                  <th className="px-3 py-2">Schema</th>
                  <th className="px-3 py-2">Columns</th>
                  <th className="px-3 py-2">Primary key</th>
                  <th className="px-3 py-2">Relationships</th>
                  <th className="w-10 px-2 py-2" />
                </tr>
              </thead>
              <tbody>
                {filtered.map((table) => {
                  const primary = table.columns.filter((column) => column.primary).map((c) => c.name);
                  const relationships = relationshipsFor(table);
                  return (
                    <tr
                      key={`${table.schema}.${table.name}`}
                      className="border-b border-border/40 transition-colors last:border-0 hover:bg-muted/30"
                    >
                      <td className="px-3 py-2">
                        <Link
                          href={tableHref(projectId, table)}
                          className="inline-flex max-w-[280px] items-center gap-2 text-[13px] font-medium text-foreground hover:underline"
                        >
                          <Table className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                          <span className="truncate">{table.name}</span>
                          {table.kind === "partitioned_table" && (
                            <span className="rounded bg-muted/60 px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-muted-foreground">
                              partitioned
                            </span>
                          )}
                        </Link>
                      </td>
                      <td className="px-3 py-2 font-mono text-[11px] text-muted-foreground">{table.schema}</td>
                      <td className="px-3 py-2 font-mono text-[11px] text-muted-foreground tabular-nums">
                        {table.columns.length}
                      </td>
                      <td className="px-3 py-2 font-mono text-[11px] text-muted-foreground">
                        {primary.length > 0 ? primary.join(", ") : "—"}
                      </td>
                      <td className="px-3 py-2 font-mono text-[11px] text-muted-foreground tabular-nums">
                        {relationships > 0 ? relationships : "—"}
                      </td>
                      <td className="px-2 py-2 text-right">
                        <Link
                          href={tableHref(projectId, table)}
                          aria-label={`Open ${table.name}`}
                          className="inline-flex rounded p-1 text-muted-foreground hover:bg-muted/50 hover:text-foreground"
                        >
                          <NavArrowRight className="h-3.5 w-3.5" />
                        </Link>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </div>
      </section>
    </div>
  );
}
