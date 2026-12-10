"use client";

import { useEffect, useRef, useState } from "react";
import { useDeploymentLogs } from "@/hooks/useDeploymentLogs";

function clock(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "--:--:--";
  return date.toLocaleTimeString(undefined, { hour12: false });
}

/**
 * Raw output of `docker compose build` for one deployment. The phase events
 * stay in the Logs tab; this terminal holds the noisy build output.
 */
export function BuildLogsPanel({ deploymentId, follow }: { deploymentId: string; follow: boolean }) {
  const { logs, error } = useDeploymentLogs(deploymentId, follow);
  const scroller = useRef<HTMLDivElement>(null);
  const [pinned, setPinned] = useState(true);

  useEffect(() => {
    const el = scroller.current;
    if (el && pinned) el.scrollTop = el.scrollHeight;
  }, [logs, pinned]);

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
        {logs.length === 0 ? (
          <p className="text-zinc-500">
            {follow ? "Waiting for the build output..." : "No build output was recorded for this deployment."}
          </p>
        ) : (
          logs.map((entry) => (
            <div key={entry.id} className="flex gap-3 whitespace-pre-wrap break-words">
              <span className="shrink-0 text-zinc-600">{clock(entry.created_at)}</span>
              <span className="min-w-0 text-zinc-300">{entry.message}</span>
            </div>
          ))
        )}
      </div>
      {error && <p className="text-xs text-amber-600 dark:text-amber-400">{error}. Retrying...</p>}
    </div>
  );
}
