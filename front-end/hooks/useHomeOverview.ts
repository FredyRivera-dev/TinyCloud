"use client";

import { useCallback, useEffect, useState } from "react";
import { getHomeOverview, type HomeOverview } from "@/lib/api";
import { usePolling } from "@/hooks/usePolling";

export function useHomeOverview(token: string | null) {
  const [data, setData] = useState<HomeOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    try {
      const next = await getHomeOverview();
      setData(next);
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Failed to load projects";
      if (message.includes("Invalid or expired token")) return;
      setError(message);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!token) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void refresh();
  }, [token, refresh]);

  const busy = (data?.counts.deploying ?? 0) > 0;
  usePolling(refresh, busy ? 4000 : 15000, !!token);

  return { data, setData, loading, error, refresh };
}
