# TinyCloud CLI

CLI to generate and document the `tinycloud.json` file used by TinyCloud.

`tinycloud.json` lives at the root of a repository, next to a Docker Compose file. It tells TinyCloud which compose services are web apps to expose on a domain, which ones are databases, and what resources and persistent volumes they use.

## Requirements

- Node.js 20 or newer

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

- In a terminal, it runs an interactive wizard. It looks for a compose file (`docker-compose.yml`, `docker-compose.yaml`, `compose.yml` or `compose.yaml`), lists its services and asks, for each one, whether it is an `app`, a `database` or should be skipped. For apps it asks for domains and container ports, suggesting ports found in the compose file. It also offers the CPU and memory limits found in the compose file, and asks for a size and backup policy for each named volume mounted by the service. It warns when a database publishes ports or when a database image is treated as an app. It shows the result and asks for confirmation before writing.
- With `--yes`, or when there is no TTY (CI, scripts, agents), it skips all prompts and writes a minimal file. If a compose file is present, its name is used.

| Option | Description |
| ------ | ----------- |
| `-y, --yes` | Skip prompts and write a minimal `tinycloud.json` |
| `--force` | Overwrite an existing `tinycloud.json` without asking |

The minimal file looks like this:

```json
{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {}
}
```

### `tinycloud docs`

Prints the `tinycloud.json` reference as plain text, without colors or prompts. It is meant for humans and for agents that need to write the file by hand.

| Option | Description |
| ------ | ----------- |
| `--format text` | Full reference (default) |
| `--format example` | Only a valid example file |
| `--format json-schema` | JSON Schema generated from the validation schema |

The example is validated against the schema every time the command runs, so the documentation cannot drift into an invalid example.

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
| `compose` | string | `docker-compose.yml` | Path to the compose file |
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
| `backup` | boolean | `false` | Whether TinyCloud should back up this volume |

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

These checks need the compose file or server-side context and are not part of the file validation:

- Each service key must exist in the compose file.
- Each volume key must be a top-level named volume in the compose file and be mounted by that service.
- A shared volume should be declared once, not under every service.
- Database ports should not be published in the compose file. TinyCloud does not route them.
- Each domain must belong to a zone linked in TinyCloud.
- Subdomains must be a single label, and `api`, `www`, `mail`, `smtp`, `imap`, `pop`, `ftp` and `admin` are reserved.
- A domain must be unique across all projects, not only inside one file.
- The compose path must stay inside the repository.

Credentials must never be written in `tinycloud.json`.

## Wizard limitations

- Compose files that rely on `include:`, `extends:` or `profiles` may show fewer services than they really define.
- Database detection uses the image name. Images named `postgres`, `postgresql`, `postgis`, `pgvector`, `mysql`, `mysql-server`, `mariadb`, `mariadb-server`, `mongo`, `mongodb`, `mongodb-community-server`, `mongodb-enterprise-server`, `valkey`, `valkey-server`, `valkey-bundle`, `redis`, `redis-stack` or `redis-stack-server` are offered as `database`.
- Resource detection reads `deploy.resources.limits.cpus`, `deploy.resources.limits.memory`, `cpus`, `mem_limit` and `storage_opt.size`. Compose cannot express the size of a named volume, so the wizard suggests a default: 10 GiB for PostgreSQL, MySQL, MariaDB and MongoDB, 1 GiB for Redis and Valkey, and 1 GiB for app volumes. Every suggested value can be changed.
- Named volume detection requires the volume to be declared under the top-level `volumes` key and mounted with short or long syntax. Bind mounts are ignored, and a shared volume is asked only once.
- The wizard warns when a database image publishes container ports in Compose, or when a service that looks like a database is classified as an app. Database services never receive a domain.
- The generated JSON Schema cannot express the version-gated `resources` and `volumes` rules, the non-empty object rule, the duplicate-domain rule or the shared-volume rule.

## License

Apache-2.0
