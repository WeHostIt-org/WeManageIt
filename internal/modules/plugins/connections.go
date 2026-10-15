package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Named connections (API 3): a plugin whose manifest sets
// connection.multiple keeps several, such as one per Pangolin
// organization. Each has its own values, revision and test.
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
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,connection,revision,tested_at,test_ok,test_error FROM plugin_connections WHERE plugin=$1 ORDER BY name`, p.ID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []NamedConnection{}
	all := map[string]map[string]string{}
	for rows.Next() {
		var c NamedConnection
		var sealed string
		if err := rows.Scan(&c.ID, &c.Name, &sealed, &c.Revision, &c.TestedAt, &c.TestOK, &c.TestError); err != nil {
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
		c.Values, c.Saved, c.Configured = shownValues(p, values)
		all[c.ID] = values
		out = append(out, c)
	}
	return out, all, rows.Err()
}

// shownValues splits values into what the browser may see and the secret
// fields that have a value, and says whether every required field is set.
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
		if f.Required && v == "" {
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
// background: each named connection, or "" for a plugin with one.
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
		if c.Configured {
			out = append(out, c.ID)
		}
	}
	return out, err
}

func (m *Module) multiple(w http.ResponseWriter, r *http.Request) (Installed, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return Installed{}, false
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return p, false
	}
	if !p.Manifest.Connection.Multiple {
		platform.Error(w, 400, p.Manifest.Name+" has one connection; use its settings")
		return p, false
	}
	return p, true
}

func (m *Module) listConnections(w http.ResponseWriter, r *http.Request) {
	p, ok := m.multiple(w, r)
	if !ok {
		return
	}
	list, _, err := m.Connections(r.Context(), &p)
	if err != nil {
		platform.Error(w, 500, "Could not load the connections")
		return
	}
	platform.JSON(w, 200, list)
}

// NamedConnectionInput adds or changes a named connection. Revision must
// be the connection's current revision when changing one.
type NamedConnectionInput struct {
	Name     string            `json:"name"`
	Values   map[string]string `json:"values"`
	Revision int               `json:"revision"`
}

func (m *Module) saveNamedConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := m.multiple(w, r)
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
	id := r.PathValue("conn")
	old := map[string]string{}
	if id != "" {
		var err error
		if old, _, err = m.connectionValues(r.Context(), &p, id); err != nil {
			platform.Error(w, 404, err.Error())
			return
		}
	}
	values, err := checkValues(p.Manifest.Connection.Fields, in.Values, old)
	if err == nil {
		err = checkRoutes(&p.Manifest, values)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(values)
	sealed := m.Vault.Seal(string(raw))
	revision := 1
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO plugin_connections(id,plugin,name,connection) VALUES($1,$2,$3,$4)`, id, p.ID, in.Name, sealed)
	} else {
		err = m.DB.QueryRow(r.Context(), `UPDATE plugin_connections SET name=$4,connection=$5,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error=''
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
	platform.Audit(m.DB, r, "plugin.connection", p.ID+"/"+id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "revision": revision})
}

// removeNamedConnection forgets a connection. Nothing changes in the
// service it reached; the plugin's stored data about it stays until the
// plugin removes it.
func (m *Module) removeNamedConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := m.multiple(w, r)
	if !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM plugin_connections WHERE plugin=$1 AND id::text=$2`, p.ID, r.PathValue("conn"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "There is no such connection")
		return
	}
	// Its webhook secrets go with it, so its addresses stop working.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM plugin_event_sources WHERE plugin=$1 AND connection=$2`, p.ID, r.PathValue("conn"))
	platform.Audit(m.DB, r, "plugin.connection.delete", p.ID+"/"+r.PathValue("conn"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) testNamedConnection(w http.ResponseWriter, r *http.Request) {
	p, ok := m.multiple(w, r)
	if !ok {
		return
	}
	conn := r.PathValue("conn")
	if _, _, err := m.connectionValues(r.Context(), &p, conn); err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	ctx := withInvocation(r.Context(), invocation{Connection: conn, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}})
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
