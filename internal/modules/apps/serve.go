package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/appbuild"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// optional authenticates a request that carries a session or an API key,
// and lets others through anonymous.
func (m *Module) optional(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "GET" {
			// The page around the app calls these like the API, with the
			// same protection against other sites.
			if r.Header.Get("X-WMI-Request") != "1" {
				platform.Error(w, 403, "Missing request protection header")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				if u, err := url.Parse(origin); err != nil || !strings.EqualFold(u.Host, r.Host) {
					platform.Error(w, 403, "Cross-origin request rejected")
					return
				}
			}
		}
		if (platform.HasSessionCookie(r) || r.Header.Get("Authorization") != "") && m.Protect != nil {
			m.Protect(h).ServeHTTP(w, r)
			return
		}
		h(w, r)
	}
}

var errSignIn = errors.New("sign in")

// byPath reads the app served at a path.
func (m *Module) byPath(ctx context.Context, p string) (App, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+from+` WHERE lower(a.path)=lower($1)`, p))
}

// access loads the app a request names, with its deployed build's access,
// settings and tables, and checks the caller may use it: workspace members
// and administrators, or anyone when the app is anonymous and anonymous
// apps are allowed.
func (m *Module) access(w http.ResponseWriter, r *http.Request) (App, platform.User, bool) {
	a, err := m.byPath(r.Context(), r.PathValue("path"))
	u := platform.CurrentUser(r)
	if err != nil {
		platform.Error(w, 404, "No app here")
		return a, u, false
	}
	m.published(r.Context(), &a)
	if a.Access == "anonymous" && m.appSettings(r.Context()).Anonymous {
		return a, u, true
	}
	if u.ID == "" {
		// An app that admits guests offers its providers' sign-in.
		if a.Access == "guests" && m.GuestProviders != nil {
			platform.JSON(w, 401, map[string]any{"error": "Sign in to use this app", "guestProviders": m.GuestProviders(r.Context(), a.Settings.GuestProviders)})
			return a, u, false
		}
		platform.Error(w, 401, "Sign in to use this app")
		return a, u, false
	}
	if m.IsGuest != nil && m.IsGuest(r.Context(), u.ID) {
		if a.Access == "guests" && m.Guests != nil && m.Guests(r.Context(), u.ID, a.Settings.GuestProviders, a.Settings.GuestGroups) {
			return a, u, true
		}
		platform.Error(w, 404, "No app here")
		return a, u, false
	}
	if workspaces.Role(r.Context(), m.DB, a.WorkspaceID, u) == "" {
		platform.Error(w, 404, "No app here")
		return a, u, false
	}
	return a, u, true
}

// build picks the build a request uses: the deployed one, or a preview for
// administrators and the developers of the app's workspace.
func (m *Module) chosenBuild(r *http.Request, a App, u platform.User, preview string) (Build, string, error) {
	id := ""
	if a.deployed != nil {
		id = *a.deployed
	}
	if preview != "" {
		if role := workspaces.Role(r.Context(), m.DB, a.WorkspaceID, u); u.Role != "admin" && role != "admin" && role != "developer" {
			return Build{}, "", errors.New("Only administrators and the workspace's developers open previews")
		}
		id = preview
	}
	if id == "" {
		return Build{}, "", errors.New("This app has not been deployed yet")
	}
	var sealed string
	var b Build
	err := m.DB.QueryRow(r.Context(), `SELECT `+buildColumns+`,backends FROM app_builds WHERE id::text=$1 AND app_id::text=$2 AND state='succeeded'`, id, a.ID).
		Scan(&b.ID, &b.Version, &b.Preview, &b.State, &b.JobID, &b.Backends, &b.Error, &b.CreatedBy, &b.CreatedAt, &b.FinishedAt, &sealed)
	if err != nil {
		return b, "", errors.New("This build is not available")
	}
	return b, sealed, nil
}

// Info is what the page around an app needs to open it.
type Info struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Build    string   `json:"build"`
	Preview  bool     `json:"preview"`
	Version  int      `json:"version"`
	Backends []string `json:"backends"`
	Tables   []string `json:"tables"`
	User     Viewer   `json:"user"`
	// Workspace is the workspace the app is in; an app open to anyone does
	// not name it to people who are not signed in.
	Workspace AppWorkspace `json:"workspace"`
}

// Viewer is who uses an app.
type Viewer struct {
	Username  string `json:"username"`
	Anonymous bool   `json:"anonymous"`
	// Guest is set for guest accounts; DisplayName is the name their
	// provider gave.
	Guest       bool   `json:"guest,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	// Groups are the groups the viewer is in, and Role their role in the
	// app's workspace.
	Groups []string `json:"groups"`
	Role   string   `json:"role"`
}

// viewerOf describes the viewer, with guest details.
func (m *Module) viewerOf(ctx context.Context, u platform.User) Viewer {
	v := viewer(u)
	v.Groups = m.viewerGroups(ctx, u)
	if u.ID != "" && m.IsGuest != nil && m.IsGuest(ctx, u.ID) {
		v.Guest = true
		_ = m.DB.QueryRow(ctx, `SELECT display_name FROM users WHERE id::text=$1`, u.ID).Scan(&v.DisplayName)
	}
	return v
}

func viewer(u platform.User) Viewer {
	if u.ID == "" {
		return Viewer{Username: "anonymous", Anonymous: true}
	}
	return Viewer{Username: u.Username}
}

func (m *Module) info(w http.ResponseWriter, r *http.Request) {
	a, u, ok := m.access(w, r)
	if !ok {
		return
	}
	b, _, err := m.chosenBuild(r, a, u, r.URL.Query().Get("preview"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	out := Info{ID: a.ID, Name: a.Name, Path: a.Path, Build: b.ID, Preview: b.Preview, Version: b.Version, Backends: b.Backends,
		Tables: tableNames(a.Tables), User: m.viewerOf(r.Context(), u)}
	if u.ID != "" && !out.User.Guest {
		out.User.Role = workspaces.Role(r.Context(), m.DB, a.WorkspaceID, u)
		out.Workspace.ID = a.WorkspaceID
		_ = m.DB.QueryRow(r.Context(), `SELECT name FROM workspaces WHERE id::text=$1`, a.WorkspaceID).Scan(&out.Workspace.Name)
	}
	platform.JSON(w, 200, out)
}

// file serves a build's files. Build IDs are unguessable, and the files run
// in a sandbox with an opaque origin: they cannot use the viewer's session
// or reach Core's API.
func (m *Module) file(w http.ResponseWriter, r *http.Request) {
	p := r.PathValue("file")
	if p == "" || strings.HasSuffix(p, "/") {
		p += "index.html"
	}
	var ct string
	var data []byte
	err := m.DB.QueryRow(r.Context(), `SELECT f.content_type,f.data FROM app_build_files f JOIN app_builds b ON b.id=f.build_id JOIN apps a ON a.id=b.app_id
 WHERE lower(a.path)=lower($1) AND b.id::text=$2 AND f.path=$3`, r.PathValue("path"), r.PathValue("build"), p).Scan(&ct, &data)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	// The sandboxed document's origin is opaque, so 'self' would match
	// nothing: name the server's own origin.
	self := m.appOrigin(r)
	remote := " https:"
	if r.URL.Query().Get("report") == "1" {
		// Drawn in the Renderer's browser, inside the network, an app
		// reaches nothing but Core.
		remote = ""
	}
	connect := strings.TrimSpace(remote)
	if connect == "" {
		connect = "'none'"
	}
	h.Set("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads; default-src "+self+" data: blob:; "+
		"script-src "+self+" 'unsafe-inline' 'unsafe-eval' blob:; style-src "+self+" 'unsafe-inline'"+remote+"; img-src "+self+" data: blob:"+remote+"; "+
		"font-src "+self+" data:"+remote+"; connect-src "+connect+"; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	// Module scripts load with CORS, and the sandbox origin is null; the
	// files are public to whoever has the build ID, without credentials.
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Cache-Control", "private, max-age=300")
	w.Write(data)
}

// plainHost is a host name or address with an optional port, nothing else.
var plainHost = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)

// appOrigin is the origin app files' policy allows: Core's configured
// public URL, so a request's Host header cannot widen what an app may load.
// Without a public URL (a fresh or local install) it is the request's own
// host when that is a plain host name.
func (m *Module) appOrigin(r *http.Request) string {
	var public string
	_ = m.DB.QueryRow(r.Context(), `SELECT public_url FROM auth_settings`).Scan(&public)
	return originFor(public, r)
}

func originFor(public string, r *http.Request) string {
	if u, err := url.Parse(strings.TrimSpace(public)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && plainHost.MatchString(u.Host) {
		return u.Scheme + "://" + strings.ToLower(u.Host)
	}
	scheme := "http"
	if r.TLS != nil || platform.ForwardedHTTPS(r) {
		scheme = "https"
	}
	if plainHost.MatchString(r.Host) {
		return scheme + "://" + strings.ToLower(r.Host)
	}
	return "'none'"
}

// CallInput calls a backend: its arguments, and a preview build for
// administrators.
type CallInput struct {
	Args    map[string]any `json:"args"`
	Preview string         `json:"preview"`
}

// CallResult is a backend's result, or why it failed.
type CallResult struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	JobID  string          `json:"jobId,omitempty"`
}

func (m *Module) callBackend(w http.ResponseWriter, r *http.Request) {
	a, u, ok := m.access(w, r)
	if !ok {
		return
	}
	var in CallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	b, sealed, err := m.chosenBuild(r, a, u, in.Preview)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var snapshots map[string]actions.Snapshot
	raw, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &snapshots)
	}
	s, found := snapshots[r.PathValue("name")]
	if err != nil || !found {
		platform.Error(w, 404, "This app has no backend named "+r.PathValue("name"))
		return
	}
	actor, r, status, err := m.actor(r, a, u, in.Preview)
	if err != nil {
		platform.Error(w, status, err.Error())
		return
	}
	who := viewer(u).Username
	m.run(w, r, a, actor, s, in.Args, fmt.Sprintf("App %s: %s (for %s, build %d)", a.Name, r.PathValue("name"), who, b.Version))
}

// actor is who a call of an app runs as, with the request to run it from. A
// preview is code nobody deployed: it runs as whoever tries it, never as
// the app's publisher. A workspace developer who is signed in runs it
// through that role, which is checked again when it runs.
func (m *Module) actor(r *http.Request, a App, u platform.User, preview string) (platform.User, *http.Request, int, error) {
	if preview == "" {
		actor, err := m.runner(r.Context(), a, u)
		return actor, r, 403, err
	}
	if u.Role == "admin" {
		return u, r, 0, nil
	}
	if !platform.HasSessionCookie(r) || r.Header.Get("Authorization") != "" {
		return u, r, 403, errors.New("Try a preview in the browser")
	}
	ctx := platform.WithDelegation(r.Context(), platform.Delegation{Grant: "workspace:" + a.WorkspaceID + ":developer", Role: u.Role})
	u.Role = "admin"
	return u, r.WithContext(platform.WithUser(ctx, u)), 0, nil
}

// runner is who an app's backends run as: its publisher, or the viewer.
func (m *Module) runner(ctx context.Context, a App, u platform.User) (platform.User, error) {
	if a.RunAs == "viewer" && m.IsGuest != nil && u.ID != "" && m.IsGuest(ctx, u.ID) {
		return u, errors.New("This app runs its backends as you; guests cannot use them")
	}
	if a.RunAs == "viewer" {
		if u.Role != "admin" {
			return u, errors.New("This app runs its backends as you; only administrators can use them")
		}
		return u, nil
	}
	var p platform.User
	if a.publisher == nil || m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND role='admin' AND status='active'`, *a.publisher).
		Scan(&p.ID, &p.Username, &p.Role) != nil {
		return p, errors.New("Whoever deployed this app can no longer run it; deploy it again")
	}
	return p, nil
}

// run runs a backend snapshot as actor and answers with its result.
func (m *Module) run(w http.ResponseWriter, r *http.Request, a App, actor platform.User, s actions.Snapshot, args map[string]any, label string) {
	if args == nil {
		args = map[string]any{}
	}
	timeout := a.Settings.TimeoutSeconds
	if timeout == 0 {
		timeout = 60
	}
	prepared, err := m.Actions.PrepareStep(s, args, label, timeout)
	if err != nil {
		platform.JSON(w, 400, CallResult{Error: err.Error()})
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), actor, prepared.Kind, "app-run:"+platform.ID(), prepared.Label, prepared.Payload)
	if err != nil {
		platform.JSON(w, 503, CallResult{Error: "Could not start the backend"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(timeout+10)*time.Second)
	defer cancel()
	for {
		cur, err := m.Jobs.Get(ctx, j.ID)
		if err == nil && cur.State != "pending" && cur.State != "running" {
			if cur.State != "succeeded" {
				platform.JSON(w, 500, CallResult{Error: actions.FailureLine(cur.Output, "The backend "+cur.State), JobID: j.ID})
				return
			}
			res, _ := m.Actions.Result(r.Context(), j.ID)
			if res == nil {
				res = json.RawMessage("null")
			}
			platform.JSON(w, 200, CallResult{Result: res, JobID: j.ID})
			return
		}
		select {
		case <-ctx.Done():
			platform.JSON(w, 504, CallResult{Error: "The backend is still running", JobID: j.ID})
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// TestInput runs a backend's local source, for the CLI's dev server.
type TestInput struct {
	Script string         `json:"script"`
	File   string         `json:"file"`
	Args   map[string]any `json:"args"`
}

// testBackend runs a backend from source as the calling administrator.
func (m *Module) testBackend(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	a, err := m.load(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) || err != nil {
		platform.Error(w, 404, "App not found")
		return
	}
	name := r.PathValue("name")
	if in.File == "" {
		in.File = "backend/" + name + ".ts"
	}
	list := appbuild.Backends(map[string]string{in.File: in.Script})
	if len(list) != 1 || list[0].Name != name {
		platform.Error(w, 400, "A backend is backend/"+name+".ts, .js or .py")
		return
	}
	settings := actions.Settings{}
	if list[0].Runtime != "deno" {
		settings.EnvironmentID = a.Settings.EnvironmentID
	}
	s, err := m.Actions.SnapshotScript(r.Context(), a.WorkspaceID, a.ID, "app "+a.Name+": "+name, list[0].Runtime, settings, in.Script)
	if err != nil {
		platform.JSON(w, 400, CallResult{Error: err.Error()})
		return
	}
	m.run(w, r, a, platform.CurrentUser(r), s, in.Args, fmt.Sprintf("App %s: %s (local development)", a.Name, name))
}
