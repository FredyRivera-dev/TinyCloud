"use client";

import { useEffect, useMemo, useState } from "react";
import { RefreshDouble } from "iconoir-react";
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
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { DatabaseColumn, DatabaseTable, TableRow } from "@/lib/api";
import { columnInputKind } from "@/lib/database";
import { cn } from "@/lib/utils";

type Mode = "insert" | "edit";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  mode: Mode;
  table: DatabaseTable;
  row: TableRow | null;
  onSubmit: (values: Record<string, unknown>) => Promise<void>;
};

type FormState = Record<string, string>;
type NullState = Record<string, boolean>;

export function RowEditorDialog({ open, onOpenChange, mode, table, row, onSubmit }: Props) {
  const columns = useMemo(() => table.columns.filter((column) => !column.identity), [table.columns]);
  const [form, setForm] = useState<FormState>({});
  const [nulls, setNulls] = useState<NullState>({});
  const [baseline, setBaseline] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) return;
    const nextForm: FormState = {};
    const nextNulls: NullState = {};
    for (const column of columns) {
      const value = row?.[column.name];
      nextForm[column.name] =
        value === null || value === undefined
          ? ""
          : typeof value === "object"
            ? JSON.stringify(value, null, 2)
            : String(value);
      nextNulls[column.name] = row ? value === null || value === undefined : false;
    }
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setForm(nextForm);
    setNulls(nextNulls);
    setBaseline(JSON.stringify({ form: nextForm, nulls: nextNulls }));
    setError(null);
    setSubmitting(false);
  }, [open, row, columns]);

  const dirty = JSON.stringify({ form, nulls }) !== baseline;
  const hasIdentity = table.columns.some((column) => column.identity);

  function setField(name: string, value: string) {
    setForm((current) => ({ ...current, [name]: value }));
  }

  function toggleNull(name: string) {
    setNulls((current) => ({ ...current, [name]: !current[name] }));
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (mode === "edit" && !dirty) return;
    setError(null);
    const values: Record<string, unknown> = {};

    for (const column of columns) {
      if (nulls[column.name]) {
        if (mode === "insert" || row?.[column.name] !== null) {
          values[column.name] = null;
        }
        continue;
      }
      const raw = form[column.name] ?? "";
      let parsed: unknown;
      try {
        parsed = parseColumnValue(column, raw, mode);
      } catch (err) {
        setError(err instanceof Error ? err.message : "Invalid value");
        return;
      }
      if (mode === "insert") {
        if (parsed !== undefined) values[column.name] = parsed;
      } else if (!sameValue(parsed, row?.[column.name] ?? null)) {
        values[column.name] = parsed;
      }
    }

    if (mode === "insert" && Object.keys(values).length === 0) {
      setError("Fill at least one column. Generated columns are handled by Postgres.");
      return;
    }
    if (mode === "edit" && Object.keys(values).length === 0) {
      onOpenChange(false);
      return;
    }

    setSubmitting(true);
    try {
      await onSubmit(values);
      onOpenChange(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : "The database rejected the change");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (submitting) return;
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-[560px]">
        <DialogHeader>
          <DialogTitle>
            {mode === "insert" ? "Insert row" : "Edit row"} in {table.schema}.{table.name}
          </DialogTitle>
          <DialogDescription>
            {mode === "insert"
              ? "Leave columns blank to use their database default. Use NULL for explicit nulls."
              : "Only changed columns are sent. The update is matched by the primary key of the row."}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={submit} className="space-y-4">
          <div className="max-h-[55vh] space-y-3 overflow-y-auto pr-1">
            {columns.map((column) => {
              const kind = columnInputKind(column);
              const isNull = nulls[column.name] ?? false;
              return (
                <div key={column.name} className="space-y-1.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <Label htmlFor={`row-field-${column.name}`} className="text-xs">
                      {column.name}
                    </Label>
                    {column.primary && (
                      <span className="rounded bg-muted/60 px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-muted-foreground">
                        PK
                      </span>
                    )}
                    <span className="text-[10px] text-muted-foreground">
                      {column.type}
                      {column.nullable ? " · nullable" : " · required"}
                      {column.default ? ` · default ${column.default}` : ""}
                    </span>
                    {column.nullable && (
                      <button
                        type="button"
                        aria-pressed={isNull}
                        onClick={() => toggleNull(column.name)}
                        className={cn(
                          "ms-auto rounded px-1.5 py-0.5 text-[10px] font-medium transition-colors",
                          isNull
                            ? "bg-muted text-foreground"
                            : "text-muted-foreground hover:bg-muted hover:text-foreground",
                        )}
                      >
                        NULL
                      </button>
                    )}
                  </div>

                  {kind === "boolean" ? (
                    <Select
                      value={form[column.name] ?? ""}
                      onValueChange={(value) => setField(column.name, value ?? "")}
                      disabled={isNull}
                    >
                      <SelectTrigger id={`row-field-${column.name}`} className="w-full">
                        <SelectValue placeholder="Select true or false" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="true">true</SelectItem>
                        <SelectItem value="false">false</SelectItem>
                      </SelectContent>
                    </Select>
                  ) : kind === "json" ? (
                    <textarea
                      id={`row-field-${column.name}`}
                      value={form[column.name] ?? ""}
                      onChange={(event) => setField(column.name, event.target.value)}
                      disabled={isNull}
                      spellCheck={false}
                      rows={3}
                      placeholder='{"key": "value"}'
                      className="w-full resize-y rounded-lg border border-input bg-transparent px-2.5 py-1.5 font-mono text-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50 dark:bg-input/30"
                    />
                  ) : (
                    <Input
                      id={`row-field-${column.name}`}
                      value={form[column.name] ?? ""}
                      onChange={(event) => setField(column.name, event.target.value)}
                      disabled={isNull}
                      spellCheck={false}
                      inputMode={kind === "number" ? "decimal" : undefined}
                      className={cn(kind === "number" && "font-mono")}
                    />
                  )}
                </div>
              );
            })}

            {hasIdentity && (
              <p className="text-[10px] text-muted-foreground">
                Identity columns are generated by Postgres and are not part of this form.
              </p>
            )}
          </div>

          {error && (
            <div className="max-h-32 overflow-auto rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
              {error}
            </div>
          )}

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={submitting}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={submitting || (mode === "edit" && !dirty)}>
              {submitting && <RefreshDouble className="h-3.5 w-3.5 animate-spin" />}
              {mode === "insert" ? "Insert row" : "Save changes"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function parseColumnValue(column: DatabaseColumn, raw: string, mode: Mode): unknown {
  const kind = columnInputKind(column);
  const trimmed = raw.trim();

  if (kind === "boolean") {
    if (raw === "true") return true;
    if (raw === "false") return false;
    if (mode === "insert" && (column.nullable || column.default !== null)) return undefined;
    if (mode === "edit" && column.nullable) return null;
    throw new Error(`Choose true or false for ${column.name}.`);
  }

  if (trimmed === "") {
    if (kind === "text") return "";
    if (mode === "insert" && (column.nullable || column.default !== null)) return undefined;
    if (mode === "edit" && column.nullable) return null;
    throw new Error(`${column.name} needs a value.`);
  }

  if (kind === "json") {
    try {
      const parsed: unknown = JSON.parse(trimmed);
      // "null" is a JSON value, not a SQL NULL. The NULL toggle handles SQL null.
      return parsed === null ? "null" : parsed;
    } catch {
      throw new Error(`${column.name} is not valid JSON.`);
    }
  }

  if (kind === "number") {
    if (!Number.isFinite(Number(trimmed))) {
      throw new Error(`${column.name} must be a number.`);
    }
    // Send the string so numeric precision is preserved; Postgres casts it.
    return trimmed;
  }

  return raw;
}

function sameValue(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (a === null || b === null || a === undefined || b === undefined) return false;
  if (typeof a === "object" || typeof b === "object") {
    try {
      return JSON.stringify(a) === JSON.stringify(b);
    } catch {
      return false;
    }
  }
  return String(a) === String(b);
}
