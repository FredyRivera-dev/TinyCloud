import path from "node:path";
import { readFile, stat } from "node:fs/promises";
import {
  TinyCloudConfigSchema,
  type ResourcesConfig,
  type ServiceConfig,
  type TinyCloudConfig,
} from "./schema.js";
import {
  analyzeProject,
  type PlanService,
  type ProjectAnalysis,
} from "./analyze.js";
import { parseByteSize } from "./size.js";
import { formatIssues } from "./utils.js";

export type ChangeSeverity = "safe" | "confirm" | "blocked";

export interface Change {
  severity: ChangeSeverity;
  code: string;
  path: string;
  message: string;
  from?: string;
  to?: string;
}

export interface ChangeCounts {
  safe: number;
  confirm: number;
  blocked: number;
}

export interface SnapshotExpose {
  domain: string;
  port: number;
}

export interface SnapshotVolume {
  name: string;
  size: string | undefined;
  backup: boolean;
}

export interface SnapshotBuild {
  context: string;
  dockerfile: string | undefined;
  target: string | undefined;
}

export interface SnapshotPlanService {
  name: string;
  managed: boolean;
  type: string;
  engine: string | undefined;
  image: string | undefined;
  build: SnapshotBuild | undefined;
  expose: SnapshotExpose[];
  resources: ResourcesConfig | undefined;
  volumes: SnapshotVolume[];
}

export interface BaselineSnapshot {
  path: string;
  kind: "directory" | "config" | "inspect";
  config: TinyCloudConfig | undefined;
  plan: SnapshotPlanService[] | undefined;
  planComplete: boolean;
  composeSpecified: boolean;
  notes: string[];
}

export interface ChangePlan {
  baseline: BaselineSnapshot;
  changes: Change[];
  counts: ChangeCounts;
  notes: string[];
  requiresConfirmation: boolean;
  blocked: boolean;
}

interface BaselineOptions {
  resolve?: boolean;
}

const SEVERITY_ORDER: Record<ChangeSeverity, number> = {
  blocked: 0,
  confirm: 1,
  safe: 2,
};

function asRecord(value: unknown): Record<string, unknown> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return undefined;
  return value as Record<string, unknown>;
}

function optionalString(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined;
}

function optionalBoolean(value: unknown): boolean | undefined {
  return typeof value === "boolean" ? value : undefined;
}

function specifiesCompose(value: unknown): boolean {
  const record = asRecord(value);
  return record !== undefined && Object.prototype.hasOwnProperty.call(record, "compose");
}

function makeChange(
  severity: ChangeSeverity,
  code: string,
  location: string,
  message: string,
  from?: string,
  to?: string,
): Change {
  const change: Change = { severity, code, path: location, message };
  if (from !== undefined) change.from = from;
  if (to !== undefined) change.to = to;
  return change;
}

function describeService(service: ServiceConfig): string {
  return service.type === "database" ? `database (${service.engine})` : "app";
}

function parseConfig(value: unknown, label: string): TinyCloudConfig {
  const parsed = TinyCloudConfigSchema.safeParse(value);
  if (!parsed.success) {
    throw new Error(`${label} is not a valid tinycloud.json: ${formatIssues(parsed.error.issues)}`);
  }
  return parsed.data;
}

function normalizePlanEntry(entry: unknown): SnapshotPlanService {
  const record = asRecord(entry);
  if (record === undefined) {
    throw new Error("baseline plan contains a non-object service entry");
  }
  const name = optionalString(record.name);
  if (name === undefined) {
    throw new Error("baseline plan contains a service without a name");
  }

  const expose: SnapshotExpose[] = [];
  if (Array.isArray(record.expose)) {
    for (const value of record.expose) {
      const item = asRecord(value);
      if (item === undefined) continue;
      const domain = optionalString(item.domain);
      const port = typeof item.port === "number" ? item.port : undefined;
      if (domain !== undefined && port !== undefined) expose.push({ domain, port });
    }
  }

  const volumes: SnapshotVolume[] = [];
  if (Array.isArray(record.volumes)) {
    for (const value of record.volumes) {
      const item = asRecord(value);
      if (item === undefined) continue;
      const volumeName = optionalString(item.name);
      if (volumeName === undefined) continue;
      volumes.push({
        name: volumeName,
        size: optionalString(item.size),
        backup: optionalBoolean(item.backup) ?? false,
      });
    }
  }

  const resourcesRecord = asRecord(record.resources);
  const resources: ResourcesConfig | undefined =
    resourcesRecord !== undefined
      ? {
          ...(typeof resourcesRecord.cpu === "number" ? { cpu: resourcesRecord.cpu } : {}),
          ...(optionalString(resourcesRecord.memory) !== undefined
            ? { memory: optionalString(resourcesRecord.memory) as string }
            : {}),
          ...(optionalString(resourcesRecord.storage) !== undefined
            ? { storage: optionalString(resourcesRecord.storage) as string }
            : {}),
        }
      : undefined;

  const buildRecord = asRecord(record.build);
  const build: SnapshotBuild | undefined =
    buildRecord !== undefined
      ? {
          context: optionalString(buildRecord.context) ?? "",
          dockerfile: optionalString(buildRecord.dockerfile),
          target: optionalString(buildRecord.target),
        }
      : undefined;

  return {
    name,
    managed: optionalBoolean(record.managed) ?? true,
    type: optionalString(record.type) ?? "unmanaged",
    engine: optionalString(record.engine),
    image: optionalString(record.image),
    build,
    expose,
    resources,
    volumes,
  };
}

function normalizePlan(value: unknown, label: string): SnapshotPlanService[] {
  if (!Array.isArray(value)) {
    throw new Error(`${label} has a plan field that is not an array`);
  }
  return value.map(normalizePlanEntry);
}

function planFromAnalysis(analysis: ProjectAnalysis): SnapshotPlanService[] {
  return analysis.plan.map((service: PlanService) => ({
    name: service.name,
    managed: service.managed,
    type: service.type,
    engine: service.engine,
    image: service.image,
    build:
      service.build !== undefined
        ? {
            context: service.build.context,
            dockerfile: service.build.dockerfile,
            target: service.build.target,
          }
        : undefined,
    expose: service.expose,
    resources: service.resources,
    volumes: service.volumes.map((volume) => ({
      name: volume.name,
      size: volume.size,
      backup: volume.backup,
    })),
  }));
}

function composePlanComplete(analysis: ProjectAnalysis): boolean {
  return (
    analysis.composePath !== undefined &&
    !analysis.warnings.some((entry) => entry.code === "compose.include") &&
    !analysis.errors.some(
      (entry) => entry.code === "compose.resolve_failed" || entry.code === "compose.parse",
    )
  );
}

async function loadJsonFile(filePath: string): Promise<unknown> {
  let content: string;
  try {
    content = await readFile(filePath, "utf8");
  } catch (error) {
    throw new Error(
      `could not read baseline ${filePath}: ${error instanceof Error ? error.message : String(error)}`,
    );
  }
  try {
    return JSON.parse(content);
  } catch (error) {
    throw new Error(
      `baseline ${filePath} is not valid JSON: ${error instanceof Error ? error.message : String(error)}`,
    );
  }
}

export async function loadBaseline(
  rawPath: string,
  options: BaselineOptions = {},
): Promise<BaselineSnapshot> {
  const absolute = path.resolve(rawPath);
  const info = await stat(absolute).catch(() => undefined);
  if (info === undefined) {
    throw new Error(`baseline ${absolute} does not exist`);
  }

  if (info.isDirectory()) {
    const analysis = await analyzeProject(absolute, { resolve: options.resolve === true });
    if (!analysis.valid) {
      const first = analysis.errors[0];
      throw new Error(
        `baseline project ${absolute} is invalid: ${first?.message ?? "see tinycloud validate"}`,
      );
    }
    const planComplete = composePlanComplete(analysis);
    return {
      path: absolute,
      kind: "directory",
      config: analysis.config,
      plan: planFromAnalysis(analysis),
      planComplete,
      composeSpecified: true,
      notes: planComplete
        ? []
        : [
            "The baseline compose model is incomplete because include, extends or compose resolution could not be applied. Compose-level changes are not compared.",
          ],
    };
  }

  if (!info.isFile()) {
    throw new Error(`baseline ${absolute} is not a file or a directory`);
  }

  const raw = await loadJsonFile(absolute);

  if (Array.isArray(raw)) {
    return {
      path: absolute,
      kind: "inspect",
      config: undefined,
      plan: normalizePlan(raw, absolute),
      planComplete: true,
      composeSpecified: true,
      notes: ["The baseline has no tinycloud.json; only compose services can be compared."],
    };
  }

  const record = asRecord(raw);
  if (record === undefined) {
    throw new Error(`baseline ${absolute} must contain a JSON object`);
  }

  if (Array.isArray(record.plan)) {
    const config =
      record.config !== undefined ? parseConfig(record.config, `baseline ${absolute}`) : undefined;
    return {
      path: absolute,
      kind: "inspect",
      config,
      plan: normalizePlan(record.plan, absolute),
      planComplete: true,
      composeSpecified: config !== undefined && specifiesCompose(record.config),
      notes: config === undefined ? ["The baseline has no tinycloud.json in the snapshot."] : [],
    };
  }

  if (record.config !== undefined && !("services" in record)) {
    const config = parseConfig(record.config, `baseline ${absolute}`);
    return {
      path: absolute,
      kind: "inspect",
      config,
      plan: undefined,
      planComplete: true,
      composeSpecified: specifiesCompose(record.config),
      notes: ["The baseline has no compose plan; compose-level changes cannot be compared."],
    };
  }

  const config = parseConfig(record, `baseline ${absolute}`);
  return {
    path: absolute,
    kind: "config",
    config,
    plan: undefined,
    planComplete: true,
    composeSpecified: specifiesCompose(record),
    notes: ["The baseline is a tinycloud.json file; compose-level changes cannot be compared."],
  };
}

function countChanges(changes: readonly Change[]): ChangeCounts {
  const counts: ChangeCounts = { safe: 0, confirm: 0, blocked: 0 };
  for (const change of changes) counts[change.severity] += 1;
  return counts;
}

function compareSize(
  changes: Change[],
  location: string,
  field: "memory" | "storage",
  label: string,
  before: string,
  after: string,
): void {
  if (before === after) return;
  const beforeBytes = parseByteSize(before);
  const afterBytes = parseByteSize(after);
  if (beforeBytes !== undefined && afterBytes !== undefined && beforeBytes === afterBytes) return;

  if (beforeBytes !== undefined && afterBytes !== undefined && afterBytes > beforeBytes) {
    changes.push(
      makeChange(
        "safe",
        `resources.${field}.increased`,
        location,
        `raises the ${label} limit from ${before} to ${after}.`,
        before,
        after,
      ),
    );
    return;
  }

  changes.push(
    makeChange(
      "confirm",
      `resources.${field}.decreased`,
      location,
      `lowers the ${label} limit from ${before} to ${after}; check current usage before deploying.`,
      before,
      after,
    ),
  );
}

function compareResources(
  changes: Change[],
  service: string,
  before: ResourcesConfig | undefined,
  after: ResourcesConfig | undefined,
): void {
  const base = `services.${service}.resources`;

  const compareNumber = (field: "cpu", label: string): void => {
    const oldValue = before?.[field];
    const newValue = after?.[field];
    if (oldValue === undefined && newValue === undefined) return;
    if (oldValue === undefined && newValue !== undefined) {
      changes.push(
        makeChange(
          "safe",
          `resources.${field}.added`,
          `${base}.${field}`,
          `sets a ${label} limit of ${newValue}.`,
          undefined,
          String(newValue),
        ),
      );
      return;
    }
    if (oldValue !== undefined && newValue === undefined) {
      changes.push(
        makeChange(
          "confirm",
          `resources.${field}.removed`,
          `${base}.${field}`,
          `removes the ${label} limit; the service can use more of the host.`,
          String(oldValue),
          undefined,
        ),
      );
      return;
    }
    if (oldValue === undefined || newValue === undefined || oldValue === newValue) return;
    changes.push(
      makeChange(
        newValue > oldValue ? "safe" : "confirm",
        `resources.${field}.changed`,
        `${base}.${field}`,
        `${newValue > oldValue ? "raises" : "lowers"} the ${label} limit from ${oldValue} to ${newValue}.`,
        String(oldValue),
        String(newValue),
      ),
    );
  };

  compareNumber("cpu", "CPU");

  for (const [field, label] of [
    ["memory", "memory"],
    ["storage", "storage"],
  ] as const) {
    const oldValue = before?.[field];
    const newValue = after?.[field];
    if (oldValue === undefined && newValue === undefined) continue;
    if (oldValue === undefined && newValue !== undefined) {
      changes.push(
        makeChange(
          "safe",
          `resources.${field}.added`,
          `${base}.${field}`,
          `sets a ${label} limit of ${newValue}.`,
          undefined,
          newValue,
        ),
      );
      continue;
    }
    if (oldValue !== undefined && newValue === undefined) {
      changes.push(
        makeChange(
          "confirm",
          `resources.${field}.removed`,
          `${base}.${field}`,
          `removes the ${label} limit; the service can use more of the host.`,
          oldValue,
          undefined,
        ),
      );
      continue;
    }
    if (oldValue !== undefined && newValue !== undefined) {
      compareSize(changes, `${base}.${field}`, field, label, oldValue, newValue);
    }
  }
}

function volumeOwners(config: TinyCloudConfig): Map<string, string> {
  const owners = new Map<string, string>();
  for (const [serviceName, service] of Object.entries(config.services)) {
    for (const volumeName of Object.keys(service.volumes ?? {})) {
      owners.set(volumeName, serviceName);
    }
  }
  return owners;
}

function domainOwners(config: TinyCloudConfig): Map<string, string> {
  const owners = new Map<string, string>();
  for (const [serviceName, service] of Object.entries(config.services)) {
    if (service.type !== "app") continue;
    for (const entry of service.expose) owners.set(entry.domain, serviceName);
  }
  return owners;
}

function compareExpose(
  changes: Change[],
  service: string,
  before: ServiceConfig,
  after: ServiceConfig,
  baselineDomains: Map<string, string>,
): void {
  if (before.type !== "app" || after.type !== "app") return;

  const oldDomains = new Map(before.expose.map((entry) => [entry.domain, entry.port]));
  const newDomains = new Map(after.expose.map((entry) => [entry.domain, entry.port]));

  for (const [domain, oldPort] of oldDomains) {
    const newPort = newDomains.get(domain);
    if (newPort === undefined) {
      changes.push(
        makeChange(
          "confirm",
          "expose.removed",
          `services.${service}.expose`,
          `removes ${domain}; clients using it stop working after the deploy.`,
          domain,
          undefined,
        ),
      );
      continue;
    }
    if (newPort !== oldPort) {
      changes.push(
        makeChange(
          "confirm",
          "expose.port_changed",
          `services.${service}.expose`,
          `${domain} changes from container port ${oldPort} to ${newPort}; the new port is checked before the route changes.`,
          String(oldPort),
          String(newPort),
        ),
      );
    }
  }

  for (const [domain, newPort] of newDomains) {
    if (oldDomains.has(domain)) continue;
    const previousOwner = baselineDomains.get(domain);
    if (previousOwner !== undefined && previousOwner !== service) {
      changes.push(
        makeChange(
          "confirm",
          "expose.moved",
          `services.${service}.expose`,
          `moves ${domain} from ${previousOwner} to this service; traffic switches after the deploy.`,
          previousOwner,
          service,
        ),
      );
      continue;
    }
    changes.push(
      makeChange(
        "safe",
        "expose.added",
        `services.${service}.expose`,
        `adds ${domain} on container port ${newPort}.`,
        undefined,
        domain,
      ),
    );
  }
}

function compareVolumes(
  changes: Change[],
  service: string,
  before: ServiceConfig,
  after: ServiceConfig,
  currentOwner: Map<string, string>,
): void {
  const oldVolumes = before.volumes ?? {};
  const newVolumes = after.volumes ?? {};
  const names = new Set([...Object.keys(oldVolumes), ...Object.keys(newVolumes)]);

  for (const name of names) {
    const oldPolicy = oldVolumes[name];
    const newPolicy = newVolumes[name];
    const location = `services.${service}.volumes.${name}`;

    if (oldPolicy === undefined && newPolicy !== undefined) {
      changes.push(
        makeChange(
          "safe",
          "volume.added",
          location,
          `adds a ${newPolicy.size} volume policy${newPolicy.backup === true ? " with backups" : ""}.`,
          undefined,
          newPolicy.size,
        ),
      );
      continue;
    }

    if (oldPolicy !== undefined && newPolicy === undefined) {
      const owner = currentOwner.get(name);
      if (owner !== undefined && owner !== service) {
        changes.push(
          makeChange(
            "safe",
            "volume.moved",
            location,
            `moves the volume policy to service ${owner}; the data is preserved.`,
            service,
            owner,
          ),
        );
        continue;
      }
      changes.push(
        makeChange(
          "blocked",
          "volume.removed",
          location,
          `removes the policy for volume ${name}. TinyCloud cannot guarantee the data is preserved; back it up and confirm separately.`,
          oldPolicy.size,
          undefined,
        ),
      );
      continue;
    }

    if (oldPolicy === undefined || newPolicy === undefined) continue;

    const oldBackup = oldPolicy.backup === true;
    const newBackup = newPolicy.backup === true;
    if (!oldBackup && newBackup) {
      changes.push(
        makeChange(
          "safe",
          "volume.backup_enabled",
          location,
          "enables backups for the volume.",
          "off",
          "on",
        ),
      );
    } else if (oldBackup && !newBackup) {
      changes.push(
        makeChange(
          "confirm",
          "volume.backup_disabled",
          location,
          "disables backups for the volume.",
          "on",
          "off",
        ),
      );
    }

    if (oldPolicy.size !== newPolicy.size) {
      const oldBytes = parseByteSize(oldPolicy.size);
      const newBytes = parseByteSize(newPolicy.size);
      if (oldBytes !== undefined && newBytes !== undefined && oldBytes === newBytes) continue;
      if (oldBytes !== undefined && newBytes !== undefined && newBytes > oldBytes) {
        changes.push(
          makeChange(
            "safe",
            "volume.size_increased",
            location,
            `grows the volume from ${oldPolicy.size} to ${newPolicy.size}.`,
            oldPolicy.size,
            newPolicy.size,
          ),
        );
      } else {
        changes.push(
          makeChange(
            "confirm",
            "volume.size_decreased",
            location,
            `shrinks the volume from ${oldPolicy.size} to ${newPolicy.size}; check the data first.`,
            oldPolicy.size,
            newPolicy.size,
          ),
        );
      }
    }
  }
}

function sameBuild(left: SnapshotBuild | undefined, right: SnapshotBuild | undefined): boolean {
  if (left === undefined || right === undefined) return left === right;
  return (
    left.context === right.context &&
    (left.dockerfile ?? "Dockerfile") === (right.dockerfile ?? "Dockerfile") &&
    (left.target ?? "") === (right.target ?? "")
  );
}

function describeBuild(build: SnapshotBuild | undefined): string {
  if (build === undefined) return "a pulled image";
  const target = build.target !== undefined ? `, target ${build.target}` : "";
  return `a build from ${build.context}${target}`;
}

function comparePlans(
  changes: Change[],
  currentPlan: readonly SnapshotPlanService[],
  baselinePlan: readonly SnapshotPlanService[],
  presenceHandled: ReadonlySet<string>,
): void {
  const currentByName = new Map(currentPlan.map((service) => [service.name, service]));
  const baselineByName = new Map(baselinePlan.map((service) => [service.name, service]));
  const names = new Set([...currentByName.keys(), ...baselineByName.keys()]);

  for (const name of names) {
    const before = baselineByName.get(name);
    const after = currentByName.get(name);
    const location = `compose.services.${name}`;

    if (before === undefined && after !== undefined && !presenceHandled.has(name)) {
      changes.push(
        makeChange(
          "safe",
          "compose.service_added",
          location,
          "is added to the compose model. It is not described in tinycloud.json, so it runs as unmanaged.",
        ),
      );
      continue;
    }

    if (before !== undefined && after === undefined && !presenceHandled.has(name)) {
      changes.push(
        makeChange(
          "confirm",
          "compose.service_removed",
          location,
          "is removed from the compose model; its containers are stopped. Named volumes are preserved.",
        ),
      );
      continue;
    }

    if (before === undefined || after === undefined) continue;

    if (!sameBuild(before.build, after.build)) {
      changes.push(
        makeChange(
          "safe",
          "build.changed",
          location,
          `build changes from ${describeBuild(before.build)} to ${describeBuild(after.build)}.`,
          describeBuild(before.build),
          describeBuild(after.build),
        ),
      );
    }

    if (before.image !== after.image) {
      const database = before.type === "database" || after.type === "database";
      changes.push(
        makeChange(
          database ? "confirm" : "safe",
          "image.changed",
          location,
          database
            ? `database image changes from ${before.image ?? "(built)"} to ${after.image ?? "(built)"}; verify the upgrade path and back up first.`
            : `image changes from ${before.image ?? "(built)"} to ${after.image ?? "(built)"}.`,
          before.image,
          after.image,
        ),
      );
    }
  }
}

export function compareProject(
  current: ProjectAnalysis,
  baseline: BaselineSnapshot,
): ChangePlan {
  if (current.config === undefined) {
    throw new Error('cannot compare changes: the current tinycloud.json is invalid. Run "tinycloud validate" first.');
  }

  const changes: Change[] = [];
  const notes = [...baseline.notes];
  const currentConfig = current.config;
  const baselineConfig = baseline.config;
  const presenceHandled = new Set<string>();
  const currentPlanComplete = composePlanComplete(current);

  if (baselineConfig !== undefined) {
    if (baseline.composeSpecified && baselineConfig.compose !== currentConfig.compose) {
      changes.push(
        makeChange(
          "safe",
          "compose.changed",
          "compose",
          `changes from ${baselineConfig.compose} to ${currentConfig.compose}. The new file is revalidated.`,
          baselineConfig.compose,
          currentConfig.compose,
        ),
      );
    }
    if (baselineConfig.version !== currentConfig.version) {
      changes.push(
        makeChange(
          "safe",
          "config.version_changed",
          "version",
          `changes from version ${baselineConfig.version} to ${currentConfig.version}.`,
          String(baselineConfig.version),
          String(currentConfig.version),
        ),
      );
    }

    const currentVolumes = volumeOwners(currentConfig);
    const baselineDomains = domainOwners(baselineConfig);
    const serviceNames = new Set([
      ...Object.keys(baselineConfig.services),
      ...Object.keys(currentConfig.services),
    ]);

    for (const name of [...serviceNames].sort()) {
      const before = baselineConfig.services[name];
      const after = currentConfig.services[name];
      const location = `services.${name}`;

      if (before === undefined && after !== undefined) {
        presenceHandled.add(name);
        changes.push(
          makeChange(
            "safe",
            "service.added",
            location,
            `is now managed as ${describeService(after)}.`,
            undefined,
            describeService(after),
          ),
        );
        if (after.type === "app") {
          for (const entry of after.expose) {
            const previousOwner = baselineDomains.get(entry.domain);
            if (previousOwner === undefined || previousOwner === name) continue;
            changes.push(
              makeChange(
                "confirm",
                "expose.moved",
                `services.${name}.expose`,
                `moves ${entry.domain} from ${previousOwner} to this service; traffic switches after the deploy.`,
                previousOwner,
                name,
              ),
            );
          }
        }
        continue;
      }

      if (before !== undefined && after === undefined) {
        presenceHandled.add(name);
        const inCompose =
          currentPlanComplete && current.plan.some((service) => service.name === name);
        const volumeNote =
          Object.keys(before.volumes ?? {}).length > 0
            ? " Named volumes are preserved but are no longer backed up."
            : "";
        changes.push(
          makeChange(
            "confirm",
            "service.removed",
            location,
            inCompose
              ? `is no longer described in tinycloud.json. It keeps running as unmanaged, without a public route, resource policy or backups.${volumeNote}`
              : currentPlanComplete
                ? `is removed from the deployment; its containers are stopped and its public routes are removed.${volumeNote}`
                : `is no longer described in tinycloud.json and loses its public route, resource policy and backups. Review the compose model to confirm whether the containers remain.${volumeNote}`,
            describeService(before),
            inCompose ? "unmanaged" : undefined,
          ),
        );
        continue;
      }

      if (before === undefined || after === undefined) continue;

      if (before.type !== after.type) {
        changes.push(
          makeChange(
            "blocked",
            "service.type_changed",
            location,
            `changes from ${describeService(before)} to ${describeService(after)}. TinyCloud cannot convert a service in place.`,
            before.type,
            after.type,
          ),
        );
      } else if (
        before.type === "database" &&
        after.type === "database" &&
        before.engine !== after.engine
      ) {
        changes.push(
          makeChange(
            "blocked",
            "service.engine_changed",
            location,
            `changes the database engine from ${before.engine} to ${after.engine}. The data is not compatible; migrate explicitly.`,
            before.engine,
            after.engine,
          ),
        );
      } else if (before.type === "app") {
        compareExpose(changes, name, before, after, baselineDomains);
      }

      compareResources(changes, name, before.resources, after.resources);
      compareVolumes(changes, name, before, after, currentVolumes);
    }
  } else {
    notes.push("The baseline has no tinycloud.json; service policy changes cannot be compared.");
  }

  if (baseline.plan !== undefined) {
    if (!currentPlanComplete) {
      notes.push(
        "The current compose model is incomplete because include, extends or compose resolution could not be applied. Compose-level changes are not compared.",
      );
    } else if (!baseline.planComplete) {
      notes.push(
        "The baseline compose model is incomplete, so compose-level changes are not compared.",
      );
    } else {
      comparePlans(changes, planFromAnalysis(current), baseline.plan, presenceHandled);
    }
  }

  changes.sort(
    (left, right) =>
      SEVERITY_ORDER[left.severity] - SEVERITY_ORDER[right.severity] ||
      left.path.localeCompare(right.path) ||
      left.code.localeCompare(right.code),
  );

  const counts = countChanges(changes);
  return {
    baseline,
    changes,
    counts,
    notes: [...new Set(notes)],
    requiresConfirmation: counts.confirm > 0,
    blocked: counts.blocked > 0,
  };
}
