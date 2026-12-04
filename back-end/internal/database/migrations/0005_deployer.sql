-- Deployments, the deployer queue and container metrics.
--
-- The API owns deployment records, environment values, routes and status. The
-- deployer only reads leased work, writes phase/events/metrics, and asks the API
-- to apply public routes. Postgres is the shared state store; the API never
-- needs access to the Docker socket.

CREATE TABLE deployments (
  id UUID PRIMARY KEY,
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  repo_full_name TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL DEFAULT '',
  commit_sha TEXT NOT NULL,
  trigger TEXT NOT NULL CHECK (trigger IN ('webhook', 'manual', 'rollback', 'confirm')),
  status TEXT NOT NULL CHECK (
    status IN ('queued', 'running', 'awaiting_confirmation', 'succeeded', 'failed', 'cancelled')
  ),
  phase TEXT NOT NULL DEFAULT 'queued',
  base_deployment_id UUID REFERENCES deployments(id) ON DELETE SET NULL,
  rollback_of UUID REFERENCES deployments(id) ON DELETE SET NULL,
  config_json JSONB,
  compose_json JSONB,
  compose_digest TEXT NOT NULL DEFAULT '',
  change_plan JSONB,
  confirmation_hash TEXT NOT NULL DEFAULT '',
  confirmed_by UUID REFERENCES users(id) ON DELETE SET NULL,
  confirmed_at TIMESTAMPTZ,
  image_digests JSONB NOT NULL DEFAULT '{}'::jsonb,
  env_revision TEXT NOT NULL DEFAULT '',
  env_snapshot_enc BYTEA,
  route_set JSONB,
  requested_by UUID REFERENCES users(id) ON DELETE SET NULL,
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_expires_at TIMESTAMPTZ,
  heartbeat_at TIMESTAMPTZ,
  cancel_requested BOOLEAN NOT NULL DEFAULT false,
  error TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ,
  finished_at TIMESTAMPTZ
);

-- One running deployment per project, and at most one pending deployment.
-- A new push updates the pending row in place instead of growing the queue.
CREATE UNIQUE INDEX deployments_one_running_uq ON deployments (project_id) WHERE status = 'running';
CREATE UNIQUE INDEX deployments_one_pending_uq ON deployments (project_id)
  WHERE status IN ('queued', 'awaiting_confirmation');
CREATE INDEX deployments_project_created_idx ON deployments (project_id, created_at DESC);
CREATE INDEX deployments_lease_idx ON deployments (lease_expires_at)
  WHERE status = 'running';

ALTER TABLE projects
  ADD COLUMN current_deployment_id UUID REFERENCES deployments(id) ON DELETE SET NULL;

CREATE TABLE deployment_events (
  id BIGSERIAL PRIMARY KEY,
  deployment_id UUID NOT NULL REFERENCES deployments(id) ON DELETE CASCADE,
  level TEXT NOT NULL DEFAULT 'info' CHECK (level IN ('debug', 'info', 'warn', 'error')),
  phase TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL,
  metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX deployment_events_deployment_idx ON deployment_events (deployment_id, id);

CREATE TABLE project_env_vars (
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$'),
  value_enc BYTEA NOT NULL,
  revision UUID NOT NULL,
  updated_by UUID REFERENCES users(id) ON DELETE SET NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, name)
);

CREATE TABLE deployer_instances (
  id TEXT PRIMARY KEY,
  hostname TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT '',
  started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX deployer_instances_heartbeat_idx ON deployer_instances (heartbeat_at DESC);

-- Connector containers are owned by the deployer. The API only reads this
-- table to show status and never starts cloudflared itself.
CREATE TABLE connector_instances (
  account_id UUID PRIMARY KEY REFERENCES cloudflare_accounts(id) ON DELETE CASCADE,
  container_id TEXT NOT NULL DEFAULT '',
  container_name TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'unknown',
  error TEXT NOT NULL DEFAULT '',
  started_at TIMESTAMPTZ,
  heartbeat_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE container_samples (
  sampled_at TIMESTAMPTZ NOT NULL,
  container_id TEXT NOT NULL,
  project_id UUID REFERENCES projects(id) ON DELETE CASCADE,
  deployment_id UUID REFERENCES deployments(id) ON DELETE SET NULL,
  service TEXT NOT NULL DEFAULT '',
  container_name TEXT NOT NULL DEFAULT '',
  cpu_pct DOUBLE PRECISION NOT NULL DEFAULT 0,
  mem_used_bytes BIGINT NOT NULL DEFAULT 0,
  mem_limit_bytes BIGINT NOT NULL DEFAULT 0,
  net_rx_bytes BIGINT NOT NULL DEFAULT 0,
  net_tx_bytes BIGINT NOT NULL DEFAULT 0,
  pids INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT '',
  health TEXT NOT NULL DEFAULT '',
  restart_count INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (sampled_at, container_id)
);

CREATE INDEX container_samples_project_idx ON container_samples (project_id, sampled_at DESC);
CREATE INDEX container_samples_deployment_idx ON container_samples (deployment_id, sampled_at DESC);

-- Deployment-owned public routes. Existing main routes keep empty project and
-- deployment references. state=removing lets the API publish a new route set
-- before deleting an old hostname.
ALTER TABLE domain_routes
  ADD COLUMN project_id UUID REFERENCES projects(id) ON DELETE CASCADE,
  ADD COLUMN deployment_id UUID REFERENCES deployments(id) ON DELETE SET NULL,
  ADD COLUMN service TEXT NOT NULL DEFAULT '',
  ADD COLUMN state TEXT NOT NULL DEFAULT 'active'
    CHECK (state IN ('pending', 'active', 'removing'));

CREATE INDEX domain_routes_project_idx ON domain_routes (project_id)
  WHERE project_id IS NOT NULL;
