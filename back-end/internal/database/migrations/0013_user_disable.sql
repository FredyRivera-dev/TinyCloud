-- Suspended accounts keep their data, memberships and history. Only access is
-- blocked, and an administrator can re-enable them.

ALTER TABLE users ADD COLUMN disabled_at TIMESTAMPTZ;

CREATE INDEX users_disabled_idx ON users (disabled_at) WHERE disabled_at IS NOT NULL;
