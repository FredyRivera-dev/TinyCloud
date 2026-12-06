"use client";

import { useEffect, useRef, useState } from "react";
import { streamDeploymentEvents, type DeploymentEvent } from "@/lib/api";

/**
 * Follows the event log of a deployment. It reconnects with a backoff while
 * the deployment is not finished, resuming after the last event it saw.
 */
export function useDeploymentEvents(deploymentId: string, follow: boolean) {
  const [events, setEvents] = useState<DeploymentEvent[]>([]);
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
          const result = await streamDeploymentEvents(
            deploymentId,
            lastId.current,
            (event) => {
              if (event.id <= lastId.current) return;
              lastId.current = event.id;
              setEvents((prev) => [...prev, event]);
            },
            controller.signal,
          );
          setError(null);
          if (result === "done" || !followRef.current) return;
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
    setEvents([]);
    void run();
    return () => {
      stopped = true;
      controller.abort();
    };
  }, [deploymentId]);

  return { events, error };
}
