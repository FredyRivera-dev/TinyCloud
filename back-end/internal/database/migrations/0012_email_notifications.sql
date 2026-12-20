-- Email notifications through Resend.
--
-- email_settings is a singleton configured by an administrator. The Resend
-- API key is encrypted with the same AES-256-GCM key as the other stored
-- tokens. email_outbox is a durable queue: the API enqueues one row per
-- recipient and a background loop sends them with retries and idempotency.

CREATE TABLE email_settings (
  id SMALLINT PRIMARY KEY CHECK (id = 1),
  enabled BOOLEAN NOT NULL DEFAULT false,
  resend_api_key_enc BYTEA,
  from_address TEXT NOT NULL DEFAULT '',
  from_name TEXT NOT NULL DEFAULT '',
  domain_id UUID REFERENCES domains(id) ON DELETE SET NULL,
  resend_domain_id TEXT NOT NULL DEFAULT '',
  resend_domain_name TEXT NOT NULL DEFAULT '',
  domain_status TEXT NOT NULL DEFAULT '',
  records_json JSONB NOT NULL DEFAULT '[]'::jsonb,
  last_error TEXT NOT NULL DEFAULT '',
  last_checked_at TIMESTAMPTZ,
  -- Failed deployments finished after this instant still need a notification.
  notify_since TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_by UUID REFERENCES users(id) ON DELETE SET NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO email_settings (id) VALUES (1);

CREATE TABLE email_outbox (
  id UUID PRIMARY KEY,
  kind TEXT NOT NULL,
  deployment_id UUID REFERENCES deployments(id) ON DELETE CASCADE,
  recipient TEXT NOT NULL,
  subject TEXT NOT NULL,
  body_text TEXT NOT NULL DEFAULT '',
  body_html TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sending', 'sent', 'failed')),
  attempts INTEGER NOT NULL DEFAULT 0,
  max_attempts INTEGER NOT NULL DEFAULT 5,
  run_after TIMESTAMPTZ NOT NULL DEFAULT now(),
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_expires_at TIMESTAMPTZ,
  error TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  sent_at TIMESTAMPTZ
);

CREATE INDEX email_outbox_queue_idx ON email_outbox (run_after) WHERE status = 'queued';
CREATE INDEX email_outbox_deployment_idx ON email_outbox (deployment_id);

-- The notifier scans failed deployments in completion order.
CREATE INDEX deployments_failed_finished_idx ON deployments (finished_at)
  WHERE status = 'failed';
