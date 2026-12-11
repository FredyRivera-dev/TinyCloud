<div align="center">

# TinyCloud

<img src="images/tinycloud-brand.png" width="800" alt="TinyCloud" />

Push to GitHub. TinyCloud builds your stack, routes it to a domain, and keeps it running on your own server.

</div>

> **Status:** TinyCloud is in active development. There is no general installer yet; the supported setup is the development stack described below.

## 🧭 What TinyCloud is

TinyCloud is a **mini Platform as a Service (PaaS)**: a small platform that takes a Docker Compose repository and runs it on a single host with the workflow of a PaaS (Git deploys, public routes, environment variables, logs and rollbacks) without a cluster or a managed platform.

It is intentionally not:

- a VPS or infrastructure manager;
- a Kubernetes distribution;
- a general-purpose cloud API.

## ✨ Features

- **Git deploys**: Link a repository branch, deploy manually, or deploy automatically on every push.
- **Docker Compose native**: Build or pull every service in your Compose file, with CPU and memory limits from `tinycloud.json`.
- **Selective public routes**: Expose only the services you choose, on hostnames from your linked Cloudflare zones.
- **Deployment plans**: Every deploy after the first is compared with the running release. Safe changes apply automatically, destructive changes require confirmation, and blocked changes stop the deployment.
- **Rollbacks**: Queue a new deployment from any previous successful release.
- **Runtime controls**: Pause, resume, restart or cancel deployments from the project page.
- **Live logs**: Follow fetch, validate, plan, build, apply, verify and route phases as they happen.
- **Environment variables**: Encrypted at rest, imported from `.env`, and snapshotted for every deployment.
- **Domains & HTTPS**: Link Cloudflare zones; TinyCloud manages the tunnel, DNS and ingress. Request, bandwidth and visit analytics are included.
- **GitHub App**: One App per instance, account linking and commit statuses, with no personal access tokens.
- **Projects & teams**: Admin-managed users, project owners and members, with emails visible only to their owner and admins.
- **First-run setup**: Create the first administrator from the web UI; registration stays closed after that.
- **Host & container stats**: CPU, memory, disk and uptime for the host, plus container history per project.
- **TinyCloud CLI**: Generate, validate, inspect and diff `tinycloud.json` before deploying, and manage a local server installation with `tinycloud server ...`.
- **Self-hosted**: Postgres, a Go API, a Next.js UI and a deployer that is the only component with Docker access.

## 📦 Installation

There are two installers, because a server operator and an app developer
need different things on different machines. See
[`install/README.md`](install/README.md) for options, version selection,
release assets and the installer Worker.

**Full server (Linux with Docker):**

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/full | bash
```

The full installer downloads the selected release, generates the instance
secrets into a `600` `.env`, and starts the production stack from
`docker/docker.prod.full.yml`. Ports bind to loopback only. Re-running it
updates the source tree and preserves the `.env` and Docker volumes.

**CLI only (Node.js 20+):**

```bash
curl -fsSL https://installer.tinycloudapp.online/installer/cli | bash
```

This installs the `tinycloud` command for generating and validating
`tinycloud.json` in user projects. It does not start a server.

Once TinyCloud is installed on a host, the same binary manages that local
installation. This namespace is Docker Compose only: it never calls the
API, needs no login, and does not manage user projects or deployments.

```bash
tinycloud server install
tinycloud server start
tinycloud server stop
tinycloud server restart
tinycloud server status
tinycloud server logs
tinycloud server update
```

The installer Worker is live at `installer.tinycloudapp.online` for the
`main` branch scripts. Until the first GitHub release is published, append
`?v=main` to the canonical commands above; `latest` and pinned versions
return `404` by design because no release assets exist yet. The raw scripts
in [`install/`](install/) also work directly from GitHub:

```bash
curl -fsSL https://raw.githubusercontent.com/FredyRivera-dev/tinycloud/main/install/full.sh | bash
curl -fsSL https://raw.githubusercontent.com/FredyRivera-dev/tinycloud/main/install/cli.sh | bash
```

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

A deployment needs a GitHub repository with a Compose file and a valid `tinycloud.json`.

1. Complete `/setup` and sign in as the administrator.
2. Link a Cloudflare zone in **Domains**. A main route is required for the GitHub App, and every public hostname must belong to a linked zone.
3. Create the GitHub App in **Admin → GitHub**, then connect and install it from **Profile**.
4. Create a project and add its members.
5. Link the repository and branch from the project page.
6. Add the environment variables reported by `tinycloud env` in **Environment variables**.
7. Push to the linked branch, or start a deployment from the project page.

Each deployment moves through `fetch → validate → plan → build → apply → verify → routes → finalize`. Live events are streamed to the UI.

## 🧩 Project configuration

`tinycloud.json` lives at the repository root, next to the Compose file. It declares which services are apps or databases, which apps get a public route, and what resources they use.

```json
{
  "version": 2,
  "compose": "docker-compose.yml",
  "services": {
    "web": {
      "type": "app",
      "expose": [{ "domain": "app.example.com", "port": 3000 }],
      "resources": { "cpu": 1, "memory": "512MiB" }
    },
    "db": {
      "type": "database",
      "engine": "postgres"
    }
  }
}
```

Generate and check it with the CLI:

```bash
cd cli
npm install
npm run build
npm link

tinycloud init .
tinycloud validate .
tinycloud inspect .
tinycloud diff . --baseline ../previous-release
tinycloud doctor .
```

`tinycloud env` lists the variables the UI must provide. See [`cli/README.md`](cli/README.md) for the full schema and every command.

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
- **api** owns auth, users, projects, domains, GitHub, environment variables, the deployment queue and stats. It never touches Docker.
- **deployer** polls the queue, checks out the repository, validates the plan, builds and applies Compose, verifies the result, publishes routes and runs `cloudflared` connectors. It is the only component with Docker access.
- **Postgres** stores users, projects, deployment history and encrypted secrets.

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
