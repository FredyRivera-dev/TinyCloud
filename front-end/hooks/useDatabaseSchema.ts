"use client";

import { useCallback, useEffect, useState } from "react";
import { getDatabaseSchema, type DatabaseSchema } from "@/lib/api";
import { waitForDatabaseJob } from "@/lib/database";

/** Loads the schema metadata and exposes a retry for the error state. */
export function useDatabaseSchema(projectId: string, service: string) {
  const [schema, setSchema] = useState<DatabaseSchema | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [version, setVersion] = useState(0);

  useEffect(() => {
    if (!service) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    getDatabaseSchema(projectId, service)
      .then((job) => waitForDatabaseJob(projectId, job))
      .then((job) => {
        if (cancelled) return;
        if (job.status === "failed") {
          throw new Error(job.error || "The database rejected the metadata query.");
        }
        if (job.status !== "succeeded" || !job.result) {
          throw new Error("The deployer is not responding. Check that it is running and try again.");
        }
        setSchema(job.result);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load the database schema");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [projectId, service, version]);

  const reload = useCallback(() => setVersion((current) => current + 1), []);

  return { schema, error, loading, reload };
}
