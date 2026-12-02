import path from "node:path";
import { confirm, intro, isCancel, log, note, select, text } from "@clack/prompts";
import {
  describeHostPorts,
  readComposeServices,
  resolveComposeFile,
  type ComposeService,
} from "./compose.js";
import {
  CONFIG_FILENAME,
  CONFIG_VERSION,
  DATABASE_ENGINES,
  DEFAULT_COMPOSE_FILE,
  DomainSchema,
  PortSchema,
  ServiceNameSchema,
  TinyCloudConfigSchema,
  type DatabaseEngine,
  type ResourcesConfig,
  type ServiceConfig,
  type TinyCloudConfig,
  type VolumesConfig,
} from "./schema.js";
import { normalizeByteSize } from "./size.js";
import { DEFAULT_DIR, configPathFor, formatIssues, pathExists } from "./utils.js";

export class WizardCancelled extends Error {
  constructor() {
    super("cancelled");
  }
}

export interface WizardResult {
  targetDir: string;
  config: TinyCloudConfig;
}

type Choice = "app" | "database" | "skip";

function unwrap<T>(value: T | symbol): T {
  if (isCancel(value)) throw new WizardCancelled();
  return value as T;
}

function domainValidator(used: Map<string, string>) {
  return (value: string | undefined): string | undefined => {
    const domain = (value ?? "").trim();
    const result = DomainSchema.safeParse(domain);
    if (!result.success) return result.error.issues[0]?.message ?? "invalid domain";
    const owner = used.get(domain);
    return owner !== undefined ? `already used by ${owner}` : undefined;
  };
}

function portValidator(value: string | undefined): string | undefined {
  const result = PortSchema.safeParse(Number((value ?? "").trim()));
  return result.success ? undefined : "port must be an integer between 1 and 65535";
}

function cpuValidator(value: string | undefined): string | undefined {
  const raw = (value ?? "").trim();
  if (raw === "") return undefined;
  const parsed = Number(raw);
  return Number.isFinite(parsed) && parsed > 0 ? undefined : "cpu must be a positive number";
}

function byteSizeValidator(value: string | undefined): string | undefined {
  const raw = (value ?? "").trim();
  if (raw === "") return undefined;
  return normalizeByteSize(raw) !== undefined
    ? undefined
    : "size must look like 512MiB, 1GiB or 10G";
}

function requiredByteSizeValidator(value: string | undefined): string | undefined {
  const raw = (value ?? "").trim();
  if (raw === "") return "size is required";
  return byteSizeValidator(raw);
}

async function askExposes(service: ComposeService, used: Map<string, string>) {
  const expose: { domain: string; port: number }[] = [];
  const firstPort = service.ports[0];
  let another = true;

  while (another) {
    const domain = unwrap<string>(
      await text({
        message: `Domain for ${service.name}`,
        placeholder: "app.example.com",
        validate: domainValidator(used),
      }),
    ).trim();

    const portRaw = unwrap<string>(
      await text({
        message: `Container port for ${domain}`,
        placeholder: service.ports.join(", ") || "3000",
        ...(firstPort !== undefined ? { initialValue: String(firstPort) } : {}),
        validate: portValidator,
      }),
    );

    used.set(domain, service.name);
    expose.push({ domain, port: Number(portRaw.trim()) });

    another = unwrap<boolean>(
      await confirm({
        message: `Add another domain to ${service.name}?`,
        initialValue: false,
      }),
    );
  }

  return expose;
}

function formatResources(resources: ResourcesConfig): string {
  const parts: string[] = [];
  if (resources.cpu !== undefined) parts.push(`${resources.cpu} CPU`);
  if (resources.memory !== undefined) parts.push(`${resources.memory} memory`);
  if (resources.storage !== undefined) parts.push(`${resources.storage} storage`);
  return parts.join(", ");
}

async function askResources(service: ComposeService): Promise<ResourcesConfig | undefined> {
  const detected = service.resources;
  const summary = formatResources(detected);
  const hasDetected = summary !== "";

  const enabled = unwrap<boolean>(
    await confirm({
      message: hasDetected
        ? `Use the resource limits detected for ${service.name}? (${summary})`
        : `Set resource limits for ${service.name}?`,
      initialValue: hasDetected,
    }),
  );
  if (!enabled) return undefined;

  const cpuRaw = unwrap<string>(
    await text({
      message: `CPU limit for ${service.name} (leave empty to omit)`,
      placeholder: "0.5",
      ...(detected.cpu !== undefined ? { initialValue: String(detected.cpu) } : {}),
      validate: cpuValidator,
    }),
  ).trim();

  const memoryRaw = unwrap<string>(
    await text({
      message: `Memory limit for ${service.name} (leave empty to omit)`,
      placeholder: "512MiB",
      ...(detected.memory !== undefined ? { initialValue: detected.memory } : {}),
      validate: byteSizeValidator,
    }),
  ).trim();

  const storageRaw = unwrap<string>(
    await text({
      message: `Ephemeral storage for ${service.name} (leave empty to omit)`,
      placeholder: "1GiB",
      ...(detected.storage !== undefined ? { initialValue: detected.storage } : {}),
      validate: byteSizeValidator,
    }),
  ).trim();

  const resources: ResourcesConfig = {};
  if (cpuRaw !== "") resources.cpu = Number(cpuRaw);
  if (memoryRaw !== "") {
    const memory = normalizeByteSize(memoryRaw);
    if (memory !== undefined) resources.memory = memory;
  }
  if (storageRaw !== "") {
    const storage = normalizeByteSize(storageRaw);
    if (storage !== undefined) resources.storage = storage;
  }

  return Object.keys(resources).length > 0 ? resources : undefined;
}

function defaultVolumeSize(engine: DatabaseEngine | undefined): string {
  switch (engine) {
    case "postgres":
    case "mysql":
    case "mariadb":
    case "mongodb":
      return "10GiB";
    case "valkey":
    case "redis":
      return "1GiB";
    default:
      return "1GiB";
  }
}

async function askVolumes(
  service: ComposeService,
  configured: Map<string, string>,
  engine: DatabaseEngine | undefined = service.engine,
): Promise<VolumesConfig | undefined> {
  const volumes: VolumesConfig = {};

  for (const name of service.volumes) {
    const owner = configured.get(name);
    if (owner !== undefined) {
      if (owner !== service.name) {
        log.info(`Volume "${name}" is shared with ${owner}. Its policy is set there.`);
      }
      continue;
    }

    const shouldConfigure = unwrap<boolean>(
      await confirm({
        message: `Configure volume "${name}" for ${service.name}?`,
        initialValue: true,
      }),
    );
    if (!shouldConfigure) continue;

    const suggested = defaultVolumeSize(engine);
    const sizeRaw = unwrap<string>(
      await text({
        message: `Size for volume "${name}"`,
        placeholder: suggested,
        initialValue: suggested,
        validate: requiredByteSizeValidator,
      }),
    ).trim();
    const size = normalizeByteSize(sizeRaw);
    if (size === undefined) continue;

    const wantsBackup = unwrap<boolean>(
      await confirm({
        message: `Back up volume "${name}"?`,
        initialValue: engine !== undefined,
      }),
    );

    volumes[name] = wantsBackup ? { size, backup: true } : { size };
    configured.set(name, service.name);
  }

  return Object.keys(volumes).length > 0 ? volumes : undefined;
}

function warnMounts(service: ComposeService): void {
  for (const mount of service.mounts) {
    if (mount.kind === "bind") {
      log.warn(
        `"${service.name}" uses the bind mount "${mount.source ?? "(unknown)"}". TinyCloud cannot size or back up bind mounts. Prefer a named volume.`,
      );
    } else if (mount.kind === "anonymous") {
      log.warn(
        `"${service.name}" uses the anonymous volume "${mount.target ?? "(unknown)"}". Use a named volume so TinyCloud can apply size and backup policy.`,
      );
    }
  }
}

async function askDatabaseEngine(service: ComposeService): Promise<DatabaseEngine> {
  return unwrap<DatabaseEngine>(
    await select<DatabaseEngine>({
      message: `Database engine for ${service.name}`,
      options: DATABASE_ENGINES.map((engine) => ({ value: engine, label: engine })),
      initialValue: "postgres",
    }),
  );
}

async function askService(
  service: ComposeService,
  used: Map<string, string>,
  volumeOwner: Map<string, string>,
): Promise<ServiceConfig | undefined> {
  const source =
    service.image ??
    (service.build !== undefined ? `build ${service.build.context}` : "no image");
  const options: { value: Choice; label: string; hint?: string }[] = [
    {
      value: "app",
      label: "app",
      hint:
        service.isInfra && service.engine === undefined
          ? "TinyCloud manages ingress; usually skip"
          : "can be exposed on a domain",
    },
    {
      value: "database",
      label: "database",
      hint: service.engine ?? "choose a supported engine",
    },
    {
      value: "skip",
      label: "skip",
      hint:
        service.isInfra && service.engine === undefined
          ? "infrastructure sidecar, usually skipped"
          : "not managed by TinyCloud",
    },
  ];

  const initialValue: Choice = service.isInfra
    ? "skip"
    : service.engine !== undefined
      ? "database"
      : "app";

  const choice = unwrap<Choice>(
    await select<Choice>({
      message: `Service "${service.name}" (${source})`,
      options,
      initialValue,
    }),
  );

  if (choice === "skip") {
    if (service.publishesHostPorts) {
      log.warn(
        `"${service.name}" publishes ${describeHostPorts(service)} to the host. TinyCloud ignores host ports.`,
      );
    }
    warnMounts(service);
    return undefined;
  }

  if (choice === "database") {
    const engine = service.engine ?? (await askDatabaseEngine(service));
    if (service.engine === undefined) {
      log.info(`Using ${engine} for a service whose image was not detected as a database.`);
    }
    if (service.publishesHostPorts) {
      log.warn(
        `"${service.name}" publishes ${describeHostPorts(service)} to the host. Database services are internal; remove the ports mapping. Run "tinycloud docs" for details.`,
      );
    }
    warnMounts(service);
    const resources = await askResources(service);
    const volumes = await askVolumes(service, volumeOwner, engine);
    return {
      type: "database",
      engine,
      ...(resources !== undefined ? { resources } : {}),
      ...(volumes !== undefined ? { volumes } : {}),
    };
  }

  if (service.publishesHostPorts) {
    log.warn(
      `"${service.name}" publishes ${describeHostPorts(service)} to the host. TinyCloud ignores host ports and only routes expose through the tunnel. Remove the ports mapping.`,
    );
  }
  if (service.engine !== undefined) {
    log.warn(
      `"${service.name}" looks like a ${service.engine} database and will not serve HTTP. Use a separate admin app for remote access.`,
    );
  }
  if (service.isInfra) {
    log.warn(
      `"${service.name}" looks like an ingress or infrastructure sidecar. TinyCloud manages ingress itself.`,
    );
  }
  warnMounts(service);

  const wantsDomain = unwrap<boolean>(
    await confirm({
      message: `Expose ${service.name} on a domain?`,
      initialValue: service.ports.length > 0,
    }),
  );
  const expose = wantsDomain ? await askExposes(service, used) : [];
  const resources = await askResources(service);
  const volumes = await askVolumes(service, volumeOwner);

  return {
    type: "app",
    expose,
    ...(resources !== undefined ? { resources } : {}),
    ...(volumes !== undefined ? { volumes } : {}),
  };
}

export async function runWizard(
  dirArg: string | undefined,
  force: boolean,
  composeOption?: string,
): Promise<WizardResult> {
  intro("tinycloud init");

  const rawDir =
    dirArg ??
    unwrap<string>(
      await text({
        message: "Target directory",
        placeholder: DEFAULT_DIR,
        defaultValue: DEFAULT_DIR,
      }),
    );
  const targetDir = path.resolve(rawDir);

  if (!force && (await pathExists(configPathFor(targetDir)))) {
    const overwrite = unwrap<boolean>(
      await confirm({
        message: `${CONFIG_FILENAME} already exists in ${targetDir}. Overwrite?`,
        initialValue: false,
      }),
    );
    if (!overwrite) throw new WizardCancelled();
  }

  const composeName = await resolveComposeFile(targetDir, composeOption);
  const services: Record<string, ServiceConfig> = {};

  if (composeName === undefined) {
    log.warn(`No compose file found in ${targetDir}. services will be empty.`);
  } else {
    let detected: ComposeService[] = [];
    try {
      detected = await readComposeServices(path.join(targetDir, composeName));
    } catch (error) {
      const reason = error instanceof Error ? error.message : String(error);
      log.warn(`Could not read ${composeName}: ${reason}`);
    }

    if (detected.length > 0) {
      log.info(`Found ${detected.length} service(s) in ${composeName}.`);
    }

    const used = new Map<string, string>();
    const volumeOwner = new Map<string, string>();
    for (const service of detected) {
      if (!ServiceNameSchema.safeParse(service.name).success) {
        log.warn(`Skipping "${service.name}": invalid service name.`);
        continue;
      }
      const config = await askService(service, used, volumeOwner);
      if (config !== undefined) services[service.name] = config;
    }
  }

  const parsed = TinyCloudConfigSchema.safeParse({
    version: CONFIG_VERSION,
    compose: composeName ?? DEFAULT_COMPOSE_FILE,
    services,
  });
  if (!parsed.success) {
    throw new Error(`Invalid ${CONFIG_FILENAME}: ${formatIssues(parsed.error.issues)}`);
  }

  note(JSON.stringify(parsed.data, null, 2), CONFIG_FILENAME);

  const write = unwrap<boolean>(
    await confirm({ message: `Write ${CONFIG_FILENAME} to ${targetDir}?`, initialValue: true }),
  );
  if (!write) throw new WizardCancelled();

  return { targetDir, config: parsed.data };
}
