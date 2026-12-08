-- Platform container samples and project volume usage. Container samples gain
-- a scope so the admin dashboard can chart the TinyCloud stack separately
-- from project workloads. Volume samples track named Docker volumes only.
ALTER TABLE container_samples
  ADD COLUMN scope TEXT NOT NULL DEFAULT 'project';

ALTER TABLE container_samples
  ADD CONSTRAINT container_samples_scope_check CHECK (scope IN ('project', 'infra'));

CREATE INDEX container_samples_scope_idx ON container_samples (scope, sampled_at DESC);

CREATE TABLE volume_samples (
  sampled_at TIMESTAMPTZ NOT NULL,
  scope TEXT NOT NULL,
  project_id UUID REFERENCES projects(id) ON DELETE CASCADE,
  owner TEXT NOT NULL DEFAULT '',
  volume_name TEXT NOT NULL,
  bytes BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (sampled_at, volume_name),
  CONSTRAINT volume_samples_scope_check CHECK (scope IN ('project', 'infra'))
);

CREATE INDEX volume_samples_project_idx ON volume_samples (project_id, sampled_at DESC);
CREATE INDEX volume_samples_scope_idx ON volume_samples (scope, sampled_at DESC);
