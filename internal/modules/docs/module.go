// Package docs is the Docs workspace (docs/DOCS-WORKSPACE.md): spaces of
// Markdown pages that people write together, kept apart from the built-in
// WeManageIt guide (the Wiki, built from the repository's docs/ at release
// time), which stays as it is.
//
// DW1 is spaces, a page tree with drag reorder, slugs and redirects,
// versions with diff and restore, a trash, optimistic locking with a
// conflict view, autosaved drafts, pasted images, and rights per space and
// page tree (Applies To, inheritance and explicit deny).
//
// DW2 adds full-text search with weighting, tags and recent searches;
// files besides images, shared stored bytes, optimised images, cleaned SVG
// pictures and an optional malware scanner; links between pages with
// backlinks and a broken-link check; aliases; and page properties (owner,
// review-by date and tags).
//
// Every table is tenant-owned: rows carry tenant_id, every query names the
// caller's tenant (tenant.Of), and the tables are in the tenancy registry,
// so row-level security policies apply to them like any other.
//
// Pages are Markdown, which the web app renders as React elements, never
// as HTML strings, so text in a page can only ever be text. Core never
// fetches anything a page names.
package docs

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Tables lists the module's tables, all tenant-owned.
var Tables = []string{"docs_settings", "docs_spaces", "docs_pages", "docs_page_versions", "docs_drafts", "docs_redirects", "docs_permissions", "docs_attachments", "docs_blobs", "docs_links", "docs_recent_searches", "docs_page_services", "docs_import_jobs", "docs_import_items", "docs_import_map", "docs_git_sync", "docs_git_files", "docs_public_sites", "docs_public_pages", "docs_comments", "docs_watches", "docs_digests", "docs_import_chunks", "docs_comment_edits", "docs_notices", "docs_limits"}

// schemaV1 creates the tables without tenant_id: tenancy.Own adds it with
// its policies (the column default is the session's tenant), and the
// indexes that name it come after (indexesV1).
const schemaV1 = `
CREATE TABLE docs_settings(
 id uuid PRIMARY KEY,
 create_role text NOT NULL DEFAULT 'operator' CHECK(create_role IN ('viewer','operator','admin')),
 default_visibility text NOT NULL DEFAULT 'restricted' CHECK(default_visibility IN ('restricted','internal')),
 max_page_kb integer NOT NULL DEFAULT 1024 CHECK(max_page_kb BETWEEN 16 AND 1536),
 max_image_mb integer NOT NULL DEFAULT 5 CHECK(max_image_mb BETWEEN 1 AND 20),
 autosave_seconds integer NOT NULL DEFAULT 5 CHECK(autosave_seconds BETWEEN 2 AND 120),
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE docs_spaces(
 id uuid PRIMARY KEY,
 key text NOT NULL CHECK(key ~ '^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$'),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=500),
 icon text NOT NULL DEFAULT 'book' CHECK(icon ~ '^[a-z-]{1,30}$'),
 visibility text NOT NULL DEFAULT 'restricted' CHECK(visibility IN ('restricted','internal','public')),
 owner_id text NOT NULL,
 owner_name text NOT NULL DEFAULT '',
 home_page_id uuid,
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 deleted_at timestamptz,
 deleted_by text NOT NULL DEFAULT '');
CREATE TABLE docs_pages(
 id uuid PRIMARY KEY,
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 parent_id uuid REFERENCES docs_pages(id) ON DELETE RESTRICT CHECK(parent_id IS NULL OR parent_id<>id),
 position integer NOT NULL DEFAULT 0,
 slug text NOT NULL CHECK(slug ~ '^[a-z0-9]([a-z0-9-]{0,78}[a-z0-9])?$'),
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 200),
 body text NOT NULL DEFAULT '',
 revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '',
 updated_by_name text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 deleted_at timestamptz,
 deleted_by text NOT NULL DEFAULT '',
 deleted_batch uuid,
 deleted_root boolean NOT NULL DEFAULT false);
CREATE INDEX docs_pages_space ON docs_pages(space_id,parent_id,position);
CREATE TABLE docs_page_versions(
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 revision integer NOT NULL,
 kind text NOT NULL DEFAULT 'edit' CHECK(kind IN ('create','edit','restore','move')),
 title text NOT NULL,
 slug text NOT NULL,
 body text NOT NULL,
 note text NOT NULL DEFAULT '' CHECK(length(note)<=300),
 author_id text NOT NULL DEFAULT '',
 author_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(page_id,revision));
CREATE TABLE docs_drafts(
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 title text NOT NULL,
 body text NOT NULL,
 base_revision integer NOT NULL,
 saved_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(page_id,user_id));
CREATE TABLE docs_redirects(
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 path text NOT NULL CHECK(length(path) BETWEEN 1 AND 2000),
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(space_id,path));
CREATE TABLE docs_permissions(
 id uuid PRIMARY KEY,
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 page_id uuid REFERENCES docs_pages(id) ON DELETE RESTRICT,
 principal_kind text NOT NULL CHECK(principal_kind IN ('everyone','group','user')),
 principal_id text NOT NULL DEFAULT '',
 principal_name text NOT NULL DEFAULT '',
 access text NOT NULL CHECK(access IN ('view','edit','admin','deny')),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 CHECK((principal_kind='everyone')=(principal_id='')));
CREATE INDEX docs_permissions_space ON docs_permissions(space_id,page_id);
CREATE TABLE docs_attachments(
 id uuid PRIMARY KEY,
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 200),
 content_type text NOT NULL CHECK(content_type IN ('image/png','image/jpeg','image/gif','image/webp')),
 size integer NOT NULL,
 sha256 text NOT NULL,
 data bytea NOT NULL,
 created_by text NOT NULL DEFAULT '',
 created_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX docs_attachments_page ON docs_attachments(page_id);`

// indexesV1 are the uniqueness rules, per tenant: one settings row, space
// keys, and page slugs among their siblings (live pages only).
const indexesV1 = `
CREATE UNIQUE INDEX docs_settings_tenant ON docs_settings(tenant_id);
CREATE UNIQUE INDEX docs_spaces_key ON docs_spaces(tenant_id,key);
CREATE UNIQUE INDEX docs_pages_slug ON docs_pages(tenant_id,space_id,COALESCE(parent_id,'00000000-0000-0000-0000-000000000000'::uuid),slug) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX docs_permissions_rule ON docs_permissions(tenant_id,space_id,COALESCE(page_id,'00000000-0000-0000-0000-000000000000'::uuid),principal_kind,principal_id);
INSERT INTO module_migrations VALUES('docs',1);`

// schemaV2 caps the images a page and a space hold in all.
const schemaV2 = `
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS max_page_images_mb integer NOT NULL DEFAULT 50 CHECK(max_page_images_mb BETWEEN 1 AND 1024);
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS max_space_images_mb integer NOT NULL DEFAULT 1024 CHECK(max_space_images_mb BETWEEN 10 AND 102400);
INSERT INTO module_migrations VALUES('docs',2) ON CONFLICT DO NOTHING;`

// schemaV3 is DW2: full-text search, page properties and tags, aliases,
// links between pages, files besides images, and stored bytes shared by
// attachments with the same content (docs_blobs, per tenant).
//
// A page's search vector is its title (weight A), tags (B) and the first
// 200,000 characters of its text (C), in the tenant's search language
// (searchVector, set by Core when a page changes). A trigger function set
// it at first; snapshots carry no functions, so versions 3 and 4 no longer
// create it and dropLegacySearch removes it where they did.
const schemaV3 = `
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS search_language text NOT NULL DEFAULT 'simple' CHECK(search_language IN ('simple','english','danish','dutch','finnish','french','german','italian','norwegian','portuguese','spanish','swedish'));
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS toc_min_headings integer NOT NULL DEFAULT 3 CHECK(toc_min_headings BETWEEN 0 AND 20);
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS file_types text[] NOT NULL DEFAULT '{pdf,txt,md,csv,json,log,zip,docx,xlsx,pptx,odt,ods}';
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS max_file_mb integer NOT NULL DEFAULT 25 CHECK(max_file_mb BETWEEN 1 AND 100);
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS svg_images boolean NOT NULL DEFAULT true;
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS optimise_images boolean NOT NULL DEFAULT true;
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS max_image_width integer NOT NULL DEFAULT 2400 CHECK(max_image_width BETWEEN 640 AND 8000);
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS scanner_address text NOT NULL DEFAULT '' CHECK(length(scanner_address)<=255);
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS scanner_required boolean NOT NULL DEFAULT true;
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS tags text[] NOT NULL DEFAULT '{}' CHECK(cardinality(tags)<=20);
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS owner_id text NOT NULL DEFAULT '';
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS owner_name text NOT NULL DEFAULT '';
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS review_by date;
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS search tsvector;
ALTER TABLE docs_redirects ADD COLUMN IF NOT EXISTS alias boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS docs_blobs(
 sha256 text NOT NULL CHECK(sha256 ~ '^[0-9a-f]{64}$'),
 size integer NOT NULL,
 data bytea NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE docs_attachments ALTER COLUMN data DROP NOT NULL;
ALTER TABLE docs_attachments DROP CONSTRAINT IF EXISTS docs_attachments_content_type_check;
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'image' CHECK(kind IN ('image','file'));
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS display_sha256 text NOT NULL DEFAULT '';
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS width integer NOT NULL DEFAULT 0;
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS height integer NOT NULL DEFAULT 0;
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS scan text NOT NULL DEFAULT 'none' CHECK(scan IN ('none','clean','unscanned'));
CREATE TABLE IF NOT EXISTS docs_links(
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 href text NOT NULL CHECK(length(href) BETWEEN 1 AND 2000),
 last_seg text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS docs_recent_searches(
 user_id text NOT NULL,
 key text NOT NULL CHECK(length(key)<=1000),
 query text NOT NULL CHECK(length(query) BETWEEN 1 AND 200),
 space text NOT NULL DEFAULT '',
 tags text[] NOT NULL DEFAULT '{}',
 searched_at timestamptz NOT NULL DEFAULT now());`

// indexesV3 come after tenancy.Own has given the new tables tenant_id; the
// stored images move to docs_blobs, and every page gets its search vector.
const indexesV3 = `
CREATE UNIQUE INDEX IF NOT EXISTS docs_blobs_sha ON docs_blobs(tenant_id,sha256);
CREATE INDEX IF NOT EXISTS docs_attachments_sha ON docs_attachments(tenant_id,sha256);
CREATE INDEX IF NOT EXISTS docs_links_page ON docs_links(tenant_id,page_id);
CREATE INDEX IF NOT EXISTS docs_links_seg ON docs_links(tenant_id,last_seg);
CREATE UNIQUE INDEX IF NOT EXISTS docs_recent_key ON docs_recent_searches(tenant_id,user_id,key);
CREATE INDEX IF NOT EXISTS docs_pages_search ON docs_pages USING gin(search);
CREATE INDEX IF NOT EXISTS docs_pages_tags ON docs_pages USING gin(tags);
INSERT INTO module_migrations VALUES('docs',3) ON CONFLICT DO NOTHING;`

// schemaV4 makes the work on rows written before DW2 background work:
// page links, search vectors in the tenant's language, moving stored bytes
// to docs_blobs and taking metadata out of images happen in small batches
// after start (jobs.go), resumable, with their progress in the settings.
// Existing rows are marked pending (the column default is false when the
// column is added); rows written from now on are done when written. It
// also adds the installation scanner's size limit and who may download
// unscanned files, lets several pages hold an alias at the same address
// (so adding one never depends on pages its author cannot see).
const schemaV4 = `
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS scanner_max_mb integer NOT NULL DEFAULT 25 CHECK(scanner_max_mb BETWEEN 1 AND 4096);
ALTER TABLE docs_settings ADD COLUMN IF NOT EXISTS unscanned_download text NOT NULL DEFAULT 'restricted' CHECK(unscanned_download IN ('restricted','readers'));
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS search_lang text NOT NULL DEFAULT '';
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS links_indexed boolean NOT NULL DEFAULT false;
ALTER TABLE docs_pages ALTER COLUMN links_indexed SET DEFAULT true;
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS meta_checked boolean NOT NULL DEFAULT false;
ALTER TABLE docs_attachments ALTER COLUMN meta_checked SET DEFAULT true;
ALTER TABLE docs_attachments ADD COLUMN IF NOT EXISTS scanned_at timestamptz;
ALTER TABLE docs_attachments DROP CONSTRAINT IF EXISTS docs_attachments_scan_check;
ALTER TABLE docs_attachments ADD CONSTRAINT docs_attachments_scan_check CHECK(scan IN ('none','clean','unscanned','found'));
ALTER TABLE docs_redirects DROP CONSTRAINT IF EXISTS docs_redirects_pkey;
ALTER TABLE docs_redirects ADD PRIMARY KEY(space_id,path,page_id);
CREATE INDEX IF NOT EXISTS docs_redirects_path ON docs_redirects(tenant_id,space_id,path);
CREATE INDEX IF NOT EXISTS docs_pages_lang ON docs_pages(tenant_id,search_lang);
CREATE INDEX IF NOT EXISTS docs_pages_unlinked ON docs_pages(tenant_id,id) WHERE NOT links_indexed;
CREATE INDEX IF NOT EXISTS docs_attachments_pending ON docs_attachments(tenant_id,id) WHERE data IS NOT NULL OR NOT meta_checked;
CREATE INDEX IF NOT EXISTS docs_attachments_unscanned ON docs_attachments(tenant_id,created_at) WHERE scan='unscanned';
INSERT INTO module_migrations VALUES('docs',4) ON CONFLICT DO NOTHING;`

// schemaV5 links pages to Inventory assets (DW3): only the asset's ID is
// kept; its name is read as each reader.
const schemaV5 = `
CREATE TABLE IF NOT EXISTS docs_page_services(
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE CASCADE,
 asset_id text NOT NULL CHECK(length(asset_id) BETWEEN 1 AND 128),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(page_id,asset_id)
);`

const indexesV5 = `
CREATE INDEX IF NOT EXISTS docs_page_services_asset ON docs_page_services(tenant_id,asset_id);
CREATE INDEX IF NOT EXISTS docs_page_services_page ON docs_page_services(tenant_id,page_id);
INSERT INTO module_migrations VALUES('docs',5) ON CONFLICT DO NOTHING;`

// schemaV6 marks a page whose links could not be recorded, so background
// work skips it and tries it again later rather than stopping on it.
const schemaV6 = `
ALTER TABLE docs_pages ADD COLUMN IF NOT EXISTS links_retry_at timestamptz;
INSERT INTO module_migrations VALUES('docs',6) ON CONFLICT DO NOTHING;`

// schemaV7 is DW4: imports (the job, its items, and which page each
// source path became, so an import can be repeated) and Git sync per
// space (its settings and the last synced state of each page).
const schemaV7 = `
CREATE TABLE IF NOT EXISTS docs_import_jobs(
 id uuid PRIMARY KEY,
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 source text NOT NULL CHECK(source IN ('upload','git','api')),
 label text NOT NULL DEFAULT '' CHECK(length(label)<=500),
 options jsonb NOT NULL DEFAULT '{}',
 archive bytea,
 state text NOT NULL DEFAULT 'reading' CHECK(state IN ('reading','ready','running','done','failed','cancelled','undoing','undone')),
 phase text NOT NULL DEFAULT '',
 queue jsonb NOT NULL DEFAULT '[]',
 cursor integer NOT NULL DEFAULT 0,
 total integer NOT NULL DEFAULT 0,
 counts jsonb NOT NULL DEFAULT '{}',
 notes text[] NOT NULL DEFAULT '{}',
 error text NOT NULL DEFAULT '',
 created_by text NOT NULL,
 undo_by text NOT NULL DEFAULT '',
 undo_by_name text NOT NULL DEFAULT '',
 created_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 started_at timestamptz,
 finished_at timestamptz,
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS docs_import_items(
 job_id uuid NOT NULL REFERENCES docs_import_jobs(id) ON DELETE RESTRICT,
 seq integer NOT NULL,
 ord integer NOT NULL DEFAULT 0,
 kind text NOT NULL CHECK(kind IN ('page','asset')),
 source_path text NOT NULL CHECK(length(source_path) BETWEEN 1 AND 1100),
 title text NOT NULL DEFAULT '',
 body text NOT NULL DEFAULT '',
 data bytea,
 size integer NOT NULL DEFAULT 0,
 hash text NOT NULL DEFAULT '',
 meta jsonb NOT NULL DEFAULT '{}',
 notes text[] NOT NULL DEFAULT '{}',
 secrets text[] NOT NULL DEFAULT '{}',
 public boolean NOT NULL DEFAULT false,
 private boolean NOT NULL DEFAULT false,
 docs_path text NOT NULL DEFAULT '',
 placed text NOT NULL DEFAULT '',
 plan text NOT NULL DEFAULT '',
 result text NOT NULL DEFAULT '',
 result_note text NOT NULL DEFAULT '',
 page_id uuid,
 attachment_id uuid,
 prev_revision integer,
 new_revision integer,
 prev_tags text[],
 alias text NOT NULL DEFAULT '',
 PRIMARY KEY(job_id,seq));
CREATE TABLE IF NOT EXISTS docs_import_map(
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 kind text NOT NULL CHECK(kind IN ('page','asset')),
 source_path text NOT NULL,
 page_id uuid,
 attachment_id uuid,
 hash text NOT NULL DEFAULT '',
 revision integer NOT NULL DEFAULT 0,
 job_id uuid NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS docs_git_sync(
 space_id uuid PRIMARY KEY REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 repository_id text NOT NULL CHECK(length(repository_id) BETWEEN 1 AND 64),
 path text NOT NULL DEFAULT '' CHECK(length(path)<=200),
 direction text NOT NULL DEFAULT 'push' CHECK(direction IN ('push','pull','both')),
 winner text NOT NULL DEFAULT 'docs' CHECK(winner IN ('docs','repository')),
 enabled boolean NOT NULL DEFAULT true,
 include_restricted boolean NOT NULL DEFAULT false,
 branch text NOT NULL DEFAULT '',
 running_until timestamptz,
 restricted_by text NOT NULL DEFAULT '',
 restricted_at timestamptz,
 owner_id text NOT NULL,
 owner_name text NOT NULL DEFAULT '',
 interval_minutes integer NOT NULL DEFAULT 15 CHECK(interval_minutes BETWEEN 5 AND 1440),
 next_at timestamptz NOT NULL DEFAULT now(),
 commit text NOT NULL DEFAULT '',
 status text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',
 report jsonb NOT NULL DEFAULT '{}',
 synced_at timestamptz,
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS docs_git_files(
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 file text NOT NULL,
 here_hash text NOT NULL DEFAULT '',
 repo_hash text NOT NULL DEFAULT '',
 written boolean NOT NULL DEFAULT false,
 PRIMARY KEY(space_id,page_id));`

const indexesV7 = `
CREATE UNIQUE INDEX IF NOT EXISTS docs_import_map_path ON docs_import_map(tenant_id,space_id,kind,source_path);
CREATE INDEX IF NOT EXISTS docs_import_jobs_space ON docs_import_jobs(tenant_id,space_id,created_at);
CREATE INDEX IF NOT EXISTS docs_import_jobs_active ON docs_import_jobs(updated_at) WHERE state IN ('reading','running','undoing');
CREATE INDEX IF NOT EXISTS docs_import_items_ord ON docs_import_items(tenant_id,job_id,ord);
CREATE INDEX IF NOT EXISTS docs_import_items_path ON docs_import_items(tenant_id,job_id,kind,source_path);
CREATE INDEX IF NOT EXISTS docs_git_sync_due ON docs_git_sync(next_at) WHERE enabled;
INSERT INTO module_migrations VALUES('docs',7) ON CONFLICT DO NOTHING;`

// schemaV8 is DW5: public sites. A site's address is unique across
// tenants, as it is served without one; so is a host name once its DNS
// record proved it (an unproved claim blocks nobody and expires).
const schemaV8 = `
CREATE TABLE IF NOT EXISTS docs_public_sites(
 space_id uuid PRIMARY KEY REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 enabled boolean NOT NULL DEFAULT false,
 slug text NOT NULL CHECK(slug ~ '^[a-z0-9][a-z0-9-]{1,48}[a-z0-9]$'),
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 120),
 accent text NOT NULL DEFAULT 'teal',
 footer text NOT NULL DEFAULT '' CHECK(length(footer)<=300),
 noindex boolean NOT NULL DEFAULT false,
 hostname text NOT NULL DEFAULT '' CHECK(length(hostname)<=253),
 host_token text NOT NULL DEFAULT '',
 host_state text NOT NULL DEFAULT 'none' CHECK(host_state IN ('none','pending','verified','failed','expired')),
 host_error text NOT NULL DEFAULT '',
 checked_at timestamptz,
 host_claimed_at timestamptz,
 gate text NOT NULL DEFAULT 'none' CHECK(gate IN ('none','password')),
 password_hash text NOT NULL DEFAULT '',
 gate_secret bytea NOT NULL,
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS docs_public_pages(
 page_id uuid PRIMARY KEY REFERENCES docs_pages(id) ON DELETE RESTRICT,
 space_id uuid NOT NULL REFERENCES docs_spaces(id) ON DELETE RESTRICT,
 revision integer NOT NULL,
 slug text NOT NULL DEFAULT '',
 title text NOT NULL,
 body text NOT NULL,
 published_by text NOT NULL DEFAULT '',
 published_by_name text NOT NULL DEFAULT '',
 published_at timestamptz NOT NULL DEFAULT now());`

const indexesV8 = `
CREATE UNIQUE INDEX IF NOT EXISTS docs_public_sites_slug ON docs_public_sites(slug);
CREATE UNIQUE INDEX IF NOT EXISTS docs_public_sites_host ON docs_public_sites(hostname) WHERE host_state='verified';
CREATE INDEX IF NOT EXISTS docs_public_sites_claims ON docs_public_sites(hostname) WHERE hostname<>'';
CREATE INDEX IF NOT EXISTS docs_public_pages_space ON docs_public_pages(tenant_id,space_id);
INSERT INTO module_migrations VALUES('docs',8) ON CONFLICT DO NOTHING;`

// schemaV9 is DW6: comments, page watching, the owners' weekly digest\n// and uploaded archives stored in chunks as they arrive (importchunks.go).
// A deleted comment keeps its row (deleted_at); only its text is no
// longer shown.
// schemaV11 keeps an imported page's earlier versions apart from its
// meta, so lists and reports never read them, with their size for the
// import's limit.
const schemaV11 = `ALTER TABLE docs_import_items ADD COLUMN IF NOT EXISTS history jsonb;
ALTER TABLE docs_import_items ADD COLUMN IF NOT EXISTS history_bytes integer NOT NULL DEFAULT 0;
UPDATE docs_import_items SET history=meta->'history', history_bytes=octet_length((meta->'history')::text), meta=meta-'history' WHERE meta ? 'history';
INSERT INTO module_migrations VALUES('docs',11) ON CONFLICT DO NOTHING;`

// schemaV14 lets a space name the workspaces it lists in besides Docs.
const schemaV14 = `ALTER TABLE docs_spaces ADD COLUMN IF NOT EXISTS workspaces text[] NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('docs',14) ON CONFLICT DO NOTHING;`

// schemaV10 adds the sign-in gate of public sites (WMI-2307).
const schemaV10 = `ALTER TABLE docs_public_sites DROP CONSTRAINT IF EXISTS docs_public_sites_gate_check;
ALTER TABLE docs_public_sites ADD CONSTRAINT docs_public_sites_gate_check CHECK(gate IN ('none','password','signin'));
INSERT INTO module_migrations VALUES('docs',10) ON CONFLICT DO NOTHING;`

const schemaV9 = `
CREATE TABLE IF NOT EXISTS docs_comments(
 id uuid PRIMARY KEY,
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 parent_id uuid REFERENCES docs_comments(id) ON DELETE RESTRICT,
 author_id text NOT NULL,
 author_name text NOT NULL DEFAULT '',
 body text NOT NULL CHECK(length(body) BETWEEN 1 AND 4000),
 created_at timestamptz NOT NULL DEFAULT now(),
 edited_at timestamptz,
 deleted_at timestamptz,
 deleted_by text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS docs_watches(
 page_id uuid NOT NULL REFERENCES docs_pages(id) ON DELETE RESTRICT,
 user_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 notified_at timestamptz,
 PRIMARY KEY(page_id,user_id));
CREATE TABLE IF NOT EXISTS docs_digests(
 owner_id text NOT NULL,
 week text NOT NULL,
 pages integer NOT NULL DEFAULT 0,
 sent_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS docs_import_chunks(
 job_id uuid NOT NULL,
 n integer NOT NULL CHECK(n>=0),
 data bytea NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(job_id,n));
CREATE TABLE IF NOT EXISTS docs_comment_edits(
 comment_id uuid NOT NULL REFERENCES docs_comments(id) ON DELETE RESTRICT,
 n integer NOT NULL,
 body text NOT NULL,
 edited_by text NOT NULL DEFAULT '',
 edited_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(comment_id,n));
CREATE TABLE IF NOT EXISTS docs_notices(
 id uuid PRIMARY KEY,
 page_id uuid NOT NULL,
 kind text NOT NULL CHECK(kind IN ('mention','comment','edit')),
 recipient_id text NOT NULL DEFAULT '',
 actor_id text NOT NULL DEFAULT '',
 actor_name text NOT NULL DEFAULT '',
 comment_id uuid,
 excerpt text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 sent_at timestamptz,
 outcome text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS docs_limits(
 key text NOT NULL CHECK(length(key) BETWEEN 1 AND 200),
 window_start timestamptz NOT NULL DEFAULT now(),
 hits integer NOT NULL DEFAULT 0);`

const indexesV9 = `
CREATE INDEX IF NOT EXISTS docs_comments_page ON docs_comments(tenant_id,page_id,created_at);
CREATE INDEX IF NOT EXISTS docs_watches_user ON docs_watches(tenant_id,user_id);
CREATE UNIQUE INDEX IF NOT EXISTS docs_digests_once ON docs_digests(tenant_id,owner_id,week);
CREATE INDEX IF NOT EXISTS docs_notices_pending ON docs_notices(created_at) WHERE sent_at IS NULL;
CREATE INDEX IF NOT EXISTS docs_notices_page ON docs_notices(tenant_id,page_id) WHERE sent_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS docs_limits_key ON docs_limits(tenant_id,key);
CREATE INDEX IF NOT EXISTS docs_pages_review ON docs_pages(tenant_id,review_by) WHERE review_by IS NOT NULL AND deleted_at IS NULL;
INSERT INTO module_migrations VALUES('docs',9) ON CONFLICT DO NOTHING;`

// dropLegacySearch removes the search trigger and its function, which
// versions 3 and 4 created before Core set search vectors itself:
// snapshots carry tables, not functions, and refuse a schema that holds
// one. It runs on every start, without a schema version of its own, and
// changes nothing (and takes no lock) where the function is gone. The
// search column, its values and its index stay as they are, so nothing is
// rebuilt. A page an older Core adds while both run has an empty
// search_lang and the background work indexes it; a page it edits keeps
// its earlier vector until it is next changed.
const dropLegacySearch = `
DROP TRIGGER IF EXISTS docs_pages_search ON docs_pages;
DROP FUNCTION IF EXISTS docs_pages_search();`

// Module serves the Docs workspace API.
type Module struct {
	DB *pgxpool.Pool
	// Now is the clock, for tests.
	Now func() time.Time
	// wake starts the background work (jobs.go) at once.
	wake chan struct{}
	// API is Core's API behind authorization and the audit trail: live
	// blocks, linked assets and Runbooks made from pages call it as the
	// reader (live.go). Nil turns those off.
	API http.Handler
	// Can reports whether the person making r may call method and path
	// (auth.Module.Can): live blocks offer Run only when they may. Nil
	// offers it to administrators only.
	Can func(r *http.Request, method, path string) bool
	// Credentials sends requests with a stored Credential through Core's
	// outbound guard (imports from the Wiki.js API). Nil turns that off.
	Credentials credentials.Service
	// GitFiles reads the regular files at or below dir of a repository of
	// the Git integration (no checkout: hooks, filters and submodules never
	// run, links are not files): those larger than maxFile are named in
	// skipped. GitCommit writes files under owned as one commit and pushes
	// it. Nil turns Git imports and sync off.
	GitFiles  func(ctx context.Context, repoID, dir string, maxFile int64, maxFiles int) (files map[string][]byte, skipped []string, err error)
	GitCommit func(ctx context.Context, repoID string, owned []string, files map[string][]byte, message, author string) (commit string, changed bool, err error)
	GitHead   func(ctx context.Context, repoID string) (string, error)
	// CoreNames are Core's own host names: public sites never take them,
	// and links to them are shown as plain text there.
	CoreNames func() []string
	// CoreURL is Core's public address, for a site's sign-in gate on its
	// own host name to send readers to.
	CoreURL func(ctx context.Context) string
	// sites remembers the host names of public sites (publicserve.go).
	sites siteCache
	// GitBranch is the branch a repository uses; GitDeploys names what
	// deploys from it (Stacks, sites and the like).
	GitBranch  func(ctx context.Context, repoID string) string
	GitDeploys func(ctx context.Context, repoID string) []string
	// UserCan says a person may call method and path now, for work done
	// on their behalf (Git sync runs as its owner).
	UserCan func(ctx context.Context, userID, method, path string, body []byte) bool
	// SiteBrand is how a tenant's public sites look, and whether they
	// answer (docs/DOCS-WORKSPACE.md, "Tenants"); BrandImage reads its logo
	// or icon (PNG). Nil serves no tenant's site.
	SiteBrand  func(ctx context.Context, id tenant.ID) (SiteBrand, error)
	BrandImage func(ctx context.Context, id tenant.ID, kind string) ([]byte, error)
	// HostTaken says a host name belongs to a tenant's domain, a status
	// page, the File Share page or website previews: public sites neither
	// claim nor answer on it, and links to it are shown as plain text.
	HostTaken func(ctx context.Context, host string) bool
	// Inbox puts a notification in a person's inbox once tx commits
	// (comments, mentions, watched pages and the owners' digest). Nil
	// sends none.
	Inbox func(ctx context.Context, tx pgx.Tx, userID, title, body, link string) error
	// FileLimit is the most bytes of files a tenant may keep, nil for no
	// limit (attachments.go).
	FileLimit func(ctx context.Context, id tenant.ID) *int64
	// Routers lists the plugin connections that can route a site's own
	// host name; RouteApply and RouteRemove run them (siteroute.go).
	// DefaultTarget is Core's public address, offered as the target. Nil
	// turns Route Through off.
	Routers     func(ctx context.Context) ([]SiteRouter, error)
	RouteApply  func(ctx context.Context, router, key, host, target string, opts RouteOptions) (id, note string, err error)
	RouteRemove func(ctx context.Context, router, key, host, id string) error
	// RoutePurge clears what the router's cache holds for host (sitecache.go).
	RoutePurge    func(ctx context.Context, router, key, host, id string) error
	DefaultTarget func(ctx context.Context) string
	// RouteGate asks the Change Calendar whether a background route change
	// may happen now (nil: no calendar); StepUp requires a recent sign-in
	// (Forget Route), answering the request when not.
	RouteGate func(ctx context.Context, actor platform.User, kind, label string) error
	StepUp    func(w http.ResponseWriter, r *http.Request) bool
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.docs.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV1); err != nil {
			return nil, err
		}
	}
	// Every start: the tables are the tenant's (tenant_id and its policies),
	// which the indexes below need on the first. Tables a later version
	// creates are owned once it has made them.
	for _, t := range Tables {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, t).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if !applied {
		if _, err = tx.Exec(ctx, indexesV1); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV2); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=3)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV3); err != nil {
			return nil, err
		}
		for _, t := range Tables {
			var exists bool
			if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, t).Scan(&exists); err != nil {
				return nil, err
			}
			if !exists {
				continue
			}
			if err = tenancy.Own(ctx, tx, t); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, indexesV3); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=4)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV4); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=5)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV5); err != nil {
			return nil, err
		}
		if err = tenancy.Own(ctx, tx, "docs_page_services"); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, indexesV5); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=6)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV6); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=7)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV7); err != nil {
			return nil, err
		}
		for _, table := range []string{"docs_import_jobs", "docs_import_items", "docs_import_map", "docs_git_sync", "docs_git_files"} {
			if err = tenancy.Own(ctx, tx, table); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, indexesV7); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=8)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV8); err != nil {
			return nil, err
		}
		for _, table := range []string{"docs_public_sites", "docs_public_pages"} {
			if err = tenancy.Own(ctx, tx, table); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, indexesV8); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=9)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV9); err != nil {
			return nil, err
		}
		for _, table := range []string{"docs_comments", "docs_watches", "docs_digests", "docs_import_chunks", "docs_comment_edits", "docs_notices", "docs_limits"} {
			if err = tenancy.Own(ctx, tx, table); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, indexesV9); err != nil {
			return nil, err
		}
	}
	var legacy bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_proc WHERE pronamespace=current_schema()::regnamespace AND proname='docs_pages_search')`).Scan(&legacy); err != nil {
		return nil, err
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=10)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV10); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=11)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV11); err != nil {
			return nil, err
		}
	}
	if legacy {
		if _, err = tx.Exec(ctx, dropLegacySearch); err != nil {
			return nil, err
		}
	}
	// Docs schema 10 and 11 (the sign-in gate, WMI-2307) come here when
	// that work is combined; see siteroute.go. Then schema 12, routes for
	// sites' own host names (siteroute.go, WMI-2308).
	if err = migrateRoutes(ctx, tx); err != nil {
		return nil, err
	}
	if err = migrateRouteOptions(ctx, tx); err != nil {
		return nil, err
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='docs' AND version=14)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV14); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Now: time.Now, wake: make(chan struct{}, 1)}, nil
}

// Register adds the Docs API to the private mux.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/docs/settings", m.getSettings)
	mux.HandleFunc("PUT /api/docs/settings", m.putSettings)
	mux.HandleFunc("GET /api/docs/principals", m.principals)
	mux.HandleFunc("GET /api/docs/search", m.search)
	mux.HandleFunc("GET /api/docs/trash", m.trash)
	mux.HandleFunc("GET /api/docs/spaces", m.listSpaces)
	mux.HandleFunc("POST /api/docs/spaces", m.createSpace)
	mux.HandleFunc("GET /api/docs/spaces/{space}", m.getSpace)
	mux.HandleFunc("PUT /api/docs/spaces/{space}", m.updateSpace)
	mux.HandleFunc("DELETE /api/docs/spaces/{space}", m.deleteSpace)
	mux.HandleFunc("POST /api/docs/spaces/{space}/restore", m.restoreSpace)
	mux.HandleFunc("GET /api/docs/spaces/{space}/tree", m.tree)
	mux.HandleFunc("GET /api/docs/spaces/{space}/site", m.getSite)
	mux.HandleFunc("GET /api/docs/sites/{slug}/sign-in", m.siteSignIn)
	mux.HandleFunc("PUT /api/docs/spaces/{space}/site", m.putSite)
	mux.HandleFunc("POST /api/docs/spaces/{space}/site/verify", m.verifySite)
	mux.HandleFunc("GET /api/docs/spaces/{space}/site/pages", m.sitePages)
	mux.HandleFunc("GET /api/docs/spaces/{space}/health", m.spaceHealth)
	mux.HandleFunc("GET /api/docs/pages/{id}/comments", m.listComments)
	mux.HandleFunc("POST /api/docs/pages/{id}/comments", m.addComment)
	mux.HandleFunc("PUT /api/docs/comments/{id}", m.editComment)
	mux.HandleFunc("DELETE /api/docs/comments/{id}", m.deleteComment)
	mux.HandleFunc("PUT /api/docs/pages/{id}/watch", m.watchPage)
	mux.HandleFunc("DELETE /api/docs/pages/{id}/watch", m.unwatchPage)
	mux.HandleFunc("POST /api/docs/pages/{id}/publish", m.publishPage)
	mux.HandleFunc("POST /api/docs/pages/{id}/unpublish", m.unpublishPage)
	mux.HandleFunc("GET /api/docs/spaces/{space}/resolve", m.resolve)
	mux.HandleFunc("GET /api/docs/spaces/{space}/permissions", m.spacePermissions)
	mux.HandleFunc("PUT /api/docs/spaces/{space}/permissions", m.putSpacePermissions)
	mux.HandleFunc("POST /api/docs/pages", m.createPage)
	mux.HandleFunc("GET /api/docs/pages/{id}", m.getPage)
	mux.HandleFunc("PUT /api/docs/pages/{id}", m.savePage)
	mux.HandleFunc("DELETE /api/docs/pages/{id}", m.deletePage)
	mux.HandleFunc("POST /api/docs/pages/{id}/restore", m.restorePage)
	mux.HandleFunc("POST /api/docs/pages/{id}/move", m.movePage)
	mux.HandleFunc("GET /api/docs/pages/{id}/export", m.exportPage)
	mux.HandleFunc("GET /api/docs/pages/{id}/versions", m.versions)
	mux.HandleFunc("GET /api/docs/pages/{id}/versions/{revision}", m.version)
	mux.HandleFunc("POST /api/docs/pages/{id}/versions/{revision}/restore", m.restoreVersion)
	mux.HandleFunc("GET /api/docs/pages/{id}/draft", m.getDraft)
	mux.HandleFunc("PUT /api/docs/pages/{id}/draft", m.putDraft)
	mux.HandleFunc("DELETE /api/docs/pages/{id}/draft", m.deleteDraft)
	mux.HandleFunc("GET /api/docs/pages/{id}/permissions", m.pagePermissions)
	mux.HandleFunc("PUT /api/docs/pages/{id}/permissions", m.putPagePermissions)
	mux.HandleFunc("POST /api/docs/pages/{id}/attachments", m.upload)
	mux.HandleFunc("GET /api/docs/attachments/{id}", m.attachment)
	mux.HandleFunc("GET /api/docs/pages/{id}/attachments", m.attachments)
	mux.HandleFunc("PUT /api/docs/pages/{id}/properties", m.putProperties)
	mux.HandleFunc("GET /api/docs/pages/{id}/backlinks", m.backlinks)
	mux.HandleFunc("GET /api/docs/pages/{id}/aliases", m.aliases)
	mux.HandleFunc("POST /api/docs/pages/{id}/aliases", m.addAlias)
	mux.HandleFunc("DELETE /api/docs/pages/{id}/aliases", m.removeAlias)
	mux.HandleFunc("GET /api/docs/spaces/{space}/links", m.brokenLinks)
	mux.HandleFunc("GET /api/docs/spaces/{space}/tags", m.spaceTags)
	mux.HandleFunc("GET /api/docs/recent-searches", m.recentSearches)
	mux.HandleFunc("DELETE /api/docs/recent-searches", m.clearRecentSearches)
	mux.HandleFunc("POST /api/docs/attachments/rescan", m.rescan)
	mux.HandleFunc("GET /api/docs/templates", m.listTemplates)
	mux.HandleFunc("POST /api/docs/live", m.live)
	mux.HandleFunc("POST /api/docs/live/run", m.runLive)
	mux.HandleFunc("POST /api/docs/pages/{id}/runbook", m.pageRunbook)
	mux.HandleFunc("GET /api/docs/pages/{id}/services", m.pageServices)
	mux.HandleFunc("POST /api/docs/pages/{id}/services", m.addPageService)
	mux.HandleFunc("DELETE /api/docs/pages/{id}/services/{asset}", m.removePageService)
	mux.HandleFunc("GET /api/docs/services/{asset}/pages", m.servicePages)
	mux.HandleFunc("GET /api/docs/imports", m.listImports)
	mux.HandleFunc("POST /api/docs/imports", m.createImport)
	mux.HandleFunc("POST /api/docs/imports/upload", m.uploadImport)
	mux.HandleFunc("GET /api/docs/imports/{id}", m.getImport)
	mux.HandleFunc("POST /api/docs/imports/{id}/start", m.startImport)
	mux.HandleFunc("POST /api/docs/imports/{id}/cancel", m.cancelImport)
	mux.HandleFunc("POST /api/docs/imports/{id}/undo", m.undoImport)
	mux.HandleFunc("GET /api/docs/imports/{id}/report", m.importReport)
	mux.HandleFunc("GET /api/docs/imports/{id}/redirects", m.importRedirects)
	mux.HandleFunc("GET /api/docs/spaces/{space}/git", m.getGitSync)
	mux.HandleFunc("PUT /api/docs/spaces/{space}/git", m.putGitSync)
	mux.HandleFunc("POST /api/docs/spaces/{space}/git/sync", m.syncNow)
	mux.HandleFunc("GET /api/docs/spaces/{space}/export", m.exportSpace)
	m.registerRoutes(mux)
}

// tenantOf is the caller's tenant, which every query names.
func tenantOf(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,78}[a-z0-9])?$`)
	keyPattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	iconPattern = regexp.MustCompile(`^[a-z-]{1,30}$`)
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	notSlug     = regexp.MustCompile(`[^a-z0-9]+`)
)

// Slugify makes a slug from a title: lowercase letters, digits and single
// hyphens, at most 80 characters; "page" when nothing is left.
func Slugify(title string, max int) string {
	s := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(foldAccents(title)), "-"), "-")
	if len(s) > max {
		s = strings.Trim(s[:max], "-")
	}
	if s == "" {
		return "page"
	}
	return s
}

// foldAccents replaces the common accented Latin letters with their base
// letter, so "Café" makes "cafe" rather than "caf".
func foldAccents(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case strings.ContainsRune("àáâãäåā", r):
			b.WriteRune('a')
		case strings.ContainsRune("çćč", r):
			b.WriteRune('c')
		case strings.ContainsRune("èéêëēė", r):
			b.WriteRune('e')
		case strings.ContainsRune("ìíîïī", r):
			b.WriteRune('i')
		case strings.ContainsRune("ñń", r):
			b.WriteRune('n')
		case strings.ContainsRune("òóôõöøō", r):
			b.WriteRune('o')
		case strings.ContainsRune("ùúûüū", r):
			b.WriteRune('u')
		case strings.ContainsRune("ýÿ", r):
			b.WriteRune('y')
		case r == 'ß':
			b.WriteString("ss")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// errNotFound answers 404 for anything the caller may not see, so a page
// they may not read is indistinguishable from one that does not exist.
var errNotFound = errors.New("not found")

// fail answers an error from the helpers below.
func fail(w http.ResponseWriter, err error, what string) {
	var he httpError
	switch {
	case errors.Is(err, errNotFound), errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, what+" not found")
	case errors.As(err, &he):
		platform.Error(w, he.status, he.message)
	default:
		slog.Error("docs: request failed", "what", what, "error", err)
		platform.Error(w, 500, "Docs could not complete the request")
	}
}

type httpError struct {
	status  int
	message string
}

func (e httpError) Error() string { return e.message }

func refuse(status int, message string) error { return httpError{status, message} }
