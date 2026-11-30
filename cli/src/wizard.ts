import path from "node:path";
import { confirm, intro, isCancel, log, note, select, text } from "@clack/prompts";
import { findComposeFile, readComposeServices, type ComposeService } from "./compose.js";
import {
  CONFIG_FILENAME,
  CONFIG_VERSION,
  DEFAULT_COMPOSE_FILE,
  DomainSchema,
  PortSchema,
  ServiceNameSchema,
  TinyCloudConfigSchema,
  type ServiceConfig,
  type TinyCloudConfig,
} from "./schema.js";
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

async function askService(
  service: ComposeService,
  used: Map<string, string>,
): Promise<ServiceConfig | undefined> {
  const options: { value: Choice; label: string; hint?: string }[] = [
    { value: "app", label: "app", hint: "can be exposed on a domain" },
  ];
  if (service.engine !== undefined) {
    options.push({ value: "database", label: "database", hint: service.engine });
  }
  options.push({
    value: "skip",
    label: "skip",
    hint: service.unsupportedDatabase ? "database engine not supported yet" : "not managed by TinyCloud",
  });

  const initialValue: Choice =
    service.engine !== undefined ? "database" : service.unsupportedDatabase ? "skip" : "app";

  const choice = unwrap<Choice>(
    await select<Choice>({
      message: `Service "${service.name}" (${service.image ?? "build"})`,
      options,
      initialValue,
    }),
  );

  if (choice === "skip") return undefined;

  if (choice === "database" && service.engine !== undefined) {
    return { type: "database", engine: service.engine };
  }

  const wantsDomain = unwrap<boolean>(
    await confirm({
      message: `Expose ${service.name} on a domain?`,
      initialValue: service.ports.length > 0,
    }),
  );

  return {
    type: "app",
    expose: wantsDomain ? await askExposes(service, used) : [],
  };
}

export async function runWizard(
  dirArg: string | undefined,
  force: boolean,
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

  const composeName = await findComposeFile(targetDir);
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
    for (const service of detected) {
      if (!ServiceNameSchema.safeParse(service.name).success) {
        log.warn(`Skipping "${service.name}": invalid service name.`);
        continue;
      }
      const config = await askService(service, used);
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