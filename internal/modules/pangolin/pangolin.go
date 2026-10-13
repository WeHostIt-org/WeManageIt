// Package pangolin connects WeManageIt to Pangolin, which owns routing,
// tunnels and network access: its Integration API is read and changed with
// an organization's API key.
package pangolin

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

const schema = `CREATE TABLE IF NOT EXISTS pangolin_connections(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,dashboard_url text NOT NULL DEFAULT '',
 org_id text NOT NULL,key_kind text NOT NULL DEFAULT 'org',api_key text NOT NULL DEFAULT '',key_value text NOT NULL DEFAULT '',server_wide boolean NOT NULL DEFAULT false,
 ca_pem text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),tested_at timestamptz,test jsonb,last_error text NOT NULL DEFAULT '');`

// Module integrates Pangolin organizations.
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Jobs runs publishing as executions.
	Jobs *jobs.Module
	// Recent requires a recent sign-in or a step-up for identity changes.
	Recent func(w http.ResponseWriter, r *http.Request) bool
	// Environments finds servers, so workload views check they exist.
	Environments *environments.Module
	// Containers lists a server's containers, to map targets to them.
	Containers func(ctx context.Context, environmentID string) ([]Container, error)
	// Changed is told when imports or links change exposure evidence.
	Changed func(ctx context.Context)
	// Deploy creates a connector container on a server, or replaces the
	// one named the same, restoring it when the replacement fails; a
	// replaced one is kept stopped as backup. Remove removes a stopped
	// container.
	Deploy func(ctx context.Context, environmentID string, in containers.CreateInput, out io.Writer) (backup string, err error)
	Remove func(ctx context.Context, environmentID, name string) error
	// RestorePlan reads a reviewed backup restore plan and Restore runs it,
	// for recoveries.
	RestorePlan func(ctx context.Context, id string) (RestorePlan, error)
	Restore     func(ctx context.Context, id, digest, confirm string, out io.Writer) (RestorePlan, error)
	// EventPage and EventPages bound how much one poll reads (1000 x 20).
	EventPage, EventPages int
	// Alert raises (raise) or resolves a health alert through Alerters.
	Alert func(ctx context.Context, key, environmentID, title, message string, raise bool) error
	// Now and Poll are replaced in tests: the clock for maintenance windows
	// and how often readiness is polled (2 seconds).
	Now  func() time.Time
	Poll time.Duration
	// OnlineWait is how long a new connector has to come online (2 minutes).
	OnlineWait time.Duration
	// SyncEvery is how often inventories are imported (15 minutes).
	SyncEvery time.Duration
}

// Connection is a Pangolin organization WeManageIt reaches through the
// Integration API. The API key is write-only: saved encrypted, or named as
// a shared value (KeyValue).
type Connection struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	DashboardURL string `json:"dashboardUrl"`
	OrgID        string `json:"orgId"`
	// KeyKind is org for an organization key or root for a server-wide key
	// of a self-hosted installation, which ServerWide must allow.
	KeyKind    string      `json:"keyKind"`
	KeyValue   string      `json:"keyValue"`
	KeySaved   bool        `json:"keySaved"`
	ServerWide bool        `json:"serverWide"`
	PrivateCA  bool        `json:"privateCa"`
	Version    int         `json:"version"`
	TestedAt   *time.Time  `json:"testedAt"`
	Test       *TestResult `json:"test"`
	Error      string      `json:"error"`
	// Profile is what the last capability check found.
	Profile *Profile `json:"profile"`
}

// ConnectionInput adds or changes a connection. An empty APIKey keeps the
// saved key; KeyValue names a shared value holding the key instead. An
// empty CAPEM trusts public certificates.
type ConnectionInput struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	DashboardURL string `json:"dashboardUrl"`
	OrgID        string `json:"orgId"`
	KeyKind      string `json:"keyKind"`
	APIKey       string `json:"apiKey"`
	KeyValue     string `json:"keyValue"`
	ServerWide   bool   `json:"serverWide"`
	CAPEM        string `json:"caPem"`
	// ClearCA removes a pinned CA; an empty CAPEM otherwise keeps it.
	ClearCA bool `json:"clearCa"`
	Version int  `json:"version"`
}

// TestResult is what a read-only connection test found.
type TestResult struct {
	OK      bool      `json:"ok"`
	Org     string    `json:"org"`
	Checks  []Check   `json:"checks"`
	Warning string    `json:"warning"`
	At      time.Time `json:"at"`
}

// Check is one read the test made and its outcome: ok, denied or failed.
type Check struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

var orgPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.pangolin.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema+adapterSchema+inventorySchema+publishSchema+sitesSchema+changesSchema+containmentSchema+recoverySchema+eventsSchema+identitySchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault}
	// Operations a stopped Core left running can be undone.
	return m, m.Interrupted(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pangolin/connections", m.list)
	mux.HandleFunc("POST /api/pangolin/connections", m.save)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}", m.save)
	mux.HandleFunc("DELETE /api/pangolin/connections/{id}", m.remove)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/test", m.test)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/capabilities", m.capabilities)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/operations", m.operations)
	mux.HandleFunc("POST /api/pangolin/operations/{id}/undo", m.undo)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/sync", m.syncNow)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/inventory", m.inventory)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}/sites/{site}/link", m.linkSite)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}/targets/{target}/link", m.linkTarget)
	mux.HandleFunc("GET /api/environments/{id}/pangolin-access", m.workloadAccess)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/publish/plan", m.planPublish)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/publish", m.publish)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/unpublish", m.unpublish)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/managed", m.managedList)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/connectors", m.connectorsList)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/sites", m.provisionSite)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/sites/{site}/adopt", m.adoptSite)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/sites/{site}/rotate", m.rotateSite)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/sites/{site}/update", m.updateSite)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/containments", m.containmentsList)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/recoveries", m.recoveries)
	mux.HandleFunc("POST /api/pangolin/recoveries", m.saveRecovery)
	mux.HandleFunc("POST /api/pangolin/recoveries/{id}/decision", m.decideRecovery)
	mux.HandleFunc("POST /api/pangolin/recoveries/{id}/run", m.runRecoveryNow)
	mux.HandleFunc("POST /api/pangolin/protection/plan", m.planProtection)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/export", m.export)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/events", m.eventsStatus)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/events/stream", m.enableStream)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}/events/retention", m.saveRetention)
	mux.HandleFunc("GET /api/pangolin/changes", m.changesList)
	mux.HandleFunc("POST /api/pangolin/changes", m.saveChange)
	mux.HandleFunc("PUT /api/pangolin/changes/{id}", m.saveChange)
	mux.HandleFunc("DELETE /api/pangolin/changes/{id}", m.deleteChange)
	mux.HandleFunc("POST /api/pangolin/changes/{id}/decision", m.decideChange)
	mux.HandleFunc("POST /api/pangolin/changes/{id}/run", m.runChangeNow)
	mux.HandleFunc("POST /api/pangolin/changes/{id}/rollback", m.rollbackChange)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/identity", m.getIdentity)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}/identity/idp-links", m.saveIdpLink)
	mux.HandleFunc("DELETE /api/pangolin/connections/{id}/identity/idp-links/{idp}", m.removeIdpLink)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}/identity/user-links", m.saveUserLink)
	mux.HandleFunc("DELETE /api/pangolin/connections/{id}/identity/user-links/{user}", m.removeUserLink)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/identity/bindings", m.saveBinding)
	mux.HandleFunc("PUT /api/pangolin/connections/{id}/identity/bindings/{binding}", m.saveBinding)
	mux.HandleFunc("DELETE /api/pangolin/connections/{id}/identity/bindings/{binding}", m.removeBinding)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/identity/plan", m.planRoles)
	mux.HandleFunc("POST /api/pangolin/connections/{id}/identity/reconcile", m.reconcileRoles)
	mux.HandleFunc("GET /api/pangolin/connections/{id}/identity/runs", m.listRoleRuns)
	if m.Jobs != nil {
		m.Jobs.Handle("pangolin.change", m.runChange)
		m.Jobs.Handle("pangolin.recovery", m.runRecovery)
		m.Jobs.Handle("pangolin.site", m.runSite)
		m.Jobs.Handle("pangolin.publish", m.runPublish)
		m.Jobs.Handle("pangolin.unpublish", m.runUnpublish)
		m.Jobs.Handle("pangolin.roles", m.runRoles)
	}
}

const connectionColumns = `id::text,name,url,dashboard_url,org_id,key_kind,key_value,api_key<>'',server_wide,ca_pem<>'',version,tested_at,test,last_error,profile`

func scanConnection(row pgx.Row) (Connection, error) {
	var c Connection
	var test, profile []byte
	if err := row.Scan(&c.ID, &c.Name, &c.URL, &c.DashboardURL, &c.OrgID, &c.KeyKind, &c.KeyValue, &c.KeySaved, &c.ServerWide, &c.PrivateCA, &c.Version, &c.TestedAt, &test, &c.Error, &profile); err != nil {
		return c, err
	}
	if test != nil {
		_ = json.Unmarshal(test, &c.Test)
	}
	if profile != nil {
		_ = json.Unmarshal(profile, &c.Profile)
	}
	return c, nil
}

// Connections lists the connections.
func (m *Module) Connections(ctx context.Context) ([]Connection, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+connectionColumns+` FROM pangolin_connections ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Get reads one connection.
func (m *Module) Get(ctx context.Context, id string) (Connection, error) {
	c, err := scanConnection(m.DB.QueryRow(ctx, `SELECT `+connectionColumns+` FROM pangolin_connections WHERE id::text=$1`, id))
	if err != nil {
		return c, errors.New("Pangolin connection not found")
	}
	return c, nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.Connections(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load Pangolin connections")
		return
	}
	platform.JSON(w, 200, out)
}

// apiBase reads the Integration API's address: https://api.example.com,
// with or without /v1.
func apiBase(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Enter the Integration API's https address, such as https://api.example.com/v1")
	}
	p := strings.TrimSuffix(u.Path, "/v1")
	return u.Scheme + "://" + u.Host + p + "/v1", nil
}

func dashboardBase(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Enter the Pangolin dashboard's https address, such as https://pangolin.example.com")
	}
	return raw, nil
}

func validCA(p string) bool {
	rest := []byte(p)
	found := false
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return found && strings.TrimSpace(string(rest)) == ""
		}
		if block.Type != "CERTIFICATE" {
			return false
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return false
		}
		found = true
	}
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.OrgID, in.KeyValue, in.CAPEM = strings.TrimSpace(in.Name), strings.TrimSpace(in.OrgID), strings.TrimSpace(in.KeyValue), strings.TrimSpace(in.CAPEM)
	if in.KeyKind == "" {
		in.KeyKind = "org"
	}
	base, err := apiBase(in.URL)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	dashboard, err := dashboardBase(in.DashboardURL)
	switch {
	case err != nil:
		platform.Error(w, 400, err.Error())
		return
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Use a name up to 80 characters")
		return
	case !orgPattern.MatchString(in.OrgID):
		platform.Error(w, 400, "Enter the organization's ID as Pangolin shows it in its address, such as acme")
		return
	case in.KeyKind != "org" && in.KeyKind != "root":
		platform.Error(w, 400, "Choose an organization key or a root key")
		return
	case in.KeyKind == "root" && !in.ServerWide:
		// A root key reaches every organization: using one is a separate,
		// explicit decision.
		platform.Error(w, 400, "A root key works across every organization; allow server-wide operations to use one, or create an organization key")
		return
	case in.KeyKind == "org" && in.ServerWide:
		platform.Error(w, 400, "Server-wide operations need a root key")
		return
	case len(in.APIKey) > 512 || strings.ContainsAny(in.APIKey, "\x00\r\n "):
		platform.Error(w, 400, "Enter the API key as Pangolin showed it")
		return
	case in.APIKey != "" && in.KeyValue != "":
		platform.Error(w, 400, "Enter the key or choose a shared value holding it, not both")
		return
	case in.CAPEM != "" && !validCA(in.CAPEM):
		platform.Error(w, 400, "The CA certificate must be PEM-encoded certificates")
		return
	}
	if in.KeyValue != "" {
		if sharedvalues.Validate(map[string]string{"KEY": in.KeyValue}) != nil {
			platform.Error(w, 400, "Choose the shared value by its name")
			return
		}
		var exists bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name=$1)`, in.KeyValue).Scan(&exists)
		if !exists {
			platform.Error(w, 400, "There is no shared value "+in.KeyValue)
			return
		}
	}
	id := r.PathValue("id")
	version := 1
	sealed := ""
	if in.APIKey != "" {
		sealed = m.Vault.Seal(in.APIKey)
	}
	if id == "" {
		if in.APIKey == "" && in.KeyValue == "" {
			platform.Error(w, 400, "Enter the API key or choose a shared value holding it")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_connections(id,name,url,dashboard_url,org_id,key_kind,api_key,key_value,server_wide,ca_pem) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			id, in.Name, base, dashboard, in.OrgID, in.KeyKind, sealed, in.KeyValue, in.ServerWide, in.CAPEM)
	} else {
		if in.APIKey == "" && in.KeyValue == "" {
			var saved bool
			_ = m.DB.QueryRow(r.Context(), `SELECT api_key<>'' FROM pangolin_connections WHERE id::text=$1`, id).Scan(&saved)
			if !saved {
				platform.Error(w, 400, "Enter the API key or choose a shared value holding it")
				return
			}
		}
		// Choosing a shared value drops a saved key; an empty key keeps it.
		err = m.DB.QueryRow(r.Context(), `UPDATE pangolin_connections SET name=$3,url=$4,dashboard_url=$5,org_id=$6,key_kind=$7,
 api_key=CASE WHEN $8<>'' THEN $8 WHEN $9<>'' THEN '' ELSE api_key END,key_value=CASE WHEN $8<>'' THEN '' ELSE $9 END,server_wide=$10,ca_pem=CASE WHEN $11<>'' THEN $11 WHEN $12 THEN '' ELSE ca_pem END,
 version=version+1,test=NULL,tested_at=NULL,profile=NULL WHERE id::text=$1 AND version=$2 RETURNING version`,
			id, in.Version, in.Name, base, dashboard, in.OrgID, in.KeyKind, sealed, in.KeyValue, in.ServerWide, in.CAPEM, in.ClearCA).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This connection changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "pangolin_connections_name_key") {
			platform.Error(w, 409, "Another connection already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	platform.Audit(m.DB, r, "pangolin.connection.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM pangolin_connections WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Pangolin connection not found")
		return
	}
	platform.Audit(m.DB, r, "pangolin.connection.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// RegisterPublic adds the routes Pangolin calls: streamed events,
// authenticated by each stream's token.
func (m *Module) RegisterPublic(public *http.ServeMux) {
	public.HandleFunc("POST /hooks/pangolin/{id}/events", m.ingest)
}

// test reads the organization and its lists, changing nothing, and keeps
// the result.
func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	c, conn, err := m.Connect(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	result := c.Test(ctx, conn)
	raw, _ := json.Marshal(result)
	lastError := ""
	if !result.OK {
		lastError = result.Checks[len(result.Checks)-1].Detail
	}
	_, _ = m.DB.Exec(context.WithoutCancel(r.Context()), `UPDATE pangolin_connections SET test=$2,tested_at=$3,last_error=$4 WHERE id::text=$1`, id, raw, result.At, lastError)
	if result.OK {
		// A working key: learn what it may do.
		_, _ = m.discover(ctx, c, conn)
	}
	platform.Audit(m.DB, r, "pangolin.connection.test", id, map[bool]string{true: "success", false: "failure"}[result.OK])
	platform.JSON(w, 200, result)
}

// Test reads, never writes: the organization, then its sites, resources and
// domains. An organization key that can also list every organization is
// broader than it needs to be.
func (c *Client) Test(ctx context.Context, conn Connection) TestResult {
	res := TestResult{Checks: []Check{}, At: time.Now().UTC()}
	var org struct {
		Org struct {
			Name  string `json:"name"`
			OrgID string `json:"orgId"`
		} `json:"org"`
	}
	if err := c.Get(ctx, "/org/"+url.PathEscape(conn.OrgID), &org); err != nil {
		res.Checks = append(res.Checks, Check{"Organization", stateOf(err), err.Error()})
		return res
	}
	res.Org = org.Org.Name
	res.Checks = append(res.Checks, Check{"Organization", "ok", "Reached " + org.Org.Name})
	for _, read := range []struct{ name, path string }{
		{"Sites", "/org/" + url.PathEscape(conn.OrgID) + "/sites?pageSize=1"},
		{"Domains", "/org/" + url.PathEscape(conn.OrgID) + "/domains?limit=1"},
	} {
		err := c.Get(ctx, read.path, nil)
		detail := "Readable"
		if err != nil {
			detail = err.Error()
		}
		res.Checks = append(res.Checks, Check{read.name, stateOf(err), detail})
	}
	res.OK = true
	for _, check := range res.Checks {
		res.OK = res.OK && check.State == "ok"
	}
	if conn.KeyKind == "org" && c.Get(ctx, "/orgs?limit=1", nil) == nil {
		res.Warning = "This key can list every organization; an organization key limited to " + conn.OrgID + " is enough"
	}
	return res
}

func stateOf(err error) string {
	var apiErr *APIError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &apiErr) && (apiErr.Status == 401 || apiErr.Status == 403):
		return "denied"
	}
	return "failed"
}
