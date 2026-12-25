package search

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Saved searches are user data, migrated and backed up like any table.
const schemaV1 = `
CREATE TABLE search_saved(id uuid PRIMARY KEY,owner_id text NOT NULL,name text NOT NULL,
 query text NOT NULL CHECK(length(query)<=2000),scope text NOT NULL DEFAULT 'all' CHECK(scope IN ('all','entities','records','logs')),
 shared_with text[] NOT NULL DEFAULT '{}',pinned boolean NOT NULL DEFAULT false,version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX search_saved_name ON search_saved(owner_id,lower(name));
CREATE INDEX search_saved_shared ON search_saved USING gin(shared_with);
INSERT INTO settings(key,value) VALUES('search','{"auditQueryText":true}') ON CONFLICT DO NOTHING;
INSERT INTO module_migrations VALUES('search',1);`

// derived are the index tables. They are derived from other tables, so
// snapshots leave them out (see internal/backup) and every start creates
// whatever is missing: after a restore they come back empty and the index
// is rebuilt.
const derived = `
CREATE TABLE IF NOT EXISTS search_docs(type text NOT NULL,id text NOT NULL,name text NOT NULL,keywords text[] NOT NULL DEFAULT '{}',
 body text NOT NULL DEFAULT '',words text NOT NULL DEFAULT '',facets jsonb NOT NULL DEFAULT '{}',acl_any text[] NOT NULL,acl_all text[] NOT NULL DEFAULT '{}',
 min_role text NOT NULL DEFAULT 'viewer',grantable boolean NOT NULL DEFAULT false,refs text[] NOT NULL DEFAULT '{}',link text NOT NULL DEFAULT '',
 source text NOT NULL DEFAULT 'core',hash text NOT NULL DEFAULT '',generation integer NOT NULL DEFAULT 0,updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(type,id));
ALTER TABLE search_docs ADD COLUMN IF NOT EXISTS changed_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX IF NOT EXISTS search_docs_keywords ON search_docs USING gin(keywords);
CREATE INDEX IF NOT EXISTS search_docs_text ON search_docs USING gin((to_tsvector('simple',words)));
CREATE INDEX IF NOT EXISTS search_docs_acl ON search_docs USING gin(acl_any);
CREATE INDEX IF NOT EXISTS search_docs_facets ON search_docs USING gin(facets jsonb_path_ops);
CREATE INDEX IF NOT EXISTS search_docs_name ON search_docs(lower(name) text_pattern_ops);
CREATE TABLE IF NOT EXISTS search_outbox(seq bigserial PRIMARY KEY,type text NOT NULL,id text NOT NULL DEFAULT '',at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS search_state(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),generation integer NOT NULL DEFAULT 0,
 rebuilding boolean NOT NULL DEFAULT true,rebuild_started timestamptz,rebuild_done timestamptz,last_reconcile timestamptz,
 last_error text NOT NULL DEFAULT '',blind_key integer NOT NULL DEFAULT 1);
ALTER TABLE search_state ADD COLUMN IF NOT EXISTS type_errors jsonb NOT NULL DEFAULT '{}';
INSERT INTO search_state DEFAULT VALUES ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS search_recent(user_id text NOT NULL,type text NOT NULL,id text NOT NULL,hits integer NOT NULL DEFAULT 1,
 last_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(user_id,type,id));
CREATE TABLE IF NOT EXISTS search_blind(type text NOT NULL,id text NOT NULL,key_version integer NOT NULL,tokens int4[] NOT NULL,
 at timestamptz NOT NULL,acl_any text[] NOT NULL,acl_all text[] NOT NULL DEFAULT '{}',min_role text NOT NULL DEFAULT 'viewer',
 grantable boolean NOT NULL DEFAULT false,PRIMARY KEY(type,id));
CREATE INDEX IF NOT EXISTS search_blind_tokens ON search_blind USING gin(tokens);
CREATE INDEX IF NOT EXISTS search_blind_at ON search_blind(type,at DESC);
ALTER TABLE search_docs ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
ALTER TABLE search_blind ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
CREATE INDEX IF NOT EXISTS search_docs_tenant ON search_docs(tenant_id) WHERE tenant_id<>1;`

// ExtensionSchema is where Core creates pg_trgm when it may: its own
// schema, so the extension's functions never sit among Core's tables.
const ExtensionSchema = "wmi_ext"

// trigram finds pg_trgm, creating it when the database allows, and returns
// the schema that holds it ("" when it is not available).
func trigram(ctx context.Context, db *pgxpool.Pool) string {
	find := func() string {
		var schema string
		_ = db.QueryRow(ctx, `SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='pg_trgm' AND has_schema_privilege(n.oid,'USAGE')`).Scan(&schema)
		return schema
	}
	if s := find(); s != "" {
		return s
	}
	_, err := db.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS `+ExtensionSchema+`;CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA `+ExtensionSchema)
	if s := find(); s != "" {
		return s
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		slog.WarnContext(ctx, "Search: pg_trgm is not available; names are matched with tsvector and ILIKE instead", "reason", pgErr.Message)
	}
	return ""
}

func migrate(ctx context.Context, db *pgxpool.Pool) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.search.schema'))`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='search' AND version=1)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV1); err != nil {
			return err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='search' AND version=2)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV2); err != nil {
			return err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='search' AND version=3)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaV3); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, derived); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// trigramIndexes are the indexes that need pg_trgm. Their names end in
// _wmi_trgm, which snapshots skip: they name the extension's schema, which
// the restored database may not have, so search creates them on start.
func (m *Module) trigramIndexes(ctx context.Context) {
	if m.trgm == "" {
		return
	}
	ops := pgx.Identifier{m.trgm, "gin_trgm_ops"}.Sanitize()
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS search_docs_name_wmi_trgm ON search_docs USING gin(lower(name) ` + ops + `)`,
		`CREATE INDEX IF NOT EXISTS search_docs_words_wmi_trgm ON search_docs USING gin(words ` + ops + `)`,
	} {
		if _, err := m.DB.Exec(ctx, stmt); err != nil {
			slog.ErrorContext(ctx, "Search: creating trigram index failed", "error", err)
		}
	}
}
