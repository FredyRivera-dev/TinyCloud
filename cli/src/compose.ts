import path from "node:path";
import { readFile } from "node:fs/promises";
import { parse } from "yaml";
import type { DatabaseEngine } from "./schema.js";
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
};

const UNSUPPORTED_DB_IMAGES = new Set([
  "mysql",
  "mariadb",
  "mongo",
  "mongodb",
  "redis",
  "valkey",
]);

export interface ComposeService {
  name: string;
  image: string | undefined;
  ports: number[];
  engine: DatabaseEngine | undefined;
  unsupportedDatabase: boolean;
}

export async function findComposeFile(dir: string): Promise<string | undefined> {
  for (const name of COMPOSE_CANDIDATES) {
    if (await pathExists(path.join(dir, name))) return name;
  }
  return undefined;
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

function extractPorts(definition: Record<string, unknown>): number[] {
  const found: number[] = [];
  const ports = Array.isArray(definition.ports) ? definition.ports : [];
  for (const entry of ports) {
    const value =
      typeof entry === "object" && entry !== null ? (entry as { target?: unknown }).target : entry;
    const port = parsePortValue(value);
    if (port !== undefined) found.push(port);
  }
  const expose = Array.isArray(definition.expose) ? definition.expose : [];
  for (const entry of expose) {
    const port = parsePortValue(entry);
    if (port !== undefined) found.push(port);
  }
  return [...new Set(found)];
}

export async function readComposeServices(filePath: string): Promise<ComposeService[]> {
  const raw = await readFile(filePath, "utf8");
  const doc: unknown = parse(raw);
  if (typeof doc !== "object" || doc === null) {
    throw new Error("compose file is not a YAML mapping");
  }
  const services = (doc as { services?: unknown }).services;
  if (typeof services !== "object" || services === null) {
    throw new Error("compose file has no services");
  }
  return Object.entries(services as Record<string, unknown>).map(([name, definition]) => {
    const record =
      typeof definition === "object" && definition !== null
        ? (definition as Record<string, unknown>)
        : {};
    const image = typeof record.image === "string" ? record.image : undefined;
    const base = image !== undefined ? imageBaseName(image) : undefined;
    return {
      name,
      image,
      ports: extractPorts(record),
      engine: base !== undefined ? ENGINE_BY_IMAGE[base] : undefined,
      unsupportedDatabase: base !== undefined && UNSUPPORTED_DB_IMAGES.has(base),
    };
  });
}