"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/common/ConfirmDialog";
import {
  cancelDeployment,
  confirmDeployment,
  rollbackDeployment,
  type DeploymentStatus,
} from "@/lib/api";
import { shortSha } from "@/lib/format";
import { Check, Undo, Xmark } from "iconoir-react";

type Target = {
  id: string;
  status: DeploymentStatus;
  commit_sha: string;
  cancel_requested?: boolean;
  confirmation_token?: string;
};

type Action = "cancel" | "confirm" | "rollback";

export function useDeploymentActions(target: Target, canManage: boolean, paused: boolean, onDone: () => void) {
  const [dialog, setDialog] = useState<Action | null>(null);

  const active = target.status === "queued" || target.status === "running";
  const available = {
    cancel: canManage && (active || target.status === "awaiting_confirmation") && !target.cancel_requested,
    confirm: canManage && !paused && target.status === "awaiting_confirmation",
    rollback: canManage && !paused && target.status === "succeeded",
  };

  const dialogs = (
    <>
      <ConfirmDialog
        open={dialog === "cancel"}
        onOpenChange={(open) => !open && setDialog(null)}
        title="Cancel deployment?"
        description="The deployer stops as soon as it safely can. Services that were already replaced stay as they are."
        confirmLabel="Cancel deployment"
        destructive
        onConfirm={async () => {
          await cancelDeployment(target.id);
          onDone();
        }}
      />
      <ConfirmDialog
        open={dialog === "confirm"}
        onOpenChange={(open) => !open && setDialog(null)}
        title="Apply these changes?"
        description="This can replace the running services of the project."
        confirmLabel="Confirm changes"
        onConfirm={async () => {
          await confirmDeployment(target.id, target.confirmation_token);
          onDone();
        }}
      />
      <ConfirmDialog
        open={dialog === "rollback"}
        onOpenChange={(open) => !open && setDialog(null)}
        title="Roll back to this deployment?"
        description={`A new deployment is queued with the code and configuration of ${shortSha(target.commit_sha)}.`}
        confirmLabel="Roll back"
        onConfirm={async () => {
          await rollbackDeployment(target.id);
          onDone();
        }}
      />
    </>
  );

  return { available, open: setDialog, dialogs };
}

export function DeploymentButtons({
  available,
  open,
}: {
  available: { cancel: boolean; confirm: boolean; rollback: boolean };
  open: (action: Action) => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      {available.confirm && (
        <Button size="sm" className="gap-1.5" onClick={() => open("confirm")}>
          <Check className="h-3.5 w-3.5" />
          Confirm changes
        </Button>
      )}
      {available.rollback && (
        <Button size="sm" variant="outline" className="gap-1.5" onClick={() => open("rollback")}>
          <Undo className="h-3.5 w-3.5" />
          Roll back
        </Button>
      )}
      {available.cancel && (
        <Button size="sm" variant="outline" className="gap-1.5" onClick={() => open("cancel")}>
          <Xmark className="h-3.5 w-3.5" />
          Cancel
        </Button>
      )}
    </div>
  );
}
