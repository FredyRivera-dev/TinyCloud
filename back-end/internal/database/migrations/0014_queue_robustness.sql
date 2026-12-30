-- Queue robustness: command cancellation and lease lookup indexes.
--
-- Running project commands can now be asked to stop when the project is
-- deleted. The deployer notices the flag during its heartbeat and records the
-- command as cancelled; an expired lease for a deleted project is likewise
-- cancelled instead of being requeued.

ALTER TABLE project_commands
  ADD COLUMN cancel_requested BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX project_commands_running_lease_idx
  ON project_commands (lease_expires_at)
  WHERE status = 'running';

CREATE INDEX project_commands_cancel_requested_idx
  ON project_commands (project_id)
  WHERE status = 'running' AND cancel_requested = true;

CREATE INDEX database_jobs_running_lease_idx
  ON database_jobs (lease_expires_at)
  WHERE status = 'running';

CREATE INDEX database_jobs_finished_idx
  ON database_jobs (finished_at)
  WHERE status IN ('succeeded', 'failed');

CREATE INDEX deployments_running_lease_idx
  ON deployments (lease_expires_at)
  WHERE status = 'running' AND lease_expires_at IS NOT NULL;
