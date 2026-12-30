import { spawn } from "node:child_process";
import { mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { homedir, tmpdir } from "node:os";
import path from "node:path";
import { pathExists } from "./utils.js";

export const SERVER_INSTALL_DIR_ENV = "TINYCLOUD_INSTALL_DIR";

const DEFAULT_REPO = "FredyRivera-dev/tinycloud";
const RELEASE_VERSION_PATTERN = /^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$/;
const REPO_PATTERN = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;
const SERVICE_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_.-]*$/;

export interface ServerInstall {
  installDir: string;
  appDir: string;
  envFile: string;
  composeFile: string;
  version?: string;
}

export interface ServerDirOptions {
  installDir?: string | undefined;
  env?: NodeJS.ProcessEnv | undefined;
  homeDir?: string | undefined;
  uid?: number | undefined;
}

export interface ServerProcessOptions {
  cwd?: string | undefined;
  env?: NodeJS.ProcessEnv | undefined;
}

export type ServerProcessRunner = (
  command: string,
  args: readonly string[],
  options: ServerProcessOptions,
) => Promise<number>;

export interface ServerInstallPlan {
  installDir: string;
  source: "local" | "download";
  scriptArgs: string[];
  scriptPath?: string;
  downloadUrl?: string;
  explicitVersion?: string;
}

export interface RunServerInstallPlanOptions {
  env?: NodeJS.ProcessEnv;
  fetchFn?: typeof fetch;
  runProcess?: ServerProcessRunner;
}

interface ComposeRunOptions extends ServerProcessOptions {
  runProcess?: ServerProcessRunner;
}

function currentUid(options: ServerDirOptions): number {
  if (options.uid !== undefined) return options.uid;
  return typeof process.getuid === "function" ? process.getuid() : 1000;
}

function dataHome(options: ServerDirOptions): string {
  const xdg = options.env?.XDG_DATA_HOME?.trim();
  if (xdg) return path.resolve(xdg);
  const home = options.homeDir ?? options.env?.HOME ?? homedir();
  return path.join(path.resolve(home), ".local", "share");
}

function explicitInstallDir(options: ServerDirOptions): string | undefined {
  const raw =
    options.installDir?.trim() || options.env?.[SERVER_INSTALL_DIR_ENV]?.trim();
  return raw ? path.resolve(raw) : undefined;
}

export function defaultServerInstallDir(options: ServerDirOptions = {}): string {
  const explicit = explicitInstallDir(options);
  if (explicit) return explicit;
  if (currentUid(options) === 0) return "/opt/tinycloud";
  return path.join(dataHome(options), "tinycloud");
}

function candidateInstallDirs(options: ServerDirOptions): string[] {
  const explicit = explicitInstallDir(options);
  if (explicit) return [explicit];
  return [...new Set(["/opt/tinycloud", path.join(dataHome(options), "tinycloud")])];
}

async function inspectServerInstall(
  installDir: string,
): Promise<ServerInstall | undefined> {
  const appDir = path.join(installDir, "app");
  const composeFile = path.join(appDir, "docker", "docker.prod.full.yml");
  const envFile = path.join(installDir, ".env");
  const [hasCompose, hasEnv] = await Promise.all([
    pathExists(composeFile),
    pathExists(envFile),
  ]);
  if (!hasCompose || !hasEnv) return undefined;

  let version: string | undefined;
  const versionPath = path.join(installDir, "VERSION");
  if (await pathExists(versionPath)) {
    const raw = await readFile(versionPath, "utf8");
    version = raw.trim().split(/\r?\n/, 1)[0]?.trim() || undefined;
  }

  return version
    ? { installDir, appDir, envFile, composeFile, version }
    : { installDir, appDir, envFile, composeFile };
}

export async function resolveServerInstall(
  options: ServerDirOptions = {},
): Promise<ServerInstall> {
  const candidates = candidateInstallDirs(options);
  for (const candidate of candidates) {
    const install = await inspectServerInstall(candidate);
    if (install) return install;
  }

  if (explicitInstallDir(options)) {
    throw new Error(
      `No TinyCloud server installation found at ${candidates[0]}. Run "tinycloud server install --install-dir ${candidates[0]}" first`,
    );
  }
  throw new Error(
    `No TinyCloud server installation found (searched ${candidates.join(", ")}). Run "tinycloud server install" first`,
  );
}

export function composeArgs(
  install: ServerInstall,
  args: readonly string[],
): string[] {
  // No --project-directory on purpose: the build contexts in
  // docker/docker.prod.full.yml are relative to the compose file location
  // (app/docker), so ../back-end must resolve inside the downloaded tree.
  return [
    "compose",
    "--env-file",
    install.envFile,
    "-f",
    install.composeFile,
    ...args,
  ];
}

export function sanitizedServerEnvironment(
  env: NodeJS.ProcessEnv = process.env,
): NodeJS.ProcessEnv {
  const sanitized: NodeJS.ProcessEnv = { ...env };
  for (const key of [
    "COMPOSE_FILE",
    "COMPOSE_PROJECT_NAME",
    "COMPOSE_PROFILES",
    "COMPOSE_ENV_FILES",
  ]) {
    delete sanitized[key];
  }
  return sanitized;
}

export async function runServerProcess(
  command: string,
  args: readonly string[],
  options: ServerProcessOptions = {},
): Promise<number> {
  const child = spawn(command, [...args], {
    cwd: options.cwd,
    env: sanitizedServerEnvironment(options.env ?? process.env),
    stdio: "inherit",
    windowsHide: true,
  });

  return await new Promise<number>((resolvePromise, reject) => {
    child.once("error", (error) => {
      const failure = error as NodeJS.ErrnoException;
      reject(
        failure.code === "ENOENT"
          ? new Error(`${command} is not installed or not in PATH`)
          : error,
      );
    });
    child.once("close", (code) => {
      resolvePromise(code ?? 1);
    });
  });
}

export async function runServerCompose(
  install: ServerInstall,
  args: readonly string[],
  options: ComposeRunOptions = {},
): Promise<number> {
  const runner = options.runProcess ?? runServerProcess;
  return await runner("docker", composeArgs(install, args), {
    cwd: install.appDir,
    env: options.env ?? process.env,
  });
}

export function parseServerVersion(raw: string): string {
  const value = raw.trim();
  if (value === "main" || value === "master" || value === "latest") {
    return value;
  }
  const version =
    value.startsWith("v") && /^\d/.test(value.slice(1)) ? value.slice(1) : value;
  if (!RELEASE_VERSION_PATTERN.test(version)) {
    throw new Error(
      `Invalid version "${raw}" (expected main, latest or X.Y.Z)`,
    );
  }
  return version;
}

export function installerScriptUrl(
  rawVersion: string | undefined,
  repoRaw?: string,
): string {
  const repo = repoRaw?.trim() || DEFAULT_REPO;
  if (!REPO_PATTERN.test(repo)) {
    throw new Error(`Invalid TinyCloud repository "${repo}"`);
  }
  const version = parseServerVersion(rawVersion?.trim() || "latest");
  if (version === "main" || version === "master") {
    return `https://raw.githubusercontent.com/${repo}/${version}/install/full.sh`;
  }
  if (version === "latest") {
    return `https://github.com/${repo}/releases/latest/download/install-full.sh`;
  }
  return `https://github.com/${repo}/releases/download/v${version}/install-full.sh`;
}

function validInstalledVersion(version: string | undefined): string | undefined {
  if (!version) return undefined;
  try {
    return parseServerVersion(version);
  } catch {
    return undefined;
  }
}

export async function planServerInstall(
  options: ServerDirOptions & { version?: string } = {},
): Promise<ServerInstallPlan> {
  const installDir = defaultServerInstallDir(options);
  const env = options.env ?? process.env;

  if (options.version?.trim()) {
    const version = parseServerVersion(options.version);
    const downloadUrl = installerScriptUrl(version, env.TC_REPO);
    return {
      installDir,
      source: "download",
      explicitVersion: version,
      downloadUrl,
      scriptArgs: ["--install-dir", installDir, "--version", version],
    };
  }

  const existing = await inspectServerInstall(installDir);
  const scriptPath = path.join(installDir, "app", "install", "full.sh");
  if (existing && (await pathExists(scriptPath))) {
    const scriptArgs = ["--install-dir", installDir];
    const version = validInstalledVersion(existing.version);
    if (version) scriptArgs.push("--version", version);
    return {
      installDir,
      source: "local",
      scriptPath,
      scriptArgs,
      ...(version ? { explicitVersion: version } : {}),
    };
  }

  const downloadUrl = installerScriptUrl("latest", env.TC_REPO);
  return {
    installDir,
    source: "download",
    downloadUrl,
    scriptArgs: ["--install-dir", installDir],
  };
}

export function serverInstallPlanLines(plan: ServerInstallPlan): string[] {
  const lines = [
    "Server install plan:",
    `  Install dir: ${plan.installDir}`,
    plan.source === "local"
      ? `  Installer:   local script ${plan.scriptPath}`
      : `  Installer:   download ${plan.downloadUrl}`,
    `  Arguments:   ${plan.scriptArgs.join(" ")}`,
  ];
  return lines;
}

export async function runServerInstallPlan(
  plan: ServerInstallPlan,
  options: RunServerInstallPlanOptions = {},
): Promise<number> {
  const runner = options.runProcess ?? runServerProcess;
  const env = options.env ?? process.env;

  if (plan.source === "local") {
    if (!plan.scriptPath) throw new Error("Local installer script is missing from the plan");
    return await runner("bash", [plan.scriptPath, ...plan.scriptArgs], { env });
  }

  if (!plan.downloadUrl) throw new Error("Installer download URL is missing from the plan");
  const fetchFn = options.fetchFn ?? fetch;
  let response: Response;
  try {
    response = await fetchFn(plan.downloadUrl, {
      headers: { Accept: "text/plain;q=0.9, */*;q=0.1" },
      redirect: "follow",
    });
  } catch {
    throw new Error(
      `Could not download the TinyCloud installer from ${plan.downloadUrl}. On a server without Node.js, use the curl command in install/README.md`,
    );
  }
  if (!response.ok) {
    throw new Error(
      `Could not download the TinyCloud installer from ${plan.downloadUrl} (HTTP ${response.status})`,
    );
  }

  const scriptText = await response.text();
  if (!scriptText.startsWith("#!")) {
    throw new Error(`Downloaded installer from ${plan.downloadUrl} is not a shell script`);
  }

  const tempDir = await mkdtemp(path.join(tmpdir(), "tinycloud-server-install-"));
  const scriptPath = path.join(tempDir, "full.sh");
  try {
    await writeFile(scriptPath, scriptText, { mode: 0o700 });
    return await runner("bash", [scriptPath, ...plan.scriptArgs], { env });
  } finally {
    await rm(tempDir, { recursive: true, force: true });
  }
}

export function serverStartArgs(options: { build?: boolean | undefined } = {}): string[] {
  return options.build ? ["up", "-d", "--build"] : ["up", "-d"];
}

export function serverStopArgs(options: { timeout?: string | undefined } = {}): string[] {
  if (!options.timeout?.trim()) return ["stop"];
  const timeout = options.timeout.trim();
  if (!/^\d+$/.test(timeout)) {
    throw new Error("--timeout must be a non-negative integer number of seconds");
  }
  return ["stop", "--time", timeout];
}

export function serverRestartArgs(options: { build?: boolean | undefined } = {}): string[] {
  return options.build ? ["up", "-d", "--build"] : ["restart"];
}

export function serverStatusArgs(options: { json?: boolean | undefined } = {}): string[] {
  return options.json ? ["ps", "--format", "json"] : ["ps"];
}

export function serverLogsArgs(
  service: string | undefined,
  options: { follow?: boolean | undefined; tail?: string | undefined } = {},
): string[] {
  const args = ["logs"];
  if (options.follow) args.push("--follow");
  if (options.tail?.trim()) {
    const tail = options.tail.trim();
    if (tail !== "all" && !/^\d+$/.test(tail)) {
      throw new Error("--tail must be a non-negative integer or \"all\"");
    }
    args.push("--tail", tail);
  }
  if (service) {
    if (!SERVICE_PATTERN.test(service)) {
      throw new Error(`Invalid service name "${service}"`);
    }
    args.push(service);
  }
  return args;
}

function validateBackupArgument(value: string, label: string): string {
  const trimmed = value.trim();
  if (!trimmed) throw new Error(`${label} must not be empty`);
  if (/[\0\r\n]/.test(trimmed)) throw new Error(`Invalid ${label}`);
  return trimmed;
}

export function serverBackupArgs(): string[] {
  return ["run", "--rm", "--no-deps", "api", "backup"];
}

export interface ServerRestoreTarget {
  backup?: string | undefined;
  hostBackupPath?: string | undefined;
  remoteKey?: string | undefined;
}

export function serverRestoreRunArgs(target: ServerRestoreTarget = {}): string[] {
  const hasLocal = Boolean(target.backup?.trim() || target.hostBackupPath?.trim());
  const remoteKey =
    target.remoteKey !== undefined
      ? validateBackupArgument(target.remoteKey, "remote backup key")
      : undefined;
  if (remoteKey && hasLocal) {
    throw new Error("Pass either a local backup or --remote, not both");
  }
  if (remoteKey) {
    return ["run", "--rm", "--no-deps", "api", "restore", `--remote=${remoteKey}`];
  }
  if (target.hostBackupPath?.trim()) {
    const hostPath = validateBackupArgument(target.hostBackupPath, "backup path");
    return [
      "run",
      "--rm",
      "--no-deps",
      "--volume",
      `${hostPath}:/restore.dump:ro`,
      "api",
      "restore",
      "/restore.dump",
    ];
  }
  if (target.backup?.trim()) {
    const backup = validateBackupArgument(target.backup, "backup name");
    return ["run", "--rm", "--no-deps", "api", "restore", "--", backup];
  }
  return ["run", "--rm", "--no-deps", "api", "restore"];
}

export async function resolveServerRestoreBackup(
  install: ServerInstall,
  rawBackup: string,
): Promise<{ backup?: string; hostBackupPath?: string }> {
  const value = validateBackupArgument(rawBackup, "backup path");
  const candidates: string[] = [];
  if (path.isAbsolute(value)) {
    candidates.push(path.resolve(value));
  } else {
    candidates.push(path.resolve(value));
    candidates.push(path.resolve(install.installDir, value));
    candidates.push(path.resolve(install.installDir, "backups", value));
  }

  let directoryMatch: string | undefined;
  for (const candidate of candidates) {
    try {
      const info = await stat(candidate);
      if (info.isFile()) return { hostBackupPath: candidate };
      if (info.isDirectory() && directoryMatch === undefined) directoryMatch = candidate;
    } catch {
      // Try the next location; a bare filename may refer to the backup volume.
    }
  }
  if (directoryMatch !== undefined) {
    throw new Error(`Backup path is a directory: ${directoryMatch}`);
  }
  if (
    !path.isAbsolute(value) &&
    !value.includes("/") &&
    !value.includes("\\") &&
    !value.startsWith("-")
  ) {
    return { backup: value };
  }
  throw new Error(`Backup file not found: ${value}`);
}

export interface ServerRestoreOptions extends ComposeRunOptions {
  yes?: boolean | undefined;
  backup?: string | undefined;
  remoteKey?: string | undefined;
}

async function waitForDatabase(
  install: ServerInstall,
  options: ComposeRunOptions,
): Promise<number> {
  return await runServerCompose(install, ["up", "-d", "--wait", "db"], options);
}

export async function runServerBackup(
  install: ServerInstall,
  options: ComposeRunOptions = {},
): Promise<number> {
  const dbCode = await waitForDatabase(install, options);
  if (dbCode !== 0) return dbCode;
  return await runServerCompose(install, serverBackupArgs(), options);
}

export async function runServerRestore(
  install: ServerInstall,
  options: ServerRestoreOptions = {},
): Promise<number> {
  if (!options.yes) {
    throw new Error("Restore overwrites the current database; pass --yes to confirm");
  }
  if (options.backup?.trim() && options.remoteKey?.trim()) {
    throw new Error("Pass either a local backup or --remote, not both");
  }
  let target: ServerRestoreTarget = {};
  if (options.remoteKey !== undefined) {
    target = { remoteKey: options.remoteKey };
  } else if (options.backup?.trim()) {
    target = await resolveServerRestoreBackup(install, options.backup);
  }
  const restoreArgs = serverRestoreRunArgs(target);
  const composeOptions: ComposeRunOptions = {
    ...(options.env ? { env: options.env } : {}),
    ...(options.cwd ? { cwd: options.cwd } : {}),
    ...(options.runProcess ? { runProcess: options.runProcess } : {}),
  };

  const stopCode = await runServerCompose(
    install,
    ["stop", "api", "deployer", "web"],
    composeOptions,
  );

  let restoreCode = stopCode;
  try {
    if (stopCode === 0) {
      const dbCode = await waitForDatabase(install, composeOptions);
      if (dbCode !== 0) {
        restoreCode = dbCode;
      } else {
        restoreCode = await runServerCompose(install, restoreArgs, composeOptions);
      }
    }
  } finally {
    // Bring the app containers back even if stopping partially failed or the
    // restore failed, so a failed restore never leaves the instance down.
    const startCode = await runServerCompose(
      install,
      ["up", "-d", "api", "deployer", "web"],
      composeOptions,
    );
    if (restoreCode === 0 && startCode !== 0) restoreCode = startCode;
  }
  return restoreCode;
}
