import path from "node:path";
import { analyzeProject, type Diagnostic } from "./analyze.js";
import { runCommand } from "./system.js";

export type DoctorStatus = "ok" | "info" | "warn" | "error";

export interface DoctorCheck {
  name: string;
  status: DoctorStatus;
  detail: string;
  hint?: string;
}

export interface DoctorCounts {
  ok: number;
  info: number;
  warn: number;
  error: number;
}

export interface DoctorReport {
  schemaVersion: 1;
  command: "doctor";
  root: string;
  checks: DoctorCheck[];
  counts: DoctorCounts;
  valid: boolean;
}

export interface DoctorOptions {
  resolve: boolean;
  strict: boolean;
}

const MINIMUM_NODE_MAJOR = 20;

function check(
  name: string,
  status: DoctorStatus,
  detail: string,
  hint?: string,
): DoctorCheck {
  const value: DoctorCheck = { name, status, detail };
  if (hint !== undefined) value.hint = hint;
  return value;
}

function countStatuses(checks: readonly DoctorCheck[]): DoctorCounts {
  const counts: DoctorCounts = { ok: 0, info: 0, warn: 0, error: 0 };
  for (const entry of checks) counts[entry.status] += 1;
  return counts;
}

function diagnosticWithCode(
  diagnostics: readonly Diagnostic[],
  code: string,
): Diagnostic | undefined {
  return diagnostics.find((entry) => entry.code === code);
}

function listNames(names: readonly string[], limit = 6): string {
  if (names.length <= limit) return names.join(", ");
  return `${names.slice(0, limit).join(", ")} and ${names.length - limit} more`;
}

export async function runDoctor(
  rootDir: string,
  options: DoctorOptions,
): Promise<DoctorReport> {
  const root = path.resolve(rootDir);
  const checks: DoctorCheck[] = [];

  const nodeMajor = Number.parseInt(process.versions.node.split(".")[0] ?? "0", 10);
  checks.push(
    check(
      "Node.js",
      nodeMajor >= MINIMUM_NODE_MAJOR ? "ok" : "error",
      `v${process.versions.node}`,
      nodeMajor >= MINIMUM_NODE_MAJOR
        ? undefined
        : `TinyCloud CLI requires Node.js ${MINIMUM_NODE_MAJOR} or newer.`,
    ),
  );

  const docker = await runCommand("docker", ["--version"], { timeoutMs: 10_000 });
  checks.push(
    docker.ok
      ? check("Docker CLI", "ok", docker.stdout || "installed")
      : check(
          "Docker CLI",
          "error",
          docker.detail,
          "Install Docker Engine or Docker Desktop. The deployer builds and runs containers on the host.",
        ),
  );

  const compose = docker.ok
    ? await runCommand("docker", ["compose", "version", "--short"], { timeoutMs: 10_000 })
    : undefined;
  checks.push(
    !docker.ok
      ? check("Docker Compose", "info", "skipped because the Docker CLI is missing")
      : compose?.ok === true
        ? check("Docker Compose", "ok", compose.stdout || "installed")
        : check(
            "Docker Compose",
            "error",
            compose?.detail ?? "Docker Compose is not available",
            "Install the Docker Compose plugin. TinyCloud resolves and deploys compose files with it.",
          ),
  );

  const daemon = docker.ok
    ? await runCommand("docker", ["info", "--format", "{{.ServerVersion}}"], {
        timeoutMs: 10_000,
      })
    : undefined;
  checks.push(
    !docker.ok
      ? check("Docker daemon", "info", "skipped because the Docker CLI is missing")
      : daemon?.ok === true
        ? check("Docker daemon", "ok", `server ${daemon.stdout}`)
        : check(
            "Docker daemon",
            "error",
            daemon?.detail ?? "Docker daemon is not reachable",
            "Start Docker and check that the current user can access it, or run the deployer on the Docker host.",
          ),
  );

  const analysis = await analyzeProject(root, { resolve: options.resolve });
  const resolved = diagnosticWithCode(analysis.diagnostics, "compose.resolved");
  const unavailable = diagnosticWithCode(analysis.diagnostics, "compose.resolve_unavailable");
  const resolveFailed = diagnosticWithCode(analysis.diagnostics, "compose.resolve_failed");

  if (!options.resolve) {
    checks.push(
      check(
        "Compose model",
        "info",
        "resolution skipped by --no-resolve; only the top-level compose file was parsed",
      ),
    );
  } else if (resolved !== undefined) {
    checks.push(check("Compose model", "ok", resolved.message));
  } else if (resolveFailed !== undefined) {
    checks.push(
      check(
        "Compose model",
        "error",
        resolveFailed.message,
        "Fix the compose file until docker compose config succeeds.",
      ),
    );
  } else if (unavailable !== undefined) {
    checks.push(
      check(
        "Compose model",
        "warn",
        unavailable.message,
        "Install Docker Compose to validate include, extends, profiles and override files.",
      ),
    );
  }

  if (!analysis.valid) {
    const first = analysis.errors[0];
    checks.push(
      check(
        "Project configuration",
        "error",
        `${analysis.errors.length} error(s). ${first?.message ?? ""}`.trim(),
        'Run "tinycloud validate" for the full report.',
      ),
    );
  } else if (analysis.warnings.length > 0) {
    checks.push(
      check(
        "Project configuration",
        "warn",
        `valid with ${analysis.warnings.length} warning(s)`,
        'Run "tinycloud validate --verbose" for details.',
      ),
    );
  } else {
    checks.push(check("Project configuration", "ok", "tinycloud.json and compose are valid"));
  }

  const databasePorts = analysis.errors.filter(
    (entry) => entry.code === "service.database_ports",
  );
  const appPorts = analysis.warnings.filter((entry) => entry.code === "service.host_ports");
  if (databasePorts.length > 0) {
    checks.push(
      check(
        "Host ports",
        "error",
        `${databasePorts.length} database service(s) publish ports`,
        "Databases must stay internal. Remove ports and connect by service name.",
      ),
    );
  } else if (appPorts.length > 0) {
    checks.push(
      check(
        "Host ports",
        "warn",
        `${appPorts.length} app service(s) publish host ports; TinyCloud ignores them`,
        "Public traffic only goes through expose and the Cloudflare tunnel.",
      ),
    );
  } else {
    checks.push(check("Host ports", "ok", "no service publishes a host port"));
  }

  const required = analysis.environment.requirements.filter((entry) => entry.required);
  const localOnly = required.filter((entry) => entry.providedBy.length > 0);
  if (required.length === 0) {
    checks.push(check("Environment", "ok", "no required environment variables"));
  } else {
    checks.push(
      check(
        "Environment",
        "info",
        `${required.length} required variable(s): ${listNames(required.map((entry) => entry.name))}`,
        localOnly.length > 0
          ? `${localOnly.length} are present in local files or the shell. Define every value in the TinyCloud UI.`
          : "Define values in the TinyCloud UI. Use tinycloud env --check <file> to compare a candidate file.",
      ),
    );
  }

  const counts = countStatuses(checks);
  const valid = counts.error === 0 && (!options.strict || counts.warn === 0);
  return {
    schemaVersion: 1,
    command: "doctor",
    root,
    checks,
    counts,
    valid,
  };
}

export function renderDoctor(report: DoctorReport): string {
  const lines = [`TinyCloud doctor`, `Project: ${report.root}`, ""];
  const labels: Record<DoctorStatus, string> = {
    ok: "ok  ",
    info: "info",
    warn: "warn",
    error: "FAIL",
  };
  for (const entry of report.checks) {
    lines.push(`[${labels[entry.status]}] ${entry.name}: ${entry.detail}`);
    if (entry.hint !== undefined) lines.push(`       ${entry.hint}`);
  }
  lines.push(
    "",
    `Summary: ${report.counts.ok} ok, ${report.counts.info} info, ${report.counts.warn} warning(s), ${report.counts.error} error(s).`,
  );
  if (report.valid) {
    lines.push(
      report.counts.warn > 0
        ? "This host is ready, but review the warnings above before deploying."
        : "This host is ready to build and deploy TinyCloud projects.",
    );
  } else if (report.counts.error > 0) {
    lines.push("Fix the errors above before deploying.");
  } else {
    lines.push("Warnings do not block validation, but review them before deploying.");
  }
  return lines.join("\n") + "\n";
}
