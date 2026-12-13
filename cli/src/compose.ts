import path from "node:path";
import { readFile, realpath, stat } from "node:fs/promises";
import { parse } from "yaml";
import type { DatabaseEngine } from "./schema.js";
import { normalizeByteSize } from "./size.js";
import { isInside, isSafeRelativePath, pathExists, toPosixPath } from "./utils.js";

// Same precedence as Docker Compose when several default files coexist.
export const COMPOSE_CANDIDATES = [
  "compose.yaml",
  "compose.yml",
  "docker-compose.yml",
  "docker-compose.yaml",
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

// Sidecars that TinyCloud normally replaces with its own ingress. The wizard
// defaults them to "skip" instead of offering a domain.
const INFRA_IMAGE_BASES = new Set([
  "autoheal",
  "certbot",
  "cloudflared",
  "docker-socket-proxy",
  "tailscale",
  "traefik",
  "watchtower",
]);

export interface ComposeResources {
  cpu?: number;
  memory?: string;
  storage?: string;
}

export interface ComposeBuild {
  context: string;
  dockerfile: string;
  dockerfileInline: boolean;
  target: string | undefined;
  args: string[];
  passThroughArgs: string[];
  additionalContexts: string[];
  hasSsh: boolean;
  hasSecrets: boolean;
  platforms: string[];
}

export interface ComposeEnvFile {
  path: string;
  required: boolean;
}

export interface ComposeMount {
  kind: "volume" | "bind" | "anonymous" | "tmpfs" | "other";
  source: string | undefined;
  target: string | undefined;
}

export interface ComposeVolumeDefinition {
  external: boolean;
  name: string | undefined;
  driver: string | undefined;
  driverOpts: Record<string, unknown> | undefined;
}

export interface ComposeNetworkDefinition {
  external: boolean;
  name: string | undefined;
  hasSubnet: boolean;
}

export interface ComposeService {
  name: string;
  image: string | undefined;
  build: ComposeBuild | undefined;
  // Container ports from both ports and expose.
  ports: number[];
  // Explicit host ports from the short or long ports syntax.
  publishedPorts: number[];
  // Container ports published to a randomly assigned host port.
  randomHostPorts: number[];
  publishesHostPorts: boolean;
  engine: DatabaseEngine | undefined;
  resources: ComposeResources;
  volumes: string[];
  mounts: ComposeMount[];
  envFiles: ComposeEnvFile[];
  passThroughEnvironment: string[];
  containerName: string | undefined;
  restart: string | undefined;
  oneShot: boolean;
  extendsFrom: string | undefined;
  privileged: boolean;
  networkMode: string | undefined;
  pid: string | undefined;
  ipc: string | undefined;
  deviceCount: number;
  capAddCount: number;
  profiles: string[];
  isInfra: boolean;
}

export interface ComposeDocument {
  filePath: string;
  name: string | undefined;
  include: boolean;
  services: ComposeService[];
  volumes: Record<string, ComposeVolumeDefinition>;
  networks: Record<string, ComposeNetworkDefinition>;
  raw: Record<string, unknown>;
}

export async function findComposeFile(dir: string): Promise<string | undefined> {
  for (const name of COMPOSE_CANDIDATES) {
    const candidate = path.join(dir, name);
    if (!(await pathExists(candidate))) continue;
    const info = await stat(candidate).catch(() => undefined);
    if (info?.isFile() === true) return name;
  }
  return undefined;
}

export async function resolveComposeFile(dir: string, requested?: string): Promise<string | undefined> {
  if (requested === undefined || requested.trim() === "") return findComposeFile(dir);
  if (!isSafeRelativePath(requested)) {
    throw new Error("compose path must be relative and stay inside the repository");
  }
  const absolute = path.resolve(dir, requested);
  if (!isInside(dir, absolute)) {
    throw new Error("compose path must stay inside the repository");
  }
  if (!(await pathExists(absolute))) {
    throw new Error(`${requested} does not exist`);
  }
  const info = await stat(absolute).catch(() => undefined);
  if (info === undefined || !info.isFile()) {
    throw new Error(`${requested} is not a file`);
  }
  const realDir = await realpath(dir).catch(() => undefined);
  const realFile = await realpath(absolute).catch(() => undefined);
  if (realDir !== undefined && realFile !== undefined && !isInside(realDir, realFile)) {
    throw new Error("compose path must stay inside the repository");
  }
  const relative = toPosixPath(path.relative(dir, absolute));
  if (relative === "") {
    throw new Error("compose path must point to a file, not the repository root");
  }
  return relative;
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

function isExternal(value: unknown): boolean {
  return value === true || asRecord(value) !== undefined;
}

const MAX_PORT_RANGE = 1000;

function parsePortNumber(value: unknown): number | undefined {
  const parsed = typeof value === "number" ? value : Number(value);
  if (!Number.isInteger(parsed) || parsed < 1 || parsed > 65535) return undefined;
  return parsed;
}

function expandPortRange(value: string): number[] {
  const trimmed = value.trim();
  const single = parsePortNumber(trimmed);
  if (single !== undefined) return [single];

  const match = trimmed.match(/^(\d+)-(\d+)$/);
  if (match === null) return [];
  const start = parsePortNumber(match[1]);
  const end = parsePortNumber(match[2]);
  if (start === undefined || end === undefined || end < start) return [];
  if (end - start + 1 > MAX_PORT_RANGE) return [start, end];
  const ports: number[] = [];
  for (let port = start; port <= end; port += 1) ports.push(port);
  return ports;
}

function parsePortList(value: unknown): number[] {
  if (typeof value === "number") {
    const port = parsePortNumber(value);
    return port === undefined ? [] : [port];
  }
  if (typeof value !== "string") return [];
  return expandPortRange(value);
}

function splitPortSpec(value: string): { host: string | undefined; container: string } {
  const withoutProtocol = value.split("/")[0] ?? "";
  const spec = withoutProtocol.trim();

  // IPv6 host: [::1]:8080:80 or [::1]:80
  if (spec.startsWith("[")) {
    const close = spec.indexOf("]");
    if (close < 0) return { host: undefined, container: "" };
    const rest = spec.slice(close + 1).replace(/^:/, "");
    const parts = rest.split(":");
    if (parts.length >= 2) {
      return { host: parts[parts.length - 2], container: parts[parts.length - 1] ?? "" };
    }
    return { host: undefined, container: parts[0] ?? "" };
  }

  const parts = spec.split(":");
  const container = parts[parts.length - 1] ?? "";
  const host = parts.length >= 2 ? (parts[parts.length - 2] ?? "") : undefined;
  return { host, container };
}

interface PortSets {
  targets: number[];
  published: number[];
  random: number[];
}

function parsePortEntry(entry: unknown, kind: "ports" | "expose"): PortSets {
  const empty: PortSets = { targets: [], published: [], random: [] };

  if (typeof entry === "object" && entry !== null) {
    const record = entry as Record<string, unknown>;
    const targets = parsePortList(record.target);
    if (kind === "expose") return { ...empty, targets };
    const published = parsePortList(record.published);
    return {
      targets,
      published,
      random: published.length === 0 ? targets : [],
    };
  }

  if (typeof entry !== "string") return empty;
  const { host, container } = splitPortSpec(entry);
  const targets = expandPortRange(container);
  if (kind === "expose") return { ...empty, targets };
  if (host === undefined || host === "") {
    return { targets, published: [], random: targets };
  }
  return { targets, published: expandPortRange(host), random: [] };
}

function extractPortSets(entries: unknown, kind: "ports" | "expose"): PortSets {
  const sets: PortSets = { targets: [], published: [], random: [] };
  for (const entry of Array.isArray(entries) ? entries : []) {
    const parsed = parsePortEntry(entry, kind);
    sets.targets.push(...parsed.targets);
    sets.published.push(...parsed.published);
    sets.random.push(...parsed.random);
  }
  return {
    targets: [...new Set(sets.targets)],
    published: [...new Set(sets.published)],
    random: [...new Set(sets.random)],
  };
}

function extractPorts(definition: Record<string, unknown>): PortSets {
  const mapped = extractPortSets(definition.ports, "ports");
  const exposed = extractPortSets(definition.expose, "expose");
  return {
    targets: [...new Set([...mapped.targets, ...exposed.targets])],
    published: mapped.published,
    random: mapped.random,
  };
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

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((entry): entry is string => typeof entry === "string");
}

function extractBuild(definition: Record<string, unknown>): ComposeBuild | undefined {
  const build = definition.build;
  if (build === undefined || build === null) return undefined;

  if (typeof build === "string") {
    return {
      context: build,
      dockerfile: "Dockerfile",
      dockerfileInline: false,
      target: undefined,
      args: [],
      passThroughArgs: [],
      additionalContexts: [],
      hasSsh: false,
      hasSecrets: false,
      platforms: stringList(definition.platforms),
    };
  }

  const record = asRecord(build);
  if (record === undefined) return undefined;

  const args: string[] = [];
  const passThroughArgs: string[] = [];
  const argsValue = record.args;
  if (Array.isArray(argsValue)) {
    for (const entry of argsValue) {
      if (typeof entry !== "string") continue;
      const separator = entry.indexOf("=");
      if (separator < 0) {
        const name = entry.trim();
        if (name !== "") {
          args.push(name);
          passThroughArgs.push(name);
        }
        continue;
      }
      args.push(entry.slice(0, separator).trim());
    }
  } else {
    const argsRecord = asRecord(argsValue);
    if (argsRecord !== undefined) {
      for (const [key, value] of Object.entries(argsRecord)) {
        args.push(key);
        if (value === null || value === undefined) passThroughArgs.push(key);
      }
    }
  }

  const additionalContexts: string[] = [];
  const contextsValue = record.additional_contexts;
  if (Array.isArray(contextsValue)) {
    for (const entry of contextsValue) {
      if (typeof entry !== "string") continue;
      const separator = entry.indexOf("=");
      additionalContexts.push(separator < 0 ? entry : entry.slice(separator + 1));
    }
  } else {
    const contextsRecord = asRecord(contextsValue);
    if (contextsRecord !== undefined) {
      for (const value of Object.values(contextsRecord)) {
        if (typeof value === "string") additionalContexts.push(value);
      }
    }
  }

  const platforms = [
    ...stringList(record.platforms),
    ...(typeof definition.platform === "string" ? [definition.platform] : []),
  ];

  return {
    context: typeof record.context === "string" ? record.context : ".",
    dockerfile: typeof record.dockerfile === "string" ? record.dockerfile : "Dockerfile",
    dockerfileInline: typeof record.dockerfile_inline === "string",
    target: typeof record.target === "string" ? record.target : undefined,
    args,
    passThroughArgs,
    additionalContexts,
    hasSsh: Array.isArray(record.ssh) ? record.ssh.length > 0 : record.ssh !== undefined,
    hasSecrets: Array.isArray(record.secrets)
      ? record.secrets.length > 0
      : record.secrets !== undefined,
    platforms: [...new Set(platforms)],
  };
}

function extractPassThroughEnvironment(definition: Record<string, unknown>): string[] {
  const value = definition.environment;
  const names: string[] = [];

  if (Array.isArray(value)) {
    for (const entry of value) {
      if (typeof entry !== "string" || entry.includes("=")) continue;
      const name = entry.trim();
      if (name !== "") names.push(name);
    }
  } else {
    const record = asRecord(value);
    if (record !== undefined) {
      for (const [key, entry] of Object.entries(record)) {
        if (entry === null || entry === undefined) names.push(key);
      }
    }
  }

  return [...new Set(names)];
}

function extractOneShot(definition: Record<string, unknown>): boolean {
  if (definition.restart === "no") return true;
  const deploy = asRecord(definition.deploy);
  const policy = deploy !== undefined ? asRecord(deploy.restart_policy) : undefined;
  return policy?.condition === "none";
}

function extractExtends(definition: Record<string, unknown>): string | undefined {
  const value = definition.extends;
  if (typeof value === "string") return value;
  const record = asRecord(value);
  if (record === undefined) return undefined;
  return typeof record.service === "string" ? record.service : undefined;
}

function extractEnvFiles(definition: Record<string, unknown>): ComposeEnvFile[] {
  const value = definition.env_file;
  if (value === undefined) return [];
  const entries = Array.isArray(value) ? value : [value];
  const files: ComposeEnvFile[] = [];
  for (const entry of entries) {
    if (typeof entry === "string") {
      files.push({ path: entry, required: true });
      continue;
    }
    const record = asRecord(entry);
    if (record === undefined || typeof record.path !== "string") continue;
    files.push({ path: record.path, required: record.required !== false });
  }
  return files;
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

function shortMount(entry: string): ComposeMount {
  const parts = entry.split(":");
  const target = parts[1] ?? (parts.length === 1 ? parts[0] : undefined);
  if (parts.length === 1) {
    return { kind: "anonymous", source: undefined, target };
  }
  const source = parts[0];
  if (source === undefined || source === "") {
    return { kind: "anonymous", source: undefined, target };
  }
  if (isPathLikeSource(source)) {
    return { kind: "bind", source, target };
  }
  return { kind: "other", source, target };
}

function extractMounts(
  definition: Record<string, unknown>,
  declaredVolumes: Set<string>,
): ComposeMount[] {
  const mounts: ComposeMount[] = [];
  for (const entry of Array.isArray(definition.volumes) ? definition.volumes : []) {
    if (typeof entry === "string") {
      const mount = shortMount(entry.trim());
      if (mount.kind === "other" && mount.source !== undefined && declaredVolumes.has(mount.source)) {
        mount.kind = "volume";
      }
      mounts.push(mount);
      continue;
    }

    const record = asRecord(entry);
    if (record === undefined) continue;
    const type = typeof record.type === "string" ? record.type : "volume";
    const source = typeof record.source === "string" ? record.source : undefined;
    const target = typeof record.target === "string" ? record.target : undefined;

    if (type === "bind") {
      mounts.push({ kind: "bind", source, target });
    } else if (type === "tmpfs") {
      mounts.push({ kind: "tmpfs", source, target });
    } else if (type === "volume") {
      if (source === undefined || source === "") {
        mounts.push({ kind: "anonymous", source: undefined, target });
      } else if (isPathLikeSource(source)) {
        mounts.push({ kind: "bind", source, target });
      } else if (declaredVolumes.has(source)) {
        mounts.push({ kind: "volume", source, target });
      } else {
        mounts.push({ kind: "other", source, target });
      }
    } else {
      mounts.push({ kind: "other", source, target });
    }
  }
  return mounts;
}

function extractVolumeDefinitions(
  document: Record<string, unknown>,
): Record<string, ComposeVolumeDefinition> {
  const definitions: Record<string, ComposeVolumeDefinition> = {};
  const volumes = asRecord(document.volumes);
  if (volumes === undefined) return definitions;
  for (const [name, value] of Object.entries(volumes)) {
    const record = asRecord(value) ?? {};
    const driverOpts =
      record.driver_opts === undefined ? undefined : (asRecord(record.driver_opts) ?? {});
    definitions[name] = {
      external: isExternal(record.external),
      name: typeof record.name === "string" ? record.name : undefined,
      driver: typeof record.driver === "string" ? record.driver : undefined,
      driverOpts: driverOpts === undefined ? undefined : { ...driverOpts },
    };
  }
  return definitions;
}

function extractNetworkDefinitions(
  document: Record<string, unknown>,
): Record<string, ComposeNetworkDefinition> {
  const definitions: Record<string, ComposeNetworkDefinition> = {};
  const networks = asRecord(document.networks);
  if (networks === undefined) return definitions;
  for (const [name, value] of Object.entries(networks)) {
    const record = asRecord(value) ?? {};
    const ipam = asRecord(record.ipam);
    const config = ipam !== undefined && Array.isArray(ipam.config) ? ipam.config : [];
    const hasSubnet = config.some((entry) => {
      const item = asRecord(entry);
      return item !== undefined && typeof item.subnet === "string";
    });
    definitions[name] = {
      external: isExternal(record.external),
      name: typeof record.name === "string" ? record.name : undefined,
      hasSubnet,
    };
  }
  return definitions;
}

function extractService(
  name: string,
  definition: unknown,
  declaredVolumes: Set<string>,
): ComposeService {
  const record = asRecord(definition) ?? {};
  const image = typeof record.image === "string" ? record.image : undefined;
  const base = image !== undefined ? imageBaseName(image) : undefined;
  const mounts = extractMounts(record, declaredVolumes);
  const ports = extractPorts(record);
  return {
    name,
    image,
    build: extractBuild(record),
    ports: ports.targets,
    publishedPorts: ports.published,
    randomHostPorts: ports.random,
    publishesHostPorts: Array.isArray(record.ports) && record.ports.length > 0,
    engine: base !== undefined ? ENGINE_BY_IMAGE[base] : undefined,
    resources: extractResources(record),
    volumes: [
      ...new Set(
        mounts
          .filter((mount) => mount.kind === "volume" && mount.source !== undefined)
          .map((mount) => mount.source as string),
      ),
    ],
    mounts,
    envFiles: extractEnvFiles(record),
    passThroughEnvironment: extractPassThroughEnvironment(record),
    containerName: typeof record.container_name === "string" ? record.container_name : undefined,
    restart: typeof record.restart === "string" ? record.restart : undefined,
    oneShot: extractOneShot(record),
    extendsFrom: extractExtends(record),
    privileged: record.privileged === true,
    networkMode: typeof record.network_mode === "string" ? record.network_mode : undefined,
    pid: typeof record.pid === "string" ? record.pid : undefined,
    ipc: typeof record.ipc === "string" ? record.ipc : undefined,
    deviceCount: Array.isArray(record.devices) ? record.devices.length : 0,
    capAddCount: Array.isArray(record.cap_add) ? record.cap_add.length : 0,
    profiles: stringList(record.profiles),
    isInfra: base !== undefined && INFRA_IMAGE_BASES.has(base),
  };
}

export function describeHostPorts(service: ComposeService): string {
  const parts: string[] = [];
  if (service.publishedPorts.length > 0) {
    parts.push(`host port(s) ${service.publishedPorts.join(", ")}`);
  }
  if (service.randomHostPorts.length > 0) {
    parts.push(
      `container port(s) ${service.randomHostPorts.join(", ")} on a random host port`,
    );
  }
  return parts.length > 0 ? parts.join(" and ") : "host port mappings";
}

export function composeDocumentFromRaw(
  parsed: unknown,
  filePath: string,
): ComposeDocument {
  const document = asRecord(parsed);
  if (document === undefined) {
    throw new Error("compose file is not a YAML mapping");
  }
  const services = asRecord(document.services);
  if (services === undefined && document.include === undefined) {
    throw new Error("compose file has no services");
  }

  const declaredVolumes = new Set(Object.keys(asRecord(document.volumes) ?? {}));

  return {
    filePath,
    name: typeof document.name === "string" ? document.name : undefined,
    include: document.include !== undefined,
    services: Object.entries(services ?? {}).map(([name, definition]) =>
      extractService(name, definition, declaredVolumes),
    ),
    volumes: extractVolumeDefinitions(document),
    networks: extractNetworkDefinitions(document),
    raw: document,
  };
}

export async function readComposeDocument(filePath: string): Promise<ComposeDocument> {
  const raw = await readFile(filePath, "utf8");
  const parsed = parse(raw, { merge: true });
  return composeDocumentFromRaw(parsed, filePath);
}

export async function readComposeServices(filePath: string): Promise<ComposeService[]> {
  return (await readComposeDocument(filePath)).services;
}
