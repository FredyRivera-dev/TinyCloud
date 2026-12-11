"use client";

import { useCallback, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Check, Copy, Hashtag, Key, NavArrowRight, Search, Table } from "iconoir-react";
import { SchemaCanvas } from "./SchemaCanvas";
import type { DatabaseSchema, DatabaseTable } from "@/lib/api";
import { tableDDL } from "@/lib/database";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { cn } from "@/lib/utils";

type Props = {
  schema: DatabaseSchema;
  projectId: string;
};

export function SchemaVisualizer({ schema, projectId }: Props) {
  const router = useRouter();
  const [search, setSearch] = useState("");
  const [schemaFilter, setSchemaFilter] = useState("all");
  const [copied, setCopied] = useState(false);
  const copyTimer = useRef<number | undefined>(undefined);

  const visibleTables = useMemo(
    () => schema.tables.filter((table) => schemaFilter === "all" || table.schema === schemaFilter),
    [schema.tables, schemaFilter],
  );

  const visibleRelationships = useMemo(() => {
    const known = new Set(visibleTables.map((table) => `${table.schema}.${table.name}`));
    return schema.relationships.filter(
      (relationship) =>
        known.has(`${relationship.source_schema}.${relationship.source_table}`) &&
        known.has(`${relationship.target_schema}.${relationship.target_table}`),
    );
  }, [schema.relationships, visibleTables]);

  const query = search.trim().toLowerCase();
  const matchingTables = useMemo(() => {
    if (!query) return visibleTables;
    return visibleTables.filter(
      (table) =>
        table.name.toLowerCase().includes(query) ||
        table.columns.some((column) => column.name.toLowerCase().includes(query)),
    );
  }, [visibleTables, query]);

  const dimmedIds = useMemo(() => {
    if (!query) return new Set<string>();
    return new Set(matchingTables.map((table) => `${table.schema}.${table.name}`));
  }, [matchingTables, query]);

  const openTable = useCallback(
    (table: DatabaseTable) => {
      router.push(
        `/projects/${projectId}/database/tables/${encodeURIComponent(table.schema)}/${encodeURIComponent(table.name)}`,
      );
    },
    [projectId, router],
  );

  const copyAsSQL = useCallback(async () => {
    try {
      await navigator.clipboard.writeText(visibleTables.map(tableDDL).join("\n\n"));
      setCopied(true);
      window.clearTimeout(copyTimer.current);
      copyTimer.current = window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }, [visibleTables]);

  if (schema.tables.length === 0) {
    return (
      <div className="h-full overflow-y-auto bg-black">
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
          <h2 className="text-sm font-medium">This database has no tables yet</h2>
          <p className="mx-auto mt-1.5 max-w-md text-sm text-muted-foreground">
            Run a CREATE TABLE statement in the SQL editor and the schema will appear here.
          </p>
          <Button variant="outline" size="sm" className="mt-4 bg-black" render={<Link href={`/projects/${projectId}/database/sql`} />}>
            Open SQL editor
          </Button>
        </div>
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col gap-4 overflow-y-auto bg-black lg:flex-row lg:overflow-hidden">
      <aside className="flex shrink-0 flex-col overflow-hidden rounded-lg border border-border bg-black lg:h-full lg:w-[248px]">
        <div className="flex h-11 shrink-0 items-center justify-between border-b border-border px-3">
          <span className="text-xs font-medium text-foreground">Tables</span>
          <span className="text-[11px] text-muted-foreground">{matchingTables.length}</span>
        </div>
        <div className="max-h-44 min-h-0 flex-1 overflow-y-auto p-1.5 lg:max-h-none">
          {matchingTables.length === 0 ? (
            <p className="px-2 py-6 text-center text-xs text-muted-foreground">No tables match.</p>
          ) : (
            matchingTables.map((table) => {
              const relationships = schema.relationships.filter(
                (relationship) =>
                  (relationship.source_schema === table.schema && relationship.source_table === table.name) ||
                  (relationship.target_schema === table.schema && relationship.target_table === table.name),
              ).length;
              return (
                <Link
                  key={`${table.schema}.${table.name}`}
                  href={`/projects/${projectId}/database/tables/${encodeURIComponent(table.schema)}/${encodeURIComponent(table.name)}`}
                  className="group flex items-center gap-3 rounded-md px-2.5 py-[7px] transition-colors hover:bg-muted/50"
                >
                  <Table className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] text-foreground">{table.name}</span>
                    <span className="block truncate text-[11px] text-muted-foreground">
                      {table.schema} · {table.columns.length} cols
                      {relationships > 0 ? ` · ${relationships} rel` : ""}
                    </span>
                  </span>
                  <NavArrowRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground opacity-0 transition-opacity group-hover:opacity-100" />
                </Link>
              );
            })
          )}
        </div>
        <div className="shrink-0 border-t border-border px-3 py-2 text-[11px] text-muted-foreground">
          {visibleTables.length} tables · {visibleRelationships.length} relationships
        </div>
      </aside>

      <section className="flex min-h-[480px] min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-black lg:min-h-0">
        <div className="flex min-h-11 shrink-0 flex-wrap items-center gap-2 border-b border-border bg-black px-3 py-1.5">
          <Select
            value={schemaFilter}
            onValueChange={(value) => setSchemaFilter(value ?? "all")}
            items={[
              { value: "all", label: "schema · all" },
              ...schema.schemas.map((name) => ({ value: name, label: `schema · ${name}` })),
            ]}
          >
            <SelectTrigger className="h-8 w-[168px] border-border/70 bg-transparent text-xs">
              <SelectValue placeholder="schema" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">All schemas</SelectItem>
              {schema.schemas.map((name) => (
                <SelectItem key={name} value={name}>
                  {name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <div className="relative w-full max-w-[240px] flex-1 sm:flex-none">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
            <input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Find table..."
              className="h-8 w-full rounded-md border border-border/70 bg-transparent pl-8 pr-2.5 text-xs outline-none placeholder:text-muted-foreground/70 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/40 sm:w-[220px]"
            />
          </div>
          <div className="ms-auto flex items-center gap-2">
            <span className="hidden text-[11px] text-muted-foreground md:block">
              {visibleTables.length} tables · {visibleRelationships.length} relationships
            </span>
            <Button
              variant="outline"
              size="sm"
              className="bg-transparent"
              onClick={() => void copyAsSQL()}
              disabled={visibleTables.length === 0}
            >
              {copied ? <Check className="h-3.5 w-3.5 text-muted-foreground" /> : <Copy className="h-3.5 w-3.5" />}
              {copied ? "Copied" : "Copy as SQL"}
            </Button>
          </div>
        </div>

        <SchemaCanvas
          tables={visibleTables}
          relationships={visibleRelationships}
          dimmedIds={dimmedIds}
          onOpenTable={openTable}
        />

        <div className="flex h-8 shrink-0 flex-wrap items-center justify-center gap-x-4 gap-y-1 border-t border-border bg-black px-3 text-[11px] text-muted-foreground">
          <span className="inline-flex items-center gap-1.5">
            <Key className="h-3 w-3 text-muted-foreground" /> Primary key
          </span>
          <span className="inline-flex items-center gap-1.5">
            <Hashtag className="h-3 w-3" /> Identity
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="rounded bg-muted/50 px-1.5 py-0.5 text-[10px] font-medium text-foreground/80">U</span> Unique
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className={cn("h-[7px] w-[7px] rotate-45 border border-muted-foreground/80")} /> Nullable
          </span>
          <span className="inline-flex items-center gap-1.5">
            <span className="h-[7px] w-[7px] rotate-45 border border-muted-foreground/80 bg-muted-foreground/80" />{" "}
            Non-Nullable
          </span>
        </div>
      </section>
    </div>
  );
}
