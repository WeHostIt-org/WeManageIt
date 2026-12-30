// Package advertising is the Advertising workspace (docs/ADVERTISING.md):
// ad accounts at Meta, Google and TikTok, connected by signing in, who may
// see each of them, and what their campaigns cost, read in the background.
//
// This part only reads: Google has no read-only permission to ask for, but nothing
// here can create, change or start an ad.
//
// The networks are behind one interface (network.go), so the rest of the
// module does not know which of them an account belongs to.
//
// Which accounts, campaigns and figures are read, and how the three sign-ins
// work, follows Ad Studio by Jason Akatiff (iSCALE.com, A4D.com), MIT
// licensed; see THIRD-PARTY-NOTICES.md.
package advertising

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Rights.
const (
	// ReadRight shows every ad account.
	ReadRight = "advertising.read"
	// ManageRight also connects networks and decides who sees what.
	ManageRight = "advertising.manage"
)

// HiddenBy is who hid the workspace when it arrived, so that this does not
// count as an administrator's choice.
const HiddenBy = "WeManageIt"

// Tables are the module's tables. Every row belongs to a tenant.
var Tables = []string{"advertising_apps", "advertising_connections", "advertising_signins", "advertising_accounts",
	"advertising_grants", "advertising_campaigns", "advertising_days"}

// Money is in millionths of the account's currency, so that no network's
// rounding is added to.
const schema = `
CREATE TABLE IF NOT EXISTS advertising_apps(
 id uuid PRIMARY KEY, network text NOT NULL CHECK(network IN ('meta','google','tiktok')),
 client_id text NOT NULL, secret text NOT NULL, developer_token text NOT NULL DEFAULT '',
 revision integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS advertising_connections(
 id uuid PRIMARY KEY, network text NOT NULL CHECK(network IN ('meta','google','tiktok')),
 person_id text NOT NULL, person text NOT NULL DEFAULT '',
 access text NOT NULL DEFAULT '', refresh text NOT NULL DEFAULT '', expires_at timestamptz,
 state text NOT NULL DEFAULT 'connected' CHECK(state IN ('connected','signin','disconnected')), message text NOT NULL DEFAULT '',
 connected_by text NOT NULL DEFAULT '', connected_at timestamptz NOT NULL DEFAULT now(), listed_at timestamptz);
CREATE TABLE IF NOT EXISTS advertising_signins(
 state_hash text PRIMARY KEY, browser_hash text NOT NULL, network text NOT NULL, user_id text NOT NULL,
 verifier text NOT NULL, redirect text NOT NULL, expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS advertising_accounts(
 id uuid PRIMARY KEY, connection_id uuid NOT NULL REFERENCES advertising_connections(id) ON DELETE CASCADE,
 network text NOT NULL, external_id text NOT NULL, manager_id text NOT NULL DEFAULT '',
 name text NOT NULL, currency text NOT NULL DEFAULT '', zone text NOT NULL DEFAULT 'UTC',
 status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','limited','closed')), status_note text NOT NULL DEFAULT '',
 used boolean NOT NULL DEFAULT false, listed boolean NOT NULL DEFAULT true,
 read_at timestamptz, full_at timestamptz, tried_at timestamptz, next_at timestamptz,
 failures integer NOT NULL DEFAULT 0, message text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS advertising_grants(
 account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('user','group')), subject text NOT NULL,
 level text NOT NULL CHECK(level IN ('viewer','creator','buyer','publisher','admin')),
 granted_by text NOT NULL DEFAULT '', granted_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(account_id,kind,subject));
CREATE TABLE IF NOT EXISTS advertising_campaigns(
 account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE, external_id text NOT NULL,
 name text NOT NULL, state text NOT NULL CHECK(state IN ('running','paused','review','attention','ended','removed')),
 network_state text NOT NULL DEFAULT '', objective text NOT NULL DEFAULT '',
 budget bigint, budget_kind text NOT NULL DEFAULT '' CHECK(budget_kind IN ('','daily','total')),
 seen_at timestamptz NOT NULL, PRIMARY KEY(account_id,external_id));
CREATE TABLE IF NOT EXISTS advertising_days(
 account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE, campaign text NOT NULL, day date NOT NULL,
 spend bigint NOT NULL DEFAULT 0, impressions bigint NOT NULL DEFAULT 0, clicks bigint NOT NULL DEFAULT 0, results double precision NOT NULL DEFAULT 0,
 PRIMARY KEY(account_id,campaign,day));
CREATE INDEX IF NOT EXISTS advertising_days_by_day ON advertising_days(account_id,day);
CREATE INDEX IF NOT EXISTS advertising_accounts_due ON advertising_accounts(next_at) WHERE used;
CREATE INDEX IF NOT EXISTS advertising_accounts_connection ON advertising_accounts(connection_id);
`

// indexes need the tenant column tenancy.Own adds.
const indexes = `
CREATE UNIQUE INDEX IF NOT EXISTS advertising_apps_one ON advertising_apps(tenant_id,network);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_connections_one ON advertising_connections(tenant_id,network,person_id);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_accounts_one ON advertising_accounts(tenant_id,network,external_id);
`

// Module is the Advertising workspace.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// HoldsRight checks a feature right of the request's person.
	HoldsRight func(r *http.Request, right string) bool
	// ActiveUser loads a person who may still sign in.
	ActiveUser func(ctx context.Context, id string) (platform.User, bool)
	// UserHoldsRight checks a right of a person outside their request.
	UserHoldsRight func(ctx context.Context, userID, right string) bool
	// PublicURL is the address people open Core at; the networks return
	// people to it after they sign in.
	PublicURL func(ctx context.Context) string
	// Client calls the networks; tests replace it.
	Client *http.Client

	networks map[string]network
	now      func() time.Time
	wake     chan struct{}
}

// New prepares the module's tables.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.advertising.schema'))`); err != nil {
		return nil, err
	}
	// The workspace starts hidden, once: an administrator shows it under
	// Settings, Sections, to everyone, a group or a person.
	if _, err = tx.Exec(ctx, `DO $$ BEGIN IF to_regclass('advertising_apps') IS NULL AND to_regclass('section_policies') IS NOT NULL THEN
 INSERT INTO section_policies(scope,scope_id,section,mode,updated_by) VALUES('instance','','advertising','hidden','`+HiddenBy+`') ON CONFLICT DO NOTHING; END IF; END $$`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	for _, t := range Tables {
		if err = tenancy.Own(ctx, tx, t); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, indexes); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault, now: time.Now, wake: make(chan struct{}, 1)}
	m.networks = m.allNetworks()
	return m, nil
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/advertising", m.overview)
	mux.HandleFunc("GET /api/advertising/campaigns", m.listCampaigns)
	mux.HandleFunc("GET /api/advertising/networks", m.listNetworks)
	mux.HandleFunc("PUT /api/advertising/networks/{network}", m.saveNetwork)
	mux.HandleFunc("DELETE /api/advertising/networks/{network}", m.deleteNetwork)
	mux.HandleFunc("POST /api/advertising/networks/{network}/sign-in", m.startSignIn)
	mux.HandleFunc("GET /api/advertising/connections", m.listConnections)
	mux.HandleFunc("PUT /api/advertising/connections/{id}/accounts", m.chooseAccounts)
	mux.HandleFunc("POST /api/advertising/connections/{id}/refresh", m.refreshConnection)
	mux.HandleFunc("POST /api/advertising/connections/{id}/disconnect", m.disconnect)
	mux.HandleFunc("DELETE /api/advertising/connections/{id}", m.deleteConnection)
	mux.HandleFunc("GET /api/advertising/accounts", m.listAccounts)
	mux.HandleFunc("POST /api/advertising/accounts/{id}/sync", m.syncAccount)
	mux.HandleFunc("GET /api/advertising/accounts/{id}/access", m.readAccess)
	mux.HandleFunc("PUT /api/advertising/accounts/{id}/access", m.saveAccess)
	mux.HandleFunc("GET /api/advertising/accounts/{id}/people", m.findPeople)
}

// RegisterPublic adds where the networks return people after signing in.
// The session cookie does not come back from another site, so the sign-in's
// own state and cookie say who it is.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET "+callbackPath, m.callback)
}

// Start runs the leader's work until ctx ends: reading the accounts that
// are due.
func (m *Module) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := m.step(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Advertising: a round of reading failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-m.wake:
			}
		}
	}()
}

// hurry starts the next round now, on the Core that leads.
func (m *Module) hurry() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func owner(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

// audited records what a person changed.
func (m *Module) audited(r *http.Request, action, resource string, before, after any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	if err := platform.AuditTx(ctx, m.DB, r, action, resource, "success", before, after); err != nil {
		slog.ErrorContext(ctx, "Advertising: a change was not audited", "action", action, "error", err)
	}
}

func missing(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
