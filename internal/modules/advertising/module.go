// Package advertising is the Advertising workspace (docs/ADVERTISING.md):
// ad accounts at Meta, Google and TikTok, connected by signing in, who may
// see each of them, and what their campaigns cost, read in the background.
// It writes and draws ads with AI, keeps them in a library, and makes
// campaigns from them.
//
// Nothing here spends money by surprise: every change to a network goes
// through one queue (queue.go), campaigns are made paused, a limit must
// cover the account before anything is published (limits.go), starts and
// raises wait for someone else's approval, and Pause All Ads stops it all.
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
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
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
	"advertising_grants", "advertising_campaigns", "advertising_days", "advertising_settings", "advertising_kept", "advertising_files", "advertising_file_parts",
	"advertising_assets", "advertising_asset_events", "advertising_drawings",
	"advertising_brakes", "advertising_marks", "advertising_jobs", "advertising_use", "advertising_sets", "advertising_ads", "advertising_ad_days",
	"advertising_results", "advertising_hooks", "advertising_found", "advertising_searches", "advertising_rule_hits",
	"advertising_reviews", "advertising_comments", "advertising_client_reports", "advertising_client_pictures"}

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

// madeSchema is what the workspace makes and keeps: its settings, small
// things (kept.go), files in parts and the library.
const madeSchema = `
CREATE TABLE IF NOT EXISTS advertising_settings(id uuid PRIMARY KEY, data jsonb NOT NULL, revision integer NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS advertising_kept(
 id uuid PRIMARY KEY, kind text NOT NULL, name text NOT NULL, data jsonb NOT NULL, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS advertising_files(
 id uuid PRIMARY KEY, mime text NOT NULL, size bigint NOT NULL, sha256 text NOT NULL, width integer NOT NULL DEFAULT 0, height integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS advertising_file_parts(
 file_id uuid NOT NULL REFERENCES advertising_files(id) ON DELETE CASCADE, n integer NOT NULL, data bytea NOT NULL, PRIMARY KEY(file_id,n));
CREATE TABLE IF NOT EXISTS advertising_assets(
 id uuid PRIMARY KEY, name text NOT NULL, kind text NOT NULL CHECK(kind IN ('image','video','audio')),
 source text NOT NULL CHECK(source IN ('made','uploaded','imported','saved')),
 file_id uuid NOT NULL REFERENCES advertising_files(id), small_id uuid REFERENCES advertising_files(id),
 bundle text NOT NULL DEFAULT '', size_name text NOT NULL DEFAULT '', brand_id text NOT NULL DEFAULT '', product_id text NOT NULL DEFAULT '',
 profile_id text NOT NULL DEFAULT '', style_id text NOT NULL DEFAULT '', headline text NOT NULL DEFAULT '', body text NOT NULL DEFAULT '',
 button text NOT NULL DEFAULT '', prompt text NOT NULL DEFAULT '', details jsonb NOT NULL DEFAULT '{}', tags jsonb NOT NULL DEFAULT '{}',
 analysis text NOT NULL DEFAULT 'none' CHECK(analysis IN ('none','running','ready','checked','failed')), analysis_error text NOT NULL DEFAULT '',
 analysis_model text NOT NULL DEFAULT '', analysis_at timestamptz, winner boolean NOT NULL DEFAULT false, category text NOT NULL DEFAULT '',
 notes text NOT NULL DEFAULT '', blueprint jsonb, rights text NOT NULL DEFAULT '', revision integer NOT NULL DEFAULT 1,
 made_by text NOT NULL DEFAULT '', maker text NOT NULL DEFAULT '', made_at timestamptz NOT NULL DEFAULT now(), archived_at timestamptz);
CREATE TABLE IF NOT EXISTS advertising_asset_events(
 id uuid PRIMARY KEY, asset_id uuid NOT NULL REFERENCES advertising_assets(id) ON DELETE CASCADE, at timestamptz NOT NULL,
 seq bigserial, who text NOT NULL DEFAULT '', action text NOT NULL, change jsonb NOT NULL DEFAULT '{}');
CREATE TABLE IF NOT EXISTS advertising_drawings(
 id uuid PRIMARY KEY, state text NOT NULL CHECK(state IN ('running','done','stopped','failed')), message text NOT NULL DEFAULT '',
 total integer NOT NULL, made integer NOT NULL DEFAULT 0, failed integer NOT NULL DEFAULT 0, input jsonb NOT NULL, copies jsonb NOT NULL, bundles text[] NOT NULL,
 made_by text NOT NULL DEFAULT '', user_id text NOT NULL DEFAULT '', at timestamptz NOT NULL, beat_at timestamptz NOT NULL, ended_at timestamptz);
CREATE INDEX IF NOT EXISTS advertising_asset_events_asset ON advertising_asset_events(asset_id,at);
`

// runSchema is what changes the networks, and their ad sets and ads.
const runSchema = `
CREATE TABLE IF NOT EXISTS advertising_brakes(id uuid PRIMARY KEY, data jsonb NOT NULL);
CREATE TABLE IF NOT EXISTS advertising_marks(id uuid PRIMARY KEY, name text NOT NULL, at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS advertising_jobs(
 id uuid PRIMARY KEY, account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE, network text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('publish','change')), title text NOT NULL, note text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('approval','queued','working','done','failed','unsure','declined','cancelled')), message text NOT NULL DEFAULT '',
 steps jsonb NOT NULL, data jsonb NOT NULL, draft_id text NOT NULL DEFAULT '', made_by text NOT NULL DEFAULT '', user_id text NOT NULL DEFAULT '',
 rule text NOT NULL DEFAULT '', reason text NOT NULL DEFAULT '', approval_id text NOT NULL DEFAULT '', approved_by text NOT NULL DEFAULT '',
 made_at timestamptz NOT NULL, next_at timestamptz, started_at timestamptz, ended_at timestamptz, beat_at timestamptz,
 attempts integer NOT NULL DEFAULT 0, urgent boolean NOT NULL DEFAULT false, started boolean NOT NULL DEFAULT false);
CREATE INDEX IF NOT EXISTS advertising_jobs_due ON advertising_jobs(network,next_at) WHERE state IN ('queued','unsure');
CREATE INDEX IF NOT EXISTS advertising_jobs_newest ON advertising_jobs(account_id,made_at DESC);
CREATE TABLE IF NOT EXISTS advertising_use(
 network text NOT NULL, day date NOT NULL, reads integer NOT NULL DEFAULT 0, writes integer NOT NULL DEFAULT 0, held_until timestamptz, why text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS advertising_sets(
 account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE, external_id text NOT NULL, campaign text NOT NULL, name text NOT NULL,
 state text NOT NULL, network_state text NOT NULL DEFAULT '', goal text NOT NULL DEFAULT '', budget bigint, budget_kind text NOT NULL DEFAULT '',
 seen_at timestamptz NOT NULL, PRIMARY KEY(account_id,external_id));
CREATE TABLE IF NOT EXISTS advertising_ads(
 account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE, external_id text NOT NULL, campaign text NOT NULL DEFAULT '', adset text NOT NULL DEFAULT '',
 name text NOT NULL, state text NOT NULL, network_state text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', headline text NOT NULL DEFAULT '', body text NOT NULL DEFAULT '',
 link text NOT NULL DEFAULT '', button text NOT NULL DEFAULT '', picture text NOT NULL DEFAULT '', media text NOT NULL DEFAULT '',
 asset_id text NOT NULL DEFAULT '', asset_by text NOT NULL DEFAULT '', job_id text NOT NULL DEFAULT '',
 quality text NOT NULL DEFAULT '', engagement_rank text NOT NULL DEFAULT '', conversion_rank text NOT NULL DEFAULT '', frequency double precision,
 seen_at timestamptz NOT NULL, first_at timestamptz NOT NULL, PRIMARY KEY(account_id,external_id));
CREATE INDEX IF NOT EXISTS advertising_ads_asset ON advertising_ads(asset_id) WHERE asset_id<>'';
CREATE TABLE IF NOT EXISTS advertising_ad_days(
 account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE, ad text NOT NULL, day date NOT NULL,
 spend bigint NOT NULL DEFAULT 0, impressions bigint NOT NULL DEFAULT 0, reach bigint NOT NULL DEFAULT 0, clicks bigint NOT NULL DEFAULT 0, link_clicks bigint NOT NULL DEFAULT 0,
 outbound bigint NOT NULL DEFAULT 0, landings bigint NOT NULL DEFAULT 0, results double precision NOT NULL DEFAULT 0, leads double precision NOT NULL DEFAULT 0,
 purchases double precision NOT NULL DEFAULT 0, value bigint NOT NULL DEFAULT 0, engagement bigint NOT NULL DEFAULT 0, plays3 bigint NOT NULL DEFAULT 0, thruplays bigint NOT NULL DEFAULT 0,
 p25 bigint NOT NULL DEFAULT 0, p50 bigint NOT NULL DEFAULT 0, p75 bigint NOT NULL DEFAULT 0, p95 bigint NOT NULL DEFAULT 0, p100 bigint NOT NULL DEFAULT 0, watch_ms bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(account_id,ad,day));
CREATE INDEX IF NOT EXISTS advertising_ad_days_by_day ON advertising_ad_days(account_id,day);
`

// resultSchema is what came of the ads, as your own systems say.
const resultSchema = `
CREATE TABLE IF NOT EXISTS advertising_results(
 id uuid PRIMARY KEY, source_id text NOT NULL, source text NOT NULL, external_id text NOT NULL, kind text NOT NULL CHECK(kind IN ('lead','purchase','customer')),
 value bigint, currency text NOT NULL DEFAULT '', click_kind text NOT NULL DEFAULT '', click_id text NOT NULL DEFAULT '', clicked_at timestamptz,
 account_id uuid REFERENCES advertising_accounts(id) ON DELETE CASCADE, ad text NOT NULL DEFAULT '', at timestamptz NOT NULL, received_at timestamptz NOT NULL,
 state text NOT NULL CHECK(state IN ('kept','waiting','sent','refused')), message text NOT NULL DEFAULT '', consent boolean NOT NULL DEFAULT false,
 sent_at timestamptz, next_at timestamptz, attempts integer NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS advertising_results_due ON advertising_results(next_at) WHERE state='waiting';
CREATE INDEX IF NOT EXISTS advertising_results_ad ON advertising_results(account_id,ad,at) WHERE ad<>'';
CREATE TABLE IF NOT EXISTS advertising_hooks(id uuid PRIMARY KEY, source_id text NOT NULL, digest text NOT NULL UNIQUE, made_by text NOT NULL DEFAULT '', made_at timestamptz NOT NULL, used_at timestamptz);
`

// foundSchema is what other companies run, and the searches for it.
const foundSchema = `
CREATE TABLE IF NOT EXISTS advertising_found(
 id uuid PRIMARY KEY, network_id text NOT NULL DEFAULT '', page text NOT NULL DEFAULT '', company text NOT NULL, headline text NOT NULL DEFAULT '', body text NOT NULL DEFAULT '',
 link text NOT NULL DEFAULT '', button text NOT NULL DEFAULT '', url text NOT NULL DEFAULT '', places text[] NOT NULL DEFAULT '{}', country text NOT NULL DEFAULT '', started_on date, ended_on date,
 hash text NOT NULL, topic text NOT NULL DEFAULT '', search_id text NOT NULL DEFAULT '', first_at timestamptz NOT NULL, last_at timestamptz NOT NULL, seen integer NOT NULL DEFAULT 1,
 saved_at timestamptz, saved_by text NOT NULL DEFAULT '', notes text NOT NULL DEFAULT '', asset_id text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS advertising_searches(
 id uuid PRIMARY KEY, at timestamptz NOT NULL, search_id text NOT NULL DEFAULT '', name text NOT NULL, country text NOT NULL DEFAULT '', made_by text NOT NULL DEFAULT '',
 calls integer NOT NULL DEFAULT 0, found integer NOT NULL DEFAULT 0, fresh integer NOT NULL DEFAULT 0, repeats integer NOT NULL DEFAULT 0, blocked integer NOT NULL DEFAULT 0, message text NOT NULL DEFAULT '');
`

// ruleSchema is what rules did.
const ruleSchema = `
CREATE TABLE IF NOT EXISTS advertising_rule_hits(
 id uuid PRIMARY KEY, rule_id text NOT NULL, rule text NOT NULL, at timestamptz NOT NULL, account_id uuid NOT NULL REFERENCES advertising_accounts(id) ON DELETE CASCADE,
 level text NOT NULL, thing text NOT NULL, name text NOT NULL, action text NOT NULL, state text NOT NULL, message text NOT NULL DEFAULT '', job_id text NOT NULL DEFAULT '',
 asset_id text NOT NULL DEFAULT '', copies jsonb NOT NULL DEFAULT '[]', seq bigserial);
CREATE INDEX IF NOT EXISTS advertising_rule_hits_thing ON advertising_rule_hits(rule_id,account_id,thing,at DESC);
`

// reviewSchema is what people say about an ad before it runs.
const reviewSchema = `
CREATE TABLE IF NOT EXISTS advertising_reviews(
 asset_id uuid PRIMARY KEY REFERENCES advertising_assets(id) ON DELETE CASCADE, state text NOT NULL CHECK(state IN ('none','asked','approved','changes')),
 who text NOT NULL DEFAULT '', at timestamptz NOT NULL, note text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS advertising_comments(
 id uuid PRIMARY KEY, asset_id uuid NOT NULL REFERENCES advertising_assets(id) ON DELETE CASCADE, x double precision, y double precision,
 text text NOT NULL, who text NOT NULL DEFAULT '', who_id text NOT NULL DEFAULT '', at timestamptz NOT NULL, done_by text NOT NULL DEFAULT '', task text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS advertising_comments_asset ON advertising_comments(asset_id,at);
`

// clientSchema is what clients see of their own accounts. Its rows belong to
// the client's tenant, so account_id is not a reference.
const clientSchema = `
ALTER TABLE advertising_accounts ADD COLUMN IF NOT EXISTS client_id bigint;
ALTER TABLE advertising_accounts ADD COLUMN IF NOT EXISTS client text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS advertising_client_reports(account_id uuid PRIMARY KEY, data jsonb NOT NULL, at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS advertising_client_pictures(id uuid PRIMARY KEY, account_id uuid NOT NULL, mime text NOT NULL, data bytea NOT NULL);
CREATE INDEX IF NOT EXISTS advertising_client_pictures_account ON advertising_client_pictures(account_id);
`

// indexes need the tenant column tenancy.Own adds.
const indexes = `
CREATE UNIQUE INDEX IF NOT EXISTS advertising_apps_one ON advertising_apps(tenant_id,network);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_connections_one ON advertising_connections(tenant_id,network,person_id);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_accounts_one ON advertising_accounts(tenant_id,network,external_id);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_settings_one ON advertising_settings(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_brakes_one ON advertising_brakes(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_marks_one ON advertising_marks(tenant_id,name);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_use_one ON advertising_use(tenant_id,network,day);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_results_one ON advertising_results(tenant_id,source_id,external_id);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_found_one ON advertising_found(tenant_id,hash);
CREATE INDEX IF NOT EXISTS advertising_searches_newest ON advertising_searches(tenant_id,at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS advertising_hooks_one ON advertising_hooks(tenant_id,source_id);
CREATE INDEX IF NOT EXISTS advertising_results_newest ON advertising_results(tenant_id,received_at DESC);
CREATE INDEX IF NOT EXISTS advertising_kept_kind ON advertising_kept(tenant_id,kind,lower(name));
CREATE INDEX IF NOT EXISTS advertising_assets_newest ON advertising_assets(tenant_id,made_at DESC);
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
	// AI answers for the person who asks; nil without it.
	AI AI
	// Client calls the networks; tests replace it.
	Client *http.Client
	// Pages opens landing pages; tests replace it.
	Pages *http.Client
	// Approve asks someone else to agree, and CloseApproval withdraws that.
	Approve       func(ctx context.Context, r approvals.Request) (approvals.Approval, error)
	CloseApproval func(ctx context.Context, kind, run string)
	// Notify sends an alert.
	Notify func(ctx context.Context, e alerts.Event) error
	// Monitor is up or down when Status watches an address, else empty.
	Monitor func(ctx context.Context, link string) string
	// SwitchRecorded notes a use of Pause All Ads in the Kill Switches log.
	SwitchRecorded func(ctx context.Context, tx pgx.Tx, r *http.Request, stop bool, reason string) error

	// SiteGoals are the goals of Web Analytics the person may read.
	SiteGoals func(ctx context.Context, r *http.Request) ([]SiteGoals, error)

	// ClientOf names a tenant that may be given accounts, and Clients lists
	// them; nil without tenants.
	ClientOf func(ctx context.Context, id int64) (string, bool)
	Clients  func(ctx context.Context) ([]Client, error)

	rate     intake.Rates
	networks map[string]network
	now      func() time.Time
	wake     chan struct{}
	queued   chan struct{}
	// going are the sets of ads being made; tests wait for them.
	going sync.WaitGroup
	pace  pace
}

// pace keeps this Core's requests to the networks apart.
type pace struct {
	sync.Mutex
	last   map[string]time.Time
	minute map[string]int64
	asked  map[string]int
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
	if _, err = tx.Exec(ctx, schema+madeSchema+runSchema+resultSchema+foundSchema+ruleSchema+reviewSchema+clientSchema); err != nil {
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
	m := &Module{DB: db, Vault: vault, now: time.Now, wake: make(chan struct{}, 1), queued: make(chan struct{}, 1), pace: pace{last: map[string]time.Time{}, minute: map[string]int64{}, asked: map[string]int{}}}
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
	mux.HandleFunc("GET /api/advertising/settings", m.at("viewer", m.readSettings))
	mux.HandleFunc("PUT /api/advertising/settings", m.at("", m.saveSettings))
	shelf[Brand](m, mux, "brands", "brand", "creator", m.brandGone)
	shelf[Product](m, mux, "products", "product", "creator", nil)
	shelf[Profile](m, mux, "profiles", "profile", "creator", nil)
	shelf[Style](m, mux, "styles", "style", "creator", nil)
	shelf[Prompt](m, mux, "prompts", "prompt", "creator", nil)
	shelf[Preset](m, mux, "presets", "preset", "buyer", nil)
	mux.HandleFunc("GET /api/advertising/ad-sets", m.at("viewer", m.listSets))
	mux.HandleFunc("GET /api/advertising/ads", m.at("viewer", m.listAds))
	mux.HandleFunc("PUT /api/advertising/accounts/{account}/ads/{id}/picture", m.at("creator", m.linkAd))
	mux.HandleFunc("POST /api/advertising/accounts/{account}/ads/{id}/picture", m.at("creator", m.bringAd))
	mux.HandleFunc("GET /api/advertising/accounts/{id}/choices/{kind}", m.at("buyer", m.readChoices))
	mux.HandleFunc("GET /api/advertising/forms", m.at("viewer", m.readForms))
	shelf[View](m, mux, "views", "view", "creator", nil)
	mux.HandleFunc("GET /api/advertising/report", m.at("viewer", m.readReport))
	mux.HandleFunc("GET /api/advertising/report/export", m.at("viewer", m.exportReport))
	mux.HandleFunc("GET /api/advertising/report/views", m.at("viewer", m.listViews))
	mux.HandleFunc("GET /api/advertising/patterns", m.at("viewer", m.readPatterns))
	mux.HandleFunc("GET /api/advertising/wearing", m.at("viewer", m.listWorn))
	shelf[Search](m, mux, "research/searches", "search", "creator", nil)
	shelf[Topic](m, mux, "research/topics", "topic", "creator", m.topicGone)
	shelf[Company](m, mux, "research/followed", "company", "creator", nil)
	shelf[Block](m, mux, "research/blocks", "block", "creator", nil)
	mux.HandleFunc("GET /api/advertising/research", m.at("viewer", m.readResearch))
	mux.HandleFunc("POST /api/advertising/research/search", m.at("creator", m.searchNow))
	mux.HandleFunc("GET /api/advertising/research/schedule", m.at("viewer", m.listSearches))
	mux.HandleFunc("GET /api/advertising/research/companies", m.at("viewer", m.listCompanies))
	mux.HandleFunc("GET /api/advertising/research/ads", m.at("viewer", m.listFound))
	mux.HandleFunc("POST /api/advertising/research/ads", m.at("creator", m.addFound))
	mux.HandleFunc("PUT /api/advertising/research/ads/{id}", m.at("creator", m.changeFound))
	mux.HandleFunc("DELETE /api/advertising/research/ads/{id}", m.at("creator", m.removeFound))
	mux.HandleFunc("GET /api/advertising/rules", m.at("viewer", m.listRules))
	mux.HandleFunc("POST /api/advertising/rules", m.at("buyer", m.saveRule))
	mux.HandleFunc("PUT /api/advertising/rules/{id}", m.at("buyer", m.saveRule))
	mux.HandleFunc("DELETE /api/advertising/rules/{id}", m.at("buyer", m.removeRule))
	mux.HandleFunc("POST /api/advertising/rules/try", m.at("buyer", m.tryRule))
	mux.HandleFunc("GET /api/advertising/rules/log", m.at("viewer", m.listHits))
	mux.HandleFunc("GET /api/advertising/experiments", m.at("viewer", m.listExperiments))
	mux.HandleFunc("POST /api/advertising/experiments", m.at("buyer", m.startExperiment))
	mux.HandleFunc("POST /api/advertising/experiments/{id}/stop", m.at("buyer", m.stopExperiment))
	mux.HandleFunc("DELETE /api/advertising/experiments/{id}", m.at("buyer", m.removeExperiment))
	mux.HandleFunc("GET /api/advertising/accounts/{id}/things/{level}", m.at("viewer", m.listThings))
	mux.HandleFunc("GET /api/advertising/sources", m.at("viewer", m.listSources))
	mux.HandleFunc("POST /api/advertising/sources", m.at("", m.saveSource))
	mux.HandleFunc("PUT /api/advertising/sources/{id}", m.at("", m.saveSource))
	mux.HandleFunc("DELETE /api/advertising/sources/{id}", m.at("", m.removeSource))
	mux.HandleFunc("POST /api/advertising/sources/{id}/address", m.at("", m.newHook))
	mux.HandleFunc("GET /api/advertising/results", m.at("viewer", m.listResults))
	mux.HandleFunc("POST /api/advertising/results/{id}/send", m.at("", m.againResult))
	mux.HandleFunc("GET /api/advertising/drafts", m.at("viewer", m.listDrafts))
	mux.HandleFunc("POST /api/advertising/drafts", m.at("buyer", m.saveDraft))
	mux.HandleFunc("GET /api/advertising/drafts/{id}", m.at("viewer", m.readDraft))
	mux.HandleFunc("PUT /api/advertising/drafts/{id}", m.at("buyer", m.saveDraft))
	mux.HandleFunc("DELETE /api/advertising/drafts/{id}", m.at("buyer", m.removeDraft))
	mux.HandleFunc("GET /api/advertising/drafts/{id}/check", m.at("viewer", m.checkDraft))
	mux.HandleFunc("POST /api/advertising/drafts/{id}/match", m.at("buyer", m.matchDraft))
	mux.HandleFunc("POST /api/advertising/drafts/{id}/publish", m.at("publisher", m.publish))
	mux.HandleFunc("POST /api/advertising/changes", m.at("buyer", m.changeInput))
	mux.HandleFunc("GET /api/advertising/queue", m.at("viewer", m.listJobs))
	mux.HandleFunc("PUT /api/advertising/queue", m.at("buyer", m.switchQueue))
	mux.HandleFunc("GET /api/advertising/queue/{id}", m.at("viewer", m.readJob))
	mux.HandleFunc("POST /api/advertising/queue/{id}/cancel", m.at("buyer", m.cancelJob))
	mux.HandleFunc("POST /api/advertising/queue/{id}/retry", m.at("buyer", m.retryJob))
	mux.HandleFunc("GET /api/advertising/queue/{id}/found", m.at("buyer", m.lookJob))
	mux.HandleFunc("POST /api/advertising/queue/{id}/settle", m.at("buyer", m.settleJob))
	mux.HandleFunc("GET /api/advertising/limits", m.at("viewer", m.readLimits))
	mux.HandleFunc("PUT /api/advertising/stop", m.at("", m.stopAds))
	mux.HandleFunc("GET /api/advertising/create/catalog", m.at("viewer", m.catalog))
	mux.HandleFunc("POST /api/advertising/create/copy", m.at("creator", m.writeCopy))
	mux.HandleFunc("POST /api/advertising/create/field", m.at("creator", m.writeField))
	mux.HandleFunc("POST /api/advertising/create/remix", m.at("creator", m.buildRemix))
	mux.HandleFunc("POST /api/advertising/create/styles", m.at("creator", m.inventStyles))
	mux.HandleFunc("GET /api/advertising/create/runs", m.at("creator", m.listDrawings))
	mux.HandleFunc("POST /api/advertising/create/runs", m.at("creator", m.draw))
	mux.HandleFunc("GET /api/advertising/create/runs/{id}", m.at("creator", m.readDrawing))
	mux.HandleFunc("POST /api/advertising/create/runs/{id}/stop", m.at("creator", m.stopDrawing))
	mux.HandleFunc("GET /api/advertising/create/speakers", m.at("creator", m.listSpeakers))
	mux.HandleFunc("POST /api/advertising/create/script", m.at("creator", m.writeScript))
	mux.HandleFunc("POST /api/advertising/create/speech", m.at("creator", m.speak))
	shelf[Video](m, mux, "videos", "video", "creator", nil)
	mux.HandleFunc("GET /api/advertising/library/{id}/review", m.at("viewer", m.readReview))
	mux.HandleFunc("PUT /api/advertising/library/{id}/review", m.at("creator", m.saveReview))
	mux.HandleFunc("POST /api/advertising/library/{id}/comments", m.at("viewer", m.addComment))
	mux.HandleFunc("PATCH /api/advertising/library/{id}/comments/{comment}", m.at("creator", m.changeComment))
	mux.HandleFunc("DELETE /api/advertising/library/{id}/comments/{comment}", m.at("viewer", m.removeComment))
	mux.HandleFunc("GET /api/advertising/clients", m.at("", m.listClients))
	mux.HandleFunc("PUT /api/advertising/accounts/{id}/client", m.at("", m.saveClient))
	mux.HandleFunc("GET /api/advertising/client", m.readClient)
	mux.HandleFunc("GET /api/advertising/client/pictures/{id}", m.clientPicture)
	mux.HandleFunc("POST /api/advertising/library/uploads/zip", m.at("creator", m.uploadZip))
	mux.HandleFunc("POST /api/advertising/library/{id}/structure", m.at("creator", m.readWinner))
	mux.HandleFunc("GET /api/advertising/library", m.at("viewer", m.library))
	mux.HandleFunc("GET /api/advertising/library/export", m.at("viewer", m.exportLibrary))
	mux.HandleFunc("POST /api/advertising/library/uploads", m.at("creator", m.upload))
	mux.HandleFunc("POST /api/advertising/library/archive", m.at("creator", m.archive))
	mux.HandleFunc("GET /api/advertising/library/{id}", m.at("viewer", m.readAsset))
	mux.HandleFunc("PATCH /api/advertising/library/{id}", m.at("creator", m.changeAsset))
	mux.HandleFunc("DELETE /api/advertising/library/{id}", m.at("creator", m.removeAsset))
	mux.HandleFunc("GET /api/advertising/library/{id}/file", m.at("viewer", m.assetFile))
	mux.HandleFunc("GET /api/advertising/library/{id}/history", m.at("viewer", m.assetHistory))
	mux.HandleFunc("POST /api/advertising/library/{id}/analyze", m.at("creator", m.analyze))
}

// RegisterPublic adds where the networks return people after signing in.
// The session cookie does not come back from another site, so the sign-in's
// own state and cookie say who it is.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET "+callbackPath, m.callback)
	mux.HandleFunc("POST /hooks/advertising/{key}", m.takeHook)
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
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			if err := m.stepQueue(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Advertising: a round of the publishing queue failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-m.queued:
			}
		}
	}()
}

// watch looks over what was read, for every tenant that has accounts: the
// limits, and spending that is odd.
func (m *Module) watch(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT tenant_id FROM advertising_accounts WHERE used`)
	list, err := collect(rows, err, func(r pgx.CollectableRow, t *int64) error { return r.Scan(t) })
	errs := []error{err, m.sendResults(ctx)}
	for _, t := range list {
		ctx := tenant.With(ctx, tenant.ID(t))
		errs = append(errs, m.watchLimits(ctx), m.watchOdd(ctx), m.watchWear(ctx), m.sendReports(ctx), m.repeatSearches(ctx), m.stepRules(ctx), m.stepExperiments(ctx), m.writeClients(ctx))
	}
	return errors.Join(errs...)
}

// hurry starts the next round now, on the Core that leads.
func (m *Module) hurry() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
	select {
	case m.queued <- struct{}{}:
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
