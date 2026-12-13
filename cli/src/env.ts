import path from "node:path";
import { readFile, realpath } from "node:fs/promises";
import type { ComposeService } from "./compose.js";
import { isInside, pathExists } from "./utils.js";

export interface EnvCheckEntry {
  name: string;
  status: "ok" | "empty" | "missing";
  providedBy: string[];
}

export interface EnvCheckCounts {
  ok: number;
  empty: number;
  missing: number;
}

export interface EnvCheckReport {
  schemaVersion: 1;
  command: "env-check";
  root: string;
  file: string;
  fileExists: boolean;
  checks: EnvCheckEntry[];
  counts: EnvCheckCounts;
  valid: boolean;
}

export async function checkEnvironmentFile(
  rootDir: string,
  requirements: readonly EnvironmentRequirement[],
  rawFile: string,
  strict: boolean,
): Promise<EnvCheckReport> {
  const root = path.resolve(rootDir);
  const file = path.isAbsolute(rawFile) ? rawFile : path.resolve(root, rawFile);
  const exists = await pathExists(file);
  const values = exists ? await readFile(file, "utf8").then(parseEnvFile).catch(() => undefined) : undefined;

  const required = requirements
    .filter((entry) => entry.required)
    .sort((left, right) => left.name.localeCompare(right.name));

  const checks: EnvCheckEntry[] = [];
  const counts: EnvCheckCounts = { ok: 0, empty: 0, missing: 0 };
  for (const requirement of required) {
    const value = values?.get(requirement.name);
    const status: EnvCheckEntry["status"] =
      value === undefined ? "missing" : value === "" ? "empty" : "ok";
    counts[status] += 1;
    checks.push({
      name: requirement.name,
      status,
      providedBy: [...requirement.providedBy],
    });
  }

  return {
    schemaVersion: 1,
    command: "env-check",
    root,
    file,
    fileExists: exists,
    checks,
    counts,
    valid: counts.missing === 0 && (!strict || counts.empty === 0),
  };
}

export interface EnvironmentRequirement {
  name: string;
  required: boolean;
  defaultValue: string | undefined;
  referencedBy: string[];
  providedBy: string[];
}

export interface EnvironmentFileReport {
  path: string;
  service: string | undefined;
  required: boolean;
  exists: boolean;
  insideRepository: boolean;
}

export interface EnvironmentAnalysis {
  requirements: EnvironmentRequirement[];
  files: EnvironmentFileReport[];
}

interface PendingRequirement {
  name: string;
  required: boolean;
  defaultValue: string | undefined;
  referencedBy: string[];
  providedBy: Set<string>;
}

const VARIABLE_NAME = /^([A-Za-z_][A-Za-z0-9_]*)/;
const VARIABLE_OPERATOR = /^(:?[-+?])/;
const BCRYPT_HASH_AT = /^\$2[abxy]\$\d{2}\$[./A-Za-z0-9]{53}/;
const ARGON2_HASH_AT =
  /^\$argon2(?:id|i|d)\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+/;
const HASH_SEARCH =
  /\$2[abxy]\$\d{2}\$[./A-Za-z0-9]{53}|\$argon2(?:id|i|d)\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+/g;

function findClosingBrace(value: string, start: number): number {
  let depth = 1;
  for (let index = start; index < value.length; index += 1) {
    if (value[index] === "$" && value[index + 1] === "{") {
      depth += 1;
      index += 1;
    } else if (value[index] === "}") {
      depth -= 1;
      if (depth === 0) return index;
    }
  }
  return -1;
}

function ensureRequirement(
  found: Map<string, PendingRequirement>,
  name: string,
): PendingRequirement {
  const existing = found.get(name);
  if (existing !== undefined) return existing;
  const created: PendingRequirement = {
    name,
    required: false,
    defaultValue: undefined,
    referencedBy: [],
    providedBy: new Set(),
  };
  found.set(name, created);
  return created;
}

function addReference(
  found: Map<string, PendingRequirement>,
  name: string,
  required: boolean,
  defaultValue: string | undefined,
  location: string,
): void {
  const requirement = ensureRequirement(found, name);
  requirement.required = requirement.required || required;
  if (requirement.defaultValue === undefined && defaultValue !== undefined) {
    requirement.defaultValue = defaultValue;
  }
  if (!requirement.referencedBy.includes(location)) {
    requirement.referencedBy.push(location);
  }
}

function unescapedHashLength(value: string, index: number): number {
  const candidate = value.slice(index);
  const match = BCRYPT_HASH_AT.exec(candidate) ?? ARGON2_HASH_AT.exec(candidate);
  return match?.[0].length ?? 0;
}

interface NormalizedDollars {
  value: string;
  escaped: boolean[];
}

// Collapses every $$ pair into one literal dollar and records whether that
// dollar was escaped. Hashes are matched against this normalized form, so a
// partially escaped hash is still rejected.
function normalizeEscapedDollars(value: string): NormalizedDollars {
  let normalized = "";
  const escaped: boolean[] = [];
  for (let index = 0; index < value.length; index += 1) {
    if (value[index] === "$" && value[index + 1] === "$") {
      normalized += "$";
      escaped.push(true);
      index += 1;
      continue;
    }
    normalized += value[index];
    escaped.push(false);
  }
  return { value: normalized, escaped };
}

function containsUnescapedHash(value: string): boolean {
  const normalized = normalizeEscapedDollars(value);
  HASH_SEARCH.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = HASH_SEARCH.exec(normalized.value)) !== null) {
    for (let index = match.index; index < match.index + match[0].length; index += 1) {
      if (normalized.value[index] === "$" && normalized.escaped[index] !== true) {
        return true;
      }
    }
  }
  return false;
}

// Supports ${VAR}, ${VAR:-default}, ${VAR-default}, ${VAR:?message},
// ${VAR?message}, ${VAR:+alternate}, ${VAR+alternate}, nested defaults such as
// ${A:-${B}} and bare $VAR. $$ is an escape and is ignored. Password hashes
// with unescaped dollars are reported separately so their segments do not
// become fake environment requirements.
function scanString(
  value: string,
  location: string,
  found: Map<string, PendingRequirement>,
): void {
  let cursor = 0;
  while (cursor < value.length) {
    const dollar = value.indexOf("$", cursor);
    if (dollar < 0) return;

    if (value[dollar + 1] === "$") {
      cursor = dollar + 2;
      continue;
    }

    const hashLength = unescapedHashLength(value, dollar);
    if (hashLength > 0) {
      cursor = dollar + hashLength;
      continue;
    }

    if (value[dollar + 1] === "{") {
      const close = findClosingBrace(value, dollar + 2);
      if (close < 0) return;
      const inner = value.slice(dollar + 2, close);
      const nameMatch = inner.match(VARIABLE_NAME);
      const name = nameMatch?.[1];
      if (name === undefined) {
        cursor = close + 1;
        continue;
      }

      const rest = inner.slice(name.length);
      const operatorMatch = rest.match(VARIABLE_OPERATOR);
      const operator = operatorMatch?.[1];
      const argument = operator !== undefined ? rest.slice(operator.length) : "";
      const required = operator === undefined || operator === ":?" || operator === "?";
      const hasDefault = operator === ":-" || operator === "-";

      addReference(found, name, required, hasDefault ? argument : undefined, location);
      if (argument.includes("$")) scanString(argument, location, found);
      cursor = close + 1;
      continue;
    }

    const nameMatch = value.slice(dollar + 1).match(VARIABLE_NAME);
    const name = nameMatch?.[1];
    if (name === undefined) {
      cursor = dollar + 1;
      continue;
    }
    addReference(found, name, true, undefined, location);
    cursor = dollar + 1 + name.length;
  }
}

function collectVariables(
  value: unknown,
  location: string,
  found: Map<string, PendingRequirement>,
): void {
  if (typeof value === "string") {
    scanString(value, location, found);
    return;
  }
  if (Array.isArray(value)) {
    value.forEach((entry, index) => collectVariables(entry, `${location}[${index}]`, found));
    return;
  }
  if (typeof value !== "object" || value === null) return;
  for (const [key, entry] of Object.entries(value)) {
    collectVariables(entry, location === "" ? key : `${location}.${key}`, found);
  }
}

function collectUnescapedHashes(value: unknown, location: string, found: string[]): void {
  if (typeof value === "string") {
    if (containsUnescapedHash(value)) {
      found.push(location === "" ? "(root)" : location);
    }
    return;
  }
  if (Array.isArray(value)) {
    value.forEach((entry, index) =>
      collectUnescapedHashes(entry, `${location}[${index}]`, found),
    );
    return;
  }
  if (typeof value !== "object" || value === null) return;
  for (const [key, entry] of Object.entries(value)) {
    collectUnescapedHashes(entry, location === "" ? key : `${location}.${key}`, found);
  }
}

// Returns the locations of bcrypt or argon2 hashes whose literal dollars were
// not escaped for Compose. Compose would interpret part of the hash as an
// environment variable and blank it before the container starts.
export function findUnescapedHashes(value: unknown, location = ""): string[] {
  const found: string[] = [];
  collectUnescapedHashes(value, location, found);
  return found;
}

export function parseEnvFile(content: string): Map<string, string> {
  const values = new Map<string, string>();
  for (const rawLine of content.split(/\r?\n/)) {
    let line = rawLine.trim();
    if (line === "" || line.startsWith("#")) continue;
    if (line.startsWith("export ")) line = line.slice("export ".length).trim();

    const match = line.match(/^([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$/);
    if (match === null) continue;
    const name = match[1];
    if (name === undefined) continue;

    let value = match[2] ?? "";
    if (value.startsWith('"') || value.startsWith("'")) {
      const quote = value[0] ?? "";
      const end = value.lastIndexOf(quote);
      if (end > 0) value = value.slice(1, end);
    } else {
      const comment = value.indexOf(" #");
      if (comment >= 0) value = value.slice(0, comment).trim();
    }
    values.set(name, value);
  }
  return values;
}

async function readEnvFile(filePath: string): Promise<Map<string, string> | undefined> {
  if (!(await pathExists(filePath))) return undefined;
  try {
    return parseEnvFile(await readFile(filePath, "utf8"));
  } catch {
    return undefined;
  }
}

async function readDotEnvKeys(rootDir: string, composeDir: string): Promise<Set<string>> {
  const keys = new Set<string>();
  const paths = new Set<string>([path.join(rootDir, ".env"), path.join(composeDir, ".env")]);
  for (const dotenvPath of paths) {
    const values = await readEnvFile(dotenvPath);
    if (values === undefined) continue;
    for (const key of values.keys()) keys.add(key);
  }
  return keys;
}

export async function analyzeEnvironment(
  document: unknown,
  services: readonly ComposeService[],
  rootDir: string,
  composeDir: string,
): Promise<EnvironmentAnalysis> {
  const found = new Map<string, PendingRequirement>();
  collectVariables(document, "", found);

  for (const service of services) {
    for (const name of service.passThroughEnvironment) {
      addReference(found, name, true, undefined, `services.${service.name}.environment`);
    }
    for (const name of service.build?.passThroughArgs ?? []) {
      addReference(found, name, true, undefined, `services.${service.name}.build.args`);
    }
  }

  const dotenvKeys = await readDotEnvKeys(rootDir, composeDir);
  for (const key of dotenvKeys) {
    const requirement = found.get(key);
    if (requirement !== undefined) requirement.providedBy.add(".env");
  }

  const realRoot = await realpath(rootDir).catch(() => rootDir);
  const files: EnvironmentFileReport[] = [];
  const envFileKeys = new Map<string, string[]>();
  for (const service of services) {
    for (const file of service.envFiles) {
      const absolute = path.resolve(composeDir, file.path);
      const exists = await pathExists(absolute);
      const realFile = exists ? await realpath(absolute).catch(() => undefined) : undefined;
      const insideRepository = isInside(realRoot, realFile ?? absolute);
      files.push({
        path: file.path,
        service: service.name,
        required: file.required,
        exists,
        insideRepository,
      });
      if (!exists) continue;
      const values = await readEnvFile(absolute);
      if (values === undefined) continue;
      for (const key of values.keys()) {
        const references = envFileKeys.get(key) ?? [];
        const location = `services.${service.name}.env_file`;
        if (!references.includes(location)) references.push(location);
        envFileKeys.set(key, references);
      }
    }
  }

  for (const key of found.keys()) {
    if (process.env[key] !== undefined) found.get(key)?.providedBy.add("shell");
  }

  // Variables that only appear in local env files are still useful for the UI:
  // they show what the deployment already provides and what can be overridden.
  const localOnly = new Map<string, { providedBy: Set<string>; referencedBy: Set<string> }>();
  const addLocal = (name: string, source: string, location: string): void => {
    const entry = localOnly.get(name) ?? { providedBy: new Set(), referencedBy: new Set() };
    entry.providedBy.add(source);
    if (location !== "") entry.referencedBy.add(location);
    localOnly.set(name, entry);
  };
  for (const key of dotenvKeys) addLocal(key, ".env", "");
  for (const [key, references] of envFileKeys) {
    for (const location of references) addLocal(key, "env_file", location);
  }

  const requirements: EnvironmentRequirement[] = [];
  for (const [name, entry] of found) {
    requirements.push({
      name,
      required: entry.required,
      defaultValue: entry.defaultValue,
      referencedBy: entry.referencedBy,
      providedBy: [...entry.providedBy].sort(),
    });
  }
  for (const [name, entry] of localOnly) {
    if (found.has(name)) continue;
    requirements.push({
      name,
      required: false,
      defaultValue: undefined,
      referencedBy: [...entry.referencedBy],
      providedBy: [...entry.providedBy].sort(),
    });
  }

  requirements.sort((a, b) => a.name.localeCompare(b.name));
  return { requirements, files };
}
