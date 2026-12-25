package inventory

// The inventory's tables (docs/design/service-map-inventory.md §5). Each
// version is applied once, under the module's advisory lock, and recorded
// in module_migrations. There are no views, triggers or functions: Core
// database snapshots cover tables only.

const schemaV1 = `CREATE TABLE inventory_assets(
 id uuid PRIMARY KEY,
 key text NOT NULL UNIQUE,
 kind text NOT NULL,
 source text NOT NULL,
 source_ref text NOT NULL DEFAULT '',
 name text NOT NULL,
 facts jsonb NOT NULL DEFAULT '{}',
 fingerprint bytea NOT NULL,
 perm_kind text NOT NULL DEFAULT '',
 perm_id text NOT NULL DEFAULT '',
 workspace_id uuid,
 scope text NOT NULL DEFAULT '',
 merged_into uuid REFERENCES inventory_assets(id) ON DELETE SET NULL,
 state text NOT NULL DEFAULT 'present' CHECK (state IN ('present','missing','removed')),
 missed smallint NOT NULL DEFAULT 0,
 first_seen timestamptz NOT NULL DEFAULT now(),
 last_seen timestamptz NOT NULL DEFAULT now(),
 removed_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX inventory_assets_kind ON inventory_assets(kind) WHERE state <> 'removed';
CREATE INDEX inventory_assets_source ON inventory_assets(source);
CREATE INDEX inventory_assets_perm ON inventory_assets(perm_kind, perm_id);
CREATE INDEX inventory_assets_merged ON inventory_assets(merged_into) WHERE merged_into IS NOT NULL;
CREATE INDEX inventory_assets_name ON inventory_assets(lower(name));
CREATE TABLE inventory_identifiers(
 asset_id uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
 scheme text NOT NULL, value text NOT NULL,
 strength smallint NOT NULL,
 trusted boolean NOT NULL,
 PRIMARY KEY(scheme, value, asset_id));
CREATE INDEX inventory_identifiers_asset ON inventory_identifiers(asset_id);
CREATE TABLE inventory_edges(
 id uuid PRIMARY KEY,
 from_id uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
 to_id uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
 type text NOT NULL CHECK (type IN ('runs-on','part-of','depends-on','routes-to','backed-up-by','monitored-by','stores-on','provisions')),
 via text NOT NULL DEFAULT '',
 label text NOT NULL DEFAULT '',
 origin text NOT NULL CHECK (origin IN ('discovered','plugin','inferred','manual','trace','import')),
 source text NOT NULL DEFAULT '',
 evidence jsonb NOT NULL DEFAULT '{}',
 confidence real NOT NULL DEFAULT 1,
 state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','suggested','rejected','stale')),
 reason text NOT NULL DEFAULT '',
 created_by text NOT NULL DEFAULT '',
 missed smallint NOT NULL DEFAULT 0,
 first_seen timestamptz NOT NULL DEFAULT now(),
 last_seen timestamptz NOT NULL DEFAULT now(),
 UNIQUE(from_id, to_id, type, via, origin),
 CHECK (from_id <> to_id));
CREATE INDEX inventory_edges_to ON inventory_edges(to_id, type) WHERE state = 'active';
CREATE INDEX inventory_edges_from ON inventory_edges(from_id, type) WHERE state = 'active';
CREATE INDEX inventory_edges_source ON inventory_edges(source);
CREATE TABLE inventory_matches(
 id uuid PRIMARY KEY, a uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE, b uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
 identifiers jsonb NOT NULL DEFAULT '[]',
 conflict boolean NOT NULL DEFAULT false,
 state text NOT NULL DEFAULT 'suggested' CHECK (state IN ('suggested','accepted','rejected')),
 decided_by text NOT NULL DEFAULT '', decided_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(a, b));
CREATE TABLE inventory_sources(
 source text PRIMARY KEY,
 last_started timestamptz, last_finished timestamptz, duration_ms int NOT NULL DEFAULT 0,
 assets int NOT NULL DEFAULT 0, edges int NOT NULL DEFAULT 0,
 error text NOT NULL DEFAULT '', unreachable jsonb NOT NULL DEFAULT '[]',
 cursor jsonb NOT NULL DEFAULT '{}');`

const schemaV2 = `CREATE TABLE inventory_changes(
 id bigserial PRIMARY KEY,
 asset_id uuid NOT NULL,
 at timestamptz NOT NULL DEFAULT now(),
 actor_kind text NOT NULL CHECK (actor_kind IN ('discovery','plugin','user','api','system')),
 actor text NOT NULL DEFAULT '',
 change text NOT NULL,
 diff jsonb NOT NULL DEFAULT '{}',
 edge_id uuid);
CREATE INDEX inventory_changes_asset ON inventory_changes(asset_id, at DESC);
CREATE INDEX inventory_changes_at ON inventory_changes(at);`

const schemaV3 = `CREATE TABLE inventory_projects(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '',
 owner_group uuid, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX inventory_projects_name ON inventory_projects(lower(name));
CREATE TABLE inventory_attributes(
 asset_id uuid PRIMARY KEY REFERENCES inventory_assets(id) ON DELETE CASCADE,
 owner_group uuid, owner_user uuid,
 project_id uuid REFERENCES inventory_projects(id) ON DELETE SET NULL,
 criticality smallint CHECK (criticality BETWEEN 1 AND 4),
 stage text CHECK (stage IN ('production','staging','development','test')),
 lifecycle text CHECK (lifecycle IN ('planned','ordered','in-stock','deployed','maintenance','retired','disposed')),
 manufacturer text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '', serial text NOT NULL DEFAULT '',
 asset_tag text NOT NULL DEFAULT '',
 supplier text NOT NULL DEFAULT '', order_ref text NOT NULL DEFAULT '',
 purchase_date date, cost numeric(12,2), currency text NOT NULL DEFAULT '',
 warranty_end date, support_end date, end_of_life date,
 site text NOT NULL DEFAULT '', location text NOT NULL DEFAULT '', rack text NOT NULL DEFAULT '', rack_unit smallint,
 notes text NOT NULL DEFAULT '' CHECK (length(notes) <= 4000),
 overrides text[] NOT NULL DEFAULT '{}',
 warned smallint NOT NULL DEFAULT 0,
 version int NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX inventory_attributes_asset_tag ON inventory_attributes(asset_tag) WHERE asset_tag <> '';
CREATE INDEX inventory_attributes_owner ON inventory_attributes(owner_group);
CREATE INDEX inventory_attributes_project ON inventory_attributes(project_id);
CREATE INDEX inventory_attributes_warranty ON inventory_attributes(warranty_end) WHERE warranty_end IS NOT NULL;`

const schemaV4 = `CREATE TABLE inventory_views(
 id uuid PRIMARY KEY, owner_kind text NOT NULL CHECK (owner_kind IN ('user','group','organization')),
 owner_id uuid, name text NOT NULL, kind text NOT NULL CHECK (kind IN ('map','list')),
 query jsonb NOT NULL DEFAULT '{}',
 positions jsonb NOT NULL DEFAULT '{}',
 version int NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE inventory_settings(
 id boolean PRIMARY KEY DEFAULT true CHECK (id),
 collect_seconds int NOT NULL DEFAULT 300,
 inference boolean NOT NULL DEFAULT true,
 network_inference boolean NOT NULL DEFAULT false,
 dns_enrichment boolean NOT NULL DEFAULT true,
 warranty_alert_days int[] NOT NULL DEFAULT '{90,30}',
 impact_policy jsonb NOT NULL DEFAULT '{}',
 require_owner_for smallint,
 backstage jsonb NOT NULL DEFAULT '[]',
 plugin_publications jsonb NOT NULL DEFAULT '[]');
INSERT INTO inventory_settings DEFAULT VALUES;`

// Version 5: the cost centre a purchase belongs to.
const schemaV5 = `ALTER TABLE inventory_attributes ADD COLUMN cost_centre text NOT NULL DEFAULT '';`

// migrations are applied in order; the index is the version minus one.
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5}
