"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { deleteProject, type Project } from "@/lib/api";
import { RefreshDouble } from "iconoir-react";

type Props = {
  target: Project | null;
  onOpenChange: (open: boolean) => void;
  onDeleted: (id: string) => void;
};

export function DeleteProjectDialog({ target, onOpenChange, onDeleted }: Props) {
  const [deleting, setDeleting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [typed, setTyped] = useState("");

  function close() {
    setTyped("");
    setError(null);
    onOpenChange(false);
  }

  async function handleConfirm() {
    if (!target) return;
    setDeleting(true);
    setError(null);
    try {
      await deleteProject(target.id);
      onDeleted(target.id);
      close();
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to delete project";
      if (msg.includes("Invalid or expired token")) return;
      setError(msg);
    } finally {
      setDeleting(false);
    }
  }

  const matches = !!target && typed.trim() === target.slug;

  return (
    <Dialog open={!!target} onOpenChange={(open) => !open && !deleting && close()}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>Delete project?</DialogTitle>
          <DialogDescription>
            This removes <span className="font-medium text-foreground">{target?.name}</span> and tears down everything it
            runs. This cannot be undone.
          </DialogDescription>
        </DialogHeader>
        <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
          <li>All containers are stopped and removed.</li>
          <li>Volumes are deleted, including any database data stored in them.</li>
          <li>Public domains and DNS records are removed.</li>
          <li>Environment variables and memberships are deleted.</li>
        </ul>
        <div className="space-y-2">
          <p className="text-sm">
            Type <span className="font-mono font-medium">{target?.slug}</span> to confirm.
          </p>
          <Input
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder={target?.slug}
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
            disabled={deleting}
          />
        </div>
        {error && <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">{error}</div>}
        <DialogFooter>
          <Button variant="outline" onClick={close} disabled={deleting}>
            Cancel
          </Button>
          <Button variant="destructive" onClick={() => void handleConfirm()} disabled={deleting || !matches}>
            {deleting ? (
              <>
                <RefreshDouble className="h-4 w-4 animate-spin" />
                Deleting...
              </>
            ) : (
              "Delete project"
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
