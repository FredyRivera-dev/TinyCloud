-- Cloudflare domains and tunnel routes. One Cloudflare account can own many
-- zones (domains) and one shared tunnel. Routes are hostnames inside a zone;
-- the "main" route is the TinyCloud web app. Future services add "service"
-- routes that point at instance:port targets.

CREATE TABLE cloudflare_accounts (
  id UUID PRIMARY KEY,
  cf_account_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  api_token_enc BYTEA NOT NULL,
  tunnel_id TEXT NOT NULL DEFAULT '',
  tunnel_name TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX cloudflare_accounts_cf_id_uq ON cloudflare_accounts (cf_account_id);

CREATE TABLE domains (
  id UUID PRIMARY KEY,
  account_id UUID NOT NULL REFERENCES cloudflare_accounts(id) ON DELETE CASCADE,
  zone_id TEXT NOT NULL,
  name TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX domains_zone_id_uq ON domains (zone_id);
CREATE UNIQUE INDEX domains_name_uq ON domains (lower(name));
CREATE INDEX domains_account_idx ON domains (account_id);

CREATE TABLE domain_routes (
  id UUID PRIMARY KEY,
  domain_id UUID NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
  hostname TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'main' CHECK (kind IN ('main', 'service')),
  target TEXT NOT NULL,
  dns_record_id TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX domain_routes_hostname_uq ON domain_routes (lower(hostname));
CREATE UNIQUE INDEX domain_routes_one_main_uq ON domain_routes (domain_id) WHERE kind = 'main';
CREATE INDEX domain_routes_domain_idx ON domain_routes (domain_id);
