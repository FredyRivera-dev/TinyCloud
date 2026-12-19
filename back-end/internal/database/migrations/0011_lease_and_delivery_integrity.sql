-- Lease and delivery integrity.
--
-- Webhook pushes are now recorded per GitHub delivery so a retried delivery
-- cannot queue the same commit twice. The deployment index backs the commit
-- deduplication and the delivery lookup.

CREATE TABLE github_push_deliveries (
  delivery_id TEXT PRIMARY KEY,
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  deployment_id UUID REFERENCES deployments(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX github_push_deliveries_project_idx
  ON github_push_deliveries (project_id, created_at DESC);

CREATE INDEX deployments_project_sha_idx ON deployments (project_id, commit_sha);
