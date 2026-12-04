import { execFile } from "node:child_process";
import path from "node:path";
import { promisify } from "node:util";
import {
  composeDocumentFromRaw,
  type ComposeDocument,
} from "./compose.js";
import { pathExists } from "./utils.js";

const execFileAsync = promisify(execFile);

const COMMAND_TIMEOUT_MS = 15_000;

export interface CommandResult {
  ok: boolean;
  stdout: string;
  stderr: string;
  code: number | null;
  unavailable: boolean;
  timedOut: boolean;
  detail: string;
}

interface CommandOptions {
  cwd?: string;
  timeoutMs?: number;
  env?: NodeJS.ProcessEnv;
}

function firstLines(value: string, limit = 4): string {
  const lines = value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== "");
  const selected = lines.slice(0, limit);
  const suffix = lines.length > limit ? " ..." : "";
  return selected.join(" ") + suffix;
}

export async function runCommand(
  command: string,
  args: readonly string[],
  options: CommandOptions = {},
): Promise<CommandResult> {
  try {
    const { stdout, stderr } = await execFileAsync(command, [...args], {
      cwd: options.cwd,
      env: options.env,
      timeout: options.timeoutMs ?? COMMAND_TIMEOUT_MS,
      maxBuffer: 16 * 1024 * 1024,
      windowsHide: true,
    });
    return {
      ok: true,
      stdout: stdout.trim(),
      stderr: stderr.trim(),
      code: 0,
      unavailable: false,
      timedOut: false,
      detail: "ok",
    };
  } catch (error) {
    const failure = error as NodeJS.ErrnoException & {
      stdout?: string;
      stderr?: string;
      code?: number | string;
      killed?: boolean;
      signal?: string;
    };
    const unavailable = failure.code === "ENOENT";
    const timedOut = failure.killed === true || failure.signal === "SIGTERM";
    const code = typeof failure.code === "number" ? failure.code : null;
    const stderr = typeof failure.stderr === "string" ? failure.stderr.trim() : "";
    const stdout = typeof failure.stdout === "string" ? failure.stdout.trim() : "";
    const detail = unavailable
      ? `${command} is not installed or not in PATH`
      : timedOut
        ? `${command} timed out`
        : stderr !== ""
          ? firstLines(stderr)
          : failure.message;
    return {
      ok: false,
      stdout,
      stderr,
      code,
      unavailable,
      timedOut,
      detail,
    };
  }
}

function sanitizedEnvironment(extra?: Record<string, string>): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = { ...process.env };
  // These variables make Compose load files or profiles that the repository
  // does not declare. A deployment must depend on the repository only.
  for (const key of [
    "COMPOSE_FILE",
    "COMPOSE_PROJECT_NAME",
    "COMPOSE_PROFILES",
    "COMPOSE_ENV_FILES",
  ]) {
    delete env[key];
  }
  return { ...env, ...extra };
}

const OVERRIDE_CANDIDATES: Record<string, readonly string[]> = {
  "compose.yaml": ["compose.override.yaml", "compose.override.yml"],
  "compose.yml": ["compose.override.yaml", "compose.override.yml"],
  "docker-compose.yml": ["docker-compose.override.yml", "docker-compose.override.yaml"],
  "docker-compose.yaml": ["docker-compose.override.yml", "docker-compose.override.yaml"],
};

async function findOverrideFile(rootDir: string, composePath: string): Promise<string | undefined> {
  const base = path.basename(composePath).toLowerCase();
  const candidates = OVERRIDE_CANDIDATES[base];
  if (candidates === undefined) return undefined;
  for (const candidate of candidates) {
    const absolute = path.join(rootDir, candidate);
    if (await pathExists(absolute)) return absolute;
  }
  return undefined;
}

export interface ComposeResolution {
  status: "resolved" | "unavailable" | "failed";
  document: ComposeDocument | undefined;
  detail: string;
  override: string | undefined;
}

export async function resolveComposeDocument(
  rootDir: string,
  composePath: string,
): Promise<ComposeResolution> {
  const composeAbsolute = path.resolve(rootDir, composePath);
  const override = await findOverrideFile(rootDir, composeAbsolute);
  const args = [
    "compose",
    "--project-directory",
    rootDir,
    "--profile",
    "*",
    "-f",
    composeAbsolute,
  ];
  if (override !== undefined) args.push("-f", override);
  args.push(
    "config",
    "--no-interpolate",
    "--no-path-resolution",
    "--no-env-resolution",
    "--format",
    "json",
  );

  const result = await runCommand("docker", args, {
    cwd: rootDir,
    env: sanitizedEnvironment(),
    timeoutMs: 20_000,
  });

  if (!result.ok) {
    if (result.unavailable) {
      return {
        status: "unavailable",
        document: undefined,
        detail: "the docker CLI is not installed or not in PATH",
        override: override !== undefined ? path.basename(override) : undefined,
      };
    }
    const composeMissing = result.stderr.includes("is not a docker command");
    if (composeMissing) {
      return {
        status: "unavailable",
        document: undefined,
        detail: "the docker compose plugin is not installed",
        override: override !== undefined ? path.basename(override) : undefined,
      };
    }
    return {
      status: "failed",
      document: undefined,
      detail: result.timedOut
        ? "docker compose config timed out"
        : result.detail || "docker compose config failed",
      override: override !== undefined ? path.basename(override) : undefined,
    };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(result.stdout);
  } catch (error) {
    return {
      status: "failed",
      document: undefined,
      detail: `docker compose config returned invalid JSON: ${
        error instanceof Error ? error.message : String(error)
      }`,
      override: override !== undefined ? path.basename(override) : undefined,
    };
  }

  try {
    return {
      status: "resolved",
      document: composeDocumentFromRaw(parsed, composeAbsolute),
      detail:
        override !== undefined
          ? `docker compose config resolved the model, including ${path.basename(override)}`
          : "docker compose config resolved the model",
      override: override !== undefined ? path.basename(override) : undefined,
    };
  } catch (error) {
    return {
      status: "failed",
      document: undefined,
      detail: `docker compose config returned an invalid model: ${
        error instanceof Error ? error.message : String(error)
      }`,
      override: override !== undefined ? path.basename(override) : undefined,
    };
  }
}
