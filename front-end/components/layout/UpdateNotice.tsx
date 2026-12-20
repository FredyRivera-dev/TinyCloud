"use client";

import { useCallback, useEffect, useState } from "react";
import { getVersionInfo, type VersionInfo } from "@/lib/api";
import { usePolling } from "@/hooks/usePolling";
import { useAuthStore } from "@/lib/auth-store";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Check, Copy, Download } from "iconoir-react";

const DISMISSED_KEY = "tinycloud-update-dismissed";

function CopyRow({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      // Clipboard access can be denied; the command stays selectable.
    }
  }

  return (
    <div className="space-y-1">
      <div className="text-xs font-medium text-muted-foreground">{label}</div>
      <div className="flex items-start gap-2 rounded-md border bg-muted/40 px-2.5 py-2">
        <code className="min-w-0 flex-1 break-all text-xs">{value}</code>
        <button
          type="button"
          onClick={() => void copy()}
          aria-label={`Copy ${label}`}
          className="shrink-0 text-muted-foreground hover:text-foreground"
        >
          {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
        </button>
      </div>
    </div>
  );
}

/**
 * Shows an update badge when the API reports a newer release than the one
 * running. It never updates anything: it only explains how to update.
 */
export function UpdateNotice() {
  const role = useAuthStore((s) => s.role);
  const [info, setInfo] = useState<VersionInfo | null>(null);
  const [dismissed, setDismissed] = useState<string | null>(() =>
    typeof window === "undefined" ? null : window.localStorage.getItem(DISMISSED_KEY),
  );
  const [open, setOpen] = useState(false);

  const check = useCallback(async () => {
    try {
      setInfo(await getVersionInfo());
    } catch {
      // Offline servers and unreachable installers simply show nothing.
    }
  }, []);

  useEffect(() => {
    if (role !== "admin") return;
    // Defer the first check so the effect only schedules work instead of
    // setting state synchronously during the render commit.
    const timer = window.setTimeout(() => void check(), 0);
    return () => window.clearTimeout(timer);
  }, [check, role]);

  // Keep checking while the app stays open, so a new release shows up
  // without a reload. The API caches the upstream lookup for a few minutes.
  usePolling(check, 5 * 60 * 1000, role === "admin");

  // Updating the instance is an operator task, so the notice is admin only.
  if (role !== "admin" || !info?.update_available || !info.latest || dismissed === info.latest) {
    return null;
  }

  function dismiss() {
    if (!info?.latest) return;
    window.localStorage.setItem(DISMISSED_KEY, info.latest);
    setDismissed(info.latest);
    setOpen(false);
  }

  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        aria-label={`Update available: version ${info.latest}`}
        className="flex h-8 items-center gap-1.5 rounded-md border border-violet-500/40 bg-violet-500/15 px-2.5 text-xs font-semibold text-violet-200 outline-none transition-colors hover:bg-violet-500/25 hover:text-violet-100 focus-visible:ring-2 focus-visible:ring-ring"
      >
        <span className="relative flex h-2 w-2 shrink-0">
          <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-violet-400 opacity-60" />
          <span className="relative inline-flex h-2 w-2 rounded-full bg-violet-400" />
        </span>
        <Download className="h-4 w-4" />
        <span>Update</span>
        <span className="hidden text-violet-300/80 sm:inline">v{info.latest}</span>
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Update available</DialogTitle>
            <DialogDescription>
              TinyCloud {info.latest} is available. This instance runs {info.current}.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            {info.update_command && <CopyRow label="Update the server" value={info.update_command} />}
            {info.cli_command && <CopyRow label="Update the CLI" value={info.cli_command} />}
            <p className="text-xs text-muted-foreground">
              Re-running the installer updates the source tree and keeps your .env and Docker
              volumes. Nothing is updated automatically.
            </p>
            {info.release_url && (
              <a
                href={info.release_url}
                target="_blank"
                rel="noreferrer"
                className="inline-block text-xs underline underline-offset-3 text-muted-foreground hover:text-foreground"
              >
                Release notes
              </a>
            )}
          </div>
          <DialogFooter>
            <Button variant="ghost" onClick={dismiss}>
              Hide for this version
            </Button>
            <Button variant="outline" onClick={() => setOpen(false)}>
              Close
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
