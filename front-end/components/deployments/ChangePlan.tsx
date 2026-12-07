import type { DeploymentChangePlan } from "@/lib/api";
import { cn } from "@/lib/utils";

const SEVERITY_STYLES: Record<string, string> = {
  safe: "text-emerald-600 dark:text-emerald-400",
  confirm: "text-amber-600 dark:text-amber-400",
  blocked: "text-destructive",
};

export function ChangePlan({ plan }: { plan?: DeploymentChangePlan | null }) {
  if (!plan) return null;
  const changes = plan.changes ?? [];
  if (changes.length === 0 && !plan.requires_confirmation && !plan.blocked) return null;

  return (
    <div className="space-y-2 rounded-lg border border-border bg-background/60 p-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] font-medium">
        <span className="text-emerald-600 dark:text-emerald-400">{plan.change_counts?.safe ?? 0} safe</span>
        <span className="text-amber-600 dark:text-amber-400">
          {plan.change_counts?.confirm ?? 0} need confirmation
        </span>
        <span className="text-destructive">{plan.change_counts?.blocked ?? 0} blocked</span>
        {plan.requires_confirmation && (
          <span className="text-amber-600 dark:text-amber-400">Confirmation required</span>
        )}
        {plan.blocked && <span className="text-destructive">Changes are blocked</span>}
      </div>
      {changes.length > 0 && (
        <ul className="space-y-1">
          {changes.map((change, index) => (
            <li key={`${change.code}-${index}`} className="flex items-start gap-2 text-xs text-muted-foreground">
              <span
                className={cn(
                  "shrink-0 text-[10px] font-medium capitalize",
                  SEVERITY_STYLES[change.severity] ?? "text-muted-foreground",
                )}
              >
                {change.severity}
              </span>
              <span>{change.message}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
