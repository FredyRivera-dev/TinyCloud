# TinyCloud CLI

CLI to generate, validate and document the `tinycloud.json` file used by TinyCloud, and to manage a local TinyCloud server installation through the separate `server` namespace.

`tinycloud.json` lives at the root of a repository, next to a Docker Compose file. It tells TinyCloud which compose services are web apps to expose on a domain, which ones are databases, and what resources and persistent volumes they use. The CLI can validate the file against the compose, resolve the model Compose actually builds, inspect the deployment plan, compare changes against a previous deployment and list the environment variables that the TinyCloud UI must provide.

The project commands work on a repository and never talk to a TinyCloud instance. The `server` commands work on the TinyCloud server installed on the same host through Docker Compose. They do not call the API, they are not logged in to any instance, and they do not manage user projects or deployments.

## Requirements

- Node.js 20 or newer
- Docker with the Compose plugin is optional for static validation, and required for `--resolve` and for a full `tinycloud doctor` report.

## Development

To use the built CLI as `tinycloud` on your machine:

```sh
npm run build
npm link
tinycloud --help
```

## Commands

### `tinycloud init [dir]`

Creates `tinycloud.json` in `dir`.

- In a terminal, it runs an interactive wizard. It looks for a compose file (`compose.yaml`, `compose.yml`, `docker-compose.yml` or `docker-compose.yaml`, in the same order as Compose), lists its services and asks, for each one, whether it is an `app`, a `database` or should be skipped. For apps it asks for domains and container ports, suggesting ports found in the compose file. It also offers the CPU and memory limits found in the compose file, and asks for a size and backup policy for each named volume mounted by the service. It warns when any service publishes host ports, when a database image is treated as an app, or when an ingress sidecar is treated as an app. It shows the result and asks for confirmation before writing.
- With `--yes`, or when there is no TTY (CI, scripts, agents), it skips all prompts and writes a minimal file. If a compose file is present, its name is used.

| Option | Description |
| ------ | ----------- |
| `-y, --yes` | Skip prompts and write a minimal `tinycloud.json` |
| `--force` | Overwrite an existing `tinycloud.json` without asking |
| `--compose <path>` | Use a compose file with another path, relative to the target directory |

The minimal file looks like this:

```json
{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {}
}
```

### `tinycloud validate [dir]`

Cross-checks `tinycloud.json` with the compose file. It validates the schema, the compose path, service names, named volumes, build contexts and Dockerfiles, `env_file` entries and required environment variables. It rejects bind mounts, anonymous volumes, external volumes, custom volume drivers and any `driver_opts`. It warns about host ports, fixed names or subnets, Compose profiles, `include`/`extends` that cannot be expanded, build platforms and host-level container settings.

| Option | Description |
| ------ | ----------- |
| `--json` | Print the full result as JSON |
| `--strict` | Treat warnings and confirmation changes as errors |
| `--verbose` | Include informational diagnostics such as build or pull decisions |
| `--resolve` | Resolve `include`, `extends`, profiles and override files with `docker compose config` |
| `--baseline <path>` | Compare against a previous `tinycloud.json`, an `inspect --json` snapshot or a project directory |

It exits with code `1` when the configuration is invalid, when the baseline comparison has blocked changes, or when `--strict` is used and there are warnings or confirmation changes.

`--resolve` runs `docker compose config` with `--no-interpolate`, `--no-path-resolution` and `--no-env-resolution`, enables every profile for the check and applies the standard override file next to the compose file. It resolves the model the deployer will use without requiring or printing environment values. If Docker or the Compose plugin is missing, the CLI falls back to static parsing and adds a warning.

### `tinycloud inspect [dir]`

Prints the resolved deployment plan: each service, whether it is built or pulled, its image, declared container ports, public route, host port mappings, resources, volumes, mounts, environment files and one-shot status. Use `--json` for the machine-readable version and `--resolve` to inspect the model Compose actually builds, including `include`, `extends`, profiles and override files. It does not deploy anything.

### `tinycloud diff [dir] --baseline <path>`

Compares the current project against a baseline and classifies every change:

| Severity | Meaning |
| -------- | ------- |
| `safe` | Applied without confirmation |
| `confirm` | Requires explicit owner or admin confirmation |
| `blocked` | Rejected until the project changes or a separate prune action runs |

The baseline can be:

- A previous `tinycloud.json`.
- A JSON snapshot produced by `tinycloud inspect --json`.
- A project directory. This is the most complete option because it compares the compose model too.

```sh
tinycloud diff . --baseline ../previous-release
tinycloud diff . --baseline tinycloud.prod.json --format json
```

| Option | Description |
| ------ | ----------- |
| `--baseline <path>` | Baseline file or directory, required |
| `--format text\|json` | Output format, default `text` |
| `--resolve` | Resolve the current and baseline compose models with Docker Compose |
| `--strict` | Exit `1` when confirmation changes exist, not only blocked changes |

It exits with code `1` when the current project is invalid or a blocked change exists. The deployer applies the same policy on the server; the CLI only reports it earlier.

Without `--resolve`, a project that uses `include` or `extends` has an incomplete compose model. The diff still compares policy, but skips compose-level changes such as images and build definitions, and says so in the notes.

### `tinycloud doctor [dir]`

Checks deployment readiness:

- Node.js version.
- Docker CLI and Compose plugin.
- Docker daemon reachability.
- Compose model resolution.
- `tinycloud.json` and compose validation.
- Host ports published by the project.
- Required environment variable names.

`--json` prints the machine-readable report. `--no-resolve` skips `docker compose config`. It exits with code `1` when a check fails, or when `--strict` is used and there are warnings.

### `tinycloud env [dir]`

Lists the environment variables the deployment needs, so they can be defined in the TinyCloud UI. It detects `${VAR}` references, pass-through names without a value, keys from `.env` and keys from `env_file`. It never prints values from `.env` or `env_file`. Formats:

| Format | Description |
| ------ | ----------- |
| `--format text` | Required, locally provided and optional variables, defaults and sources (default) |
| `--format json` | Machine-readable list |
| `--format example` | Empty `KEY=` lines for required variables that are not already provided locally |

Required names always come from the raw compose file, so escaped dollars and inline `configs.content` are read exactly as written. `--resolve` resolves services, volumes, profiles and overrides for the rest of the analysis, but it does not change the required environment names.

Literal dollar signs in compose values must be written as `$$`. This includes bcrypt or argon2 password hashes in `configs.content` and `environment`. `tinycloud validate` rejects an unescaped hash instead of treating fragments such as the salt as environment variables.

`--check <file>` validates a candidate env file without printing its values. The path is relative to the project directory. It reports:

- `ok`: the required variable has a non-empty value.
- `empty`: the variable exists but is empty. This is a warning unless `--strict` is used.
- `missing`: the variable is not in the file. The command exits `1`.

```sh
tinycloud env . --check .env.production
tinycloud env . --check .env.production --format json
```

`--format example` cannot be combined with `--check`.

### `tinycloud server ...`

Manage the local TinyCloud server installation on this host. This namespace
is separate from the project commands above: it only delegates to Docker
Compose and to `install/full.sh`. It needs an existing installation for
every command except `install`, and it can be pointed at one with
`--install-dir` or `TINYCLOUD_INSTALL_DIR`.

The full server installer installs this CLI with a private Node.js runtime
under the install directory, so a server does not need a system Node.js
installation.

```sh
tinycloud server install [--version X.Y.Z] [--install-dir <path>] [--dry-run]
tinycloud server start   [--install-dir <path>] [--build]
tinycloud server stop    [--install-dir <path>] [--timeout <seconds>]
tinycloud server restart [--install-dir <path>] [--build]
tinycloud server status  [--install-dir <path>] [--json]
tinycloud server logs    [service] [--install-dir <path>] [-f] [--tail <n|all>]
tinycloud server backup  [--install-dir <path>]
tinycloud server restore [backup] [--remote <key>] [--install-dir <path>] --yes
tinycloud server update  [--version X.Y.Z] [--install-dir <path>] [--dry-run]
```

- The install directory is resolved in this order: `--install-dir`,
  `TINYCLOUD_INSTALL_DIR`, `/opt/tinycloud`, then
  `$XDG_DATA_HOME/tinycloud` or `~/.local/share/tinycloud`. An installation
  is recognized by `app/docker/docker.prod.full.yml` plus its `.env`. The
  CLI never prints `.env` values.
- `install` and `update` delegate to `install/full.sh`. For an existing
  installation they reuse the local script in `app/install/full.sh` and the
  version recorded in `VERSION`; for a fresh installation or an explicit
  `--version`, they download the canonical installer for that release. The
  existing `.env` and Docker volumes are preserved.
- `start` runs `docker compose up -d` and `restart` runs
  `docker compose restart`. `--build` switches both to `up -d --build`.
- `stop` runs `docker compose stop`. It never deletes volumes, and there is
  deliberately no `server uninstall` command yet.
- `status` runs `docker compose ps`, with `--json` passing
  `--format json`.
- `logs` runs `docker compose logs` with `--tail 100` by default. `-f`
  follows, and an optional service name limits the output.
- `backup` ensures `db` is running and runs a one-shot `api backup` container
  that creates a Postgres dump in the shared backup volume (and uploads it to
  S3/R2 when configured in `.env`).
- `restore` requires `--yes`, stops `api`, `deployer` and `web`, restores a
  local backup filename from the backup volume, a host file path, or an S3
  key with `--remote`, then starts the app containers again even on failure.
  Keep `.env` and its secrets (`ENCRYPTION_KEY`, `JWT_SECRET`,
  `DEPLOYER_TOKEN`, `POSTGRES_PASSWORD`) to recover an instance.

Server subcommands stream the underlying compose output and exit with its
exit code. They select their target only through `--install-dir`, because
their target is host infrastructure, not a repository. See
[`../install/README.md`](../install/README.md) for the full installer design.

### `tinycloud docs`

Prints the `tinycloud.json` reference as plain text, without colors or prompts. It is meant for humans and for agents that need to write the file by hand.

| Option | Description |
| ------ | ----------- |
| `--format text` | Full reference (default) |
| `--format example` | Only a valid example file |
| `--format json-schema` | JSON Schema generated from the validation schema |

The example is validated against the schema every time the command runs, so the documentation cannot drift into an invalid example.

### JSON output

Every machine-readable output includes `schemaVersion` and `command`:

- `validate --json`: `command: "validate"`, plus `baseline`, `changes` and `changeCounts` when `--baseline` is used.
- `inspect --json`: `command: "inspect"`.
- `diff --format json`: `command: "diff"`, `changes`, `changeCounts`, `blocked` and `requiresConfirmation`.
- `doctor --json`: `command: "doctor"`, `checks` and `counts`.
- `env --format json`: `command: "env"`, `requirements` and `files`.
- `env --check --format json`: `command: "env-check"`, `checks` and `counts`.

The CLI never prints environment values in any of these outputs. This contract is shared with the server-side deployer so the UI and CI can read the same diagnostics.

## `tinycloud.json` reference

```json
{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {
    "nodeapp": {
      "type": "app",
      "expose": [{ "domain": "app.tinycloud.online", "port": 3000 }],
      "resources": { "cpu": 0.5, "memory": "512MiB", "storage": "1GiB" },
      "volumes": { "uploads": { "size": "5GiB" } }
    },
    "postgres": {
      "type": "database",
      "engine": "postgres",
      "resources": { "cpu": 1, "memory": "1GiB" },
      "volumes": { "pgdata": { "size": "10GiB", "backup": true } }
    }
  }
}
```

### Top-level fields

| Field | Type | Default | Description |
| ----- | ---- | ------- | ----------- |
| `version` | `2` | `2` | Config format version. Version `1` is still accepted for existing files |
| `compose` | string | first compose file found | Path to the compose file. When omitted, `compose.yaml`, `compose.yml`, `docker-compose.yml` or `docker-compose.yaml` is used, in that order. If none exists, `docker-compose.yml` is used |
| `services` | object | `{}` | Services by compose service name |
| `$schema` | string | none | Optional, for editor autocompletion only |

Unknown keys are rejected at every level.

Version `1` accepts only `type`, `expose` and `engine`. Using `resources` or `volumes` requires version `2`. Existing version `1` files keep working; change `version` to `2` before adding those fields. The wizard always writes version `2`.

### Service types

Each key in `services` must match a service name in the compose file.

**`app`**: a service that can be exposed on a domain.

| Field | Type | Default | Description |
| ----- | ---- | ------- | ----------- |
| `type` | `"app"` | required | |
| `expose` | array of `{ domain, port }` | `[]` | Optional. Domains that route to this service. Omit it for apps that do not need a public URL |
| `resources` | object | none | Optional. CPU, memory and ephemeral storage limits |
| `volumes` | object | none | Optional. Persistent named volumes mounted by this service |

- `domain`: lowercase hostname, for example `app.example.com`.
- `port`: integer from 1 to 65535. Use the port the container listens on, not the published host port.

**`database`**: a database service.

| Field | Type | Description |
| ----- | ---- | ----------- |
| `type` | `"database"` | required |
| `engine` | `"postgres"`, `"mysql"`, `"mariadb"`, `"mongodb"`, `"valkey"` or `"redis"` | required. PostgreSQL is the primary target; the others are accepted for compatibility |
| `resources` | object | Optional. CPU, memory and ephemeral storage limits |
| `volumes` | object | Optional. Persistent named volumes mounted by this service |

PostgreSQL is the recommended engine. MySQL, MariaDB, MongoDB, Valkey and Redis
are accepted so existing compose stacks can be described without changing
engines.

### Databases are private

A `database` service is internal. It cannot use `expose`, and TinyCloud never creates a public hostname or tunnel route for it. Other compose services connect to it by service name and container port, for example `postgres:5432`.

Cloudflare public hostnames carry HTTP and HTTPS, including WebSockets. They do not publish arbitrary raw TCP. Public raw TCP would require Spectrum, which TinyCloud does not support.

Do not publish database ports in the compose file. For remote access, run an admin UI as a separate `app` service, for example Adminer, pgAdmin, Mongo Express or RedisInsight, and protect it. A private tunnel or VPN is another option.

Writing `expose` in a database service is rejected with an error that points to this rule.

### Deployment contract

- Deployments are triggered from GitHub changes. TinyCloud checks out the linked repository and branch and builds on the host.
- Compose is the source of truth for images, build definitions, environment, healthchecks, `depends_on` and networks.
- Services with `build:` are built with `docker compose build` before they start. The build context and Dockerfile must stay inside the repository. `tinycloud validate` checks both.
- No host ports are used for public access. `ports:` is ignored by TinyCloud. `expose` is the only public route and it goes through the Cloudflare tunnel. Database ports are rejected because databases stay internal.
- Environment values are defined in the TinyCloud UI, not in `tinycloud.json`. `tinycloud env` lists the names the compose file needs, including `${VAR}` references, pass-through names, `.env` and `env_file` entries.
- Named volumes without `driver_opts` are the only persistent volumes that can carry a declarative size and backup policy. TinyCloud records those policies but does not enforce size limits or run backups. Bind mounts, anonymous volumes, external volumes, custom volume drivers and `driver_opts` host paths are rejected by `tinycloud validate` and by the deployer. A volume with `driver_opts` using `type: none`, `o: bind` and `device:` is a host bind mount even when it has a volume name.
- Services that disable restart are flagged as one-shot. The deployer must check the exit code of migrations and jobs separately.
- `tinycloud.json` does not control the GitHub trigger, the build host or the tunnel. It only describes the services and their policies.

### Change policy

`tinycloud diff` and `tinycloud validate --baseline` compare the project against the last known configuration and classify changes with the same policy the deployer uses:

| Change | Severity |
| ------ | -------- |
| Add a domain, service, volume or backup | `safe` |
| Move a volume to another service | `safe` |
| Raise CPU, memory or volume size | `safe` |
| Change the compose path or build definition | `safe`, the model is revalidated |
| Remove a domain | `confirm` |
| Change the port behind an existing domain | `confirm` |
| Move a domain to another service | `confirm` |
| Lower CPU, memory or volume size | `confirm` |
| Disable backups | `confirm` |
| Remove a service from `tinycloud.json` | `confirm` |
| Remove a service from the compose model | `confirm` |
| Change a service type (`app` to `database` or the reverse) | `blocked` |
| Change the database engine | `blocked` |
| Remove a volume policy | `blocked` |

`confirm` changes need an explicit owner or admin decision before the deployer applies them. `blocked` changes require editing the project or running a separate action such as a volume prune with `allowDataLoss`.

When a domain moves, the deployer creates and verifies the new route before removing the old one. When a domain is removed, the old route stays until it is confirmed. A typo or a merge does not take production down by itself.

The CLI is not the authority. The deployer re-runs the same comparison on the server because repository contents and the UI state can change between validation and deployment.

### Resources

`resources` is optional and available in version `2`. It sets explicit limits for the service container.

| Field | Type | Description |
| ----- | ---- | ----------- |
| `cpu` | number greater than 0 | CPU limit, for example `0.5` |
| `memory` | string | Memory limit, for example `512MiB` or `1GiB` |
| `storage` | string | Ephemeral disk, for example `1GiB`. This is not a named volume |

Sizes use `B`, `KiB`, `MiB`, `GiB` or `TiB`. When `resources` is present it must set at least one field. Omitted fields are left undefined and TinyCloud may apply a default.

The wizard prefills these values from `deploy.resources.limits.cpus`, `deploy.resources.limits.memory`, `cpus`, `mem_limit` and `storage_opt.size` when the compose file defines them.

### Volumes

`volumes` is optional and available in version `2`. It maps a named compose volume to its policy:

```json
{
  "volumes": {
    "pgdata": { "size": "10GiB", "backup": true }
  }
}
```

| Field | Type | Default | Description |
| ----- | ---- | ------- | ----------- |
| `size` | string | required | Volume size, for example `10GiB` |
| `backup` | boolean | `false` | Declarative backup policy. TinyCloud records it but does not back up the volume; keep your own backups |

Only named volumes declared in the compose file belong here. Keys must be top-level volume names, and the service must mount them. Bind mounts, anonymous volumes and paths are not named volumes.

A volume shared by several services is declared once, under one of the services that mount it. Do not repeat the same volume with different sizes.

### Rules enforced by the schema

- Version `1` cannot use `resources` or `volumes`.
- Database services cannot use `expose`. They are internal only.
- `resources` and `volumes` must not be empty objects.
- Size values use `B`, `KiB`, `MiB`, `GiB` or `TiB`, for example `512MiB`.
- Service and volume keys use letters, digits, `_`, `.` and `-`, and start with a letter or digit.
- Domains are lowercase.
- A domain appears only once per file.

### Not enforced by the schema

These checks need the compose file or server-side context. They are not part of the file schema, but `tinycloud validate` checks them when possible:

- Each service key must exist in the compose file.
- Each volume key must be a top-level named volume in the compose file and be mounted by that service.
- A shared volume should be declared once, not under every service.
- Compose `include` and `extends` are not expanded by the default parser. Use `--resolve` to expand them with `docker compose config`; otherwise `validate` reports what it cannot verify.
- Compose override files such as `compose.override.yaml` are not merged by the default parser. `--resolve` applies the standard override file next to the compose file.
- Build contexts and Dockerfiles must stay inside the repository.
- Database ports must not be published in the compose file. TinyCloud does not route them, and `validate` reports them as an error.
- Host ports on app services are ignored. `validate` reports them as a warning.
- Each domain must belong to a zone linked in TinyCloud.
- Subdomains must be a single label, and `api`, `www`, `mail`, `smtp`, `imap`, `pop`, `ftp` and `admin` are reserved.
- A domain must be unique across all projects, not only inside one file.
- The compose path must stay inside the repository.

Credentials must never be written in `tinycloud.json`. Define values in the TinyCloud UI. `tinycloud env` lists the names the compose file needs.

## Wizard limitations

- Compose files that rely on `include:`, `extends:`, `profiles` or override files may show fewer services than they really define.
- Database detection uses the image name. Images named `postgres`, `postgresql`, `postgis`, `pgvector`, `mysql`, `mysql-server`, `mariadb`, `mariadb-server`, `mongo`, `mongodb`, `mongodb-community-server`, `mongodb-enterprise-server`, `valkey`, `valkey-server`, `valkey-bundle`, `redis`, `redis-stack` or `redis-stack-server` are offered as `database`. Other images can be classified manually by choosing `database` and a supported engine.
- Ingress sidecars such as `cloudflared`, `tailscale`, `traefik`, `watchtower`, `certbot`, `autoheal` and `docker-socket-proxy` default to `skip`, because TinyCloud manages ingress.
- Resource detection reads `deploy.resources.limits.cpus`, `deploy.resources.limits.memory`, `cpus`, `mem_limit` and `storage_opt.size`. Compose cannot express the size of a named volume, so the wizard suggests a default: 10 GiB for PostgreSQL, MySQL, MariaDB and MongoDB, 1 GiB for Redis and Valkey, and 1 GiB for app volumes. Every suggested value can be changed.
- Named volume detection requires the volume to be declared under the top-level `volumes` key and mounted with short or long syntax. Bind mounts, anonymous volumes, custom volume drivers and `driver_opts` are rejected by `tinycloud validate`, and a shared volume is asked only once.
- The wizard warns when any service publishes host ports, when a database image is classified as an app, or when an ingress sidecar is treated as an app. Database services never receive a domain.
- The wizard does not ask for environment values. `tinycloud env` lists the names for the TinyCloud UI.
- The generated JSON Schema cannot express the version-gated `resources` and `volumes` rules, the non-empty object rule, the duplicate-domain rule or the shared-volume rule. `tinycloud validate` covers the compose-dependent rules.

## License

Apache-2.0
