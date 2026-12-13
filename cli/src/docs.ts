import * as z from "zod";
import {
  CONFIG_FILENAME,
  CONFIG_VERSION,
  DATABASE_ENGINES,
  DEFAULT_COMPOSE_FILE,
  TinyCloudConfigSchema,
} from "./schema.js";

export const DOC_FORMATS = ["text", "json-schema", "example"] as const;
export type DocFormat = (typeof DOC_FORMATS)[number];

function buildExample() {
  return TinyCloudConfigSchema.parse({
    version: CONFIG_VERSION,
    compose: DEFAULT_COMPOSE_FILE,
    services: {
      web: {
        type: "app",
        expose: [{ domain: "app.example.com", port: 3000 }],
        resources: { cpu: 0.5, memory: "512MiB", storage: "1GiB" },
        volumes: { uploads: { size: "5GiB" } },
      },
      db: {
        type: "database",
        engine: "postgres",
        resources: { cpu: 1, memory: "1GiB" },
        volumes: { pgdata: { size: "10GiB", backup: true } },
      },
      cache: {
        type: "database",
        engine: "redis",
        resources: { cpu: 0.25, memory: "256MiB" },
      },
    },
  });
}

function textDoc(): string {
  const example = JSON.stringify(buildExample(), null, 2);
  return `${CONFIG_FILENAME} REFERENCE

PURPOSE
  ${CONFIG_FILENAME} lives at the repository root next to a Docker Compose file.
  It tells TinyCloud which compose services are web apps to expose on a domain,
  which ones are databases, and what resources and persistent volumes they use.
  Use "tinycloud validate" to cross-check it with the compose file, "tinycloud
  inspect" to see the resolved plan, "tinycloud env" to list the variables the
  TinyCloud UI must provide and "tinycloud diff" to review changes against a
  previous deployment. "tinycloud doctor" checks the host and Docker.

TOP-LEVEL FIELDS
  version   number, 1 or 2. Optional, defaults to ${CONFIG_VERSION}.
            Version 1 is legacy and does not accept resources or volumes.
  compose   string, path to the compose file. When omitted, the first default
            file found is used, in the same order as Compose: compose.yaml,
            compose.yml, docker-compose.yml, docker-compose.yaml. If none
            exists, the value is docker-compose.yml.
  services  object. Keys are compose service names. Default {}.
  $schema   string, optional, only for editor autocompletion.

  Unknown keys are rejected at every level.

SERVICE TYPES
  app
    type    "app"
    expose  array of { domain, port }. Optional, defaults to [].
            Omit it for apps that do not need a public URL.
      domain  lowercase hostname, for example app.example.com
      port    integer 1-65535, the port the container listens on
    resources  optional. See COMMON FIELDS.
    volumes    optional. See COMMON FIELDS.

  database
    type    "database"
    engine  one of: ${DATABASE_ENGINES.join(", ")}
            PostgreSQL is the primary target. The other engines are accepted
            for compatibility with existing compose stacks.
    resources  optional. See COMMON FIELDS.
    volumes    optional. See COMMON FIELDS.

DATABASES ARE PRIVATE
  database services are internal. They do not accept expose, and TinyCloud does
  not create a public hostname or tunnel route for them. Writing expose in a
  database is rejected. Other compose services reach them by service name and
  container port, for example postgres:5432. Do not publish database ports in
  the compose file.

  Cloudflare public hostnames carry HTTP and HTTPS, including WebSockets. They
  do not publish arbitrary raw TCP. For remote access, run an admin UI as an
  app (Adminer, pgAdmin, Mongo Express, RedisInsight) and protect it, or use a
  private tunnel or VPN. Public raw TCP would require Spectrum, which TinyCloud
  does not support.

DEPLOYMENT CONTRACT
  - Deployments are triggered from GitHub changes. TinyCloud checks out the
    linked repository and branch and builds on the host.
  - Compose is the source of truth for images, build definitions, environment,
    healthchecks, depends_on and networks.
  - Services with build are built with docker compose build before start. The
    build context and Dockerfile must stay inside the repository.
  - No host ports. ports is ignored for public access. expose is the only
    public route and it goes through the Cloudflare tunnel. Databases never
    publish ports.
  - Environment values are defined in the TinyCloud UI, not in this file. Run
    "tinycloud env" to list the required names. It detects \${VAR} references,
    pass-through names, .env and env_file entries.
  - Named volumes are the only persistent volumes with size and backup policy.
    Bind mounts and anonymous volumes are reported by "tinycloud validate".
  - Services with restart disabled are flagged as one-shot. The deployer must
    check the exit code of migrations and jobs separately.
  - This file does not control the GitHub trigger, the build host or the
    tunnel. It only describes the services and their policies.

COMMON FIELDS (VERSION 2)
  resources
    object, optional. Explicit limits for the service container.
      cpu      number greater than 0, for example 0.5
      memory   string like 512MiB or 1GiB
      storage  string like 1GiB. Ephemeral disk, not a named volume.
    Omit a field to leave it undefined; TinyCloud may apply a default.
    At least one field is required when resources is present.

  volumes
    object, optional. Persistent named volumes mounted by the service.
    Keys are named volumes declared in the compose file.
    Each value is:
      size    string like 10GiB, required, greater than 0
      backup  boolean, optional, default false
    Only volumes mounted by this service belong here. A volume shared by
    several services is declared once, under one of them.

RULES ENFORCED BY THE SCHEMA
  - version 1 cannot use resources or volumes.
  - database services cannot use expose. They are internal-only.
  - resources and volumes must not be empty objects.
  - Size values use B, KiB, MiB, GiB or TiB, for example 512MiB.
  - Service and volume keys use letters, digits, "_", "." and "-", and start
    with a letter or digit.
  - A domain can appear only once per file.
  - Domains are lowercase.

NOT ENFORCED BY THE SCHEMA (checked by validate or TinyCloud when possible)
  - Each service key must match a service name in the compose file.
  - Each volume key must be a top-level named volume in the compose file and
    be mounted by that service. Bind mounts are not named volumes.
  - A shared volume should be declared once, not under every service.
  - Build contexts and Dockerfiles must stay inside the repository.
  - include and extends are not expanded by the default parser. Use
    "validate --resolve" to expand them with docker compose config. Without
    --resolve, validate reports what it cannot verify instead of silently
    ignoring it.
  - Compose override files are not merged by the default parser. --resolve
    applies the standard override file next to the compose file.
  - --resolve uses docker compose config with --no-interpolate,
    --no-path-resolution and --no-env-resolution, so it never needs or prints
    environment values. If Docker is missing, the CLI falls back to the static
    parser and warns.
  - Database ports must not be published in the compose file. TinyCloud does
    not route them, and validate reports them as an error.
  - Host ports on app services are ignored. validate reports them as a warning.
  - Each domain must belong to a zone linked in TinyCloud.
  - Subdomains are a single label, and api, www, mail, smtp, imap, pop, ftp
    and admin are reserved.
  - A domain must be unique across all projects, not only inside one file.
  - The compose path must stay inside the repository.
  - Credentials never go in this file. Define values in the TinyCloud UI.

BASELINE CHANGES
  "tinycloud diff [dir] --baseline <path>" compares the current policy and
  compose plan against a previous tinycloud.json, an inspect snapshot or a
  project directory. Every change is classified as:
    safe     applied without confirmation
    confirm  requires explicit owner or admin confirmation
    blocked  rejected until the project changes or a separate prune action runs
  Main rules:
    - add a domain, service, volume or backup: safe
    - remove a domain, shrink resources or a volume, disable backups: confirm
    - change a service type or database engine, remove a volume policy: blocked
    - move a domain or volume to another service: confirmation or safe,
      depending on whether traffic changes
    - change the compose path or build definition: safe, the model is revalidated
  "tinycloud validate --baseline" applies the same policy to the normal report.
  "tinycloud diff" exits 1 when a blocked change exists. With --strict it also
  exits 1 when a confirmation change exists. The deployer re-runs the same
  policy on the server; the CLI only reports it earlier.

EXAMPLE
${example}

HOW TO WRITE ONE
  1. Read the compose file and list its services.
  2. For each service pick: app, database (supported engines only) or leave
     it out. Database services stay internal and must not use expose.
  3. For apps that need a public URL add one { domain, port } per domain.
     Use the container port, not the published host port. Apps without a
     public URL can omit expose entirely.
  4. For resources, copy deploy.resources.limits.cpus and memory when present.
     Also check cpus, mem_limit and storage_opt.size. Convert sizes to the
     canonical form, for example 512m becomes 512MiB.
  5. For volumes, list only named volumes mounted by the service. Give each
     one a size and decide whether it needs backups.
  6. Check the result against: tinycloud docs --format json-schema

COMMANDS
  tinycloud init [dir]                 interactive wizard
  tinycloud init [dir] --yes           minimal file, no prompts
  tinycloud init [dir] --force         overwrite an existing file
  tinycloud init [dir] --compose <p>   use a compose file with another path
  tinycloud validate [dir]             check schema, compose and build paths
  tinycloud validate [dir] --strict    treat warnings and confirmation changes as errors
  tinycloud validate [dir] --json      machine-readable result
  tinycloud validate [dir] --verbose   include informational diagnostics
  tinycloud validate [dir] --resolve   resolve include, extends, profiles and
                                       overrides with docker compose config
  tinycloud validate [dir] --baseline <path>
                                       apply the change policy from a baseline
  tinycloud inspect [dir]              show the resolved deployment plan
  tinycloud inspect [dir] --json       machine-readable plan
  tinycloud inspect [dir] --resolve    inspect the model Compose actually builds
  tinycloud diff [dir] --baseline <path>
                                       classify changes as safe, confirm or blocked
  tinycloud diff [dir] --format json   machine-readable change plan
  tinycloud doctor [dir]               check Node, Docker, Compose, the daemon,
                                       host ports and the resolved project
  tinycloud doctor [dir] --json        machine-readable readiness report
  tinycloud doctor [dir] --no-resolve  skip docker compose config
  tinycloud env [dir]                  list variables for the TinyCloud UI
  tinycloud env [dir] --format json    machine-readable variable list
  tinycloud env [dir] --format example  empty KEY= lines for required names
  tinycloud env [dir] --resolve        resolve services and overrides; required
                                       names still come from the raw compose file
  tinycloud env [dir] --check <file>   verify required names without printing values
  tinycloud env [dir] --check <file> --strict
                                       fail when a required value is empty
  tinycloud docs                       this text
  tinycloud docs --format example      valid example only
  tinycloud docs --format json-schema  JSON Schema (draft 2020-12). It does
                                       not include the version-gated fields,
                                       the empty-object rule, the duplicate-
                                       domain rule or the shared-volume rule.
  Exit codes: 0 success, 1 invalid project, blocked change or failed doctor
  check. Commands that print JSON include schemaVersion and command fields.
`;
}

export function renderDocs(format: DocFormat): string {
  switch (format) {
    case "text":
      return textDoc();
    case "example":
      return JSON.stringify(buildExample(), null, 2) + "\n";
    case "json-schema":
      return (
        JSON.stringify(z.toJSONSchema(TinyCloudConfigSchema, { io: "input" }), null, 2) + "\n"
      );
  }
}
