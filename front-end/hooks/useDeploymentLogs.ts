"use client";

import { useEffect, useRef, useState } from "react";
import { streamDeploymentLogs, type DeploymentLog } from "@/lib/api";

const MAX_LINES = 5000;

/**
 * Follows the raw build output of a deployment. The stream replays from the
 * first line and ends with a done event once the deployment is terminal.
 */
export function useDeploymentLogs(deploymentId: string, follow: boolean) {
  const [logs, setLogs] = useState<DeploymentLog[]>([]);
  const [error, setError] = useState<string | null>(null);
  const lastId = useRef(0);
  const followRef = useRef(follow);

  useEffect(() => {
    followRef.current = follow;
  }, [follow]);

  useEffect(() => {
    const controller = new AbortController();
    let stopped = false;
    lastId.current = 0;

    async function run() {
      let delay = 1000;
      while (!stopped) {
        try {
          const result = await streamDeploymentLogs(
            deploymentId,
            lastId.current,
            (entry) => {
              if (entry.id <= lastId.current) return;
              lastId.current = entry.id;
              setLogs((prev) => {
                const next = [...prev, entry];
                return next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next;
              });
            },
            controller.signal,
            () => setError(null),
          );
          setError(null);
          if (result === "done" || !followRef.current) return;
          delay = 1000;
        } catch (err) {
          if (stopped || controller.signal.aborted) return;
          setError(err instanceof Error ? err.message : "Lost connection to the build log stream");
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
  }, [deploymentId]);

  return { logs, error };
}
