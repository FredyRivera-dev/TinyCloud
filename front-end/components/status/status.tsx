import { cn } from "@/lib/utils";
import type { DerivedStatus, DeploymentStatus, ServiceHealth } from "@/lib/api";

type Tone = "green" | "amber" | "red" | "sky" | "muted";

const DOT: Record<Tone, string> = {
  green: "bg-emerald-500",
  amber: "bg-amber-500",
  red: "bg-red-500",
  sky: "bg-sky-500",
  muted: "bg-zinc-500",
};

const TEXT: Record<Tone, string> = {
  green: "text-emerald-600 dark:text-emerald-400",
  amber: "text-amber-600 dark:text-amber-400",
  red: "text-red-600 dark:text-red-400",
  sky: "text-sky-600 dark:text-sky-400",
  muted: "text-muted-foreground",
};

const PROJECT_STATUS: Record<DerivedStatus, { label: string; tone: Tone; pulse?: boolean }> = {
  healthy: { label: "Healthy", tone: "green" },
  starting: { label: "Starting", tone: "amber", pulse: true },
  degraded: { label: "Degraded", tone: "amber" },
  deploying: { label: "Deploying", tone: "amber", pulse: true },
  needs_confirmation: { label: "Needs confirmation", tone: "amber" },
  failed: { label: "Failed", tone: "red" },
  paused: { label: "Paused", tone: "muted" },
  no_deployments: { label: "No deployments", tone: "muted" },
  unknown: { label: "Unknown", tone: "muted" },
};

const DEPLOYMENT_STATUS: Record<DeploymentStatus, { label: string; tone: Tone; pulse?: boolean }> = {
  queued: { label: "Queued", tone: "amber" },
  running: { label: "Building", tone: "amber", pulse: true },
  awaiting_confirmation: { label: "Needs confirmation", tone: "amber" },
  succeeded: { label: "Ready", tone: "green" },
  failed: { label: "Failed", tone: "red" },
  cancelled: { label: "Cancelled", tone: "muted" },
};

const SERVICE_STATUS: Record<ServiceHealth, { tone: Tone; pulse?: boolean }> = {
  healthy: { tone: "green" },
  starting: { tone: "amber", pulse: true },
  unhealthy: { tone: "amber" },
  failed: { tone: "red" },
  stopped: { tone: "muted" },
};

export function StatusDot({
  tone,
  pulse,
  className,
}: {
  tone: Tone;
  pulse?: boolean;
  className?: string;
}) {
  return (
    <span
      aria-hidden
      className={cn("inline-block h-1.5 w-1.5 shrink-0 rounded-full", DOT[tone], pulse && "animate-pulse", className)}
    />
  );
}

export function ProjectStatus({ status, className }: { status: DerivedStatus; className?: string }) {
  const meta = PROJECT_STATUS[status] ?? PROJECT_STATUS.unknown;
  return (
    <span className={cn("inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium", TEXT[meta.tone], className)}>
      <StatusDot tone={meta.tone} pulse={meta.pulse} />
      {meta.label}
    </span>
  );
}

export function DeploymentStatusLabel({ status, className }: { status: DeploymentStatus; className?: string }) {
  const meta = DEPLOYMENT_STATUS[status] ?? DEPLOYMENT_STATUS.cancelled;
  return (
    <span className={cn("inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium", className)}>
      <StatusDot tone={meta.tone} pulse={meta.pulse} />
      <span className="text-foreground">{meta.label}</span>
    </span>
  );
}

export function ServiceChip({ name, state }: { name: string; state: ServiceHealth }) {
  const meta = SERVICE_STATUS[state] ?? SERVICE_STATUS.stopped;
  return (
    <span
      title={`${name}: ${state}`}
      className="inline-flex items-center gap-1.5 rounded-md border border-border bg-background/60 px-2 py-1 text-xs"
    >
      <StatusDot tone={meta.tone} pulse={meta.pulse} />
      {name}
    </span>
  );
}

export function instanceTone(status: string, health: string): { tone: Tone; label: string; pulse?: boolean } {
  if (status === "running") {
    if (health === "unhealthy") return { tone: "amber", label: "unhealthy" };
    if (health === "starting") return { tone: "amber", label: "starting", pulse: true };
    return { tone: "green", label: "running" };
  }
  if (status === "restarting") return { tone: "amber", label: "restarting", pulse: true };
  if (status === "exited" || status === "dead") return { tone: "red", label: status };
  return { tone: "muted", label: status || "unknown" };
}
