package cloud

// schemaV6 finishes the plan's CP1 to CP6: OVHcloud, the account's other
// resources (snapshots, volumes, addresses, firewalls, networks and SSH
// keys), firewall templates, a server's labels, time to live, snapshot
// schedule and set-up, a pool's policy, what a game panel or a billing
// system reports, scheduled capacity, the daily cost of everything,
// provider quotas and imported invoices.
const schemaV6 = `
ALTER TABLE cloud_providers DROP CONSTRAINT IF EXISTS cloud_providers_provider_check;
ALTER TABLE cloud_providers ADD CONSTRAINT cloud_providers_provider_check CHECK(provider IN ('hetzner','digitalocean','ovh'));
ALTER TABLE cloud_providers ADD COLUMN options jsonb NOT NULL DEFAULT '{}', ADD COLUMN server_limit integer NOT NULL DEFAULT 0 CHECK(server_limit BETWEEN 0 AND 100000),
 ADD COLUMN resources_at timestamptz, ADD COLUMN resources_message text NOT NULL DEFAULT '';
ALTER TABLE cloud_catalog_cache DROP CONSTRAINT IF EXISTS cloud_catalog_cache_kind_check;
ALTER TABLE cloud_catalog_cache ADD CONSTRAINT cloud_catalog_cache_kind_check CHECK(kind IN ('type','location','image','price'));
ALTER TABLE cloud_operations DROP CONSTRAINT IF EXISTS cloud_operations_kind_check;
ALTER TABLE cloud_operations ADD CONSTRAINT cloud_operations_kind_check CHECK(kind IN ('create','destroy','resize','stop','start','reboot','rescue','unrescue','rebuild','snapshot'));
ALTER TABLE cloud_operations DROP CONSTRAINT IF EXISTS cloud_operations_origin_check;
ALTER TABLE cloud_operations ADD CONSTRAINT cloud_operations_origin_check CHECK(origin IN ('manual','autoscale','schedule','expiry','cleanup'));
ALTER TABLE cloud_settings ADD COLUMN baseline boolean NOT NULL DEFAULT true,
 ADD COLUMN enrol_cleanup text NOT NULL DEFAULT 'leave' CHECK(enrol_cleanup IN ('leave','ask','destroy')),
 ADD COLUMN final_snapshot_max bigint NOT NULL DEFAULT 5000000 CHECK(final_snapshot_max >= 0);
ALTER TABLE cloud_servers ADD COLUMN role text NOT NULL DEFAULT '', ADD COLUMN customer text NOT NULL DEFAULT '', ADD COLUMN game text NOT NULL DEFAULT '',
 ADD COLUMN expires_at timestamptz, ADD COLUMN snapshot_hours integer NOT NULL DEFAULT 0 CHECK(snapshot_hours IN (0,24,168)),
 ADD COLUMN snapshot_keep integer NOT NULL DEFAULT 7 CHECK(snapshot_keep BETWEEN 1 AND 30), ADD COLUMN snapshot_next timestamptz,
 ADD COLUMN rescue boolean NOT NULL DEFAULT false,
 ADD COLUMN flow_id text NOT NULL DEFAULT '', ADD COLUMN flow_by text NOT NULL DEFAULT '',
 ADD COLUMN setup text NOT NULL DEFAULT '' CHECK(setup IN ('','waiting','running','done','failed')), ADD COLUMN setup_event text NOT NULL DEFAULT '',
 ADD COLUMN setup_run text NOT NULL DEFAULT '', ADD COLUMN setup_message text NOT NULL DEFAULT '', ADD COLUMN setup_at timestamptz,
 ADD COLUMN revenue bigint NOT NULL DEFAULT 0, ADD COLUMN revenue_by text NOT NULL DEFAULT '', ADD COLUMN revenue_at timestamptz,
 ADD COLUMN host_kind text NOT NULL DEFAULT '', ADD COLUMN host_memory_mb integer NOT NULL DEFAULT 0, ADD COLUMN host_used_mb integer NOT NULL DEFAULT 0,
 ADD COLUMN host_free_ports integer NOT NULL DEFAULT 0, ADD COLUMN host_guests integer NOT NULL DEFAULT 0, ADD COLUMN host_players integer NOT NULL DEFAULT 0,
 ADD COLUMN host_maintenance boolean NOT NULL DEFAULT false, ADD COLUMN host_at timestamptz,
 ADD COLUMN drain_empty_at timestamptz;
UPDATE cloud_servers SET drain_empty_at=drain_at;
-- Installations that already create servers keep creating them as before,
-- until an administrator turns the hardening on.
UPDATE cloud_settings SET baseline=false WHERE EXISTS(SELECT 1 FROM cloud_providers);
ALTER TABLE cloud_pools DROP CONSTRAINT IF EXISTS cloud_pools_mode_check;
ALTER TABLE cloud_pools ADD CONSTRAINT cloud_pools_mode_check CHECK(mode IN ('off','simulate','notify','propose','act'));
ALTER TABLE cloud_pools DROP CONSTRAINT IF EXISTS cloud_pools_metric_check;
ALTER TABLE cloud_pools ADD CONSTRAINT cloud_pools_metric_check CHECK(metric IN ('cpu','memory','capacity'));
ALTER TABLE cloud_pools ADD COLUMN policy jsonb NOT NULL DEFAULT '{}', ADD COLUMN paused boolean NOT NULL DEFAULT false, ADD COLUMN paused_by text NOT NULL DEFAULT '',
 ADD COLUMN hold_size integer CHECK(hold_size BETWEEN 0 AND 100), ADD COLUMN hold_until timestamptz, ADD COLUMN hold_by text NOT NULL DEFAULT '',
 ADD COLUMN queued_orders integer NOT NULL DEFAULT 0, ADD COLUMN queued_memory_mb integer NOT NULL DEFAULT 0, ADD COLUMN queued_at timestamptz;
CREATE TABLE cloud_pool_windows(
 id uuid PRIMARY KEY, pool_id uuid NOT NULL REFERENCES cloud_pools(id) ON DELETE CASCADE, name text NOT NULL,
 starts_at timestamptz NOT NULL, ends_at timestamptz NOT NULL, servers integer NOT NULL CHECK(servers BETWEEN 1 AND 100),
 repeats text NOT NULL DEFAULT 'none' CHECK(repeats IN ('none','daily','weekly')), timezone text NOT NULL DEFAULT 'UTC',
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), CHECK(ends_at > starts_at));
CREATE INDEX cloud_pool_windows_pool ON cloud_pool_windows(pool_id);
CREATE TABLE cloud_firewall_templates(
 id uuid PRIMARY KEY, name text NOT NULL, rules jsonb NOT NULL DEFAULT '[]', version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz);
CREATE UNIQUE INDEX cloud_firewall_templates_name ON cloud_firewall_templates(lower(name)) WHERE archived_at IS NULL;
CREATE TABLE cloud_resources(
 id uuid PRIMARY KEY, provider_id uuid NOT NULL REFERENCES cloud_providers(id),
 kind text NOT NULL CHECK(kind IN ('snapshot','volume','ip','firewall','network','ssh-key')),
 external_id text NOT NULL, name text NOT NULL DEFAULT '', location text NOT NULL DEFAULT '', detail text NOT NULL DEFAULT '',
 size_gb double precision NOT NULL DEFAULT 0, monthly bigint NOT NULL DEFAULT 0, attached text NOT NULL DEFAULT '', in_use boolean NOT NULL DEFAULT false,
 status text NOT NULL DEFAULT '', tags jsonb NOT NULL DEFAULT '{}', protected boolean NOT NULL DEFAULT false,
 origin text NOT NULL DEFAULT 'found' CHECK(origin IN ('created','found')), purpose text NOT NULL DEFAULT '', server_id uuid REFERENCES cloud_servers(id),
 provider_created timestamptz, first_seen timestamptz NOT NULL, unused_since timestamptz, seen_at timestamptz, gone_at timestamptz);
CREATE UNIQUE INDEX cloud_resources_external ON cloud_resources(provider_id, kind, external_id);
CREATE TABLE cloud_resource_operations(
 id uuid PRIMARY KEY, provider_id uuid NOT NULL REFERENCES cloud_providers(id), resource_id uuid REFERENCES cloud_resources(id),
 kind text NOT NULL CHECK(kind IN ('create','delete')), resource_kind text NOT NULL, name text NOT NULL DEFAULT '', origin text NOT NULL DEFAULT 'manual' CHECK(origin IN ('manual','retention')),
 state text NOT NULL CHECK(state IN ('approval','queued','sending','sent','done','failed','unknown','rejected','cancelled')),
 request jsonb NOT NULL DEFAULT '{}', approval_id text NOT NULL DEFAULT '', monthly bigint NOT NULL DEFAULT 0,
 requested_by text NOT NULL DEFAULT '', requested_by_id text NOT NULL DEFAULT '', answered_by text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 attempts integer NOT NULL DEFAULT 0, created_at timestamptz NOT NULL, sent_at timestamptz, finished_at timestamptz);
CREATE UNIQUE INDEX cloud_resource_operations_one_open ON cloud_resource_operations(resource_id) WHERE resource_id IS NOT NULL AND state IN ('approval','queued','sending','sent');
CREATE INDEX cloud_resource_operations_created ON cloud_resource_operations(created_at DESC);
CREATE TABLE cloud_cost_days(
 day date NOT NULL, provider_id uuid NOT NULL REFERENCES cloud_providers(id), kind text NOT NULL, item_id uuid NOT NULL,
 pool_id uuid, customer text NOT NULL DEFAULT '', game text NOT NULL DEFAULT '', amount bigint NOT NULL DEFAULT 0, revenue bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(day, item_id, customer, game));
CREATE INDEX cloud_cost_days_provider ON cloud_cost_days(provider_id, day);
CREATE TABLE cloud_cost_state(id boolean PRIMARY KEY DEFAULT true CHECK(id), counted_to timestamptz NOT NULL);
CREATE TABLE cloud_quotas(
 provider_id uuid NOT NULL REFERENCES cloud_providers(id) ON DELETE CASCADE, name text NOT NULL, used integer NOT NULL, most integer NOT NULL,
 read_at timestamptz NOT NULL, PRIMARY KEY(provider_id, name));
CREATE TABLE cloud_invoices(
 id uuid PRIMARY KEY, provider_id uuid NOT NULL REFERENCES cloud_providers(id), month date NOT NULL, name text NOT NULL, source text NOT NULL CHECK(source IN ('csv','api')),
 currency text NOT NULL, total bigint NOT NULL, estimate bigint NOT NULL DEFAULT 0, lines integer NOT NULL, matched integer NOT NULL DEFAULT 0,
 imported_by text NOT NULL DEFAULT '', imported_at timestamptz NOT NULL);
CREATE UNIQUE INDEX cloud_invoices_month ON cloud_invoices(provider_id, month);
CREATE TABLE cloud_invoice_lines(
 invoice_id uuid NOT NULL REFERENCES cloud_invoices(id) ON DELETE CASCADE, line integer NOT NULL, product text NOT NULL DEFAULT '', description text NOT NULL DEFAULT '',
 external_id text NOT NULL DEFAULT '', amount bigint NOT NULL, server_id uuid REFERENCES cloud_servers(id), estimate bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(invoice_id, line));
INSERT INTO module_migrations VALUES('cloud',6);`
