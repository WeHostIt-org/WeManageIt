// Package connresources stores connection resources: named, typed
// connections (databases, buckets, APIs) of an automation workspace that
// Actions, Flows and apps use without copying credentials. A resource's
// secret fields are sealed with its workspace's key, never returned to the
// browser, and hidden in the output of the runs that use them.
//
// Workspace roles apply as for other items: viewers read a resource's
// non-secret fields, operators and developers use it in runs, and
// developers and workspace admins edit it. See docs/AUTOMATION-RESOURCES.md.
package connresources

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE resource_types(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,name text NOT NULL,
 title text NOT NULL DEFAULT '',description text NOT NULL DEFAULT '',schema jsonb NOT NULL,version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '',UNIQUE(workspace_id,name));
CREATE TABLE connection_resources(id uuid PRIMARY KEY,workspace_id uuid NOT NULL REFERENCES workspaces(id),
 folder_id uuid REFERENCES workspace_folders(id) ON DELETE SET NULL,name text NOT NULL,description text NOT NULL DEFAULT '',type text NOT NULL,
 value jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX connection_resources_name ON connection_resources(workspace_id,name);
CREATE INDEX connection_resources_folder ON connection_resources(folder_id) WHERE folder_id IS NOT NULL;
CREATE TABLE workspace_keys(workspace_id uuid PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,key text NOT NULL,fingerprint text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),rotated_at timestamptz,rotated_by text NOT NULL DEFAULT '');
INSERT INTO module_migrations VALUES('connresources',1);`

// Module serves connection resources and resource types. It starts after
// the workspaces module, whose tables it refers to.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Trash snapshots a resource into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
	// BackendClient reaches external secret backends; nil uses a client
	// with a 20-second timeout.
	BackendClient *http.Client
	// EgressClient sends requests that carry a Credential; nil uses the
	// guarded client (egress.go). Tests replace it.
	EgressClient func(allowPrivate bool) *http.Client
	// StepUp requires a recent sign-in in a browser session, and answers
	// the request when there is none.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Agree asks another administrator to agree to exactly target, or says
	// that one did.
	Agree func(ctx context.Context, r *http.Request, kind, target, reason, title, what, action string) (approver string, waiting bool, err error)
	// Alert raises (open) or resolves a secrets backend's alert.
	Alert func(ctx context.Context, open bool, key, id, name, level, title, message string) error
	// HealthSettings are how often backends are checked, in minutes, and
	// how many days before its end Core's token there is reported.
	// leaseHours is the longest a lent account is renewed for.
	HealthSettings func(ctx context.Context) (minutes, tokenDays, leaseHours int)
	// uses counts Credential requests per node run until Done.
	uses tallies
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.connresources.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaBackends); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaOpenBao); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaCredentials); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=5)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaNodeResourcesSaved); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=6)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaBackendUse); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='connresources' AND version=7)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaLeaseIntent); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/resource-types", m.listTypes)
	mux.HandleFunc("POST /api/resource-types", m.saveType)
	mux.HandleFunc("PUT /api/resource-types/{id}", m.saveType)
	mux.HandleFunc("DELETE /api/resource-types/{id}", m.removeType)
	mux.HandleFunc("GET /api/connection-resources", m.list)
	mux.HandleFunc("POST /api/connection-resources", m.save)
	mux.HandleFunc("GET /api/connection-resources/value", m.value)
	mux.HandleFunc("GET /api/connection-resources/{id}", m.get)
	mux.HandleFunc("PUT /api/connection-resources/{id}", m.save)
	mux.HandleFunc("DELETE /api/connection-resources/{id}", m.remove)
	mux.HandleFunc("POST /api/connection-resources/{id}/test", m.test)
	mux.HandleFunc("GET /api/workspaces/{id}/encryption-key", m.keyStatus)
	mux.HandleFunc("GET /api/secret-backends", m.listBackends)
	mux.HandleFunc("POST /api/secret-backends", m.saveBackend)
	mux.HandleFunc("PUT /api/secret-backends/{id}", m.saveBackend)
	mux.HandleFunc("DELETE /api/secret-backends/{id}", m.removeBackend)
	mux.HandleFunc("POST /api/secret-backends/{id}/test", m.testBackend)
	mux.HandleFunc("POST /api/secret-backends/check", m.checkNow)
	mux.HandleFunc("POST /api/secret-backends/{id}/transit", m.transit)
	mux.HandleFunc("GET /api/secret-leases", m.leases)
	mux.HandleFunc("POST /api/secret-leases/{id}/revoke", m.revokeLease)
	mux.HandleFunc("POST /api/workspaces/{id}/encryption-key", m.rotate)
	m.registerReferences(mux)
	mux.HandleFunc("GET /api/credentials", m.listCredentials)
	mux.HandleFunc("GET /api/credentials/{id}", m.getCredential)
	mux.HandleFunc("POST /api/credentials/{id}/oauth/start", m.oauthStart)
	mux.HandleFunc("POST /api/credentials/{id}/oauth/disconnect", m.oauthDisconnect)
}

// RegisterPublic serves the OAuth2 callback, which providers send browsers
// to without Core's Strict session cookie (oauth.go).
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth/callback", m.oauthCallback)
}

// member resolves the caller's role in a workspace and writes 404 for
// workspaces they cannot see, so names never leak.
func (m *Module) member(w http.ResponseWriter, r *http.Request, workspace string) (string, bool) {
	if !workspaces.Exists(r.Context(), m.DB, workspace) {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	role := workspaces.Role(r.Context(), m.DB, workspace, workspaces.Caller(r.Context()))
	if role == "" {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	return role, true
}

// key is a workspace's data key and its fingerprint, created on first use
// and sealed with Core's master key. It is read for every use, never
// cached, so a rotation applies at once on every replica.
func (m *Module) key(ctx context.Context, workspace string) (*platform.Vault, string, error) {
	var sealed, print string
	err := m.DB.QueryRow(ctx, `SELECT key,fingerprint FROM workspace_keys WHERE workspace_id::text=$1`, workspace).Scan(&sealed, &print)
	if errors.Is(err, pgx.ErrNoRows) {
		raw := make([]byte, 32)
		if _, err = rand.Read(raw); err != nil {
			return nil, "", err
		}
		var stored string
		if stored, err = m.wrap(ctx, m.Vault.Seal(hex.EncodeToString(raw))); err != nil {
			return nil, "", err
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO workspace_keys(workspace_id,key,fingerprint) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`,
			workspace, stored, fingerprint(raw)); err != nil {
			return nil, "", err
		}
		err = m.DB.QueryRow(ctx, `SELECT key,fingerprint FROM workspace_keys WHERE workspace_id::text=$1`, workspace).Scan(&sealed, &print)
	}
	if err != nil {
		return nil, "", errors.New("Could not load the workspace key")
	}
	v, err := m.open(ctx, sealed)
	return v, print, err
}

// open unseals a stored workspace key, asking the secrets backend that
// wraps it first when one does (transit.go).
func (m *Module) open(ctx context.Context, stored string) (*platform.Vault, error) {
	sealed, err := m.unwrap(ctx, stored)
	if err != nil {
		return nil, fmt.Errorf("Could not unwrap the workspace key: %w", err)
	}
	text, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, errors.New("Could not decrypt the workspace key")
	}
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("The workspace key is damaged")
	}
	return platform.NewVault(raw)
}

func fingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	return "SHA256:" + hex.EncodeToString(sum[:8])
}
