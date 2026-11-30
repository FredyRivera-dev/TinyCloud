-- GitHub App integration. One app per TinyCloud instance, created through the
-- GitHub App Manifest flow. Credentials are encrypted with ENCRYPTION_KEY.
-- Repository links are managed per project; checks are a placeholder until the
-- deployment pipeline exists.

CREATE TABLE github_app (
  id SMALLINT PRIMARY KEY CHECK (id = 1),
  app_id BIGINT NOT NULL UNIQUE,
  slug TEXT NOT NULL,
  name TEXT NOT NULL,
  owner_login TEXT NOT NULL DEFAULT '',
  owner_type TEXT NOT NULL DEFAULT 'User' CHECK (owner_type IN ('User', 'Organization')),
  domain_id UUID NOT NULL REFERENCES domains(id) ON DELETE RESTRICT,
  public_url TEXT NOT NULL,
  client_id TEXT NOT NULL DEFAULT '',
  client_secret_enc BYTEA NOT NULL,
  webhook_secret_enc BYTEA NOT NULL,
  private_key_enc BYTEA NOT NULL,
  permissions JSONB NOT NULL DEFAULT '{}'::jsonb,
  events JSONB NOT NULL DEFAULT '[]'::jsonb,
  webhook_verified_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE github_manifest_states (
  state TEXT PRIMARY KEY,
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  domain_id UUID NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
  public_url TEXT NOT NULL,
  owner_type TEXT NOT NULL CHECK (owner_type IN ('User', 'Organization')),
  owner_login TEXT NOT NULL DEFAULT '',
  app_name TEXT NOT NULL,
  public BOOLEAN NOT NULL DEFAULT false,
  expires_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX github_manifest_states_expires_idx ON github_manifest_states (expires_at);

CREATE TABLE github_oauth_states (
  state TEXT PRIMARY KEY,
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX github_oauth_states_expires_idx ON github_oauth_states (expires_at);

CREATE TABLE github_installations (
  installation_id BIGINT PRIMARY KEY,
  account_github_id BIGINT NOT NULL,
  account_login TEXT NOT NULL,
  account_type TEXT NOT NULL CHECK (account_type IN ('User', 'Organization')),
  repository_selection TEXT NOT NULL DEFAULT 'selected',
  suspended_at TIMESTAMPTZ,
  deleted_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX github_installations_account_idx ON github_installations (lower(account_login));

CREATE TABLE github_users (
  user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  github_user_id BIGINT NOT NULL UNIQUE,
  login TEXT NOT NULL,
  avatar_url TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE github_user_installations (
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  installation_id BIGINT NOT NULL REFERENCES github_installations(installation_id) ON DELETE CASCADE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, installation_id)
);

CREATE INDEX github_user_installations_install_idx ON github_user_installations (installation_id);

CREATE TABLE github_repo_cache (
  installation_id BIGINT NOT NULL REFERENCES github_installations(installation_id) ON DELETE CASCADE,
  github_repo_id BIGINT NOT NULL,
  full_name TEXT NOT NULL,
  default_branch TEXT NOT NULL DEFAULT 'main',
  private BOOLEAN NOT NULL DEFAULT false,
  has_json BOOLEAN NOT NULL DEFAULT false,
  config_json JSONB,
  config_sha TEXT NOT NULL DEFAULT '',
  checked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (installation_id, github_repo_id)
);

CREATE INDEX github_repo_cache_checked_idx ON github_repo_cache (checked_at DESC);

CREATE TABLE project_sources (
  project_id UUID PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  installation_id BIGINT NOT NULL REFERENCES github_installations(installation_id) ON DELETE RESTRICT,
  github_repo_id BIGINT NOT NULL,
  repo_full_name TEXT NOT NULL,
  branch TEXT NOT NULL DEFAULT 'main',
  status TEXT NOT NULL DEFAULT 'active' CHECK (
    status IN ('active', 'suspended_install', 'repo_removed', 'branch_gone', 'needs_reconnect')
  ),
  config_json JSONB,
  config_sha TEXT NOT NULL DEFAULT '',
  created_by UUID REFERENCES users(id) ON DELETE SET NULL,
  last_checked_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (github_repo_id, branch)
);

CREATE INDEX project_sources_installation_idx ON project_sources (installation_id);
CREATE INDEX project_sources_repo_idx ON project_sources (github_repo_id);
CREATE INDEX project_sources_fullname_idx ON project_sources (lower(repo_full_name));

CREATE TABLE github_webhook_deliveries (
  delivery_id TEXT PRIMARY KEY,
  event TEXT NOT NULL,
  action TEXT NOT NULL DEFAULT '',
  installation_id BIGINT,
  repo_id BIGINT,
  ref TEXT NOT NULL DEFAULT '',
  after_sha TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'received',
  received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX github_webhook_deliveries_received_idx ON github_webhook_deliveries (received_at DESC);
