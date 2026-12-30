<div align="center">

# TinyCloud

<img src="images/tinycloud-brand.png" width="800" alt="TinyCloud" />

Push to GitHub. TinyCloud builds your stack, routes it to a domain, and keeps it running on your own server.

</div>

## 📦 Install TinyCloud

**Full server in one command (Linux with Docker):**

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/full | bash
```

That downloads the latest published release, generates the instance secrets, starts the production stack, and installs the `tinycloud` CLI with a private Node.js runtime. Re-running the installer updates the source tree and CLI while preserving the `.env` and Docker volumes. Ports bind to loopback only.

Pin an exact version with `?v=X.Y.Z`, or use `?v=main` for the development branch. See [`install/README.md`](install/README.md) for every option, version rule and security note.

When a newer release is published, the web UI shows an update notice with the command to run. It only informs: TinyCloud never updates itself.

**CLI (Node.js 20+), for laptops and CI machines:**

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/cli | bash
```

This installs the `tinycloud` command used to create and validate `tinycloud.json` in your app repositories. It does not start a server. The full installer already installs this command on the server with its own Node.js runtime.

Once TinyCloud is installed on a host, the same binary manages that local installation. This namespace is Docker Compose only: it never calls the API, needs no login, and does not manage user projects or deployments.

```bash
tinycloud server install
tinycloud server start
tinycloud server stop
tinycloud server restart
tinycloud server status
tinycloud server logs
tinycloud server backup
tinycloud server restore [backup] --yes
tinycloud server update
```

## 🧭 What TinyCloud is

TinyCloud is a **mini Platform as a Service (PaaS)**: a small platform that takes a Docker Compose repository and runs it on a single host with the workflow of a PaaS (Git deploys, public routes, environment variables, logs and rollbacks) without a cluster or a managed platform.

It is intentionally not:

- a VPS or infrastructure manager;
- a Kubernetes distribution;
- a general-purpose cloud API.

## ✨ Features

- **Git deploys**: Link a repository branch, deploy manually, or deploy automatically on every push.
- **Docker Compose native**: Build or pull every service in your Compose file, with public routes and CPU/memory limits from `tinycloud.json`. Storage and volume size/backup policies are recorded as declarative metadata only.
- **Selective public routes**: Expose only the services you choose, on hostnames from your linked Cloudflare zones.
- **Deployment plans**: Every deploy after the first is compared with the running release. Safe changes apply automatically, destructive changes require confirmation, and blocked changes stop the deployment.
- **Rollbacks**: Queue a new deployment from any previous successful release.
- **Runtime controls**: Pause, resume, restart or cancel deployments from the project page.
- **Live logs**: Follow fetch, validate, plan, build, apply, verify and route phases as they happen.
- **Environment variables**: Encrypted at rest, imported from `.env`, and snapshotted for every deployment.
- **Domains & HTTPS**: Link Cloudflare zones; TinyCloud manages the tunnel, DNS and ingress. Request, bandwidth and visit analytics are included.
- **GitHub App**: One App per instance, account linking and commit statuses, with no personal access tokens.
- **Email notifications**: Optional Resend integration that emails project owners and the deploy requester when a deployment fails. The sending domain's MX, SPF and DKIM records are published in your linked Cloudflare zone from **Admin → Email**.
- **Projects & teams**: Admin-managed users, project owners and members, with emails visible only to their owner and admins.
- **First-run setup**: Create the first administrator from the web UI; registration stays closed after that.
- **Host & container stats**: CPU, memory, disk and uptime for the host, plus container history per project.
- **Postgres backups**: scheduled `pg_dump -Fc` backups with retention, optional S3/R2 copies, a pre-update snapshot on every update, and `tinycloud server backup` / `restore`.
- **Observability**: Prometheus metrics for the API, deployer, queues/leases, database pool and host, plus an optional internal deployer metrics listener.
- **Database Studio**: For Postgres projects, visualize schemas and relationships, run SQL, and browse or edit table rows from the project workspace.
- **TinyCloud CLI**: Generate, validate, inspect and diff `tinycloud.json` before deploying, and manage a local server installation with `tinycloud server ...`.
- **Self-hosted**: Postgres, a Go API, a Next.js UI and a deployer that is the only component with Docker access.

## 📸 Screenshots

These are only a few representative screenshots from the platform. They do not show the complete TinyCloud interface, which also includes deployments, logs, environment variables, members, settings and admin screens, and more.

**Overview**: projects, health and recent deployments across the instance.

![TinyCloud overview with projects and recent deployments](images/tiny1.png)

**Database Studio**: the schema visualizer for a Postgres project, with tables, columns, relationships and copy-as-SQL.

![TinyCloud Database Studio schema visualizer](images/tiny5.png)

**Analytics**: traffic, visits, error rate and data transferred for a project hostname.

![TinyCloud project analytics dashboard](images/tiny2.png)

**Analytics breakdown**: paths, hostnames, status codes, countries, devices, browsers and operating systems.

![TinyCloud analytics breakdown by path, status, country, device and operating system](images/tiny3.png)

**Request logs**: recent edge requests with filters for status, method, hostname and path.

![TinyCloud request logs with filters](images/tiny4.png)

## 🛠️ Development mode

The supported development path is the Compose stack described below, with every component including the deployer, so you can run real deployments against a local checkout.

> [!WARNING]
> The development stack uses development defaults and mounts the Docker socket into the deployer. Read the security notes below before exposing it to the internet.

### Requirements

- Docker with the Compose plugin
- `make`
- Go 1.26+ and Node.js 24+ only for running the API or web app locally (the CLI needs Node.js 20+)

### Full stack

```bash
cp .env.example .env
make stack-up
```

Open <http://localhost:3000>. On an empty database, TinyCloud redirects to `/setup` to create the first administrator.

| Service | Role |
| --- | --- |
| `web` | Next.js UI on port 3000 |
| `api` | Go API on `127.0.0.1:5950` for debugging |
| `deployer` | Builds and deploys projects; the only service with the Docker socket |
| `db` | Postgres 17 |

```bash
make stack-ps      # status
make stack-logs    # follow logs
make stack-down    # stop
make stack-reset   # stop and delete volumes (destructive)
```

### Local development

For UI and API work without rebuilding containers:

```bash
cp .env.example .env   # if you have not done it yet
make install
make db-up
make api-dev
```

In another terminal:

```bash
make web-dev
```

`make db-up` starts Postgres on `127.0.0.1:5433`, `make api-dev` runs the API on `127.0.0.1:5950`, and `make web-dev` runs Next.js on <http://localhost:3000>. This mode does not start the deployer, so use the full stack when you need to run deployments.

```bash
make db-reset   # remove the local Postgres volume (destructive)
make test       # backend tests
make check      # go vet + backend tests
make build      # build backend and frontend
```

Run `make help` for every target, and see [`.env.example`](.env.example) for the common settings.

## 🚀 First deploy

A deployment needs a GitHub repository with a Compose file and a valid `tinycloud.json` at the repository root. You can generate `tinycloud.json` from the web UI while linking the repository, or with the CLI. See [Project configuration](#-project-configuration) for what goes inside and how to generate it.

1. Complete `/setup` and sign in as the administrator.
2. Link a Cloudflare zone in **Domains**. A main route is required for the GitHub App, and every public hostname in `tinycloud.json` must belong to a linked zone.
3. Create the GitHub App in **Admin → GitHub**, then connect and install it from **Profile**.
4. Create a project and add its members.
5. Link the repository and branch from the project page. All repositories in the installation are listed: repositories with a valid `tinycloud.json` link directly, and repositories marked `needs tinycloud.json` or `invalid tinycloud.json` can open **Generate tinycloud.json** to inspect the Compose file, edit services, domains, ports, limits and volumes, and copy, download or commit the generated file to the branch. For public routes, pick a linked Cloudflare domain and type only the subdomain or prefix; leave it empty to use the root domain. The GitHub App needs **Contents: Read and write** to commit directly; commit and link does not queue a deployment automatically.
6. Alternatively, from your repository root run `tinycloud init .` and answer the prompts. Commit the generated `tinycloud.json` next to your Compose file and push it, then link the repository in TinyCloud. The CLI remains useful for local workflows, scripts and CI.
7. Run `tinycloud env .` in your repository to see which environment variables are required, then add their values in **Environment variables**.
8. Push to the linked branch, or start a deployment from the project page.

Optionally, configure **Admin → Email** with a Resend API key, sender and a sending domain to receive a notice when a deployment fails. The notice goes to project owners and to the user who requested the deployment, and TinyCloud never updates itself.

Each deployment moves through `fetch → validate → plan → build → apply → verify → routes → finalize`. Live events are streamed to the UI.

## 🧩 Project configuration

`tinycloud.json` is a short file at the root of the repository, next to the Compose file. It is required: TinyCloud only links a repository and branch when this file exists and is valid.

You do not have to write it by hand. When linking a repository from a project, the UI lists all repositories in the GitHub installation with their status. For repositories without `tinycloud.json` (or with an invalid file), **Generate tinycloud.json** reads the Compose file on the selected branch, suggests apps, databases, container ports, resource limits and named volumes, and validates the result against the same schema used by the deployer before you copy it, download it or commit it to the branch. An existing `tinycloud.json` is never regenerated or overwritten.

Compose describes how to run the containers. `tinycloud.json` describes how TinyCloud should treat them:

- which services are **apps** and which are **databases**;
- which apps are published on a domain, and on which container port;
- optional CPU and memory limits, which TinyCloud applies to the project containers;
- optional storage and volume size/backup policies, which TinyCloud records as declarative metadata only.

Services omitted from `tinycloud.json` still run as part of the Compose stack, but they get no public route, resource limits or volume policy. Environment variable values do not go in this file; they are defined in the TinyCloud UI.

TinyCloud applies `resources.cpu` and `resources.memory` to the project containers. It does **not** enforce `resources.storage`, volume `size` limits or volume `backup` policies: those values are recorded in the deployment plan as metadata, and backups remain the operator's responsibility. Monitor disk usage and keep your own backups.

### Minimal working example

For a Compose file with `web` and `db` services, put this `tinycloud.json` next to it:

```json
{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {
    "web": {
      "type": "app",
      "expose": [{ "domain": "app.example.com", "port": 3000 }]
    },
    "db": {
      "type": "database",
      "engine": "postgres"
    }
  }
}
```

- The keys inside `services` must match service names in the Compose file.
- `web` is exposed at `app.example.com` and forwarded to port `3000` inside the container. Use the container port, not a host port from `ports:`, and use a hostname from a Cloudflare zone linked in **Domains**. Host ports are ignored; public traffic goes through the Cloudflare tunnel.
- `db` is internal and cannot be exposed. Supported engines are `postgres`, `mysql`, `mariadb`, `mongodb`, `valkey` and `redis`. **Database Studio** is available for Postgres projects.

### Fields

Top-level fields:

| Field | Required | Description |
| --- | --- | --- |
| `version` | No, defaults to `2` | File format version. Use `2`. Version `1` is legacy and does not support `resources` or `volumes`. |
| `compose` | No, defaults to `docker-compose.yml` | Path to the Compose file, relative to the repository root. Set it explicitly if your file is named differently, for example `compose.yaml`. |
| `services` | Yes in practice | Map keyed by service name from the Compose file. A service must appear here to get a route, limits or volume policy. |

Fields inside each service:

| Field | Applies to | Required | Description |
| --- | --- | --- | --- |
| `type` | all | Yes | `app` or `database`. |
| `expose` | apps | No | List of `{ "domain": "...", "port": ... }` public routes. Omit it for private apps and workers. Databases cannot use `expose`. |
| `engine` | databases | Yes | `postgres`, `mysql`, `mariadb`, `mongodb`, `valkey` or `redis`. |
| `resources` | all | No | Optional limits: `cpu`, `memory` and `storage`. `cpu` and `memory` are applied to the container; `storage` is recorded but not enforced. Set at least one when the object is present. Sizes look like `"512MiB"` or `"1GiB"`. |
| `volumes` | all | No | Optional declarative policies for named volumes mounted by the service, keyed by volume name: `{ "size": "10GiB", "backup": true }`. `size` is required and `backup` defaults to `false`. TinyCloud records both but does not enforce size limits or run backups. |

Optional fields go inside an app or database service:

```json
"resources": { "cpu": 1, "memory": "512MiB", "storage": "1GiB" },
"volumes": { "uploads": { "size": "5GiB", "backup": true } }
```

In this example `cpu` and `memory` limit the container. `storage`, the volume `size` and `backup: true` are recorded in the plan and shown to the operator, but TinyCloud does not enforce them or create backups.

Only named volumes declared in the Compose file belong in `volumes`. Bind mounts, anonymous volumes, external volumes and custom volume drivers are rejected. A volume shared by several services is declared once, under one of them.

### Generate and validate

From the web UI, open **Link repository** (or **Change repository**) on a project, select a repository and branch, and choose **Generate tinycloud.json** when the repository is marked `needs tinycloud.json` or `invalid tinycloud.json`. TinyCloud looks for `compose.yaml`, `compose.yml`, `docker-compose.yml` and `docker-compose.yaml` at the repository root and shows warnings for things it cannot resolve automatically, such as `include`, `extends`, host port mappings, bind mounts and anonymous volumes. For each public route, select one of the Cloudflare domains linked in **Domains** and type only the subdomain or prefix, or leave it empty for the root domain. The generated config is validated against the deployer schema, the selected Compose file and the linked zones. If the GitHub App has **Contents: Read and write**, **Commit and link repository** adds `tinycloud.json` to the selected branch (without overwriting an existing file) and links the project. Without that permission, or if the branch is protected, use **Copy JSON** or **Download tinycloud.json** and commit the file manually.

For local workflows, scripts and CI, run from your repository root:

```bash
tinycloud init .       # interactive wizard, reads your Compose file
tinycloud validate .   # checks tinycloud.json against the Compose file
tinycloud inspect .    # prints the resolved deployment plan
tinycloud env .        # lists environment variables to define in the UI
tinycloud doctor .     # checks local deployment readiness
```

`tinycloud init .` walks through each Compose service and can prefill ports, resource limits and volume sizes detected in the Compose file. For scripts or CI, `tinycloud init . --yes` writes a skeleton with `services: {}`; it passes validation, but you still need to define your services before anything is exposed. Use `--force` to overwrite an existing file.

To compare against a previous release:

```bash
tinycloud diff . --baseline ../previous-release
```

Install the CLI with the CLI command shown at the top of this README before using these commands in your app repositories. To build it from source, see [`cli/README.md`](cli/README.md#development). See [`cli/README.md`](cli/README.md#tinycloudjson-reference) for the full reference and every command.

## 🏗️ Architecture

```text
back-end/   Go API and deployer
front-end/  Next.js 16 app (App Router, Tailwind)
cli/        tinycloud.json CLI and local server management
install/    Full server and CLI installer scripts
workers/    Installer Worker that resolves release versions
docker/     Development and production Compose files
```

- **web** calls same-origin `/api/*`. Next.js proxies those requests to the API, so the browser never talks to it directly.
- **api** owns auth, users, projects, domains, GitHub, email notifications, environment variables, the deployment queue and stats. It never touches Docker.
- **deployer** polls the queue, checks out the repository, validates the plan, builds and applies Compose, verifies the result, publishes routes and runs `cloudflared` connectors. It is the only component with Docker access. It processes up to `DEPLOYER_WORKERS` different projects concurrently (2 by default) while keeping each project exclusive.
- **Postgres** stores users, projects, deployment history and encrypted secrets. Advisory locks around migrations and singleton background work keep multiple API or deployer replicas from duplicating cron-like tasks such as backups, stats collection, email, reconciliation and log streaming.

## 💾 Backups and recovery

Production enables scheduled backups by default (`BACKUP_ENABLED=true`): the API runs `pg_dump -Fc` into the `tinycloud-backups` Docker volume, prunes dumps older than `BACKUP_RETENTION_DAYS` (14 by default), and can upload a copy to any S3-compatible bucket (AWS S3, Cloudflare R2, MinIO) when `BACKUP_S3_*` is configured. The full installer also writes `pre-update-<timestamp>.dump` under `<install-dir>/backups/` before updating an existing instance and aborts the update if that backup fails.

```bash
tinycloud server backup
tinycloud server restore --yes
tinycloud server restore tinycloud-20261229T100000Z.dump --yes
tinycloud server restore --remote tinycloud/tinycloud-20261229T100000Z.dump --yes
```

`restore` stops `api`, `deployer` and `web`, restores into Postgres in a single transaction, and starts them again even if the restore fails. It requires `--yes` because it overwrites the current database. A bare filename is looked up in the local backup volume; a host path is mounted read-only into the one-shot restore container.

A database dump is not a complete instance backup. Keep `.env` and the secrets that protect the data: `POSTGRES_PASSWORD` to connect, `ENCRYPTION_KEY` (and `JWT_SECRET` if `ENCRYPTION_KEY` is unset) to decrypt stored Cloudflare, GitHub and environment secrets, `JWT_SECRET` for sessions, and `DEPLOYER_TOKEN` so the recovered API and deployer can authenticate each other.

## 📈 Observability

- **API**: `GET /metrics` on the API port (`http://127.0.0.1:5950/metrics` on a production install). It is unauthenticated but bound to loopback/internal networks and is not proxied by the web app.
- **Deployer**: optional Prometheus listener configured by `METRICS_ADDR` (default `127.0.0.1:9091`; production Compose binds `0.0.0.0:9091` inside the Compose network only). Set it to `off` or empty to disable.

Metrics use low-cardinality labels (HTTP routes use ServeMux patterns, never raw paths) and cover HTTP requests/SSE slots, Postgres pool and queue/lease state, host CPU/memory/disk, backup runs, and deployer heartbeats, active work and loops. `tinycloud_build_info` exposes the component version.

The admin **Stats** page renders a live **Metrics** section from the authenticated `GET /admin/stats/metrics` endpoint. The API gathers its own registry and scrapes the deployer through `DEPLOYER_METRICS_URL` (the Compose stacks wire `http://deployer:9091/metrics` automatically; leave it empty to show only API, queue and backup metrics). The deployer section degrades gracefully when its metrics listener is unreachable.

## 🔐 Before exposing it

- Change `JWT_SECRET` (16+ characters) and set a stable 32-byte `ENCRYPTION_KEY`: `openssl rand -base64 32`.
- Set a long random `DEPLOYER_TOKEN`; it is the shared secret between the API and the deployer. The development stack ships a known default, so replace it before exposing the instance.
- Use a scoped Cloudflare token: **Zone → Zone → Read**, **Zone → DNS → Edit**, **Account → Cloudflare Tunnel → Edit**, and optionally **Zone → Analytics → Read** for usage data.
- Create the GitHub App on a public HTTPS URL. If Cloudflare Access protects the instance, bypass `/api/webhooks/github`, `/api/github/manifest/callback` and `/api/github/callback`.
- Serve the instance over HTTPS, keep `.env` out of Git, and add rate limiting at the proxy if the instance is public.
- Passwords use bcrypt, sessions expire after 24 hours, and Cloudflare/GitHub credentials are encrypted with AES-256-GCM.

## ⭐ Star History

<p align="center">
  <a href="https://star-history.com/#FredyRivera-dev/TinyCloud&Date"><img alt="Star history chart" src="https://shieldcn.dev/chart/github/stars/FredyRivera-dev/TinyCloud.svg?theme=violet&amp;font=geist&amp" /></a>
</p>

## 📄 License

Apache-2.0. See [LICENSE](LICENSE).
