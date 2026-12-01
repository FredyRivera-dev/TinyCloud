import path from "node:path";
import { readFile } from "node:fs/promises";
import { parse } from "yaml";
import { VolumeNameSchema, type DatabaseEngine } from "./schema.js";
import { normalizeByteSize } from "./size.js";
import { pathExists } from "./utils.js";

export const COMPOSE_CANDIDATES = [
  "docker-compose.yml",
  "docker-compose.yaml",
  "compose.yml",
  "compose.yaml",
] as const;

const ENGINE_BY_IMAGE: Record<string, DatabaseEngine> = {
  postgres: "postgres",
  postgresql: "postgres",
  postgis: "postgres",
  pgvector: "postgres",
  mysql: "mysql",
  "mysql-server": "mysql",
  mariadb: "mariadb",
  "mariadb-server": "mariadb",
  mongo: "mongodb",
  mongodb: "mongodb",
  "mongodb-community-server": "mongodb",
  "mongodb-enterprise-server": "mongodb",
  valkey: "valkey",
  "valkey-server": "valkey",
  "valkey-bundle": "valkey",
  redis: "redis",
  "redis-stack": "redis",
  "redis-stack-server": "redis",
};

export interface ComposeResources {
  cpu?: number;
  memory?: string;
  storage?: string;
}

export interface ComposeService {
  name: string;
  image: string | undefined;
  ports: number[];
  publishedPorts: number[];
  engine: DatabaseEngine | undefined;
  resources: ComposeResources;
  volumes: string[];
}

export async function findComposeFile(dir: string): Promise<string | undefined> {
  for (const name of COMPOSE_CANDIDATES) {
    if (await pathExists(path.join(dir, name))) return name;
  }
  return undefined;
}

function asRecord(value: unknown): Record<string, unknown> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return undefined;
  return value as Record<string, unknown>;
}

function positiveNumber(value: unknown): number | undefined {
  if (typeof value === "number") {
    return Number.isFinite(value) && value > 0 ? value : undefined;
  }
  if (typeof value !== "string") return undefined;
  const parsed = Number(value.trim());
  return Number.isFinite(parsed) && parsed > 0 ? parsed : undefined;
}

function imageBaseName(image: string): string {
  const withoutDigest = image.split("@")[0] ?? "";
  const lastSegment = withoutDigest.split("/").pop() ?? "";
  return (lastSegment.split(":")[0] ?? "").toLowerCase();
}

function parsePortValue(value: unknown): number | undefined {
  if (typeof value === "number") return Number.isInteger(value) ? value : undefined;
  if (typeof value !== "string") return undefined;
  const withoutProtocol = value.split("/")[0] ?? "";
  const last = withoutProtocol.split(":").pop() ?? "";
  return /^\d+$/.test(last) ? Number(last) : undefined;
}

function extractPortList(entries: unknown): number[] {
  const found: number[] = [];
  for (const entry of Array.isArray(entries) ? entries : []) {
    const value =
      typeof entry === "object" && entry !== null ? (entry as { target?: unknown }).target : entry;
    const port = parsePortValue(value);
    if (port !== undefined) found.push(port);
  }
  return [...new Set(found)];
}

function extractPorts(definition: Record<string, unknown>): number[] {
  return [...new Set([...extractPortList(definition.ports), ...extractPortList(definition.expose)])];
}

function extractResources(definition: Record<string, unknown>): ComposeResources {
  const deploy = asRecord(definition.deploy);
  const deployResources = deploy !== undefined ? asRecord(deploy.resources) : undefined;
  const limits = deployResources !== undefined ? asRecord(deployResources.limits) : undefined;

  const resources: ComposeResources = {};

  const cpu = positiveNumber(limits?.cpus) ?? positiveNumber(definition.cpus);
  if (cpu !== undefined) resources.cpu = cpu;

  const memory = normalizeByteSize(limits?.memory) ?? normalizeByteSize(definition.mem_limit);
  if (memory !== undefined) resources.memory = memory;

  const storageOpt = asRecord(definition.storage_opt);
  const storage = normalizeByteSize(storageOpt?.size);
  if (storage !== undefined) resources.storage = storage;

  return resources;
}

function isPathLikeSource(source: string): boolean {
  return (
    source.startsWith(".") ||
    source.startsWith("/") ||
    source.startsWith("~") ||
    source.startsWith("$") ||
    source.includes("/") ||
    source.includes("\\")
  );
}

function namedVolumeSource(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const source = value.trim();
  if (source === "" || isPathLikeSource(source)) return undefined;
  return VolumeNameSchema.safeParse(source).success ? source : undefined;
}

function extractVolumeSource(entry: unknown): string | undefined {
  if (typeof entry === "string") {
    const parts = entry.split(":");
    if (parts.length < 2) return undefined;
    return namedVolumeSource(parts[0]);
  }

  const record = asRecord(entry);
  if (record === undefined) return undefined;
  const type = typeof record.type === "string" ? record.type : undefined;
  if (type !== undefined && type !== "volume") return undefined;
  return namedVolumeSource(record.source);
}

function extractVolumes(definition: Record<string, unknown>, declared: Set<string>): string[] {
  const mounts = Array.isArray(definition.volumes) ? definition.volumes : [];
  const names = mounts
    .map(extractVolumeSource)
    .filter((name): name is string => name !== undefined)
    .filter((name) => declared.has(name));
  return [...new Set(names)];
}

export async function readComposeServices(filePath: string): Promise<ComposeService[]> {
  const raw = await readFile(filePath, "utf8");
  const document = asRecord(parse(raw));
  if (document === undefined) {
    throw new Error("compose file is not a YAML mapping");
  }
  const services = asRecord(document.services);
  if (services === undefined) {
    throw new Error("compose file has no services");
  }

  const declaredVolumes = new Set(Object.keys(asRecord(document.volumes) ?? {}));

  return Object.entries(services).map(([name, definition]) => {
    const record = asRecord(definition) ?? {};
    const image = typeof record.image === "string" ? record.image : undefined;
    const base = image !== undefined ? imageBaseName(image) : undefined;
    return {
      name,
      image,
      ports: extractPorts(record),
      publishedPorts: extractPortList(record.ports),
      engine: base !== undefined ? ENGINE_BY_IMAGE[base] : undefined,
      resources: extractResources(record),
      volumes: extractVolumes(record, declaredVolumes),
    };
  });
}
