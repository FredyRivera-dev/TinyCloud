# TinyCloud backend agent guide

Go 1.26 (`tinycloud/backend`), PostgreSQL through pgx/v5, no ORM. Two binaries:
the API (control plane) and the deployer (data plane). The frontend lives in
`../front-end`.

## Commands

- `go test ./...`, `go vet ./...`, `gofmt -w ./cmd ./internal`.
- `make db-up` starts the development Postgres on port 5433. Then
  `TEST_DATABASE_URL='postgres://tinycloud:tinycloud@127.0.0.1:5433/tinycloud?sslmode=disable' go test ./...`
  runs the integration tests; without `TEST_DATABASE_URL` they skip.
- `go run ./cmd/api` (needs `DATABASE_URL` and `JWT_SECRET`),
  `go run ./cmd/deployer`.
- `make check` runs vet plus tests; `make build` builds backend and frontend.
- `back-end/Dockerfile` has the `api` and `deployer` targets.

## Architecture

- `cmd/api`: HTTP control plane. It owns auth, users, projects, domains,
  GitHub, environment variables, the deployment queue and stats. It must never
  talk to Docker.
- `cmd/deployer`: data plane. It owns the Docker socket, leases deployments and
  runtime commands from Postgres, runs compose, builds and rollbacks, and calls
  the private API (`/internal/*`) for env, routes and GitHub status.
- `internal/api`: handlers, middleware, SSE and route registration.
- `internal/deployments`: queue and state machine (deployments, leases,
  commands, events, logs, stats). Its SQL lives here.
- `internal/deploy`: deployer pipeline, compose normalization, change plans,
  Docker runner and git checkout.
- `internal/domains`: Cloudflare accounts, tunnels, DNS, ingress and project
  routes.
- `internal/github`: GitHub App manifest and OAuth, repository links, webhooks
  and commit status.
- `internal/secrets`: AES-256-GCM for tokens and environment snapshots.
- `internal/config`: environment configuration with validation.
- `internal/database`: pgx pool and embedded migrations.
- `internal/users`, `auth`, `projects`, `hoststats`, `dbstudio`, `updates`,
  `tunnel`, `projectconfig`: focused stores and services.

## Data and invariants

- Postgres is both the database and the queue. Use pgx/v5 and parameterized SQL,
  and keep queries in the store package that owns them. No ORM.
- Migrations are embedded (`//go:embed migrations/*.sql`) and applied in order at
  startup. NEVER edit an applied migration; add the next numbered file.
- Deployment status: `queued`, `running`, `awaiting_confirmation`,
  `succeeded`, `failed`, `cancelled`. Partial unique indexes allow one running
  and one pending deployment per project.
- Leases use `lease_owner` as a fencing token plus `lease_expires_at`. Every
  state write checks the owner and heartbeats extend the lease.
- Project advisory locks (`pg_advisory_xact_lock(hashtext(project_id))`)
  serialize enqueue, delete and command work. Leasing uses
  `pg_try_advisory_xact_lock` and must never wait while holding a row lock. A
  project must never run a deployment and a runtime command at the same time.
- Cancellation is a flag (`cancel_requested`) while running; terminal
  transitions clear it. Use `context.WithoutCancel` for terminal writes and
  cleanup after a cancelled context.
- The API and deployer share Postgres but not Docker. `/internal/*` is
  authenticated with `DEPLOYER_TOKEN`.
- GitHub webhook deliveries are idempotent: a delivery is complete only after
  the deployment is queued, and duplicates are deduplicated by delivery id and
  by project plus commit SHA.
- Never log decrypted secrets, environment values or Cloudflare and GitHub
  tokens.

## Code style

- gofmt, idiomatic Go, standard library first. Wrap errors with `%w` and
  context. No panics in request paths.
- Comments explain why, in English. Exported identifiers get doc comments.
- Pass contexts through. Never use `context.Background()` in a request path
  except for fully detached terminal or cleanup work with a timeout.
- Use `slog` structured logging with stable keys.
- Validate input at the boundary (API handlers, config) and return typed errors
  that the API maps to HTTP status codes.

## Testing

- Tests live next to the code. Integration tests require `TEST_DATABASE_URL`
  and call `t.Skip` otherwise; the fixture pattern is in
  `internal/deployments/commands_test.go`.
- Use `httptest` for HTTP handlers and for fake Cloudflare or GitHub upstreams
  instead of real services.
- For concurrency changes run `go test -race` on the affected package.
- `go vet ./...` must pass and `gofmt -l` must stay empty.

## Gotchas

- Do not edit migrations that already shipped; add a new numbered one.
- Do not run `docker compose` against the production stack from tests or agent
  work.
- The deployer may run as one instance, but lease logic must stay crash-safe:
  assume two deployers can race.
- Cloudflare calls are serialized per account with a keyed mutex, not globally.
- Request timeouts: normal API 20s, internal API 90s, SSE endpoints exempt.
