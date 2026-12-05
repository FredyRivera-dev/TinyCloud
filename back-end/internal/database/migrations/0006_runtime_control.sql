-- Runtime control: pause, resume, restart and project teardown.
--
-- runtime_state is the desired state of a project. The API flips it when a
-- command is accepted, so deployments are rejected immediately while a project
-- is paused. The deployer applies the matching Docker action from
-- project_commands, which is the same Postgres-as-queue pattern used for
-- deployments: the API never needs the Docker socket.

ALTER TABLE projects
  ADD COLUMN runtime_state TEXT NOT NULL DEFAULT 'running'
    CHECK (runtime_state IN ('running', 'paused'));

ALTER TABLE deployments
  ADD COLUMN commit_message TEXT NOT NULL DEFAULT '';

CREATE TABLE project_commands (
  id UUID PRIMARY KEY,
  project_id UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  project_slug TEXT NOT NULL,
  action TEXT NOT NULL CHECK (action IN ('pause', 'resume', 'restart', 'teardown')),
  status TEXT NOT NULL DEFAULT 'queued'
    CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
  attempts INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 3,
  run_after TIMESTAMPTZ NOT NULL DEFAULT now(),
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_expires_at TIMESTAMPTZ,
  requested_by UUID REFERENCES users(id) ON DELETE SET NULL,
  error TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at TIMESTAMPTZ,
  finished_at TIMESTAMPTZ
);

-- One active runtime command per project. Teardown has its own slot so a
-- delete can always be queued behind a command that is already running.
CREATE UNIQUE INDEX project_commands_one_active_uq ON project_commands (project_id)
  WHERE status IN ('queued', 'running') AND action <> 'teardown';
CREATE UNIQUE INDEX project_commands_one_teardown_uq ON project_commands (project_id)
  WHERE action = 'teardown' AND status IN ('queued', 'running');
CREATE INDEX project_commands_queue_idx ON project_commands (run_after)
  WHERE status = 'queued';
CREATE INDEX project_commands_project_idx ON project_commands (project_id, created_at DESC);
CREATE INDEX project_commands_slug_teardown_idx ON project_commands (project_slug)
  WHERE action = 'teardown' AND status IN ('queued', 'running');
