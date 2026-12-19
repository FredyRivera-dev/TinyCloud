"use client";

import { useEffect, useRef } from "react";

/**
 * Calls fn every intervalMs while the tab is visible. The next call is only
 * scheduled after the previous one settles, so a slow async fn never stacks
 * up. The interval is read on each tick, so callers can switch between a fast
 * and a slow cadence.
 */
export function usePolling(fn: () => void | Promise<void>, intervalMs: number, enabled = true) {
  const saved = useRef(fn);
  useEffect(() => {
    saved.current = fn;
  }, [fn]);

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return;

    let disposed = false;
    let timer: number | undefined;

    function schedule() {
      if (disposed) return;
      timer = window.setTimeout(tick, intervalMs);
    }

    async function tick() {
      if (disposed) return;
      if (document.visibilityState === "hidden") {
        schedule();
        return;
      }
      try {
        await saved.current();
      } finally {
        schedule();
      }
    }

    schedule();
    return () => {
      disposed = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [intervalMs, enabled]);
}
