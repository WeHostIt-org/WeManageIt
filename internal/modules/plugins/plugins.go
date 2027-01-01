// Package plugins installs and runs plugins that add integrations: each
// adds a page under Integrations, drawn by Core from its manifest, whose
// data comes from sandboxed Deno handlers that reach only the hosts the
// plugin declared. Plugins come from WeManageIt's official catalog (built
// by the wemanageit-plugins repository), from signed catalogs an
// administrator adds, or from an uploaded bundle.
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/errsummary"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/jobs"
	build "wemanageit/internal/origin"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

const schema = `CREATE TABLE IF NOT EXISTS plugin_catalogs(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL UNIQUE,public_key text NOT NULL,
 tier text NOT NULL DEFAULT 'community',official boolean NOT NULL DEFAULT false,token text NOT NULL DEFAULT '',token_type text NOT NULL DEFAULT '',index_json jsonb,fetched_at timestamptz,last_error text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE plugin_catalogs ADD COLUMN IF NOT EXISTS serial bigint NOT NULL DEFAULT 0,ADD COLUMN IF NOT EXISTS channel text NOT NULL DEFAULT '',ADD COLUMN IF NOT EXISTS checked_at timestamptz;
CREATE TABLE IF NOT EXISTS plugins(id text PRIMARY KEY,version text NOT NULL,tier text NOT NULL,source text NOT NULL,source_name text NOT NULL,
 manifest jsonb NOT NULL,digest text NOT NULL,bundle bytea NOT NULL,sha256 text NOT NULL,installed_by text NOT NULL,installed_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),connection text NOT NULL DEFAULT '',tested_at timestamptz,test_ok boolean,test_error text NOT NULL DEFAULT '',
 revision integer NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS plugin_uploads(id uuid PRIMARY KEY,bundle bytea NOT NULL,sha256 text NOT NULL,manifest jsonb NOT NULL,uploaded_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now());`

// Tiers say how far a plugin is trusted: official plugins come from
// the project's signed catalog; other catalogs are community or, for an
// organization's own, private; uploaded bundles are local.
const (
	TierOfficial  = "official"
	TierCommunity = "community"
	TierPrivate   = "private"
	TierLocal     = "local"
)

// Module installs, configures and runs plugins.
type Module struct {
	// RecordingRequired says whether everything on a Server must be
	// recorded (remote.Module.RequiredOn): commands and consoles that cannot
	// be recorded are refused then. Nil means never.
	RecordingRequired func(ctx context.Context, environmentID string) (bool, error)
	// WayIn holds this way onto a Server to the access policies of its own
	// connection (remote.Module.WayIn): an error refuses it.
	WayIn func(r *http.Request, environmentID string) error
	// Busy says why a plugin cannot be replaced or removed now, for example
	// because a rotation is under way with it. It is asked with the
	// plugin's row locked.
	Busy  func(ctx context.Context, tx pgx.Tx, plugin string) error
	DB    *pgxpool.Pool
	Vault *platform.Vault
	Jobs  *jobs.Module
	// Deno returns the Deno executable handlers run with.
	Deno func() string
	// DenoDir is Deno's cache directory for handler runs; BundleDir keeps
	// extracted bundles (bundles.go).
	DenoDir, BundleDir string
	// HTTP fetches catalogs and bundles.
	HTTP *http.Client
	// OfficialURL and OfficialKey locate and verify the official catalog.
	OfficialURL, OfficialKey string
	// ReadTimeout and WriteTimeout bound a handler run, and MemoryMB its
	// V8 heap (0 is 512 MB).
	ReadTimeout, WriteTimeout time.Duration
	MemoryMB                  int
	// Operations lists the API operations plugins may be granted; APIBase
	// is the address handlers call the API at.
	Operations func() []Operation
	APIBase    func() string
	// Agents relays requests to hosts a plugin reaches through an agent.
	Agents Relayer
	// Host is what Core lends API 3 plugins (host.go).
	Host Host
	// Tenants is what plugins inside tenants need (tenants.go).
	Tenants TenantHost
	// Approvals keeps the approvals gated handlers wait for (API 6,
	// approvals.go); set by RegisterApprovals.
	Approvals *approvals.Module
	// Links reports whether a Core data source of kind is linked to a
	// plugin connection (Observability), for SharedSecret; nil refuses.
	Links func(ctx context.Context, kind, pluginID, connID string) bool
	// API is Core's API router, called in-process as the person an
	// import or a provisioner's consumer acts for (corecalls.go).
	API http.Handler
	// Credentials adds workspace Credentials to node handlers' requests
	// (API 7); nil makes Credential nodes fail. NodesChanged is told when
	// installed plugins change, so the Builder's node types follow.
	Credentials  credentials.Service
	NodesChanged func()
	// Builtins stand in for retired plugins Core now does itself, by
	// plugin ID (builtins.go).
	Builtins  map[string]*Builtin
	consumers map[string]Consumer
	nodes     nodeCache
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault, queue *jobs.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.plugins.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+accessSchema+storeSchema+connectionsSchema+scheduleSchema+eventsSchema+api6Schema+credentialsSchema+approvalsSchema+importsSchema+managedSchema+nodesSchema+areaSchema+readsSchema+toolSchema+tenantsSchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, Jobs: queue, Deno: func() string { return "deno" },
		HTTP: &http.Client{Timeout: 30 * time.Second, CheckRedirect: redirect}, ReadTimeout: 30 * time.Second, WriteTimeout: 120 * time.Second,
		OfficialURL: build.Plugins(), OfficialKey: DefaultOfficialKey}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	auditModule.Store(m)
	mux.HandleFunc("GET /api/marketplace", m.marketplace)
	mux.HandleFunc("GET /api/marketplace/catalogs", m.listCatalogs)
	mux.HandleFunc("POST /api/marketplace/catalogs", m.addCatalog)
	mux.HandleFunc("DELETE /api/marketplace/catalogs/{id}", m.removeCatalog)
	mux.HandleFunc("POST /api/marketplace/catalogs/{id}/refresh", m.refreshCatalog)
	mux.HandleFunc("PUT /api/marketplace/catalogs/{id}/token", m.saveToken)
	mux.HandleFunc("POST /api/plugins/uploads", m.upload)
	mux.HandleFunc("POST /api/plugins/install", m.install)
	mux.HandleFunc("GET /api/plugins", m.list)
	m.registerLegacy(mux)
	mux.HandleFunc("GET /api/plugins/{id}", m.get)
	mux.HandleFunc("DELETE /api/plugins/{id}", m.uninstall)
	mux.HandleFunc("PUT /api/plugins/{id}/connection", m.saveConnection)
	mux.HandleFunc("POST /api/plugins/{id}/connection/test", m.testConnection)
	mux.HandleFunc("POST /api/plugins/{id}/call/{handler}", m.call)
	m.consoleRoutes(mux)
	mux.HandleFunc("POST /api/plugin-runtime/relay", m.relayCall)
	mux.HandleFunc("GET /api/plugins/{id}/icons/{path...}", m.icon)
	mux.HandleFunc("GET /api/plugins/{id}/node-connections", m.nodeConnections)
	m.registerExtensions(mux)
	if m.Jobs != nil {
		m.Jobs.Handle("plugin.install", m.runInstall)
	}
}

// Installed is a plugin as installed: its manifest, where it came from and
// its connection. Secret values are never returned: Saved names the
// secret fields that have one.
type Installed struct {
	ID          string             `json:"id"`
	Version     string             `json:"version"`
	Tier        string             `json:"tier"`
	Source      string             `json:"source"`
	SourceName  string             `json:"sourceName"`
	Manifest    pluginkit.Manifest `json:"manifest"`
	Digest      string             `json:"digest"`
	SHA256      string             `json:"sha256"`
	InstalledBy string             `json:"installedBy"`
	InstalledAt time.Time          `json:"installedAt"`
	UpdatedAt   time.Time          `json:"updatedAt"`
	// Configured says every required connection field has a value.
	Configured bool              `json:"configured"`
	Values     map[string]string `json:"values"`
	Saved      []string          `json:"saved"`
	TestedAt   *time.Time        `json:"testedAt"`
	TestOK     *bool             `json:"testOk"`
	TestError  string            `json:"testError"`
	// TestExplained is TestError in plain words, when it is a common one.
	TestExplained *errsummary.Explanation `json:"testExplained,omitempty"`
	Revision      int                     `json:"revision"`
	// LastReadAt is when a read last succeeded with these settings, and
	// Reads what each read handler last did (reads.go); a test counts as
	// neither.
	LastReadAt *time.Time    `json:"lastReadAt"`
	Reads      []HandlerRead `json:"reads"`
	// Operations are the WeManageIt operations the plugin may call.
	Operations []Operation `json:"operations"`
	// Area is the workspace area whose sidebar lists the plugin besides
	// Integrations: AreaChosen, the administrator's choice, else
	// SuggestedArea, the manifest's (API 9). "integrations" is Integrations
	// only (areas.go).
	Area          string `json:"area"`
	AreaChosen    string `json:"areaChosen"`
	SuggestedArea string `json:"suggestedArea"`
}

const installedColumns = `id,version,tier,source,source_name,manifest,digest,sha256,installed_by,installed_at,updated_at,connection,tested_at,test_ok,test_error,revision,area`

func (m *Module) scan(row pgx.Row) (Installed, map[string]string, error) {
	var p Installed
	var manifest []byte
	var sealed string
	var area string
	if err := row.Scan(&p.ID, &p.Version, &p.Tier, &p.Source, &p.SourceName, &manifest, &p.Digest, &p.SHA256, &p.InstalledBy, &p.InstalledAt, &p.UpdatedAt, &sealed, &p.TestedAt, &p.TestOK, &p.TestError, &p.Revision, &area); err != nil {
		return p, nil, err
	}
	if err := json.Unmarshal(manifest, &p.Manifest); err != nil {
		return p, nil, err
	}
	p.Manifest.From(p.SHA256)
	placeArea(&p, area)
	p.TestExplained = errsummary.Explain(p.TestError)
	values := map[string]string{}
	if sealed != "" {
		plain, err := m.Vault.Open(sealed)
		if err != nil {
			return p, nil, errors.New("The plugin's connection could not be decrypted")
		}
		_ = json.Unmarshal([]byte(plain), &values)
	}
	p.Reads = []HandlerRead{}
	p.Values, p.Saved, p.Configured = map[string]string{}, []string{}, true
	p.Operations = m.describe(p.Manifest.Operations())
	for _, f := range p.Manifest.Connection.Fields {
		v := values[f.ID]
		switch {
		case f.Type == "secret" && v != "":
			p.Saved = append(p.Saved, f.ID)
		case f.Type != "secret":
			p.Values[f.ID] = v
		}
		if f.Required && v == "" {
			p.Configured = false
		}
	}
	return p, values, nil
}

// Plugins lists installed plugins by name.
func (m *Module) Plugins(ctx context.Context) ([]Installed, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+installedColumns+` FROM plugins`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Installed{}
	for rows.Next() {
		p, _, err := m.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Manifest.Name) < strings.ToLower(out[j].Manifest.Name)
	})
	return out, rows.Err()
}

// Plugin reads one installed plugin with its connection values.
func (m *Module) Plugin(ctx context.Context, id string) (Installed, map[string]string, error) {
	p, values, err := m.scan(m.DB.QueryRow(ctx, `SELECT `+installedColumns+` FROM plugins WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil, errNotInstalled
	}
	return p, values, err
}

var errNotInstalled = errors.New("This plugin is not installed")

// list lists installed plugins: every one for administrators, and for
// others the API 6 plugins enabled for a workspace they belong to.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	out, err := m.Plugins(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load plugins")
		return
	}
	if !ownAdmin(r.Context()) {
		mine, err := m.memberPlugins(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not load plugins")
			return
		}
		kept := []Installed{}
		for _, p := range out {
			if len(mine[p.ID]) > 0 && p.Manifest.API >= 6 {
				kept = append(kept, forMember(p))
			}
		}
		out = kept
	}
	for i := range out {
		m.withReads(r.Context(), &out[i])
	}
	platform.JSON(w, 200, out)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err == nil && !ownAdmin(r.Context()) {
		mine, merr := m.memberPlugins(r.Context())
		if merr != nil || len(mine[p.ID]) == 0 || p.Manifest.API < 6 {
			err = errNotInstalled
		}
		p = forMember(p)
	}
	if err != nil {
		status := 500
		if errors.Is(err, errNotInstalled) {
			status = 404
		}
		platform.Error(w, status, err.Error())
		return
	}
	m.withReads(r.Context(), &p)
	platform.JSON(w, 200, p)
}

// uninstall removes a plugin with its connection. Its page, handlers and
// saved values go; nothing it changed in the systems it reached is undone.
// busy locks a plugin's row and asks Busy.
func (m *Module) busy(ctx context.Context, tx pgx.Tx, id string) error {
	var have bool
	if err := tx.QueryRow(ctx, `SELECT true FROM plugins WHERE id=$1 FOR UPDATE`, id).Scan(&have); errors.Is(err, pgx.ErrNoRows) || m.Busy == nil {
		return nil
	} else if err != nil {
		return errors.New("Could not read the installed plugin")
	}
	return m.Busy(ctx, tx, id)
}

func (m *Module) uninstall(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	var tag pgconn.CommandTag
	var busy error
	err := pgx.BeginFunc(r.Context(), m.DB, func(tx pgx.Tx) (err error) {
		if busy = m.busy(r.Context(), tx, id); busy != nil {
			return busy
		}
		tag, err = tx.Exec(r.Context(), `DELETE FROM plugins WHERE id=$1`, id)
		return err
	})
	if busy != nil {
		platform.Error(w, 409, busy.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not uninstall the plugin")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, errNotInstalled.Error())
		return
	}
	m.forgetNodes()
	m.unregisterAssets(context.WithoutCancel(r.Context()), id, "*")
	if m.Host.DropFlowTemplates != nil {
		_ = m.Host.DropFlowTemplates(context.WithoutCancel(r.Context()), id, platform.CurrentUser(r).Username)
	}
	if m.Host.DropQuietTimes != nil {
		if err := m.Host.DropQuietTimes(context.WithoutCancel(r.Context()), id); err != nil {
			slog.ErrorContext(r.Context(), "The quiet times of an uninstalled plugin could not be removed", "plugin", id, "error", err)
		}
	}
	platform.Audit(m.DB, r, "plugin.uninstall", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
