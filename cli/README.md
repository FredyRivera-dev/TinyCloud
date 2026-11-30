# TinyCloud CLI

CLI to generate and document the `tinycloud.json` file used by TinyCloud.

`tinycloud.json` lives at the root of a repository, next to a Docker Compose file. It tells TinyCloud which compose services are web apps to expose on a domain and which ones are databases.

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

- In a terminal, it runs an interactive wizard. It looks for a compose file (`docker-compose.yml`, `docker-compose.yaml`, `compose.yml` or `compose.yaml`), lists its services and asks, for each one, whether it is an `app`, a `database` or should be skipped. For apps it asks for domains and container ports, suggesting ports found in the compose file. It shows the result and asks for confirmation before writing.
- With `--yes`, or when there is no TTY (CI, scripts, agents), it skips all prompts and writes a minimal file.

| Option | Description |
| ------ | ----------- |
| `-y, --yes` | Skip prompts and write a minimal `tinycloud.json` |
| `--force` | Overwrite an existing `tinycloud.json` without asking |

The minimal file looks like this:

```json
{
  "version": 1,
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
  "version": 1,
  "compose": "docker-compose.yml",
  "services": {
    "nodeapp": {
      "type": "app",
      "expose": [{ "domain": "app.tinycloud.online", "port": 3000 }]
    },
    "postgres": {
      "type": "database",
      "engine": "postgres"
    }
  }
}
```

### Top-level fields

| Field | Type | Default | Description |
| ----- | ---- | ------- | ----------- |
| `version` | `1` | `1` | Config format version |
| `compose` | string | `docker-compose.yml` | Path to the compose file |
| `services` | object | `{}` | Services by compose service name |
| `$schema` | string | none | Optional, for editor autocompletion only |

Unknown keys are rejected at every level.

### Service types

Each key in `services` must match a service name in the compose file.

**`app`**: a service that can be exposed on a domain.

| Field | Type | Default | Description |
| ----- | ---- | ------- | ----------- |
| `type` | `"app"` | required | |
| `expose` | array of `{ domain, port }` | `[]` | Domains that route to this service |

- `domain`: lowercase hostname, for example `app.example.com`.
- `port`: integer from 1 to 65535. Use the port the container listens on, not the published host port.

**`database`**: a database service.

| Field | Type | Description |
| ----- | ---- | ----------- |
| `type` | `"database"` | required |
| `engine` | `"postgres"` | required. Only PostgreSQL is supported for now |

### Rules enforced by the schema

- Service keys use letters, digits, `_`, `.` and `-`, and start with a letter or digit.
- Domains are lowercase.
- A domain appears only once per file.

### Not enforced by the schema

These checks need server-side context and are not part of the file validation:

- Each service key must exist in the compose file.
- Each domain must belong to a zone linked in TinyCloud.
- Subdomains must be a single label, and `api`, `www`, `mail`, `smtp`, `imap`, `pop`, `ftp` and `admin` are reserved.
- A domain must be unique across all projects, not only inside one file.
- The compose path must stay inside the repository.

Credentials must never be written in `tinycloud.json`.

## Wizard limitations

- Compose files that rely on `include:`, `extends:` or `profiles` may show fewer services than they really define.
- Only images named `postgres`, `postgresql`, `postgis` and `pgvector` are offered as `database`. Other databases (MySQL, MariaDB, MongoDB, Redis, Valkey) are suggested as skipped until their engines are supported.
- The generated JSON Schema cannot express the duplicate-domain rule.

## License

Apache-2.0