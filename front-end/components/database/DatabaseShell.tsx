"use client";

import { createContext, useContext, useState } from "react";
import Link from "next/link";
import { Database, Lock, RefreshDouble, WarningTriangle } from "iconoir-react";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import type { DatabaseInfo } from "@/lib/api";

type DatabaseContextValue = {
  projectId: string;
  service: string;
  info: DatabaseInfo;
  canWrite: boolean;
};

const DatabaseContext = createContext<DatabaseContextValue | null>(null);

export function useDatabase(): DatabaseContextValue {
  const value = useContext(DatabaseContext);
  if (!value) throw new Error("useDatabase must be used inside DatabaseShell");
  return value;
}

const EMPTY_INFO: DatabaseInfo = { available: false, paused: false, can_write: false, services: [] };

type Props = {
  actions?: React.ReactNode;
  children: React.ReactNode;
};

export function DatabaseShell({ actions, children }: Props) {
  const { overview } = useLoadedProject();
  const info = overview.database ?? EMPTY_INFO;
  const [selected, setSelected] = useState(info.services[0]?.name ?? "");
  const service = info.services.some((item) => item.name === selected)
    ? selected
    : info.services[0]?.name ?? "";

  // No page title row: the project sidebar and each view's own panel header
  // already say where you are. Only render a slim controls row when it carries
  // something the content cannot show itself (service picker for projects
  // with several Postgres services, or the read-only badge), so the common
  // single-service case gives all vertical space to the content.
  const showControls =
    info.available && (info.services.length > 1 || !info.can_write || actions !== undefined);
  const controls = showControls ? (
    <div className="flex shrink-0 flex-wrap items-center gap-2 px-1">
      {!info.can_write && (
        <span className="inline-flex items-center gap-1 rounded bg-muted/60 px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-muted-foreground">
          <Lock className="h-3 w-3" />
          Read only
        </span>
      )}
      <div className="ms-auto flex items-center gap-2">
        {actions}
        {info.services.length > 1 && (
          <Select
            value={service}
            onValueChange={(value) => setSelected(value ?? "")}
            items={info.services.map((item) => ({ value: item.name, label: item.name }))}
          >
            <SelectTrigger className="h-8 w-[160px] border-border/70 bg-transparent text-xs">
              <SelectValue placeholder="Database" />
            </SelectTrigger>
            <SelectContent>
              {info.services.map((item) => (
                <SelectItem key={item.name} value={item.name}>
                  {item.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
    </div>
  ) : null;

  if (!info.available) {
    return (
      <div className="flex h-full min-h-0 flex-col gap-4 overflow-y-auto bg-black px-3 pb-3 pt-3 lg:px-4 lg:pb-4 lg:pt-4">
        <div className="mx-auto w-full max-w-3xl rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
          <Database className="mx-auto h-6 w-6 text-muted-foreground" />
          <h2 className="mt-3 text-sm font-medium">
            {info.paused ? "This project is paused" : "No Postgres database yet"}
          </h2>
          <p className="mx-auto mt-1.5 max-w-md text-sm text-muted-foreground">
            {info.paused
              ? "Resume the project to use the schema visualizer, the SQL editor and the table editor."
              : "Add a Postgres service to tinycloud.json and deploy the project to unlock the database tools."}
          </p>
          {info.paused ? (
            <Button variant="outline" size="sm" className="mt-4" render={<Link href={`/projects/${overview.project.id}`} />}>
              Open overview
            </Button>
          ) : (
            <pre className="mx-auto mt-4 w-fit max-w-full overflow-x-auto rounded-md border border-border bg-black px-3 py-2 text-left text-xs text-muted-foreground">
{`"services": {
  "db": { "type": "database", "engine": "postgres" }
}`}
            </pre>
          )}
        </div>
      </div>
    );
  }

  return (
    <DatabaseContext.Provider
      value={{ projectId: overview.project.id, service, info, canWrite: info.can_write }}
    >
      <div className="flex h-full min-h-0 flex-col gap-4 bg-black px-3 pb-3 pt-3 lg:px-4 lg:pb-4 lg:pt-4">
        {controls}
        <div className="min-h-0 flex-1">{children}</div>
      </div>
    </DatabaseContext.Provider>
  );
}

export function DatabaseLoading({ label = "Loading database..." }: { label?: string }) {
  return (
    <div className="flex items-center justify-center gap-2 rounded-lg border border-border bg-black py-16 text-sm text-muted-foreground">
      <RefreshDouble className="h-4 w-4 animate-spin" />
      {label}
    </div>
  );
}

export function DatabaseError({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3">
      <div className="flex items-start gap-2.5">
        <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
        <div className="min-w-0 flex-1">
          <p className="text-sm font-medium text-destructive">The database request failed</p>
          <p className="mt-1 break-words text-xs text-muted-foreground">{message}</p>
          {onRetry && (
            <Button variant="outline" size="sm" className="mt-3" onClick={onRetry}>
              Try again
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}
