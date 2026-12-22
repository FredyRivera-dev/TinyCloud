# TinyCloud installers

TinyCloud has two installers because the audiences and privileges are
different:

| Installer | Audience | Runs on | Needs | Result |
| --- | --- | --- | --- | --- |
| `full.sh` | Server operators | The Linux server that will host TinyCloud | Docker with the Compose plugin | A running TinyCloud instance and the `tinycloud` command |
| `cli.sh` | Developers | A laptop or CI machine | Node.js 20+ and npm | The `tinycloud` command |

The full installer also installs the CLI on the server with a private Node.js
runtime under the install directory, so the host does not need Node.js. The CLI
also has a `server` namespace for day to day lifecycle tasks on a machine where
TinyCloud is already installed:

```bash
tinycloud server install
tinycloud server start
tinycloud server stop
tinycloud server restart
tinycloud server status
tinycloud server logs
tinycloud server update
```

That namespace is local only. It runs Docker Compose against the installed
server directory. It never calls the TinyCloud API, it is not logged in to
any instance, and it does not manage user projects or deployments. Those
remain web UI and GitHub webhook responsibilities.

Table of contents:

- [Version selection](#version-selection)
- [Full server installer](#full-server-installer)
- [CLI installer](#cli-installer)
- [Local server management with the CLI](#local-server-management-with-the-cli)
- [Installer Worker](#installer-worker)
- [Release assets](#release-assets)
- [Updates and rollback](#updates-and-rollback)
- [Security notes](#security-notes)

## Version selection

Both installers accept the same version forms:

| Value | Meaning | Source code downloaded from |
| --- | --- | --- |
| `latest` | Newest published release, the default for released scripts | `tinycloud-source.tar.gz` release asset |
| `main` | Current development branch | GitHub branch archive |
| `X.Y.Z` | One exact release, optionally written `vX.Y.Z` | `tinycloud-source.tar.gz` asset of tag `vX.Y.Z` |

The scripts served from a release already carry their tag embedded, so a
pinned URL installs that exact version even when no flag is passed:

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/full?v=X.Y.Z | bash
curl -fsSL https://installer.tinycloudapp.online/installer/cli?v=X.Y.Z | bash
```

For branch installs there is no checksum file in GitHub, so the scripts print
a warning and rely on TLS integrity only. Release installs verify
`tinycloud-source.tar.gz` against `checksums.txt` when `sha256sum` exists.

Current live status, verified against
`https://installer.tinycloudapp.online`: the Worker is deployed, and the
canonical URLs without a version resolve to the latest published release
with `200`. `?v=main` serves the development branch, and `?v=X.Y.Z` pins an
exact release.

## Full server installer

The full installer is for a Linux server. It is not supported on macOS or
Windows because the production stack mounts host metrics and the Docker
socket.

Canonical commands:

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/full | bash
curl -fsSL https://installer.tinycloudapp.online/installer/full | bash -s -- --version X.Y.Z
```

The same script also works directly from the repository without the Worker:

```bash
curl -fsSL https://raw.githubusercontent.com/FredyRivera-dev/tinycloud/main/install/full.sh | bash
```

### What it does

1. Checks Linux, `curl`, `tar`, Docker and the Compose plugin. With
   `--install-docker` it can install Docker through the official convenience
   script on Debian, Ubuntu, RHEL and Fedora family systems.
2. Downloads the source bundle for the selected version.
3. Installs it into `/opt/tinycloud` as root, or into
   `~/.local/share/tinycloud` as a regular user. Override with
   `--install-dir` or `TC_INSTALL_DIR`.
4. Preserves any previous source tree under `backups/app-<timestamp>`.
5. Creates `.env` only when needed. On updates the existing secrets are
   kept untouched. New secrets are generated locally and the file is
   written with mode `600`.
6. Validates `docker/docker.prod.full.yml` with `docker compose config`.
7. Builds and starts the stack, then waits for the web UI on loopback.
8. Installs the `tinycloud` CLI with a private Node.js runtime under
   `<install-dir>/runtime`. The host does not need Node.js or npm. The command
   is placed in `/usr/local/bin` as root, or `~/.local/bin` as a regular user;
   override it with `--cli-bin-dir` or `TC_CLI_BIN_DIR`.

Resulting layout:

```text
<install-dir>/
  .env                  TinyCloud instance secrets and ports, mode 600
  VERSION               Installed TinyCloud version
  app/                  Downloaded source tree
    docker/docker.prod.full.yml
    install/full.sh
  cli/                  Installed CLI package
  runtime/              Private Node.js runtime for the CLI
  backups/
    app-<timestamp>/    Previous source tree, kept on updates
```

Docker named volumes hold the instance database and deployer work. Replacing
the source tree never deletes them.

### Options

```text
--version <main|latest|X.Y.Z>  Release to install
--install-dir <path>           Install directory
--port <port>                  Loopback web port, default 3000
--api-port <port>              Loopback API port, default 5950
--cors-origin <origins>        Comma separated CORS origins
--install-docker               Install Docker when missing
--no-cli                       Do not install the tinycloud CLI
--cli-bin-dir <path>           Directory for the tinycloud command
--dry-run                      Print the plan and exit
```

Environment equivalents: `TC_VERSION`, `TC_INSTALL_DIR`, `TC_WEB_PORT`,
`TC_API_PORT`, `TC_CORS_ORIGIN`, `TC_CLI_BIN_DIR`, `TC_NODE_SERIES`, `TC_REPO`.

Both web and API ports bind to `127.0.0.1` only. Reach the UI through an SSH
tunnel, a local reverse proxy, or the Cloudflare tunnel TinyCloud manages
after setup.

## CLI installer

The CLI installer puts the developer command on a laptop or CI machine. It
does not start a server. On a TinyCloud server, the full installer already
installs the same command with its own Node.js runtime, so this installer is
only needed on development machines.

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/cli | bash
curl -fsSL https://installer.tinycloudapp.online/installer/cli | bash -s -- --version X.Y.Z
```

From the repository, without the Worker:

```bash
curl -fsSL https://raw.githubusercontent.com/FredyRivera-dev/tinycloud/main/install/cli.sh | bash
```

### What it does

1. Checks Node.js 20 or newer and `npm`. It does not install Node for you.
2. Downloads the same source bundle the full installer uses.
3. Builds `cli/`, packs it with `npm pack`, and installs the tarball with
   `npm install -g --prefix <prefix>`.
4. Defaults to `~/.local` for regular users and `/usr/local` for root.
   Override with `--prefix` or `TC_PREFIX`.
5. Verifies `tinycloud --version` and warns when the prefix `bin` directory
   is not in `PATH`.

Docker stays optional for the CLI. It is only needed for `doctor` daemon
checks and for `--resolve` compose expansion.

## Local server management with the CLI

The project commands and the server commands are separate namespaces:

| Namespace | Scope | Needs an install dir | Talks to the API |
| --- | --- | --- | --- |
| `tinycloud init|validate|inspect|diff|doctor|env|docs` | A user project with `tinycloud.json` | No | No |
| `tinycloud server ...` | The TinyCloud server installed on this host | Yes, except `install` | No |

The full installer provides the CLI and its Node.js runtime, so the server
namespace works on a host without a system Node.js installation. The runtime
lives under the install directory and is not added to the system `PATH`; only
the `tinycloud` wrapper is.

### Commands

```bash
tinycloud server install [--version X.Y.Z] [--install-dir <path>] [--dry-run]
tinycloud server start   [--install-dir <path>] [--build]
tinycloud server stop    [--install-dir <path>] [--timeout <seconds>]
tinycloud server restart [--install-dir <path>] [--build]
tinycloud server status  [--install-dir <path>] [--json]
tinycloud server logs    [service] [--install-dir <path>] [-f] [--tail <n|all>]
tinycloud server update  [--version X.Y.Z] [--install-dir <path>] [--dry-run]
```

Semantics:

- `install` and `update` delegate to `install/full.sh`. For an existing
  installation they reuse the local script in `app/install/full.sh` and pin
  the version recorded in `VERSION`. For a fresh installation, or when you
  pass `--version`, they download the canonical installer script for that
  release and execute it. The existing `.env` is always preserved by the
  full installer.
- `start` runs `docker compose up -d`, adding `--build` only with `--build`.
- `stop` runs `docker compose stop`. Containers stop, volumes and install
  files stay in place. Nothing here runs `down -v`.
- `restart` runs `docker compose restart`, or `up -d --build` with `--build`.
- `status` runs `docker compose ps`.
- `logs` runs `docker compose logs` with `--tail 100` by default.

### Finding the installation

Resolution order for every `server` command:

1. `--install-dir`
2. `TINYCLOUD_INSTALL_DIR`
3. `/opt/tinycloud`
4. `$XDG_DATA_HOME/tinycloud`, or `~/.local/share/tinycloud`

An installation is recognized by `app/docker/docker.prod.full.yml` plus its
`.env`. The CLI never prints `.env` values. Commands other than `install`,
`update` and `--dry-run` fail with a clear error when no installation is
found.

## Installer Worker

The Worker in `workers/installer` is a thin version resolver. It contains no
installer logic and makes no GitHub API calls, so it cannot hit API rate
limits from shared Worker egress IPs.

Routes:

```text
GET /installer/full?v=latest|main|X.Y.Z
GET /installer/full.sh?v=...
GET /installer/cli?v=latest|main|X.Y.Z
GET /installer/cli.sh?v=...
GET /releases/latest
GET /healthz
```

`/releases/latest` returns public JSON release metadata: the latest version,
its tag and release URL, the installer URLs and the commands to update the
server or the CLI. It is intentionally unauthenticated, since it only exposes
public release information, and it is cached for five minutes. The TinyCloud
API proxies it for the web UI's update notice.

Mapping:

| `v` | Upstream |
| --- | --- |
| omitted or `latest` | `releases/latest/download/install-full.sh` or `install-cli.sh` |
| `main` or `master` | `raw.githubusercontent.com/.../install/full.sh` or `cli.sh` |
| `X.Y.Z` or `vX.Y.Z` | `releases/download/vX.Y.Z/<asset>` |

Rules that matter for `curl ... | bash`:

- Versions are validated against a strict allowlist before any URL is built.
- Unknown versions return a real `404`, invalid ones return `400`. The
  scripts are never replaced with a `200` error page, so `curl -f` aborts.
- Pinned releases are cached as immutable. `main` and `latest` use a 60
  second cache so new releases appear quickly.
- Responses carry `Content-Type: text/x-shellscript` and
  `X-Content-Type-Options: nosniff`.

### Deploying the Worker from this monorepo

The Worker is a standalone package at `workers/installer`. It is not part of
a root npm workspace, so Cloudflare must be pointed at that directory:

| Setting | Value |
| --- | --- |
| Root directory | `/workers/installer/` |
| Build command | empty |
| Deploy command | `npx wrangler deploy` |
| Watch paths | `workers/installer/**` |

The `name` in `workers/installer/wrangler.jsonc` must match the Worker name
in the dashboard. The repository defaults to the public
`FredyRivera-dev/tinycloud` repository through the `GITHUB_REPO` variable.

The live public route is the dedicated subdomain
`installer.tinycloudapp.online`, declared as a custom domain in
`wrangler.jsonc`. It cannot collide with the TinyCloud web app or its
tunnel. Keep that route when redeploying from this monorepo.

The root help page resolves the latest GitHub release tag and uses that
version in the pinned install examples. If GitHub cannot be reached, it
falls back to the canonical `?v=latest` URLs so the page stays usable.

The Cache API only takes effect behind a custom domain or route. On
`*.workers.dev` every request proxies to GitHub, which is still correct and
still free at installer traffic levels.

## Release assets

Pushing a version tag runs `.github/workflows/release.yml`, which:

1. Syncs the CLI package version and its reported `--version` to the tag.
2. Builds and tests the CLI.
3. Stamps `__TINYCLOUD_VERSION__` in both installer scripts with the tag.
4. Packs the CLI tarball.
5. Creates `tinycloud-source.tar.gz` from the tagged tree.
6. Writes `checksums.txt` for every asset.
7. Creates or updates the GitHub release with all assets attached.

Published assets:

```text
install-full.sh
install-cli.sh
tinycloud-cli-X.Y.Z.tgz
tinycloud-source.tar.gz
checksums.txt
```

The raw scripts committed in `install/` keep the `__TINYCLOUD_VERSION__`
placeholder and fall back to `main` when run directly from the branch, which
is exactly what `?v=main` is for.

## Updates and rollback

Update by rerunning the full installer or `tinycloud server update`. The
`.env`, Docker volumes, private CLI runtime and previous source tree are
preserved; the CLI package is rebuilt from the new source tree.

The web UI compares the version written by the installer with the latest
release published by the installer Worker and shows a notice with the update
command. That notice is informational only: TinyCloud never updates itself,
and an offline server simply shows no notice.

Rolling back the source to an older release is possible by rerunning the
installer with that version, but database migrations are forward only. An
older API binary may refuse to run against a newer schema. Back up the
instance database before updating a production instance, and treat source
rollback as a recovery step to rehearse, not as a guarantee.

## Security notes

- Review any installer script before piping it to `bash`. The Worker only
  proxies the public GitHub file over HTTPS, it does not sign anything.
- The full installer generates instance secrets locally and keeps them in a
  `600` `.env`. Rotating `JWT_SECRET` invalidates sessions, and rotating
  `ENCRYPTION_KEY` makes data encrypted with the old key unreadable, so do
  not rotate them casually.
- `docker/docker.prod.full.yml` publishes web and API on loopback only and
  fails fast when required secrets are missing. There are no development
  default secrets in the production compose file.
- The deployer container still receives the host Docker socket. That is the
  core TinyCloud architecture, and it is why the full installer belongs on a
  server you control.
- `tinycloud server stop` never deletes volumes. There is deliberately no
  `server uninstall` command yet because deleting the instance database and
  deployer work volume should be an explicit, separate decision.
