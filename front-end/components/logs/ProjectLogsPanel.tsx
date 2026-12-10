"use client";

import { useEffect, useRef, useState } from "react";
import { useProjectLogs } from "@/hooks/useProjectLogs";
import type { ProjectInstance } from "@/lib/api";
import { cn } from "@/lib/utils";

function clock(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "--:--:--";
  return date.toLocaleTimeString(undefined, { hour12: false });
}

function instanceLabel(instance: ProjectInstance) {
  if (!instance.service || instance.service === instance.container_name) return instance.container_name;
  return `${instance.service} · ${instance.container_name}`;
}

/**
 * Live terminal for the project containers. The selector narrows the stream to
 * one instance; All instances interleaves every service with its own tag.
 */
export function ProjectLogsPanel({ projectId, instances }: { projectId: string; instances: ProjectInstance[] }) {
  const [containerId, setContainerId] = useState("");
  const activeContainer = instances.some((instance) => instance.container_id === containerId) ? containerId : "";
  const { logs, error } = useProjectLogs(projectId, activeContainer);
  const scroller = useRef<HTMLDivElement>(null);
  const [pinned, setPinned] = useState(true);

  useEffect(() => {
    const el = scroller.current;
    if (el && pinned) el.scrollTop = el.scrollHeight;
  }, [logs, pinned]);

  const selected = instances.find((instance) => instance.container_id === activeContainer);
  const empty = logs.length === 0;

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <select
          value={activeContainer}
          onChange={(e) => setContainerId(e.target.value)}
          aria-label="Instance"
          className="h-9 max-w-full rounded-md border border-border bg-background px-3 text-sm outline-none transition-colors focus:border-foreground/30"
        >
          <option value="">All instances</option>
          {instances.map((instance) => (
            <option key={instance.container_id} value={instance.container_id}>
              {instanceLabel(instance)}
            </option>
          ))}
        </select>
        <span
          className={cn(
            "inline-flex items-center gap-1.5 text-xs",
            error ? "text-amber-600 dark:text-amber-400" : "text-muted-foreground",
          )}
        >
          <span className="relative flex h-1.5 w-1.5">
            <span
              className={cn(
                "absolute inline-flex h-full w-full animate-ping rounded-full opacity-60",
                error ? "bg-amber-500" : "bg-emerald-500",
              )}
            />
            <span
              className={cn(
                "relative inline-flex h-1.5 w-1.5 rounded-full",
                error ? "bg-amber-500" : "bg-emerald-500",
              )}
            />
          </span>
          {error ? "Reconnecting" : "Live"}
          {selected && <span className="text-border">/</span>}
          {selected && <span className="font-mono">{selected.status}</span>}
        </span>
      </div>

      <div
        ref={scroller}
        onScroll={(e) => {
          const el = e.currentTarget;
          setPinned(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
        }}
        className="max-h-[600px] min-h-[320px] overflow-auto rounded-lg border border-border bg-black p-3 font-mono text-xs leading-relaxed"
      >
        {empty ? (
          <p className="text-zinc-500">
            {instances.length === 0
              ? "No instances are running for this project yet. Logs appear here once its containers start."
              : "Waiting for log output..."}
          </p>
        ) : (
          logs.map((entry) => (
            <div key={entry.id} className="flex gap-3">
              <span className="shrink-0 text-zinc-600">{clock(entry.logged_at)}</span>
              {!activeContainer && (
                <span className="w-28 shrink-0 truncate text-violet-400">
                  {entry.service || entry.container_name}
                </span>
              )}
              <span className="min-w-0 whitespace-pre-wrap break-words text-zinc-300">{entry.message}</span>
            </div>
          ))
        )}
      </div>
      {error && <p className="text-xs text-amber-600 dark:text-amber-400">{error}. Retrying...</p>}
    </div>
  );
}
