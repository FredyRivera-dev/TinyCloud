"use client";

import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { bulkSetProjectEnv, revealProjectEnv } from "@/lib/api";
import { ENV_NAME_PATTERN, looksLikeDotenv, parseDotenv, type EnvPair } from "@/lib/env";
import { Plus, RefreshDouble, Xmark } from "iconoir-react";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  projectId: string;
  existing: string[];
  editing: string | null;
  initialRows?: EnvPair[];
  canReveal: boolean;
  onSaved: (count: number) => void;
};

const EMPTY: EnvPair = { name: "", value: "" };

export function EnvVarDialog({ open, onOpenChange, projectId, existing, editing, initialRows, canReveal, onSaved }: Props) {
  const [rows, setRows] = useState<EnvPair[]>([{ ...EMPTY }]);
  const [loadingValue, setLoadingValue] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setError(null);
    if (!editing) {
      setRows(initialRows && initialRows.length > 0 ? initialRows.map((row) => ({ ...row })) : [{ ...EMPTY }]);
      return;
    }
    setRows([{ name: editing, value: "" }]);
    if (!canReveal) return;
    let cancelled = false;
    setLoadingValue(true);
    revealProjectEnv(projectId, editing)
      .then((res) => {
        if (!cancelled) setRows([{ name: editing, value: res.value }]);
      })
      .catch(() => undefined)
      .finally(() => {
        if (!cancelled) setLoadingValue(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, editing, canReveal, projectId, initialRows]);

  function update(index: number, patch: Partial<EnvPair>) {
    setRows((prev) => prev.map((row, i) => (i === index ? { ...row, ...patch } : row)));
    setError(null);
  }

  function handlePaste(event: React.ClipboardEvent<HTMLInputElement>) {
    if (editing) return;
    const text = event.clipboardData.getData("text");
    if (!looksLikeDotenv(text)) return;
    const pairs = parseDotenv(text);
    if (pairs.length === 0) return;
    event.preventDefault();
    setRows((prev) => {
      const kept = prev.filter((row) => row.name.trim() || row.value);
      return [...kept, ...pairs];
    });
    setError(null);
  }

  async function handleSave() {
    const cleaned = rows
      .map((row) => ({ name: row.name.trim(), value: row.value }))
      .filter((row) => row.name || row.value);
    if (cleaned.length === 0) {
      setError("Add at least one variable.");
      return;
    }
    const seen = new Set<string>();
    for (const row of cleaned) {
      if (!ENV_NAME_PATTERN.test(row.name)) {
        setError(`"${row.name || "(empty)"}" is not a valid name. Use letters, numbers and underscores, and do not start with a number.`);
        return;
      }
      if (seen.has(row.name)) {
        setError(`${row.name} appears more than once.`);
        return;
      }
      seen.add(row.name);
    }
    setSaving(true);
    setError(null);
    try {
      await bulkSetProjectEnv(projectId, cleaned);
      onSaved(cleaned.length);
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not save the variables");
    } finally {
      setSaving(false);
    }
  }

  const overwriting = rows.filter((row) => existing.includes(row.name.trim())).length;

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogContent className="sm:max-w-[560px]">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit ${editing}` : "Add environment variables"}</DialogTitle>
          <DialogDescription>
            {editing
              ? "Changes apply on the next deployment."
              : initialRows && initialRows.length > 0
                ? "Review the variables imported from the file, then save."
                : "Paste the contents of a .env file into the first field to add several variables at once."}
          </DialogDescription>
        </DialogHeader>

        <div className="max-h-[50vh] space-y-2 overflow-y-auto pr-1">
          {rows.map((row, index) => (
            <div key={index} className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)_auto] items-center gap-2">
              <Input
                value={row.name}
                onChange={(e) => update(index, { name: e.target.value })}
                onPaste={index === 0 ? handlePaste : undefined}
                placeholder="CLIENT_KEY"
                autoComplete="off"
                spellCheck={false}
                disabled={saving || !!editing}
                className="font-mono"
                aria-label="Name"
              />
              <Input
                value={row.value}
                onChange={(e) => update(index, { value: e.target.value })}
                placeholder={loadingValue ? "Loading..." : "Value"}
                autoComplete="off"
                spellCheck={false}
                disabled={saving || loadingValue}
                className="font-mono"
                aria-label="Value"
              />
              {!editing && rows.length > 1 ? (
                <Button
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => setRows((prev) => prev.filter((_, i) => i !== index))}
                  aria-label="Remove row"
                  disabled={saving}
                >
                  <Xmark className="h-3.5 w-3.5" />
                </Button>
              ) : (
                <span className="w-6" />
              )}
            </div>
          ))}
        </div>

        {!editing && (
          <Button
            variant="ghost"
            size="sm"
            className="w-fit gap-1.5"
            onClick={() => setRows((prev) => [...prev, { ...EMPTY }])}
            disabled={saving}
          >
            <Plus className="h-3.5 w-3.5" />
            Add another
          </Button>
        )}

        {overwriting > 0 && !editing && (
          <p className="text-xs text-amber-600 dark:text-amber-400">
            {overwriting} existing variable{overwriting === 1 ? "" : "s"} will be overwritten.
          </p>
        )}
        {error && (
          <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
            {error}
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
            Cancel
          </Button>
          <Button onClick={() => void handleSave()} disabled={saving || loadingValue}>
            {saving && <RefreshDouble className="h-4 w-4 animate-spin" />}
            Save
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
