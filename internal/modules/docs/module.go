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
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Tables lists the module's tables, all tenant-owned.
var Tables = []string{"docs_settings", "docs_spaces", "docs_pages", "docs_page_versions", "docs_drafts", "docs_redirects", "docs_permissions", "docs_attachments"}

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

// Module serves the Docs workspace API.
type Module struct {
	DB *pgxpool.Pool
	// Now is the clock, for tests.
	Now func() time.Time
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
	// which the indexes below need on the first.
	for _, t := range Tables {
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
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Now: time.Now}, nil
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
		platform.Error(w, 500, "Docs could not complete the request")
	}
}

type httpError struct {
	status  int
	message string
}

func (e httpError) Error() string { return e.message }

func refuse(status int, message string) error { return httpError{status, message} }
