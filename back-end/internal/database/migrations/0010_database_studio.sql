-- Database Studio jobs. The API enqueues SQL work and the deployer runs psql
-- inside the project's database container, so the API keeps no Docker access
-- and the database never exposes a port.

CREATE TABLE database_jobs (
  id UUID PRIMARY KEY,
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  service TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('json', 'sql')),
  sql TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'queued'
    CHECK (status IN ('queued', 'running', 'succeeded', 'failed')),
  attempts INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 2,
  run_after TIMESTAMPTZ NOT NULL DEFAULT now(),
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_expires_at TIMESTAMPTZ,
  result JSONB,
  error TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  requested_by UUID REFERENCES users(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ,
  finished_at TIMESTAMPTZ
);

CREATE INDEX database_jobs_queue_idx ON database_jobs (run_after)
  WHERE status = 'queued';
CREATE INDEX database_jobs_project_idx ON database_jobs (project_id, created_at DESC);
CREATE INDEX database_jobs_created_idx ON database_jobs (created_at);

-- Saved SQL is private to its author in this first version. The project id is
-- kept on every row so access checks stay the same as the rest of the module.
CREATE TABLE database_saved_queries (
  id UUID PRIMARY KEY,
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  sql TEXT NOT NULL,
  created_by UUID REFERENCES users(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX database_saved_queries_project_idx
  ON database_saved_queries (project_id, created_by, created_at DESC);
