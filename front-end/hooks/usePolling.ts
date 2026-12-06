"use client";

import { useEffect, useRef } from "react";

/**
 * Calls fn every intervalMs while the tab is visible. The interval is read on
 * each tick, so callers can switch between a fast and a slow cadence.
 */
export function usePolling(fn: () => void | Promise<void>, intervalMs: number, enabled = true) {
  const saved = useRef(fn);
  useEffect(() => {
    saved.current = fn;
  }, [fn]);

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "hidden") return;
      void saved.current();
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [intervalMs, enabled]);
}
