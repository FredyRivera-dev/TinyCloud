"use client";

import { useEffect, useRef, useState } from "react";
import { streamProjectLogs, type ProjectLog } from "@/lib/api";

const MAX_LINES = 5000;

/**
 * Follows the stored logs of a project, optionally narrowed to one container.
 * The deployer writes Docker output to Postgres, so this only reads from the
 * API; it reconnects with a backoff and resumes after the last line received.
 */
export function useProjectLogs(projectId: string, containerId: string) {
  const [logs, setLogs] = useState<ProjectLog[]>([]);
  const [error, setError] = useState<string | null>(null);
  const lastId = useRef(0);

  useEffect(() => {
    const controller = new AbortController();
    let stopped = false;
    lastId.current = 0;

    function append(entry: ProjectLog) {
      if (entry.id <= lastId.current) return;
      lastId.current = entry.id;
      setLogs((prev) => {
        const next = [...prev, entry];
        return next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next;
      });
    }

    async function run() {
      let delay = 1000;
      while (!stopped) {
        try {
          await streamProjectLogs(
            projectId,
            containerId,
            lastId.current,
            append,
            controller.signal,
            () => setError(null),
          );
          setError(null);
          delay = 1000;
        } catch (err) {
          if (stopped || controller.signal.aborted) return;
          setError(err instanceof Error ? err.message : "Lost connection to the log stream");
          delay = Math.min(delay * 2, 10000);
        }
        await new Promise((resolve) => setTimeout(resolve, delay));
      }
    }

    // eslint-disable-next-line react-hooks/set-state-in-effect
    setLogs([]);
    void run();
    return () => {
      stopped = true;
      controller.abort();
    };
  }, [projectId, containerId]);

  return { logs, error };
}
