"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { updateUser, validateEmail, type User } from "@/lib/api";
import { RefreshDouble } from "iconoir-react";

type Props = {
  target: User;
  onOpenChange: (open: boolean) => void;
  onUpdated: (user: User) => void;
};

export function EditUserDialog({ target, onOpenChange, onUpdated }: Props) {
  const [email, setEmail] = useState(target.email ?? "");
  const [disabled, setDisabled] = useState(Boolean(target.disabled_at));
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const canEditEmail = target.role !== "admin";
  const emailChanged = canEditEmail && email.trim().toLowerCase() !== (target.email ?? "").toLowerCase();
  const disabledChanged = disabled !== Boolean(target.disabled_at);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (canEditEmail && emailChanged) {
      const validation = validateEmail(email.trim());
      if (validation) {
        setError(validation);
        return;
      }
    }
    if (!emailChanged && !disabledChanged) {
      onOpenChange(false);
      return;
    }
    setError(null);
    setSaving(true);
    try {
      const updated = await updateUser(target.id, {
        ...(emailChanged ? { email: email.trim().toLowerCase() } : {}),
        ...(disabledChanged ? { disabled } : {}),
      });
      onUpdated(updated);
      onOpenChange(false);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Failed to update user";
      if (message.includes("Invalid or expired token")) return;
      setError(message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onOpenChange(false)}>
      <DialogContent className="sm:max-w-[400px]">
        <DialogHeader>
          <DialogTitle>Edit user</DialogTitle>
          <DialogDescription>
            {target.display_name || target.username}
            {target.username ? ` (@${target.username})` : ""}. Disabling keeps the account and its
            data, it only blocks access.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={handleSubmit} className="space-y-4">
          {canEditEmail ? (
            <div className="space-y-1.5">
              <Label htmlFor="edit-user-email">Email</Label>
              <Input
                id="edit-user-email"
                type="email"
                autoComplete="off"
                value={email}
                onChange={(e) => {
                  setEmail(e.target.value);
                  if (error) setError(null);
                }}
                disabled={saving}
              />
            </div>
          ) : (
            <p className="rounded-md border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
              Admin accounts change their own email from Profile.
            </p>
          )}
          <label className="flex items-center gap-2 text-xs text-muted-foreground">
            <input
              type="checkbox"
              checked={disabled}
              onChange={(e) => {
                setDisabled(e.target.checked);
                if (error) setError(null);
              }}
              disabled={saving}
              className="size-4 rounded border-border accent-violet-500"
            />
            Account disabled
          </label>
          {error && (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {error}
            </div>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              {saving ? (
                <>
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                  Saving...
                </>
              ) : (
                "Save"
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
