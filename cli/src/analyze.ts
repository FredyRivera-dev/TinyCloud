import path from "node:path";
import { readFile, realpath, stat } from "node:fs/promises";
import {
  CONFIG_FILENAME,
  TinyCloudConfigSchema,
  type ResourcesConfig,
  type TinyCloudConfig,
} from "./schema.js";
import {
  describeHostPorts,
  findComposeFile,
  readComposeDocument,
  type ComposeBuild,
  type ComposeDocument,
  type ComposeService,
} from "./compose.js";
import {
  analyzeEnvironment,
  findUnescapedHashes,
  type EnvironmentAnalysis,
} from "./env.js";
import { resolveComposeDocument } from "./system.js";
import {
  configPathFor,
  formatIssues,
  isInside,
  isSafeRelativePath,
  pathExists,
  toPosixPath,
} from "./utils.js";

export interface AnalyzeOptions {
  resolve?: boolean;
}

export type DiagnosticLevel = "error" | "warning" | "info";

export interface Diagnostic {
  level: DiagnosticLevel;
  code: string;
  message: string;
  path?: string;
}

export interface PlanBuild {
  context: string;
  dockerfile: string;
  dockerfileInline: boolean;
  target: string | undefined;
  external: boolean;
}

export interface PlanVolume {
  name: string;
  size: string;
  backup: boolean;
  declared: boolean;
  mounted: boolean;
}

export interface PlanService {
  name: string;
  managed: boolean;
  type: "app" | "database" | "unmanaged";
  engine: string | undefined;
  image: string | undefined;
  build: PlanBuild | undefined;
  expose: { domain: string; port: number }[];
  ports: number[];
  publishedPorts: number[];
  randomHostPorts: number[];
  publishesHostPorts: boolean;
  resources: ResourcesConfig | undefined;
  volumes: PlanVolume[];
  namedVolumes: string[];
  bindMounts: string[];
  anonymousVolumes: string[];
  envFiles: string[];
  profiles: string[];
  restart: string | undefined;
  oneShot: boolean;
  extendsFrom: string | undefined;
}

export interface ProjectAnalysis {
  root: string;
  configPath: string;
  composePath: string | undefined;
  config: TinyCloudConfig | undefined;
  plan: PlanService[];
  environment: EnvironmentAnalysis;
  diagnostics: Diagnostic[];
  errors: Diagnostic[];
  warnings: Diagnostic[];
  info: Diagnostic[];
  valid: boolean;
}

function diagnostic(
  level: DiagnosticLevel,
  code: string,
  message: string,
  location?: string,
): Diagnostic {
  const value: Diagnostic = { level, code, message };
  if (location !== undefined) value.path = location;
  return value;
}

function push(
  diagnostics: Diagnostic[],
  level: DiagnosticLevel,
  code: string,
  message: string,
  location?: string,
): void {
  diagnostics.push(diagnostic(level, code, message, location));
}

function isRemoteContext(value: string): boolean {
  return value.includes("://") || value.startsWith("git@");
}

async function realPathIfExists(value: string): Promise<string | undefined> {
  try {
    return await realpath(value);
  } catch {
    return undefined;
  }
}

function hasFileReferences(value: unknown): boolean {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return false;
  for (const entry of Object.values(value)) {
    if (typeof entry !== "object" || entry === null || Array.isArray(entry)) continue;
    if (typeof (entry as Record<string, unknown>).file === "string") return true;
  }
  return false;
}

async function inspectBuild(
  root: string,
  realRoot: string,
  composeDir: string,
  serviceName: string,
  build: ComposeBuild,
  diagnostics: Diagnostic[],
): Promise<PlanBuild> {
  const location = `compose.services.${serviceName}.build`;
  const remote = isRemoteContext(build.context.trim());
  let contextAbsolute: string | undefined;

  if (remote) {
    push(
      diagnostics,
      "error",
      "build.external",
      `${serviceName}: build context "${build.context}" is external. TinyCloud builds from the linked repository, so the context must be a path inside it.`,
      location,
    );
  } else if (!isSafeRelativePath(build.context)) {
    push(
      diagnostics,
      "error",
      "build.path",
      `${serviceName}: build context "${build.context}" must be a relative path inside the repository.`,
      location,
    );
  } else {
    contextAbsolute = path.resolve(composeDir, build.context);
    if (!isInside(root, contextAbsolute)) {
      push(
        diagnostics,
        "error",
        "build.outside",
        `${serviceName}: build context "${build.context}" is outside the repository.`,
        location,
      );
      contextAbsolute = undefined;
    } else if (!(await pathExists(contextAbsolute))) {
      push(
        diagnostics,
        "error",
        "build.missing",
        `${serviceName}: build context "${build.context}" does not exist.`,
        location,
      );
      contextAbsolute = undefined;
    } else {
      const info = await stat(contextAbsolute).catch(() => undefined);
      if (info === undefined || !info.isDirectory()) {
        push(
          diagnostics,
          "error",
          "build.not_directory",
          `${serviceName}: build context "${build.context}" is not a directory.`,
          location,
        );
        contextAbsolute = undefined;
      } else {
        const realContext = await realPathIfExists(contextAbsolute);
        if (realContext !== undefined && !isInside(realRoot, realContext)) {
          push(
            diagnostics,
            "error",
            "build.symlink",
            `${serviceName}: build context "${build.context}" resolves outside the repository.`,
            location,
          );
          contextAbsolute = undefined;
        }
      }
    }
  }

  if (!build.dockerfileInline && contextAbsolute !== undefined) {
    if (!isSafeRelativePath(build.dockerfile)) {
      push(
        diagnostics,
        "error",
        "build.dockerfile_path",
        `${serviceName}: Dockerfile path "${build.dockerfile}" must be relative.`,
        location,
      );
    } else {
      const dockerfile = path.resolve(contextAbsolute, build.dockerfile);
      if (!isInside(root, dockerfile)) {
        push(
          diagnostics,
          "error",
          "build.dockerfile_outside",
          `${serviceName}: Dockerfile "${build.dockerfile}" is outside the repository.`,
          location,
        );
      } else if (!(await pathExists(dockerfile))) {
        push(
          diagnostics,
          "error",
          "build.dockerfile_missing",
          `${serviceName}: Dockerfile "${build.dockerfile}" does not exist.`,
          location,
        );
      } else {
        const realDockerfile = await realPathIfExists(dockerfile);
        if (realDockerfile !== undefined && !isInside(realRoot, realDockerfile)) {
          push(
            diagnostics,
            "error",
            "build.dockerfile_symlink",
            `${serviceName}: Dockerfile "${build.dockerfile}" resolves outside the repository.`,
            location,
          );
        }
      }
    }
  }

  if (build.hasSsh) {
    push(
      diagnostics,
      "warning",
      "build.ssh",
      `${serviceName}: build.ssh needs an SSH agent on the build host and is not supported by TinyCloud.`,
      location,
    );
  }
  if (build.hasSecrets) {
    push(
      diagnostics,
      "warning",
      "build.secrets",
      `${serviceName}: build secrets must exist on the build host before deployment.`,
      location,
    );
  }
  if (build.platforms.length > 0) {
    push(
      diagnostics,
      "warning",
      "build.platform",
      `${serviceName}: build requests platform(s) ${build.platforms.join(", ")}. Host builds produce the deployment host platform unless Buildx is configured.`,
      location,
    );
  }
  for (const additional of build.additionalContexts) {
    if (additional.startsWith("service:")) {
      push(
        diagnostics,
        "warning",
        "build.additional_context_service",
        `${serviceName}: additional build context "${additional}" refers to another service. Compose resolves it during the build; the CLI cannot verify it.`,
        location,
      );
      continue;
    }
    if (isRemoteContext(additional)) {
      push(
        diagnostics,
        "warning",
        "build.additional_context_remote",
        `${serviceName}: additional build context "${additional}" is external and needs network access during the build.`,
        location,
      );
      continue;
    }
    if (!isSafeRelativePath(additional)) {
      push(
        diagnostics,
        "warning",
        "build.additional_context_path",
        `${serviceName}: additional build context "${additional}" must be relative to the compose file.`,
        location,
      );
      continue;
    }
    const absolute = path.resolve(composeDir, additional);
    if (!isInside(root, absolute) || !(await pathExists(absolute))) {
      push(
        diagnostics,
        "warning",
        "build.additional_context_missing",
        `${serviceName}: additional build context "${additional}" is missing or outside the repository.`,
        location,
      );
    }
  }

  return {
    context: build.context,
    dockerfile: build.dockerfile,
    dockerfileInline: build.dockerfileInline,
    target: build.target,
    external: remote,
  };
}

function planFromConfig(
  name: string,
  config: TinyCloudConfig,
  composeService: ComposeService | undefined,
  composeDocument: ComposeDocument,
  build: PlanBuild | undefined,
  diagnostics: Diagnostic[],
  volumeOwner: Map<string, string>,
  configuredVolumeNames: Set<string>,
): PlanService {
  const service = config.services[name];
  if (service === undefined) {
    throw new Error(`missing config service ${name}`);
  }

  const volumes: PlanVolume[] = [];
  const configuredVolumes = service.volumes ?? {};
  for (const [volumeName, policy] of Object.entries(configuredVolumes)) {
    const definition = composeDocument.volumes[volumeName];
    const mounted = composeService?.volumes.includes(volumeName) ?? false;
    const declared = definition !== undefined;
    volumes.push({
      name: volumeName,
      size: policy.size,
      backup: policy.backup === true,
      declared,
      mounted,
    });

    const location = `services.${name}.volumes.${volumeName}`;
    if (!declared) {
      push(
        diagnostics,
        composeDocument.include ? "warning" : "error",
        composeDocument.include ? "volume.not_declared_include" : "volume.not_declared",
        composeDocument.include
          ? `${name}: volume "${volumeName}" is not in the top-level compose file. include is not expanded, so this cannot be verified.`
          : `${name}: volume "${volumeName}" is not a top-level named volume in the compose file.`,
        location,
      );
    }
    if (composeService !== undefined && !mounted) {
      push(
        diagnostics,
        "error",
        "volume.not_mounted",
        `${name}: volume "${volumeName}" is declared but not mounted by the service.`,
        location,
      );
    }
    const owner = volumeOwner.get(volumeName);
    if (owner !== undefined && owner !== name) {
      push(
        diagnostics,
        "error",
        "volume.shared",
        `${name}: volume "${volumeName}" is already declared under ${owner}. Declare a shared volume once.`,
        location,
      );
    } else {
      volumeOwner.set(volumeName, name);
    }
  }

  if (composeService !== undefined) {
    for (const volumeName of composeService.volumes) {
      if (!configuredVolumeNames.has(volumeName)) {
        push(
          diagnostics,
          "warning",
          "volume.no_policy",
          `${name}: volume "${volumeName}" is mounted but has no size or backup policy.`,
          `services.${name}.volumes`,
        );
      }
    }
  }

  return {
    name,
    managed: true,
    type: service.type,
    engine: service.type === "database" ? service.engine : undefined,
    image: composeService?.image,
    build,
    expose: service.type === "app" ? service.expose : [],
    ports: composeService?.ports ?? [],
    publishedPorts: composeService?.publishedPorts ?? [],
    randomHostPorts: composeService?.randomHostPorts ?? [],
    publishesHostPorts: composeService?.publishesHostPorts ?? false,
    resources: service.resources,
    volumes,
    namedVolumes: composeService?.volumes ?? [],
    bindMounts:
      composeService?.mounts
        .filter((mount) => mount.kind === "bind")
        .map((mount) => `${mount.source ?? "(unknown)"}:${mount.target ?? "(unknown)"}`) ?? [],
    anonymousVolumes:
      composeService?.mounts
        .filter((mount) => mount.kind === "anonymous")
        .map((mount) => mount.target ?? "(unknown)") ?? [],
    envFiles: composeService?.envFiles.map((file) => file.path) ?? [],
    profiles: composeService?.profiles ?? [],
    restart: composeService?.restart,
    oneShot: composeService?.oneShot ?? false,
    extendsFrom: composeService?.extendsFrom,
  };
}

function planUnmanaged(
  name: string,
  composeService: ComposeService,
  build: PlanBuild | undefined,
): PlanService {
  return {
    name,
    managed: false,
    type: "unmanaged",
    engine: composeService.engine,
    image: composeService.image,
    build,
    expose: [],
    ports: composeService.ports,
    publishedPorts: composeService.publishedPorts,
    randomHostPorts: composeService.randomHostPorts,
    publishesHostPorts: composeService.publishesHostPorts,
    resources: undefined,
    volumes: [],
    namedVolumes: composeService.volumes,
    bindMounts: composeService.mounts
      .filter((mount) => mount.kind === "bind")
      .map((mount) => `${mount.source ?? "(unknown)"}:${mount.target ?? "(unknown)"}`),
    anonymousVolumes: composeService.mounts
      .filter((mount) => mount.kind === "anonymous")
      .map((mount) => mount.target ?? "(unknown)"),
    envFiles: composeService.envFiles.map((file) => file.path),
    profiles: composeService.profiles,
    restart: composeService.restart,
    oneShot: composeService.oneShot,
    extendsFrom: composeService.extendsFrom,
  };
}

function inspectServiceSecurity(
  name: string,
  managed: boolean,
  service: ComposeService,
  diagnostics: Diagnostic[],
): void {
  const location = `compose.services.${name}`;
  if (service.containerName !== undefined) {
    push(
      diagnostics,
      "warning",
      "service.container_name",
      `${name}: container_name "${service.containerName}" can collide with another deployment. TinyCloud controls container names.`,
      `${location}.container_name`,
    );
  }
  if (service.privileged) {
    push(
      diagnostics,
      "warning",
      "service.privileged",
      `${name}: privileged mode gives the container host-level access.`,
      `${location}.privileged`,
    );
  }
  if (service.networkMode !== undefined) {
    push(
      diagnostics,
      "warning",
      "service.network_mode",
      `${name}: network_mode "${service.networkMode}" bypasses the deployment network and ingress.`,
      `${location}.network_mode`,
    );
  }
  if (service.pid !== undefined) {
    push(
      diagnostics,
      "warning",
      "service.pid",
      `${name}: pid mode "${service.pid}" exposes host processes.`,
      `${location}.pid`,
    );
  }
  if (service.ipc !== undefined) {
    push(
      diagnostics,
      "warning",
      "service.ipc",
      `${name}: ipc mode "${service.ipc}" shares host inter-process communication.`,
      `${location}.ipc`,
    );
  }
  if (service.deviceCount > 0) {
    push(
      diagnostics,
      "warning",
      "service.devices",
      `${name}: host devices are exposed to the container.`,
      `${location}.devices`,
    );
  }
  if (service.capAddCount > 0) {
    push(
      diagnostics,
      "warning",
      "service.cap_add",
      `${name}: added Linux capabilities may allow host-level access.`,
      `${location}.cap_add`,
    );
  }
  if (managed && service.profiles.length > 0) {
    push(
      diagnostics,
      "warning",
      "service.profiles",
      `${name}: the service belongs to profile(s) ${service.profiles.join(", ")}. TinyCloud does not activate Compose profiles yet.`,
      `${location}.profiles`,
    );
  }
  for (const mount of service.mounts) {
    if (mount.kind === "bind") {
      push(
        diagnostics,
        "error",
        "service.bind_mount",
        `${name}: bind mount "${mount.source ?? "(unknown)"}" is a host path. Only named volumes and tmpfs are allowed. Use a named volume and copy the data into it.`,
        `${location}.volumes`,
      );
    } else if (mount.kind === "anonymous") {
      push(
        diagnostics,
        "error",
        "service.anonymous_volume",
        `${name}: anonymous volume "${mount.target ?? "(unknown)"}" is not allowed. Use a named volume so TinyCloud can manage its size and backup.`,
        `${location}.volumes`,
      );
    } else if (mount.kind === "other") {
      push(
        diagnostics,
        "error",
        "service.unknown_mount",
        `${name}: mount "${mount.source ?? "(unknown)"}" is not a declared named volume. Only named volumes and tmpfs are allowed.`,
        `${location}.volumes`,
      );
    }
  }
}

export async function analyzeProject(
  rootDir: string,
  options: AnalyzeOptions = {},
): Promise<ProjectAnalysis> {
  const root = path.resolve(rootDir);
  const configPath = configPathFor(root);
  const diagnostics: Diagnostic[] = [];
  const plan: PlanService[] = [];
  const emptyEnvironment: EnvironmentAnalysis = { requirements: [], files: [] };

  const finish = (config: TinyCloudConfig | undefined, composePath: string | undefined, environment: EnvironmentAnalysis): ProjectAnalysis => {
    const errors = diagnostics.filter((entry) => entry.level === "error");
    const warnings = diagnostics.filter((entry) => entry.level === "warning");
    const info = diagnostics.filter((entry) => entry.level === "info");
    return {
      root,
      configPath,
      composePath,
      config,
      plan,
      environment,
      diagnostics,
      errors,
      warnings,
      info,
      valid: errors.length === 0,
    };
  };

  if (!(await pathExists(configPath))) {
    push(
      diagnostics,
      "error",
      "config.missing",
      `${CONFIG_FILENAME} not found in ${root}. Run "tinycloud init".`,
    );
    return finish(undefined, undefined, emptyEnvironment);
  }

  let parsedJson: unknown;
  try {
    parsedJson = JSON.parse(await readFile(configPath, "utf8"));
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error);
    push(diagnostics, "error", "config.json", `Invalid ${CONFIG_FILENAME}: ${reason}`);
    return finish(undefined, undefined, emptyEnvironment);
  }

  const parsed = TinyCloudConfigSchema.safeParse(parsedJson);
  if (!parsed.success) {
    push(
      diagnostics,
      "error",
      "config.schema",
      `Invalid ${CONFIG_FILENAME}: ${formatIssues(parsed.error.issues)}`,
    );
    return finish(undefined, undefined, emptyEnvironment);
  }
  const rawConfig =
    typeof parsedJson === "object" && parsedJson !== null && !Array.isArray(parsedJson)
      ? (parsedJson as Record<string, unknown>)
      : undefined;
  const composeSpecified =
    rawConfig !== undefined && Object.prototype.hasOwnProperty.call(rawConfig, "compose");
  const detectedCompose = composeSpecified ? undefined : await findComposeFile(root);
  const config: TinyCloudConfig = {
    ...parsed.data,
    compose: detectedCompose ?? parsed.data.compose,
  };

  if (!isSafeRelativePath(config.compose)) {
    push(
      diagnostics,
      "error",
      "compose.path",
      `"${config.compose}" must be a relative path inside the repository.`,
      "compose",
    );
    return finish(config, undefined, emptyEnvironment);
  }

  const composeAbsolute = path.resolve(root, config.compose);
  if (!isInside(root, composeAbsolute)) {
    push(
      diagnostics,
      "error",
      "compose.outside",
      `"${config.compose}" is outside the repository.`,
      "compose",
    );
    return finish(config, undefined, emptyEnvironment);
  }
  if (!(await pathExists(composeAbsolute))) {
    push(
      diagnostics,
      "error",
      "compose.missing",
      `"${config.compose}" does not exist.`,
      "compose",
    );
    return finish(config, undefined, emptyEnvironment);
  }
  const composeInfo = await stat(composeAbsolute).catch(() => undefined);
  if (composeInfo === undefined || !composeInfo.isFile()) {
    push(
      diagnostics,
      "error",
      "compose.not_file",
      `"${config.compose}" is not a file.`,
      "compose",
    );
    return finish(config, undefined, emptyEnvironment);
  }

  const realRoot = (await realPathIfExists(root)) ?? root;
  const realCompose = await realPathIfExists(composeAbsolute);
  if (realCompose === undefined || !isInside(realRoot, realCompose)) {
    push(
      diagnostics,
      "error",
      "compose.symlink",
      `"${config.compose}" resolves outside the repository.`,
      "compose",
    );
    return finish(config, undefined, emptyEnvironment);
  }

  let rawDocument: ComposeDocument;
  try {
    rawDocument = await readComposeDocument(composeAbsolute);
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error);
    push(diagnostics, "error", "compose.parse", `could not read ${config.compose}: ${reason}`);
    return finish(config, undefined, emptyEnvironment);
  }

  let document = rawDocument;
  let composeDir = path.dirname(composeAbsolute);
  let resolvedModel = false;

  if (options.resolve === true) {
    const resolution = await resolveComposeDocument(root, config.compose);
    if (resolution.status === "resolved" && resolution.document !== undefined) {
      document = resolution.document;
      composeDir = root;
      resolvedModel = true;
      push(
        diagnostics,
        "info",
        "compose.resolved",
        `compose: ${resolution.detail}. include, extends, profiles and override files are applied.`,
        "compose",
      );
    } else if (resolution.status === "unavailable") {
      push(
        diagnostics,
        "warning",
        "compose.resolve_unavailable",
        `compose: ${resolution.detail}. Falling back to static parsing; include, extends and profiles cannot be verified.`,
        "compose",
      );
    } else {
      push(
        diagnostics,
        "error",
        "compose.resolve_failed",
        `compose: ${resolution.detail}`,
        "compose",
      );
    }
  }

  for (const location of findUnescapedHashes(rawDocument.raw)) {
    push(
      diagnostics,
      "error",
      "environment.unescaped_hash",
      `password hash contains an unescaped "$". Escape every literal "$" as "$$", or pass the hash through a TinyCloud environment variable.`,
      location,
    );
  }

  const composePath = toPosixPath(path.relative(root, composeAbsolute));

  if (!resolvedModel && document.name !== undefined) {
    push(
      diagnostics,
      "warning",
      "compose.project_name",
      `compose: top-level name "${document.name}" overrides the deployment project name. TinyCloud assigns its own name.`,
      "compose.name",
    );
  }
  if (document.include) {
    push(
      diagnostics,
      "warning",
      "compose.include",
      "compose: include is not expanded by the CLI, so service and volume checks may be incomplete.",
      "compose.include",
    );
  }
  for (const [name, definition] of Object.entries(document.volumes)) {
    const location = `compose.volumes.${name}`;
    if (definition.external) {
      push(
        diagnostics,
        "error",
        "compose.volume_external",
        `external volumes are not supported. Declare a named volume managed by TinyCloud instead.`,
        location,
      );
    }
    if (definition.driver !== undefined && definition.driver !== "local") {
      push(
        diagnostics,
        "error",
        "compose.volume_driver",
        `volume driver "${definition.driver}" is not supported. Only named volumes with the local driver are allowed.`,
        location,
      );
    }
    if (definition.driverOpts !== undefined) {
      const device =
        typeof definition.driverOpts.device === "string"
          ? definition.driverOpts.device
          : undefined;
      const detail =
        device !== undefined
          ? `this named volume is a host path volume in disguise: driver_opts.device is "${device}"`
          : "this named volume sets driver_opts, so it is a custom volume and not a TinyCloud named volume";
      push(
        diagnostics,
        "error",
        "compose.volume_driver_opts",
        `${detail}. Host paths and custom volume options are not allowed. Use a named volume without driver_opts and copy the existing data into it.`,
        location,
      );
    }
    if (!resolvedModel && definition.name !== undefined) {
      push(
        diagnostics,
        "warning",
        "compose.volume_name",
        `compose.volumes.${name}: fixed name "${definition.name}" can collide across projects.`,
      );
    }
  }
  for (const [name, definition] of Object.entries(document.networks)) {
    if (definition.external) {
      push(
        diagnostics,
        "warning",
        "compose.network_external",
        `compose.networks.${name}: external network is shared outside the deployment.`,
      );
    }
    if (definition.hasSubnet) {
      push(
        diagnostics,
        "warning",
        "compose.network_subnet",
        `compose.networks.${name}: fixed IPAM subnet can collide with another project.`,
      );
    }
    if (!resolvedModel && definition.name !== undefined) {
      push(
        diagnostics,
        "warning",
        "compose.network_name",
        `compose.networks.${name}: fixed name "${definition.name}" can collide across projects.`,
      );
    }
  }
  if (hasFileReferences(rawDocument.raw.secrets)) {
    push(
      diagnostics,
      "warning",
      "compose.secrets",
      "compose.secrets: secret files must exist on the deployment host. TinyCloud does not create them yet.",
    );
  }
  if (hasFileReferences(rawDocument.raw.configs)) {
    push(
      diagnostics,
      "warning",
      "compose.configs",
      "compose.configs: config files must exist on the deployment host. TinyCloud does not create them yet. Inline content does not need a file.",
    );
  }

  const composeByName = new Map(document.services.map((service) => [service.name, service]));
  const configuredNames = new Set(Object.keys(config.services));
  const configuredVolumeNames = new Set<string>();
  for (const service of Object.values(config.services)) {
    for (const volumeName of Object.keys(service.volumes ?? {})) {
      configuredVolumeNames.add(volumeName);
    }
  }
  const volumeOwner = new Map<string, string>();

  for (const [name, service] of Object.entries(config.services)) {
    const composeService = composeByName.get(name);
    const location = `services.${name}`;
    if (composeService === undefined) {
      push(
        diagnostics,
        document.include ? "warning" : "error",
        document.include ? "service.missing_include" : "service.missing",
        document.include
          ? `${name}: not found in the top-level compose file. include is not expanded, so this cannot be verified.`
          : `${name}: not found in ${composePath}.`,
        location,
      );
    }

    let build: PlanBuild | undefined;
    if (composeService?.build !== undefined) {
      build = await inspectBuild(root, realRoot, composeDir, name, composeService.build, diagnostics);
    }

    if (composeService !== undefined) {
      if (
        composeService.image === undefined &&
        composeService.build === undefined &&
        composeService.extendsFrom === undefined
      ) {
        push(
          diagnostics,
          "error",
          "service.source",
          `${name}: the compose service has neither image nor build.`,
          `compose.services.${name}`,
        );
      } else if (composeService.build !== undefined) {
        push(
          diagnostics,
          "info",
          "service.build",
          `${name}: will be built on the host from ${composeService.build.context}.`,
          `compose.services.${name}.build`,
        );
      } else if (composeService.image !== undefined) {
        push(
          diagnostics,
          "info",
          "service.pull",
          `${name}: will use image ${composeService.image}.`,
          `compose.services.${name}.image`,
        );
      }

      if (composeService.publishesHostPorts) {
        const ports = describeHostPorts(composeService);
        if (service.type === "database") {
          push(
            diagnostics,
            "error",
            "service.database_ports",
            `${name}: ${ports} are published to the host. Databases must stay internal. Remove ports and use a service-to-service connection.`,
            `compose.services.${name}.ports`,
          );
        } else {
          push(
            diagnostics,
            "warning",
            "service.host_ports",
            `${name}: ${ports} are published to the host. TinyCloud ignores host ports and only routes expose through the tunnel.`,
            `compose.services.${name}.ports`,
          );
        }
      }

      if (composeService.extendsFrom !== undefined) {
        push(
          diagnostics,
          "warning",
          "service.extends",
          `${name}: extends "${composeService.extendsFrom}" is not expanded by the CLI. Fields inherited from another service are not checked.`,
          `compose.services.${name}.extends`,
        );
      }
      if (composeService.oneShot) {
        push(
          diagnostics,
          "info",
          "service.one_shot",
          `${name}: restart is disabled, so this may be a one-shot migration or job. The deployer must check its exit code separately.`,
          `compose.services.${name}`,
        );
      }

      if (service.type === "database") {
        if (composeService.engine !== undefined && composeService.engine !== service.engine) {
          push(
            diagnostics,
            "error",
            "service.engine_mismatch",
            `${name}: configured engine "${service.engine}" does not match the detected image engine "${composeService.engine}".`,
            `services.${name}.engine`,
          );
        }
        if (composeService.engine === undefined) {
          push(
            diagnostics,
            "warning",
            "service.engine_unknown",
            `${name}: the image does not look like a supported database engine. TinyCloud cannot verify backups for it.`,
            `services.${name}.engine`,
          );
        }
      } else {
        if (composeService.engine !== undefined) {
          push(
            diagnostics,
            "warning",
            "service.database_as_app",
            `${name}: the image looks like a ${composeService.engine} database but is configured as an app.`,
            location,
          );
        }
        if (composeService.isInfra) {
          push(
            diagnostics,
            "warning",
            "service.infra_as_app",
            `${name}: the image looks like an ingress or infrastructure sidecar. TinyCloud manages ingress itself.`,
            location,
          );
        }
      }

      inspectServiceSecurity(name, true, composeService, diagnostics);
    }

    plan.push(
      planFromConfig(
        name,
        config,
        composeService,
        document,
        build,
        diagnostics,
        volumeOwner,
        configuredVolumeNames,
      ),
    );
  }

  for (const composeService of document.services) {
    if (configuredNames.has(composeService.name)) continue;
    let build: PlanBuild | undefined;
    if (composeService.build !== undefined) {
      build = await inspectBuild(
        root,
        realRoot,
        composeDir,
        composeService.name,
        composeService.build,
        diagnostics,
      );
    }
    if (
      composeService.image === undefined &&
      composeService.build === undefined &&
      composeService.extendsFrom === undefined
    ) {
      push(
        diagnostics,
        "error",
        "service.source",
        `${composeService.name}: the compose service has neither image nor build.`,
        `compose.services.${composeService.name}`,
      );
    }
    if (composeService.publishesHostPorts) {
      const ports = describeHostPorts(composeService);
      if (composeService.engine !== undefined) {
        push(
          diagnostics,
          "error",
          "service.database_ports",
          `${composeService.name}: ${ports} are published to the host. Databases must stay internal.`,
          `compose.services.${composeService.name}.ports`,
        );
      } else {
        push(
          diagnostics,
          "warning",
          "service.host_ports",
          `${composeService.name}: ${ports} are published to the host. TinyCloud ignores host ports.`,
          `compose.services.${composeService.name}.ports`,
        );
      }
    }
    if (composeService.extendsFrom !== undefined) {
      push(
        diagnostics,
        "warning",
        "service.extends",
        `${composeService.name}: extends "${composeService.extendsFrom}" is not expanded by the CLI. Fields inherited from another service are not checked.`,
        `compose.services.${composeService.name}.extends`,
      );
    }
    if (composeService.oneShot) {
      push(
        diagnostics,
        "info",
        "service.one_shot",
        `${composeService.name}: restart is disabled, so this may be a one-shot migration or job. The deployer must check its exit code separately.`,
        `compose.services.${composeService.name}`,
      );
    }
    inspectServiceSecurity(composeService.name, false, composeService, diagnostics);
    plan.push(planUnmanaged(composeService.name, composeService, build));
    push(
      diagnostics,
      "info",
      "service.unmanaged",
      `${composeService.name}: not described in ${CONFIG_FILENAME}. TinyCloud will not classify it, but Compose still runs it.`,
      `compose.services.${composeService.name}`,
    );
  }

  // Variable references and hash diagnostics come from the raw compose file.
  // Compose resolution can drop configs content and may reinterpret escaped
  // dollars, so the raw file is the stable source for required names. Resolved
  // services are still used to find env_file entries and pass-through names.
  const environment = await analyzeEnvironment(
    rawDocument.raw,
    document.services,
    root,
    composeDir,
  );

  for (const file of environment.files) {
    const location =
      file.service !== undefined
        ? `compose.services.${file.service}.env_file`
        : "compose.env_file";
    if (!file.exists) {
      push(
        diagnostics,
        file.required ? "error" : "warning",
        "environment.file_missing",
        `${file.path}: env_file does not exist${file.required ? "" : " (optional)"}.`,
        location,
      );
    } else if (!file.insideRepository) {
      push(
        diagnostics,
        "warning",
        "environment.file_outside",
        `${file.path}: env_file is outside the repository and will not be available from a GitHub checkout.`,
        location,
      );
    }
  }

  for (const requirement of environment.requirements) {
    if (!requirement.required || requirement.providedBy.length > 0) continue;
    const examples = requirement.referencedBy.slice(0, 3).join(", ");
    const suffix = requirement.referencedBy.length > 3 ? " and others" : "";
    push(
      diagnostics,
      "warning",
      "environment.missing",
      `${requirement.name}: required by ${examples}${suffix}. Define it in the TinyCloud UI.`,
      "environment",
    );
  }

  return finish(config, composePath, environment);
}
