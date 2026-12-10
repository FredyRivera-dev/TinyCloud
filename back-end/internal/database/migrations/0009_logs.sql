-- Raw build and container logs. Deployment events remain the compact audit
-- trail; these tables hold the high volume output shown in the log viewers.
-- Both are written by the deployer, which is the only process with Docker
-- access. The API reads them for project members.

CREATE TABLE deployment_logs (
  id BIGSERIAL PRIMARY KEY,
  deployment_id UUID NOT NULL REFERENCES deployments(id) ON DELETE CASCADE,
  stream TEXT NOT NULL DEFAULT 'build' CHECK (stream IN ('build')),
  message TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX deployment_logs_deployment_idx ON deployment_logs (deployment_id, id);
CREATE INDEX deployment_logs_created_idx ON deployment_logs (created_at);

CREATE TABLE container_logs (
  id BIGSERIAL PRIMARY KEY,
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  deployment_id UUID REFERENCES deployments(id) ON DELETE SET NULL,
  container_id TEXT NOT NULL,
  container_name TEXT NOT NULL DEFAULT '',
  service TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL,
  logged_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX container_logs_project_idx ON container_logs (project_id, id);
CREATE INDEX container_logs_container_idx ON container_logs (container_id, id);
CREATE INDEX container_logs_logged_idx ON container_logs (project_id, logged_at DESC);
CREATE INDEX container_logs_created_idx ON container_logs (created_at);
-- Docker replays a line when the collector reconnects at the same timestamp,
-- and every deployer replica may see the same container. The expression index
-- keeps the raw TEXT column indexable without hitting the btree size limit.
CREATE UNIQUE INDEX container_logs_dedupe_idx ON container_logs (container_id, logged_at, md5(message));
