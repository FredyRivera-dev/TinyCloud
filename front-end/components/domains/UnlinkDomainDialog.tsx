"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { unlinkDomain, type LinkedDomain } from "@/lib/api";
import { RefreshDouble, WarningTriangle } from "iconoir-react";

type Props = {
  target: { accountId: string; accountName: string; domain: LinkedDomain; lastInAccount: boolean } | null;
  onOpenChange: (open: boolean) => void;
  onUnlinked: (domain: LinkedDomain, accountId: string) => void;
};

export function UnlinkDomainDialog({ target, onOpenChange, onUnlinked }: Props) {
  const [unlinking, setUnlinking] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function handleOpenChange(next: boolean) {
    onOpenChange(next);
    if (!next) setError(null);
  }

  async function handleUnlink() {
    if (!target) return;
    setError(null);
    setUnlinking(true);
    try {
      await unlinkDomain(target.domain.id);
      onUnlinked(target.domain, target.accountId);
      handleOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not unlink the domain");
    } finally {
      setUnlinking(false);
    }
  }

  return (
    <Dialog open={!!target} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-[440px]">
        <DialogHeader>
          <DialogTitle>Unlink {target?.domain.name ?? "domain"}?</DialogTitle>
          <DialogDescription>
            This removes the Cloudflare DNS records and ingress rules for{" "}
            <span className="font-medium text-foreground">{target?.domain.name}</span> from the{" "}
            <span className="font-medium text-foreground">{target?.accountName}</span> account.
            {target?.lastInAccount
              ? " This is the last domain in the account, so the shared tunnel and its connector are deleted too."
              : " The shared tunnel stays because other domains in the account still use it."}
          </DialogDescription>
        </DialogHeader>

        <div className="flex items-start gap-2 rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
          <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <span>
            Traffic to these hostnames stops immediately. You can link the domain again later,
            but the previous tunnel configuration is not restored automatically.
          </span>
        </div>

        {error && (
          <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
            {error}
          </div>
        )}

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => handleOpenChange(false)}
            disabled={unlinking}
          >
            Cancel
          </Button>
          <Button
            type="button"
            variant="destructive"
            onClick={handleUnlink}
            disabled={unlinking}
          >
            {unlinking ? (
              <>
                <RefreshDouble className="h-4 w-4 animate-spin" />
                Unlinking...
              </>
            ) : (
              "Unlink domain"
            )}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
