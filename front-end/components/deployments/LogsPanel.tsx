"use client";

import { useEffect, useRef, useState } from "react";
import { useDeploymentEvents } from "@/hooks/useDeploymentEvents";
import { cn } from "@/lib/utils";

const LEVEL_STYLES: Record<string, string> = {
  info: "text-zinc-300",
  warn: "text-amber-400",
  warning: "text-amber-400",
  error: "text-red-400",
  success: "text-emerald-400",
};

function clock(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "--:--:--";
  return date.toLocaleTimeString(undefined, { hour12: false });
}

export function LogsPanel({ deploymentId, follow }: { deploymentId: string; follow: boolean }) {
  const { events, error } = useDeploymentEvents(deploymentId, follow);
  const scroller = useRef<HTMLDivElement>(null);
  const [pinned, setPinned] = useState(true);

  useEffect(() => {
    const el = scroller.current;
    if (el && pinned) el.scrollTop = el.scrollHeight;
  }, [events, pinned]);

  return (
    <div className="space-y-2">
      <div
        ref={scroller}
        onScroll={(e) => {
          const el = e.currentTarget;
          setPinned(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
        }}
        className="max-h-[520px] min-h-[220px] overflow-auto rounded-lg border border-border bg-black p-3 font-mono text-xs leading-relaxed"
      >
        {events.length === 0 ? (
          <p className="text-zinc-500">{follow ? "Waiting for the deployer..." : "No log entries were recorded."}</p>
        ) : (
          events.map((event) => (
            <div key={event.id} className="flex gap-3 whitespace-pre-wrap break-words">
              <span className="shrink-0 text-zinc-600">{clock(event.created_at)}</span>
              <span className="w-16 shrink-0 text-zinc-500">{event.phase}</span>
              <span className={cn("min-w-0", LEVEL_STYLES[event.level] ?? "text-zinc-300")}>{event.message}</span>
            </div>
          ))
        )}
      </div>
      {error && <p className="text-xs text-amber-600 dark:text-amber-400">{error}. Retrying...</p>}
    </div>
  );
}
