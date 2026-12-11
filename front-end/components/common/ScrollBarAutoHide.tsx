"use client";

import { useEffect } from "react";

const IDLE_MS = 1000;
const ACTIVE_CLASS = "scrolling-active";

/**
 * Marks whichever element is scrolling with `.scrolling-active` and removes
 * the mark after a short idle delay. globals.css only paints scrollbar thumbs
 * on hovered or `.scrolling-active` elements, so every scrollbar (page and
 * nested panels alike) appears while scrolling and fades away when idle,
 * like macOS overlay scrollbars.
 */
export function ScrollBarAutoHide() {
  useEffect(() => {
    const timers = new WeakMap<Element, number>();
    const active = new Set<Element>();

    function onScroll(event: Event) {
      const target = event.target === document ? document.documentElement : event.target;
      if (!(target instanceof Element)) return;
      target.classList.add(ACTIVE_CLASS);
      active.add(target);
      const existing = timers.get(target);
      if (existing !== undefined) window.clearTimeout(existing);
      timers.set(
        target,
        window.setTimeout(() => {
          target.classList.remove(ACTIVE_CLASS);
          active.delete(target);
          timers.delete(target);
        }, IDLE_MS),
      );
    }

    document.addEventListener("scroll", onScroll, true);
    return () => {
      document.removeEventListener("scroll", onScroll, true);
      for (const element of active) {
        element.classList.remove(ACTIVE_CLASS);
        const timer = timers.get(element);
        if (timer !== undefined) window.clearTimeout(timer);
      }
    };
  }, []);

  return null;
}
