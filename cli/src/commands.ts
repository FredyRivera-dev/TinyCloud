import type { ProjectAnalysis, Diagnostic } from "./analyze.js";
import type { ResourcesConfig } from "./schema.js";
import type { ChangePlan } from "./changes.js";
import type {
  EnvCheckReport,
  EnvironmentAnalysis,
  EnvironmentRequirement,
} from "./env.js";

export const ENV_FORMATS = ["text", "json", "example"] as const;
export type EnvFormat = (typeof ENV_FORMATS)[number];

export interface ValidateOptions {
  strict: boolean;
  verbose: boolean;
  changePlan?: ChangePlan;
}

export interface ValidateOutput {
  text: string;
  payload: Record<string, unknown>;
  valid: boolean;
}

function formatResources(resources: ResourcesConfig | undefined): string {
  if (resources === undefined) return "none";
  const parts: string[] = [];
  if (resources.cpu !== undefined) parts.push(`cpu ${resources.cpu}`);
  if (resources.memory !== undefined) parts.push(`memory ${resources.memory}`);
  if (resources.storage !== undefined) parts.push(`storage ${resources.storage}`);
  return parts.join(", ") || "none";
}

function formatRequirement(requirement: EnvironmentRequirement): string {
  const details = [requirement.required ? "required" : "optional"];
  if (requirement.defaultValue !== undefined) {
    details.push(
      requirement.defaultValue === "" ? "default empty" : `default ${requirement.defaultValue}`,
    );
  }
  if (requirement.providedBy.length > 0) {
    details.push(`provided by ${requirement.providedBy.join(", ")}`);
  }
  return `${requirement.name} (${details.join(", ")})`;
}

function environmentLines(environment: EnvironmentAnalysis): string[] {
  const lines: string[] = [];
  const required = environment.requirements.filter(
    (entry) => entry.required && entry.providedBy.length === 0,
  );
  const provided = environment.requirements.filter((entry) => entry.providedBy.length > 0);
  const optional = environment.requirements.filter(
    (entry) => !entry.required && entry.providedBy.length === 0,
  );
  if (required.length > 0) {
    lines.push("  Required (define in the TinyCloud UI):");
    for (const requirement of required) lines.push(`    ${formatRequirement(requirement)}`);
  }
  if (provided.length > 0) {
    lines.push("  Provided locally (set them in the TinyCloud UI to override):");
    for (const requirement of provided) lines.push(`    ${formatRequirement(requirement)}`);
  }
  if (optional.length > 0) {
    lines.push("  Optional:");
    for (const requirement of optional) lines.push(`    ${formatRequirement(requirement)}`);
  }
  if (environment.files.length > 0) {
    lines.push("  env_file:");
    for (const file of environment.files) {
      const owner = file.service !== undefined ? `service ${file.service}` : "compose";
      const state = file.exists ? "found" : file.required ? "missing" : "optional, missing";
      lines.push(`    ${file.path} (${owner}, ${state})`);
    }
  }
  return lines;
}

function diagnosticLines(entries: readonly Diagnostic[], label: string): string[] {
  if (entries.length === 0) return [];
  const lines = [label];
  for (const entry of entries) {
    const location = entry.path !== undefined ? `${entry.path}: ` : "";
    lines.push(`  ${location}${entry.message}`);
  }
  return lines;
}

function managedCount(analysis: ProjectAnalysis): number {
  return analysis.plan.filter((service) => service.managed).length;
}

function unmanagedCount(analysis: ProjectAnalysis): number {
  return analysis.plan.filter((service) => !service.managed).length;
}

function headerLines(analysis: ProjectAnalysis): string[] {
  return [
    `Project: ${analysis.root}`,
    `Config:  ${analysis.configPath}`,
    `Compose: ${analysis.composePath ?? "(not found)"}`,
    `Services: ${managedCount(analysis)} managed, ${unmanagedCount(analysis)} unmanaged`,
  ];
}

function payloadFor(
  analysis: ProjectAnalysis,
  strict: boolean,
  changePlan?: ChangePlan,
): Record<string, unknown> {
  const valid =
    analysis.valid &&
    (!strict || analysis.warnings.length === 0) &&
    (changePlan === undefined ||
      (!changePlan.blocked && (!strict || !changePlan.requiresConfirmation)));
  const payload: Record<string, unknown> = {
    schemaVersion: 1,
    command: "validate",
    ...analysis,
    strict,
    valid,
  };
  if (changePlan !== undefined) {
    payload.baseline = {
      path: changePlan.baseline.path,
      kind: changePlan.baseline.kind,
      planComplete: changePlan.baseline.planComplete,
      composeSpecified: changePlan.baseline.composeSpecified,
    };
    payload.changes = changePlan.changes;
    payload.changeCounts = changePlan.counts;
    payload.notes = changePlan.notes;
  }
  return payload;
}

export function changeSummaryLines(plan: ChangePlan): string[] {
  const lines = [
    "CHANGES AGAINST BASELINE",
    `  Baseline: ${plan.baseline.path} (${plan.baseline.kind})`,
  ];
  if (plan.changes.length === 0) {
    lines.push("  No changes.");
  } else {
    const groups: { severity: "blocked" | "confirm" | "safe"; label: string }[] = [
      { severity: "blocked", label: "Blocked" },
      { severity: "confirm", label: "Confirmation required" },
      { severity: "safe", label: "Safe" },
    ];
    for (const group of groups) {
      const entries = plan.changes.filter((entry) => entry.severity === group.severity);
      if (entries.length === 0) continue;
      lines.push(`  ${group.label} (${entries.length})`);
      for (const entry of entries) {
        lines.push(`    ${entry.path}: ${entry.message}`);
      }
    }
    lines.push(
      `  Summary: ${plan.counts.blocked} blocked, ${plan.counts.confirm} confirmation required, ${plan.counts.safe} safe.`,
    );
  }
  for (const note of plan.notes) {
    lines.push(`  Note: ${note}`);
  }
  return lines;
}

export function changePlanPayload(
  plan: ChangePlan,
  project?: string,
): Record<string, unknown> {
  return {
    schemaVersion: 1,
    command: "diff",
    ...(project !== undefined ? { project } : {}),
    baseline: {
      path: plan.baseline.path,
      kind: plan.baseline.kind,
      planComplete: plan.baseline.planComplete,
      composeSpecified: plan.baseline.composeSpecified,
    },
    changes: plan.changes,
    changeCounts: plan.counts,
    notes: plan.notes,
    blocked: plan.blocked,
    requiresConfirmation: plan.requiresConfirmation,
  };
}

export function renderChangePlan(plan: ChangePlan, project?: string): string {
  const lines = project !== undefined ? [`Project:  ${project}`, ""] : [];
  lines.push(...changeSummaryLines(plan));
  return lines.join("\n") + "\n";
}

export function validateProject(analysis: ProjectAnalysis, options: ValidateOptions): ValidateOutput {
  const lines = headerLines(analysis);
  const errors = [...analysis.errors];
  const warnings = [...analysis.warnings];

  if (errors.length > 0) {
    lines.push("", ...diagnosticLines(errors, "ERRORS"));
  }
  if (warnings.length > 0) {
    lines.push("", ...diagnosticLines(warnings, "WARNINGS"));
  }
  if (options.verbose && analysis.info.length > 0) {
    lines.push("", ...diagnosticLines(analysis.info, "INFO"));
  }

  const envLines = environmentLines(analysis.environment);
  if (envLines.length > 0) {
    lines.push("", "ENVIRONMENT", ...envLines);
  }

  const changePlan = options.changePlan;
  if (changePlan !== undefined) {
    lines.push("", ...changeSummaryLines(changePlan));
  }

  const strictWarnings = options.strict && warnings.length > 0;
  const strictChanges =
    options.strict === true && changePlan !== undefined && changePlan.requiresConfirmation;
  const blockedChanges = changePlan !== undefined && changePlan.blocked;
  const valid = analysis.valid && !strictWarnings && !strictChanges && !blockedChanges;

  if (valid && errors.length === 0 && warnings.length === 0 && changePlan === undefined) {
    lines.push("", "No issues found.");
  } else if (valid && changePlan !== undefined && changePlan.changes.length > 0) {
    lines.push("", "Configuration is valid; review the changes above.");
  } else if (valid && changePlan !== undefined && warnings.length === 0) {
    lines.push("", "Configuration is valid and matches the baseline.");
  } else if (valid) {
    lines.push("", "Configuration is valid with warnings.");
  } else if (blockedChanges) {
    lines.push("", "Configuration is invalid: the baseline comparison has blocked changes.");
  } else if ((strictWarnings || strictChanges) && errors.length === 0) {
    lines.push(
      "",
      strictWarnings && strictChanges
        ? "Strict mode treats warnings and confirmation changes as errors."
        : strictChanges
          ? "Strict mode treats confirmation changes as errors."
          : "Strict mode treats warnings as errors.",
    );
  } else {
    lines.push("", "Configuration is invalid.");
  }

  return {
    text: lines.join("\n") + "\n",
    payload: payloadFor(analysis, options.strict, changePlan),
    valid,
  };
}

export function inspectProject(analysis: ProjectAnalysis): string {
  const lines = headerLines(analysis);
  lines.push("", "SERVICES");

  for (const service of analysis.plan) {
    const kind =
      service.type === "database"
        ? `database${service.engine !== undefined ? ` (${service.engine})` : ""}`
        : service.type;
    lines.push(`  ${service.name} (${kind})`);

    if (service.image !== undefined) {
      lines.push(`    image: ${service.image}`);
    }
    if (service.build !== undefined) {
      const source = service.build.dockerfileInline
        ? "inline Dockerfile"
        : service.build.dockerfile;
      lines.push(
        `    build: ${service.build.context} (${source}${service.build.target !== undefined ? `, target ${service.build.target}` : ""})`,
      );
    }
    if (service.image === undefined && service.build === undefined) {
      lines.push(
        service.extendsFrom !== undefined
          ? `    image: inherited from ${service.extendsFrom} (not expanded)`
          : "    image: none",
      );
    }
    if (service.ports.length > 0) {
      lines.push(`    container ports: ${service.ports.join(", ")}`);
    }
    for (const expose of service.expose) {
      lines.push(`    expose: ${expose.domain} -> ${expose.port}`);
    }
    if (service.publishesHostPorts) {
      const note =
        service.type === "database"
          ? "must be removed for databases"
          : "ignored by TinyCloud";
      if (service.publishedPorts.length > 0) {
        lines.push(`    host ports: ${service.publishedPorts.join(", ")} (${note})`);
      }
      if (service.randomHostPorts.length > 0) {
        lines.push(
          `    random host ports for container port(s): ${service.randomHostPorts.join(", ")} (${note})`,
        );
      }
    }
    if (service.restart !== undefined) {
      lines.push(
        `    restart: ${service.restart}${service.oneShot ? " (one-shot)" : ""}`,
      );
    } else if (service.oneShot) {
      lines.push("    one-shot: yes");
    }
    if (service.extendsFrom !== undefined) {
      lines.push(`    extends: ${service.extendsFrom} (not expanded)`);
    }
    if (service.resources !== undefined) {
      lines.push(`    resources: ${formatResources(service.resources)}`);
    }
    for (const volume of service.volumes) {
      const state = !volume.declared
        ? "not declared"
        : !volume.mounted
          ? "not mounted"
          : volume.backup
            ? "backup"
            : "no backup";
      lines.push(`    volume: ${volume.name} ${volume.size} (${state})`);
    }
    const configuredVolumes = new Set(service.volumes.map((volume) => volume.name));
    for (const volume of service.namedVolumes) {
      if (configuredVolumes.has(volume)) continue;
      lines.push(`    volume: ${volume} (no policy)`);
    }
    for (const mount of service.bindMounts) {
      lines.push(`    bind mount: ${mount}`);
    }
    for (const mount of service.anonymousVolumes) {
      lines.push(`    anonymous volume: ${mount}`);
    }
    for (const file of service.envFiles) {
      lines.push(`    env_file: ${file}`);
    }
    if (service.profiles.length > 0) {
      lines.push(`    profiles: ${service.profiles.join(", ")}`);
    }
  }

  const envLines = environmentLines(analysis.environment);
  if (envLines.length > 0) {
    lines.push("", "ENVIRONMENT", ...envLines);
  }

  if (analysis.errors.length > 0) {
    lines.push("", ...diagnosticLines(analysis.errors, "ERRORS"));
  }
  if (analysis.warnings.length > 0) {
    lines.push("", ...diagnosticLines(analysis.warnings, "WARNINGS"));
  }

  return lines.join("\n") + "\n";
}

export function inspectionPayload(analysis: ProjectAnalysis): Record<string, unknown> {
  return { ...payloadFor(analysis, false), command: "inspect" };
}

export function environmentProject(analysis: ProjectAnalysis, format: EnvFormat): string {
  if (format === "json") {
    return (
      JSON.stringify(
        {
          schemaVersion: 1,
          command: "env",
          root: analysis.root,
          compose: analysis.composePath,
          requirements: analysis.environment.requirements,
          files: analysis.environment.files,
        },
        null,
        2,
      ) + "\n"
    );
  }

  if (format === "example") {
    const lines: string[] = ["# TinyCloud environment variables"];
    for (const requirement of analysis.environment.requirements) {
      if (requirement.providedBy.length > 0) {
        lines.push(`# Provided by ${requirement.providedBy.join(", ")}: ${requirement.name}`);
        continue;
      }
      if (!requirement.required) {
        lines.push(`# Optional: ${requirement.name}`);
        continue;
      }
      lines.push(`${requirement.name}=`);
    }
    return lines.join("\n") + "\n";
  }

  const lines = [
    `Project: ${analysis.root}`,
    `Compose: ${analysis.composePath ?? "(not found)"}`,
  ];
  const envLines = environmentLines(analysis.environment);
  if (envLines.length === 0) {
    lines.push("", "No environment variables are referenced by the compose file.");
  } else {
    lines.push("", "ENVIRONMENT", ...envLines);
  }
  return lines.join("\n") + "\n";
}

export function environmentHint(analysis: ProjectAnalysis): string | undefined {
  const required = analysis.environment.requirements
    .filter((entry) => entry.required && entry.providedBy.length === 0)
    .map((entry) => entry.name);
  if (required.length === 0) return undefined;
  return `Environment variables to define in the TinyCloud UI: ${required.join(", ")}. Run "tinycloud env" for details.`;
}

export function renderEnvCheck(report: EnvCheckReport): string {
  const lines = [
    "TinyCloud environment check",
    `Project: ${report.root}`,
    `File:    ${report.file}${report.fileExists ? "" : " (not found)"}`,
    "",
  ];

  if (report.checks.length === 0) {
    lines.push("No required environment variables.");
  } else {
    const labels: Record<EnvCheckReport["checks"][number]["status"], string> = {
      ok: "ok     ",
      empty: "EMPTY  ",
      missing: "MISSING",
    };
    for (const entry of report.checks) {
      const local =
        entry.providedBy.length > 0 ? ` (provided locally by ${entry.providedBy.join(", ")})` : "";
      lines.push(`  ${labels[entry.status]} ${entry.name}${local}`);
    }
    lines.push(
      "",
      `Summary: ${report.counts.ok} ok, ${report.counts.empty} empty, ${report.counts.missing} missing.`,
    );
  }

  if (report.counts.missing > 0) {
    lines.push("Required variables are missing. Add them without printing their values in logs.");
  } else if (report.counts.empty > 0) {
    lines.push(
      report.valid
        ? "Some required variables are empty. Use --strict to treat them as errors."
        : "Some required variables are empty. Fill them or remove the empty entries.",
    );
  } else {
    lines.push("Every required variable is present in the file.");
  }
  return lines.join("\n") + "\n";
}
