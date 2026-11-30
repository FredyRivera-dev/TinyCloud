<div align="center">

# TinyCloud

<img src="/images/tinycloud-brand.png" width="800"/>

A mini-cloud for deploying your projects.

TinyCloud is a small, self-hostable web app built around five things: **users**,
**projects**, **project membership**, **host stats**, and optional **Cloudflare
domains**. It is a Go API backed by Postgres with a Next.js frontend. This
version intentionally leaves out instances, Docker orchestration, Tailscale and
deploy pipelines. A per-instance GitHub App can link repositories to projects;
commit checks are placeholders until deployments exist.

</div>

## Features

- First-run setup: the first administrator is created from the web UI.
- Admin-managed user accounts (registration is disabled).
- Projects with `owner` / `member` roles and admin-only project creation.
- Host-only stats (CPU, RAM, disk, uptime) sampled every 60 seconds, kept 90 days.
- Optional Cloudflare domains: link one or more zones, share a tunnel per
  Cloudflare account, and see request, bandwidth and visit usage on the same page.
- One GitHub App per instance, created through GitHub's manifest flow. Users
  link their GitHub account from their profile, and admins or project owners
  link a repository with `tinycloud.json` from the project page.
- Placeholder check endpoints and disabled UI until deployments are added.
- One frontend that works locally, on Vercel, and in a shared Docker instance.

## Repository layout

```
back-end/    Go API (net/http, pgxpool, embedded SQL migrations)
front-end/   Next.js 16 app (App Router, Tailwind, shadcn-style UI)
docker/      Development compose files
Makefile     Local and Docker workflows
```

## Requirements

- Go 1.26 or newer
- Node.js 24 or newer
- npm
- Docker (for the Postgres container or the full stack)

## Quick start (local development)

```bash
cp .env.example .env
make db-up      # Postgres on 127.0.0.1:5433
make api-dev    # Go API on 127.0.0.1:5950

# in another terminal
make web-dev    # Next.js on http://localhost:3000
```

Open <http://localhost:3000>. On an empty database the login page redirects to
`/setup`, where you create the first administrator and are signed in
automatically.

To start over from scratch:

```bash
make db-reset   # removes the development Postgres volume (destructive)
```

## First-run setup

- `GET /setup/status` is public and returns `{ "needs_setup": true }` while the
  users table is empty.
- `POST /setup` creates the first `admin` and returns a session token. It uses a
  Postgres advisory transaction lock, so concurrent setup requests cannot create
  two administrators; after the first success it returns `409`.
- Once any user exists, `/setup` redirects to `/login`.

An optional environment bootstrap remains available for automated deployments:

```env
ADMIN_EMAIL=admin@example.com
ADMIN_PASSWORD=a-long-password
ADMIN_USERNAME=admin
ADMIN_DISPLAY_NAME=TinyCloud Admin
```

Set both `ADMIN_EMAIL` and `ADMIN_PASSWORD` to seed the first administrator on
startup. Leave both empty (the default in the compose files) to use the UI.

## Roles and permissions

There are two independent role systems:

- **Global role:** `admin` or `user`.
- **Project role:** `owner` or `member`.

| Action | Global admin | Project owner | Project member |
| --- | --- | --- | --- |
| See all projects | yes | only memberships | only memberships |
| Create / delete projects | yes | no | no |
| Edit project name / description | yes | yes | no |
| Change project slug | yes | no | no |
| Add / remove regular members | yes | yes | no |
| Promote / demote owners | yes | no | no |
| Remove another owner | yes | no | no |
| View host stats | yes | no | no |
| Create / delete users | yes | no | no |

Additional rules:

- The admin who creates a project becomes its `owner` automatically.
- Non-members of a project receive `404` (the project's existence is not leaked).
- Deleting a project is a soft delete: its name and slug become reusable and the
  memberships are removed.
- A user cannot delete their own account, and the last administrator cannot be
  deleted.

## Privacy

- Email addresses are visible only to the owner of the account and to global
  admins.
- User search (used to add project members) and member lists never include email.
- Avatars are generated from the username, so they do not expose the email.

## Host stats

Stats are admin-only. In this version the collector reads directly from the host
filesystem, so the API needs no Docker socket access. That keeps the current
deployment small; a future version can add Docker-backed features without this
being a permanent design constraint.

- Sampling interval: `STATS_INTERVAL` (default `60s`, minimum `5s`).
- Retention: `STATS_RETENTION_DAYS` (default `90`, maximum `3660`).
- `HOST_PROC` and `HOST_ROOT` select the `/proc` and root filesystem paths.
- The full compose stack mounts the real host paths read-only:

  ```yaml
  volumes:
    - /proc:/host/proc:ro
    - /:/host:ro
  ```

  with `HOST_PROC=/host/proc` and `HOST_ROOT=/host`.

> With Docker Desktop on macOS or Windows, `/proc` and `/` are those of the Linux
> VM, not of the host operating system.

## Cloudflare domains

Domains are optional and admin-only. The setup screen offers to link one, and
the **Domains** page can add more at any time. A domain is a Cloudflare zone
that is already active in the account that owns the API token.

How linking works:

1. The API resolves the zone and its Cloudflare account from the domain name and
   API token. The token is verified by using it; it is never echoed back.
2. If the account is new, a remotely-managed tunnel named `tinycloud` is created.
   Every domain in the same Cloudflare account reuses that tunnel.
3. A proxied `CNAME` points the chosen hostname at
   `<tunnel_id>.cfargotunnel.com`. The apex is supported through Cloudflare's
   CNAME flattening.
4. Remote ingress sends the hostname to `DOMAIN_MAIN_TARGET`, which is
   `http://web:3000` in the Docker stack and `http://localhost:3000` in local
   development.
5. The API starts one `cloudflared` child process per Cloudflare account with
   the tunnel token supplied through the environment. The child receives only
   the tunnel token and basic runtime variables (home, `PATH`, proxy and TLS
   certificate paths); API secrets such as `DATABASE_URL` and `JWT_SECRET` are
   not inherited.

The link flow is lazy and reversible:

- The tunnel is created only when the account has at least one route.
- Removing the last domain from an account stops the connector and deletes the
  tunnel. A tunnel that is already gone counts as success.
- Unlinking removes the route's DNS record and ingress entry. Removing a domain
  does not touch the zone or unrelated DNS records.

Subdomains are a single label (`cloud`, `app-1`). Leaving the subdomain empty
uses the zone apex. `api`, `www`, `mail`, `smtp`, `imap`, `pop`, `ftp` and `admin`
are reserved. Multi-level subdomains such as `a.b.example.com` require a paid
Cloudflare Advanced Certificate.

### Multiple domains and accounts

A Cloudflare account can contain several zones. Linking a second domain from the
same account reuses the existing `tinycloud` tunnel and connector; TinyCloud
only adds the new DNS record and ingress rule. Linking a domain from another
account creates a separate tunnel and a separate `cloudflared` process.

When linking a second domain in the same account, the API token can be left
empty: the API tries the tokens already stored. If the stored token is scoped to
the first zone only, enter a token that can read the new zone. A token entered
for an existing account replaces the token stored for that whole account, so it
must keep access to every linked zone.

### API token permissions

Create a scoped token in the Cloudflare dashboard with:

- **Zone → Zone → Read**
- **Zone → DNS → Edit**
- **Account → Cloudflare Tunnel → Edit**
- **Zone → Analytics → Read** (for the Usage section)
- **Account → Account Analytics → Read** (optional, for account-level datasets)

The first three are required to link a domain. Analytics Read is optional: when
it is missing, the domain still links and the Usage section explains that traffic
stats need the extra permission. Tokens are encrypted at rest with AES-256-GCM
and are never returned by the API or written to logs.

Set `ENCRYPTION_KEY` to a stable 32-byte key before storing domains. When it is
empty, the API derives a key from `JWT_SECRET` and logs a warning; rotating
`JWT_SECRET` afterwards makes stored tokens unreadable. Generate a key with:

```bash
openssl rand -base64 32
```

### Usage analytics

Usage appears below the linked domains on the Domains page. It uses Cloudflare's
GraphQL Analytics API (`httpRequestsAdaptiveGroups`) for requests, edge response
bytes and visits per hostname, with a 7, 14 or 30 day range. Results are cached
for one minute.

Cloudflare's HTTP dataset is sampled, so the numbers are useful estimates rather
than billing-grade counters. Tunnel status is separate: it comes from the tunnel
detail and connections endpoints, and the connector badge reflects the local
`cloudflared` process. WAN tunnel analytics do not apply to `cloudflared`
tunnels; traffic is attributed through the route hostnames instead.

For local development, install `cloudflared` (or point `CLOUDFLARED_PATH` at it)
and set `DOMAIN_MAIN_TARGET=http://localhost:3000`. The Docker API image already
contains the connector.

## GitHub App

TinyCloud uses one GitHub App per instance. The admin creates it from
`/admin/github` through GitHub's manifest flow, then users link their GitHub
account from `/profile`. Account linking only grants repository access; it is
not a sign-in method.

### Requirements

- At least one Cloudflare domain with a main route. The admin selects the
  canonical domain when creating the App, and TinyCloud uses
  `https://<main-hostname>` for the App URL, callbacks and webhook.
- The public URL must be reachable by GitHub over HTTPS.
- If Cloudflare Access protects the instance, bypass these paths:
  `/api/webhooks/github`, `/api/github/manifest/callback` and
  `/api/github/callback`. GitHub sends webhooks and redirects browsers there
  without a Cloudflare session.

### Create and install

1. Sign in as an admin and open `/admin/github`.
2. Select the canonical domain, the App owner (your account or an organization)
   and optionally a name.
3. Continue to GitHub, review the manifest and create the App. GitHub returns the
   credentials to TinyCloud, where they are encrypted with `ENCRYPTION_KEY`.
4. Open `/profile` and connect GitHub. Install the App on your account or
   organization. Organization owners may need to approve an install request.
5. In a project, an admin or the project owner opens the repository card and
   links a branch. Only repositories with a valid `tinycloud.json` are listed.

The App requests `checks: write`, `contents: read` and `metadata: read`. It
subscribes to repository and push events. GitHub sends installation and
installation repository events to every App automatically, so they are not
listed in the manifest. Checks are not implemented yet: the check endpoints are
placeholders and the UI button is disabled until deployments exist.

Installation tokens are cached in memory only. Removing the App configuration
from the danger zone deletes the encrypted credentials and repository links from
TinyCloud, but does not delete the App on GitHub. The canonical domain cannot be
unlinked while the App configuration exists.

## Docker

### Postgres only

```bash
make db-up     # start
make db-logs   # follow logs
make db-down   # stop
make db-reset  # stop and delete the volume (destructive)
```

Compose file: `docker/docker.dev.postgres.yml`. Postgres listens on
`127.0.0.1:5433` to avoid clashing with a local server on 5432.

### Full validation stack

```bash
make stack-up     # build and start db + api + web
make stack-ps     # status
make stack-logs   # follow logs
make stack-down   # stop
make stack-reset  # stop and delete the volume (destructive)
```

Compose file: `docker/docker.dev.full.yml`.

- **web**: publicly exposed on <http://localhost:3000>.
- **api**: exposed only on `127.0.0.1:5950` for debugging.
- **db**: internal only.

The API image includes `cloudflared`. Linked domains route through the tunnel to
`http://web:3000` inside the compose network, so the web port does not need to be
public for Cloudflare traffic. The connector is supervised by the API, not by a
separate compose service; this avoids mounting the Docker socket.

The frontend calls same-origin `/api/*`, and Next.js rewrites those requests to
`API_PROXY_TARGET`. The target is baked in at build time, so the compose file
passes `http://api:5950` as a Docker build arg.

There is no production compose file yet; these files are for development and
end-to-end validation.

## Vercel

Deploy `front-end` as the project root and set:

```env
API_PROXY_TARGET=https://api.your-domain.example
```

Notes:

- `API_PROXY_TARGET` is read by `next.config.ts` during `next build`; changing it
  requires a new deployment.
- The API must be reachable from Vercel over HTTPS.
- If the API links domains while the frontend is hosted on Vercel, set
  `DOMAIN_MAIN_TARGET` on the API to the Vercel URL (for example
  `https://tinycloud.vercel.app`). The tunnel connector runs next to the API, so
  it cannot reach a `web` service that only exists in the Docker stack.
- Requests from the browser go to the Vercel app and are proxied server-side, so
  browser CORS does not apply to the normal flow.
- If you call the API directly from another origin, add that origin to
  `CORS_ORIGIN` on the API.

## Environment variables

Backend (`back-end/`):

| Variable | Default | Notes |
| --- | --- | --- |
| `DATABASE_URL` | required | Postgres connection string |
| `JWT_SECRET` | required | At least 16 characters |
| `HOST` / `PORT` | `0.0.0.0` / `5950` | API listen address |
| `CORS_ORIGIN` | localhost:3000 origins | Comma-separated allowed origins |
| `ADMIN_EMAIL` | empty | Optional bootstrap admin email |
| `ADMIN_USERNAME` | `admin` | Optional bootstrap username |
| `ADMIN_DISPLAY_NAME` | `TinyCloud Admin` | Optional bootstrap display name |
| `ADMIN_PASSWORD` | empty | Optional bootstrap password (min 8 chars) |
| `STATS_INTERVAL` | `60s` | Host sampling interval |
| `STATS_RETENTION_DAYS` | `90` | Host sample retention |
| `HOST_PROC` | `/proc` | Path to host `/proc` |
| `HOST_ROOT` | `/` | Path to host root filesystem |
| `ENCRYPTION_KEY` | empty | Base64/hex 32-byte key for Cloudflare tokens and GitHub App credentials |
| `CLOUDFLARED_PATH` | `cloudflared` | Connector binary path |
| `DOMAIN_MAIN_TARGET` | `http://web:3000` | Ingress target for the main app |
| `CLOUDFLARE_TUNNEL_NAME` | `tinycloud` | Shared tunnel name per account |
| `CLOUDFLARE_API_BASE_URL` | `https://api.cloudflare.com/client/v4` | Advanced: API base URL override |
| `GITHUB_API_BASE_URL` | `https://api.github.com` | Advanced: GitHub API base URL override |
| `GITHUB_WEB_BASE_URL` | `https://github.com` | Advanced: GitHub web base URL override |
| `PG_POOL_MAX` | `10` | Max Postgres connections |
| `PG_POOL_MIN` | `2` | Warm Postgres connections |
| `PG_POOL_MAX_LIFETIME` | `30m` | Connection max age |
| `PG_POOL_MAX_IDLE` | `5m` | Max idle time |
| `PG_POOL_HEALTH_PERIOD` | `30s` | Pool health check period |
| `PG_CONNECT_TIMEOUT` | `10s` | Initial connection timeout |

Frontend (`front-end/`):

| Variable | Default | Notes |
| --- | --- | --- |
| `API_PROXY_TARGET` | `http://127.0.0.1:5950` | Build-time `/api` rewrite target |
| `API_URL` / `NEXT_PUBLIC_API_URL` | `/api` | Optional direct API base URL |

## API overview

All protected routes expect `Authorization: Bearer <token>`. Errors use
`{ "error": "...", "message": "..." }`.

| Method | Path | Access |
| --- | --- | --- |
| `GET` | `/healthz` | public |
| `GET` | `/setup/status` | public |
| `POST` | `/setup` | public, only while no users exist |
| `POST` | `/auth/login` | public |
| `GET` / `PATCH` | `/auth/me` | authenticated |
| `GET` | `/users?q=` | authenticated |
| `GET` | `/users/{username}` | authenticated |
| `GET` / `POST` | `/admin/users` | admin |
| `DELETE` | `/admin/users/{id}` | admin |
| `GET` | `/projects` | authenticated (scoped) |
| `POST` | `/projects` | admin |
| `GET` / `PATCH` | `/projects/{id}` | member / owner or admin |
| `DELETE` | `/projects/{id}` | admin |
| `GET` / `POST` | `/projects/{id}/members` | member / owner or admin |
| `PATCH` | `/projects/{id}/members/{userId}` | admin |
| `DELETE` | `/projects/{id}/members/{userId}` | owner (members only) or admin |
| `GET` | `/admin/stats/overview` | admin |
| `GET` | `/admin/stats/history?days=&tz=` | admin |
| `GET` / `POST` | `/admin/domains` | admin |
| `GET` | `/admin/domains/usage?days=` | admin |
| `POST` | `/admin/domains/{id}/sync` | admin |
| `DELETE` | `/admin/domains/{id}` | admin; blocked while the domain is the GitHub App canonical domain |
| `GET` | `/admin/github` | admin |
| `POST` | `/admin/github/manifest` | admin |
| `POST` | `/admin/github/sync` | admin |
| `DELETE` | `/admin/github` | admin |
| `GET` | `/profile/github` | authenticated |
| `GET` | `/profile/github/connect-url` | authenticated |
| `GET` | `/github/manifest/callback` | public, single-use state |
| `GET` | `/github/callback` | public, single-use state |
| `POST` | `/webhooks/github` | public, HMAC signature |
| `GET` | `/projects/{id}/source` | member / owner or admin |
| `GET` | `/projects/{id}/source/repos` | owner or admin |
| `GET` | `/projects/{id}/source/branches` | owner or admin |
| `POST` / `DELETE` | `/projects/{id}/source` | owner or admin |
| `GET` | `/projects/{id}/checks` | member / owner or admin; placeholder response |
| `POST` | `/projects/{id}/source/check` | owner or admin; returns 501 until deployments exist |

## Development commands

```bash
make help     # list targets
make install  # install backend modules and frontend dependencies
make test     # backend tests
make check    # go vet + tests
make build    # build backend and frontend
make fmt      # gofmt
```

## Security notes

- Set a long, random `JWT_SECRET` outside development.
- Set a stable `ENCRYPTION_KEY` before linking Cloudflare domains. Treat it like
  any other production secret: losing it makes stored API tokens unreadable.
- Put the public deployment behind TLS and a reverse proxy.
- TinyCloud does not ship rate limiting; add it at the proxy for public
  deployments.
- Passwords are hashed with bcrypt and JWTs expire after 24 hours.
- Cloudflare API tokens are scoped, encrypted at rest and never returned by the
  API. Use a dedicated token per deployment rather than a global API key.
- GitHub App credentials are encrypted with the same `ENCRYPTION_KEY`. Webhook
  deliveries are verified with HMAC-SHA256, and installation tokens are cached
  in memory only.
- Bypass Cloudflare Access for the GitHub webhook and callback paths listed in
  the GitHub App section, and keep the webhook secret only in TinyCloud.
