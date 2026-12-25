package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/errsummary"
	"wemanageit/internal/platform"
)

// Named connections (API 3): a plugin whose manifest sets
// connection.multiple keeps several, such as one per Pangolin
// organization. Each has its own values, revision and test. With API 6 a
// connection may belong to a workspace (workspaces.go).
const connectionsSchema = `CREATE TABLE IF NOT EXISTS plugin_connections(id uuid PRIMARY KEY,plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,name text NOT NULL,
 connection text NOT NULL DEFAULT '',revision integer NOT NULL DEFAULT 1,tested_at timestamptz,test_ok boolean,test_error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(plugin,name));`

// NamedConnection is one of a plugin's connections. As for a plugin's
// only connection, secret values are never returned.
type NamedConnection struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Configured bool              `json:"configured"`
	Values     map[string]string `json:"values"`
	Saved      []string          `json:"saved"`
	Revision   int               `json:"revision"`
	TestedAt   *time.Time        `json:"testedAt"`
	TestOK     *bool             `json:"testOk"`
	TestError  string            `json:"testError"`
	// TestExplained is a common test error in plain words.
	TestExplained *errsummary.Explanation `json:"testExplained,omitempty"`
	// LastReadAt is when a read last succeeded with these settings, and
	// Reads what each read handler last did (reads.go); a test counts as
	// neither.
	LastReadAt *time.Time    `json:"lastReadAt"`
	Reads      []HandlerRead `json:"reads"`
	// Workspace owns the connection; "" for an instance connection (API 6).
	Workspace string `json:"workspace,omitempty"`
	// ManagedBy names the Core feature that keeps it (API 6); people
	// cannot change or remove it.
	ManagedBy string `json:"managedBy,omitempty"`
}

func (m *Module) registerConnections(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/{id}/connections", m.listConnections)
	mux.HandleFunc("POST /api/plugins/{id}/connections", m.saveNamedConnection)
	mux.HandleFunc("PUT /api/plugins/{id}/connections/{conn}", m.saveNamedConnection)
	mux.HandleFunc("DELETE /api/plugins/{id}/connections/{conn}", m.removeNamedConnection)
	mux.HandleFunc("POST /api/plugins/{id}/connections/{conn}/test", m.testNamedConnection)
}

// Connections lists a plugin's named connections by name, with their
// values (secret values left out) and the full values for Core's use.
func (m *Module) Connections(ctx context.Context, p *Installed) ([]NamedConnection, map[string]map[string]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,connection,revision,tested_at,test_ok,test_error,COALESCE(workspace_id::text,''),managed_by FROM plugin_connections WHERE plugin=$1 ORDER BY name`, p.ID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []NamedConnection{}
	all := map[string]map[string]string{}
	for rows.Next() {
		var c NamedConnection
		var sealed string
		if err := rows.Scan(&c.ID, &c.Name, &sealed, &c.Revision, &c.TestedAt, &c.TestOK, &c.TestError, &c.Workspace, &c.ManagedBy); err != nil {
			return nil, nil, err
		}
		values := map[string]string{}
		if sealed != "" {
			plain, err := m.Vault.Open(sealed)
			if err != nil {
				return nil, nil, errors.New("A plugin connection could not be decrypted")
			}
			_ = json.Unmarshal([]byte(plain), &values)
		}
		c.TestExplained = errsummary.Explain(c.TestError)
		c.Reads = []HandlerRead{}
		c.Values, c.Saved, c.Configured = shownValues(p, values)
		all[c.ID] = values
		out = append(out, c)
	}
	return out, all, rows.Err()
}

// shownValues splits values into what the browser may see and the secret
// fields that have a value, and says whether every required field is set.
// A field hidden by its when (API 6) is not required.
func shownValues(p *Installed, values map[string]string) (map[string]string, []string, bool) {
	shown, saved, configured := map[string]string{}, []string{}, true
	for _, f := range p.Manifest.Connection.Fields {
		v := values[f.ID]
		switch {
		case f.Type == "secret" && v != "":
			saved = append(saved, f.ID)
		case f.Type != "secret":
			shown[f.ID] = v
		}
		if f.Required && v == "" && shownByWhen(f, values) {
			configured = false
		}
	}
	return shown, saved, configured
}

// connectionValues reads one named connection's values for a run.
func (m *Module) connectionValues(ctx context.Context, p *Installed, id string) (map[string]string, bool, error) {
	if id == "" {
		return nil, false, errors.New("Choose one of " + p.Manifest.Name + "'s connections")
	}
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT connection FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, p.ID, id).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, errors.New(p.Manifest.Name + " has no such connection")
	}
	if err != nil {
		return nil, false, err
	}
	values := map[string]string{}
	if sealed != "" {
		plain, err := m.Vault.Open(sealed)
		if err != nil {
			return nil, false, errors.New("The connection could not be decrypted")
		}
		_ = json.Unmarshal([]byte(plain), &values)
	}
	_, _, configured := shownValues(p, values)
	return values, configured, nil
}

// ConnectionIDs lists the connections handlers run for in the
// background: each named connection, or "" for a plugin with one. A
// workspace's connection runs only while the plugin is enabled there.
func (m *Module) ConnectionIDs(ctx context.Context, p *Installed) ([]string, error) {
	if !p.Manifest.Connection.Multiple {
		if !p.Configured {
			return nil, nil
		}
		return []string{""}, nil
	}
	list, _, err := m.Connections(ctx, p)
	out := []string{}
	for _, c := range list {
		if !c.Configured {
			continue
		}
		if c.Workspace != "" {
			if on, _ := m.enabled(ctx, p.ID, c.Workspace); !on {
				continue
			}
		}
		out = append(out, c.ID)
	}
	return out, err
}

// named loads a plugin with several connections for the connection
// routes; who may do what is checked by each.
func (m *Module) named(w http.ResponseWriter, r *http.Request) (Installed, bool) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return Installed{}, false
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		if !ownAdmin(r.Context()) {
			platform.Error(w, 403, "Only administrators manage plugins")
			return p, false
		}
		platform.Error(w, 404, err.Error())
		return p, false
	}
	if !p.Manifest.Connection.Multiple {
		if !ownAdmin(r.Context()) {
			platform.Error(w, 403, "Only administrators manage plugins")
			return p, false
		}
		platform.Error(w, 400, p.Manifest.Name+" has one connection; use its settings")
		return p, false
	}
	if !ownAdmin(r.Context()) && p.Manifest.API < 6 {
		platform.Error(w, 403, "Only administrators manage plugins")
		return p, false
	}
	return p, true
}

// listConnections lists the connections the caller may see. Others than
// administrators see the connections of workspaces they belong to, and
// instance connections with a scope bound to one, with the values shown
// only to the connection's workspace administrators.
func (m *Module) listConnections(w http.ResponseWriter, r *http.Request) {
	p, ok := m.named(w, r)
	if !ok {
		return
	}
	list, _, err := m.Connections(r.Context(), &p)
	if err != nil {
		platform.Error(w, 500, "Could not load the connections")
		return
	}
	m.withConnectionReads(r.Context(), &p, list)
	if ownAdmin(r.Context()) {
		platform.JSON(w, 200, list)
		return
	}
	out := []NamedConnection{}
	for _, c := range list {
		g, err := m.authorize(r.Context(), &p, c.ID, "", "viewer")
		if err != nil && c.Workspace == "" && p.Manifest.Connection.Scopes != nil {
			// An instance connection is listed to those who may use one of
			// its scopes.
			scopes, _ := m.Scopes(r.Context(), p.ID, c.ID)
			for _, s := range scopes {
				if _, serr := m.authorize(r.Context(), &p, c.ID, s.ID, "viewer"); serr == nil {
					err = nil
					break
				}
			}
		}
		if err != nil {
			continue
		}
		if c.Workspace == "" || workspaceRank[g.Role] < workspaceRank["admin"] {
			c.Values, c.Saved = map[string]string{}, []string{}
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

// NamedConnectionInput adds or changes a named connection. Revision must
// be the connection's current revision when changing one. Workspace,
// when adding one, makes it that workspace's (API 6).
type NamedConnectionInput struct {
	Name      string            `json:"name"`
	Values    map[string]string `json:"values"`
	Revision  int               `json:"revision"`
	Workspace string            `json:"workspace,omitempty"`
	// Confirmed is the connection's name typed, which a change to a
	// guarded field needs (API 15).
	Confirmed string `json:"confirmed,omitempty"`
}

// manages checks the caller may add, change or remove a connection owned
// by ws ("" for the instance): instance administrators, or that
// workspace's administrators while the plugin is enabled there.
func (m *Module) manages(ctx context.Context, p *Installed, ws string) error {
	if ownAdmin(ctx) {
		if ws != "" && p.Manifest.API < 6 {
			return refuse(400, "%s does not support workspace connections", p.Manifest.Name)
		}
		if ws != "" {
			if on, _ := m.enabled(ctx, p.ID, ws); !on {
				return refuse(400, "%s is not enabled for that workspace", p.Manifest.Name)
			}
		}
		return nil
	}
	if ws == "" {
		return refuse(403, "Only administrators manage instance connections")
	}
	if on, _ := m.enabled(ctx, p.ID, ws); !on {
		return refuse(403, "%s is not enabled for that workspace", p.Manifest.Name)
	}
	if workspaceRank[m.workspaceRole(ctx, ws)] < workspaceRank["admin"] {
		return refuse(403, "Managing this connection needs the admin role in its workspace")
	}
	return nil
}

func (m *Module) saveNamedConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := m.named(w, r)
	if !ok {
		return
	}
	var in NamedConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "Name the connection, up to 80 characters")
		return
	}
	ctx := r.Context()
	id := r.PathValue("conn")
	old := map[string]string{}
	owner := strings.TrimSpace(in.Workspace)
	if id != "" {
		var err error
		if owner, err = m.connectionOwner(ctx, p.ID, id); err != nil {
			writeErr(w, err, "Could not load the connection")
			return
		}
		if by := m.managedBy(ctx, p.ID, id); by != "" {
			platform.Error(w, 409, "This connection is managed by "+by+"; change it there")
			return
		}
		if in.Workspace != "" && in.Workspace != owner {
			platform.Error(w, 400, "A connection never changes workspace; add one in the other workspace")
			return
		}
	}
	if err := m.manages(ctx, &p, owner); err != nil {
		writeErr(w, err, "Could not check the connection")
		return
	}
	if id != "" {
		var err error
		if old, _, err = m.connectionValues(ctx, &p, id); err != nil {
			platform.Error(w, 404, err.Error())
			return
		}
	}
	values, err := m.checkConnectionValues(ctx, &p, in.Values, old, owner, true)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	confirmName := in.Name
	if id != "" {
		// An existing connection's stored name, not the one being typed in.
		if err := m.DB.QueryRow(ctx, `SELECT name FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, p.ID, id).Scan(&confirmName); err != nil {
			platform.Error(w, 404, "No such connection")
			return
		}
	}
	if m.guardFields(w, r, &p, confirmName, in.Confirmed, old, heldConnection{Named: true, ID: id, Name: in.Name, Workspace: owner, Revision: in.Revision, Values: values}) {
		return
	}
	raw, _ := json.Marshal(values)
	sealed := m.Vault.Seal(string(raw))
	revision := 1
	var ws any
	if owner != "" {
		ws = owner
	}
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,connection,workspace_id) VALUES($1,$2,$3,$4,$5)`, id, p.ID, in.Name, sealed, ws)
	} else {
		err = m.DB.QueryRow(ctx, `UPDATE plugin_connections SET name=$4,connection=$5,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error=''
 WHERE plugin=$1 AND id::text=$2 AND revision=$3 RETURNING revision`, p.ID, id, in.Revision, in.Name, sealed).Scan(&revision)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "plugin_connections_plugin_name_key") {
			platform.Error(w, 409, "Another connection already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	// Exchanged tokens and sessions belong to the values they came from.
	m.dropSessions(context.WithoutCancel(ctx), p.ID, id)
	outcome := "success"
	if owner != "" {
		outcome += "; workspace " + owner
	}
	outcome += switchChanges(p.Manifest.Connection.Fields, old, values)
	platform.Audit(m.DB, r, "plugin.connection", p.ID+"/"+id, outcome)
	if p.Manifest.API >= 6 && p.Manifest.Connection.Scopes != nil {
		// The connection's scopes are read again once it is saved.
		inv := invocation{Connection: id, Caller: callerOf(r), Owner: owner}
		if !ownAdmin(ctx) {
			inv.WorkspaceRole = "admin"
		}
		go func(ctx context.Context) {
			if _, err := m.RefreshScopes(withInvocation(ctx, inv), &p, id); err != nil {
				slog.ErrorContext(ctx, "Plugin: reading the scopes of connection failed", "plugin", p.ID, "connection_id", id, "request_id", platform.RequestID(ctx), "error", err)
			}
		}(platform.WithUser(context.WithoutCancel(ctx), platform.ContextUser(ctx)))
	}
	platform.JSON(w, 200, map[string]any{"id": id, "revision": revision})
}

// checkAgentsFor checks the servers chosen in agent fields: they must be
// agent-managed, and for a workspace's administrator, servers they may
// run things on.
func (m *Module) checkAgentsFor(ctx context.Context, p *Installed, values map[string]string, owner string) error {
	if err := m.checkAgents(ctx, p.Manifest.Connection.Fields, values); err != nil {
		return err
	}
	if ownAdmin(ctx) {
		return nil
	}
	for _, f := range p.Manifest.Connection.Fields {
		if f.Type != "agent" || values[f.ID] == "" {
			continue
		}
		if m.Host.CanUseServer == nil || !m.Host.CanUseServer(ctx, values[f.ID]) {
			return refuse(403, "%s: you may not run things on that server", f.Label)
		}
	}
	return nil
}

// removeNamedConnection forgets a connection. Nothing changes in the
// service it reached; the plugin's stored data about it stays until the
// plugin removes it.
func (m *Module) removeNamedConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := m.named(w, r)
	if !ok {
		return
	}
	conn := r.PathValue("conn")
	owner, err := m.connectionOwner(r.Context(), p.ID, conn)
	if err != nil {
		writeErr(w, err, "Could not load the connection")
		return
	}
	if by := m.managedBy(r.Context(), p.ID, conn); by != "" {
		platform.Error(w, 409, "This connection is managed by "+by+"; remove it there")
		return
	}
	if err := m.manages(r.Context(), &p, owner); err != nil && !(ownAdmin(r.Context()) && owner != "") {
		// An instance administrator may remove a workspace's connection
		// even while the plugin is disabled there.
		writeErr(w, err, "Could not check the connection")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, p.ID, conn)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "There is no such connection")
		return
	}
	// Its webhook secrets go with it, so its addresses stop working; so do
	// its scopes, sessions and the links Core data sources made to it.
	for _, q := range []string{`DELETE FROM plugin_event_sources WHERE plugin=$1 AND connection=$2`, `DELETE FROM plugin_scopes WHERE plugin=$1 AND connection=$2`,
		`DELETE FROM plugin_sessions WHERE plugin=$1 AND connection=$2`, `DELETE FROM plugin_connection_links WHERE plugin=$1 AND connection=$2`, `DELETE FROM plugin_reads WHERE plugin=$1 AND connection=$2`} {
		_, _ = m.DB.Exec(r.Context(), q, p.ID, conn)
	}
	m.unregisterAssets(context.WithoutCancel(r.Context()), p.ID, conn)
	platform.Audit(m.DB, r, "plugin.connection.delete", p.ID+"/"+conn, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) testNamedConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := m.named(w, r)
	if !ok {
		return
	}
	conn := r.PathValue("conn")
	g, err := m.authorize(r.Context(), &p, conn, "", "admin")
	if err != nil {
		writeErr(w, err, "Could not check the connection")
		return
	}
	if _, _, err := m.connectionValues(r.Context(), &p, conn); err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	inv := invocation{Connection: conn, Caller: callerOf(r), Workspace: g.Workspace, Owner: g.Owner, Private: g.Private, Uncounted: true}
	if !g.Admin {
		inv.WorkspaceRole = g.Role
	}
	ctx := withInvocation(r.Context(), inv)
	t := TestResult{At: time.Now()}
	if p.Manifest.Connection.Test == "" {
		_, configured, _ := m.connectionValues(ctx, &p, conn)
		t.OK = configured
		if !configured {
			t.Error = "Fill in the required settings"
		}
	} else {
		res, err := m.Run(ctx, p.ID, p.Manifest.Connection.Test, nil)
		switch {
		case err != nil:
			t.Error = err.Error()
		case res.Error != "":
			t.Error = res.Error
		default:
			t.OK, t.Result = true, res.Result
		}
	}
	_, _ = m.DB.Exec(context.WithoutCancel(r.Context()), `UPDATE plugin_connections SET tested_at=$3,test_ok=$4,test_error=$5 WHERE plugin=$1 AND id::text=$2`, p.ID, conn, t.At, t.OK, t.Error)
	platform.JSON(w, 200, t)
}
