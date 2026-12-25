// Package webviews keeps people's boards of embedded web pages: any page
// by its address, or the web interfaces of containers on their servers,
// found from published ports, proxy labels and Pangolin routes. Boards are
// private to the person who made them. Administrators set an embed policy:
// who may embed addresses outside the allowed hosts, whether plain HTTP is
// allowed, and whether Core checks pages for framing, titles and icons.
package webviews

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

type Module struct {
	DB           *pgxpool.Pool
	Environments *environments.Module
	// Containers lists a server's containers as the engine reports them.
	Containers func(ctx context.Context, environmentID string) ([]map[string]any, error)
	// Ingress returns plugins' ingress evidence: server-ID/container to a
	// description naming the public address.
	Ingress func(ctx context.Context) (map[string]string, error)
	// Guard replaces the probe's address check; tests use it to reach
	// loopback servers.
	Guard func(network, address string, c syscall.RawConn) error

	ingressMu   sync.Mutex
	ingressAt   time.Time
	ingressData map[string]string
	ingressErr  error
	limitMu     sync.Mutex
	limits      map[string][]time.Time
}

// Board is one person's arrangement of embedded pages.
type Board struct {
	ID string `json:"id"`
	// Layout is grid (tiles side by side) or tabs (one page at a time).
	Layout    string    `json:"layout"`
	Name      string    `json:"name"`
	Items     []Item    `json:"items"`
	Position  int       `json:"position"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Item is one embedded page.
type Item struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	// Icon is a data: URI image, found when the page was added.
	Icon string `json:"icon"`
	// Source is the container the page was found on, if any.
	Source *Source `json:"source,omitempty"`
	// W is the tile's width in twelfths of the board, H its height in
	// rows.
	W int `json:"w"`
	H int `json:"h"`
	// Sandbox is standard (the page keeps its own cookies and storage) or
	// isolated (an opaque origin, with no popups or downloads).
	Sandbox string `json:"sandbox"`
	// Zoom scales the page, 50 to 100 percent.
	Zoom int `json:"zoom"`
	// Refresh reloads the page every so many seconds; 0 never does.
	Refresh int `json:"refresh"`
	// Blocked says why the embed policy no longer allows the address.
	Blocked string `json:"blocked,omitempty"`
}

// Source names the container a page was discovered on.
type Source struct {
	EnvironmentID string `json:"environmentId"`
	Container     string `json:"container"`
	// Via is how it was found: port, traefik, caddy, homepage, label or
	// pangolin.
	Via string `json:"via"`
}

// Settings are the embed policy.
type Settings struct {
	// AnyURLRole is the lowest role that may embed addresses outside the
	// allowed hosts and the servers' own addresses: viewer, operator or
	// admin.
	AnyURLRole string `json:"anyUrlRole"`
	// AllowedHosts everyone may embed: example.com or *.example.com.
	AllowedHosts []string `json:"allowedHosts"`
	// AllowHTTP allows plain http:// addresses.
	AllowHTTP bool `json:"allowHttp"`
	// Probe lets Core fetch pages to check framing, titles and icons.
	Probe     bool      `json:"probe"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ContainerState is a container's state and health.
type ContainerState struct {
	State  string `json:"state"`
	Health string `json:"health"`
}

// Discovery is a server's web interfaces.
type Discovery struct {
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	// Address is the host browsers reach the server's published ports at;
	// AddressSource is saved, endpoint, core or "" when unknown.
	Address       string `json:"address"`
	AddressSource string `json:"addressSource"`
	Apps          []App  `json:"apps"`
	// States are every container's state and health by name, so pages
	// from a container that stopped (and published nothing) still say so.
	States map[string]ContainerState `json:"states"`
	// Notes name what could not be checked.
	Notes []string `json:"notes"`
}

const schema = `CREATE TABLE webview_boards(id uuid PRIMARY KEY,owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,name text NOT NULL,
 layout text NOT NULL DEFAULT 'grid' CHECK(layout IN ('grid','tabs')),items jsonb NOT NULL DEFAULT '[]',position integer NOT NULL DEFAULT 0,
 version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX webview_boards_owner ON webview_boards(owner_id,position);
CREATE TABLE webview_addresses(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,address text NOT NULL,
 updated_by uuid REFERENCES users(id) ON DELETE SET NULL,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE webview_settings(id integer PRIMARY KEY CHECK(id=1),any_url_role text NOT NULL DEFAULT 'viewer' CHECK(any_url_role IN ('viewer','operator','admin')),
 allowed_hosts text[] NOT NULL DEFAULT '{}',allow_http boolean NOT NULL DEFAULT true,probe boolean NOT NULL DEFAULT true,
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO webview_settings(id) VALUES(1);`

var migrations = []string{schema}

func New(ctx context.Context, db *pgxpool.Pool, env *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.webviews.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='webviews' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('webviews',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	return &Module{DB: db, Environments: env, limits: map[string][]time.Time{}}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/web-views/boards", m.boards)
	mux.HandleFunc("POST /api/web-views/boards", m.save)
	mux.HandleFunc("GET /api/web-views/boards/{id}", m.board)
	mux.HandleFunc("PUT /api/web-views/boards/{id}", m.save)
	mux.HandleFunc("DELETE /api/web-views/boards/{id}", m.remove)
	mux.HandleFunc("PUT /api/web-views/board-order", m.order)
	mux.HandleFunc("POST /api/web-views/probe", m.check)
	mux.HandleFunc("GET /api/web-views/settings", m.settings)
	mux.HandleFunc("PUT /api/web-views/settings", m.saveSettings)
	mux.HandleFunc("GET /api/environments/{id}/web-apps", m.apps)
	mux.HandleFunc("PUT /api/environments/{id}/web-address", m.saveAddress)
}

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	itemID      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	hostPattern = regexp.MustCompile(`^(\*\.)?[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	// addressPattern is a host name, an IPv4 address or a bracketed IPv6
	// address.
	addressPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*|\[[0-9a-f:.]+\])$`)
	roleRank       = map[string]int{"viewer": 1, "operator": 2, "admin": 3}
	roleWords      = map[string]string{"viewer": "everyone", "operator": "operators and administrators", "admin": "administrators"}
)

const (
	maxBoards = 50
	maxItems  = 48
)

// Load reads the embed policy.
func (m *Module) Load(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT any_url_role,allowed_hosts,allow_http,probe,version,updated_at FROM webview_settings WHERE id=1`).
		Scan(&s.AnyURLRole, &s.AllowedHosts, &s.AllowHTTP, &s.Probe, &s.Version, &s.UpdatedAt)
	if s.AllowedHosts == nil {
		s.AllowedHosts = []string{}
	}
	return s, err
}

// policy decides what one person may embed.
type policy struct {
	Settings
	user platform.User
	// known are the servers' own addresses and Core's, which everyone may
	// embed.
	known map[string]bool
	// core is the host the request reached Core at.
	core string
}

func requestHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

func (m *Module) policyFor(r *http.Request) (policy, error) {
	s, err := m.Load(r.Context())
	if err != nil {
		return policy{}, err
	}
	p := policy{Settings: s, user: platform.CurrentUser(r), known: map[string]bool{}, core: requestHost(r)}
	p.known[p.core] = true
	rows, err := m.DB.Query(r.Context(), `SELECT e.endpoint,COALESCE(a.address,'') FROM environments e LEFT JOIN webview_addresses a ON a.environment_id=e.id`)
	if err != nil {
		return policy{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var endpoint, saved string
		if err := rows.Scan(&endpoint, &saved); err != nil {
			return policy{}, err
		}
		if saved != "" {
			p.known[strings.Trim(saved, "[]")] = true
		}
		if h, source := endpointHost(endpoint); source == "endpoint" {
			p.known[strings.ToLower(h)] = true
		}
	}
	return p, rows.Err()
}

// allows says why the policy refuses an address, or "".
func (p policy) allows(u *url.URL) string {
	if u.Scheme == "http" && !p.AllowHTTP {
		return "The embed policy allows https:// addresses only"
	}
	if roleRank[p.user.Role] >= roleRank[p.AnyURLRole] {
		return ""
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if p.known[host] || hostAllowed(p.AllowedHosts, host) {
		return ""
	}
	return "The embed policy lets " + roleWords[p.AnyURLRole] + " embed addresses outside the allowed hosts"
}

// private reports whether Core may reach a private network to check u:
// for administrators, and for hosts an administrator listed or that are
// WeManageIt's own (audit 2026-11 M-13).
func (p policy) private(u *url.URL) bool {
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	return p.user.Role == "admin" || p.known[host] || hostAllowed(p.AllowedHosts, host)
}

func hostAllowed(patterns []string, host string) bool {
	for _, pattern := range patterns {
		if after, ok := strings.CutPrefix(pattern, "*."); ok {
			if strings.HasSuffix(host, "."+after) {
				return true
			}
		} else if pattern == host {
			return true
		}
	}
	return false
}

const columns = `id,name,layout,items,position,version,updated_at`

func scan(row pgx.Row) (Board, error) {
	var b Board
	err := row.Scan(&b.ID, &b.Name, &b.Layout, &b.Items, &b.Position, &b.Version, &b.UpdatedAt)
	if b.Items == nil {
		b.Items = []Item{}
	}
	return b, err
}

// mark notes the items the policy no longer allows; they stay on the board.
func (p policy) mark(b *Board) {
	for i := range b.Items {
		if u, err := checkURL(b.Items[i].URL); err != nil {
			b.Items[i].Blocked = err.Error()
		} else {
			b.Items[i].Blocked = p.allows(u)
		}
	}
}

func (m *Module) boards(w http.ResponseWriter, r *http.Request) {
	p, err := m.policyFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the embed policy")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM webview_boards WHERE owner_id::text=$1 ORDER BY position,created_at`, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load boards")
		return
	}
	defer rows.Close()
	out := []Board{}
	for rows.Next() {
		b, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load boards")
			return
		}
		p.mark(&b)
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

// own loads one of the caller's boards; other people's boards are missing.
func (m *Module) own(ctx context.Context, u platform.User, id string) (Board, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM webview_boards WHERE id::text=$1 AND owner_id::text=$2`, id, u.ID))
}

func (m *Module) board(w http.ResponseWriter, r *http.Request) {
	b, err := m.own(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Board not found")
		return
	}
	p, err := m.policyFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the embed policy")
		return
	}
	p.mark(&b)
	platform.JSON(w, 200, b)
}

type boardInput struct {
	Name    string `json:"name"`
	Layout  string `json:"layout"`
	Items   []Item `json:"items"`
	Version int    `json:"version"`
}

// validate checks a board. Addresses new to the board, or changed, must
// pass the embed policy; ones already on it stay even after the policy
// tightens, and show as blocked.
func (p policy) validate(in *boardInput, previous []Item) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
		return errors.New("Name the board in up to 60 characters")
	}
	if in.Layout == "" {
		in.Layout = "grid"
	}
	if in.Layout != "grid" && in.Layout != "tabs" {
		return errors.New("Choose the grid or tabs layout")
	}
	if in.Items == nil {
		in.Items = []Item{}
	}
	if len(in.Items) > maxItems {
		return errors.New("A board holds up to 48 pages")
	}
	old := map[string]string{}
	for _, it := range previous {
		old[it.ID] = it.URL
	}
	seen := map[string]bool{}
	for i := range in.Items {
		it := &in.Items[i]
		it.Blocked = ""
		if !itemID.MatchString(it.ID) || seen[it.ID] {
			return errors.New("Each page needs its own ID of up to 40 letters, digits, dashes and underscores")
		}
		seen[it.ID] = true
		u, err := checkURL(it.URL)
		if err != nil {
			return err
		}
		it.URL = u.String()
		if old[it.ID] != it.URL {
			if why := p.allows(u); why != "" {
				return errors.New(u.Host + ": " + why)
			}
		}
		it.Title = strings.TrimSpace(it.Title)
		if it.Title == "" {
			it.Title = u.Hostname()
		}
		if utf8.RuneCountInString(it.Title) > 120 {
			return errors.New("Use page titles of up to 120 characters")
		}
		if !validIcon(it.Icon) {
			return errors.New("Page icons must be PNG, ICO, SVG, JPEG, GIF or WebP images of up to 48 KiB")
		}
		if it.Source != nil {
			s := it.Source
			if !uuidPattern.MatchString(s.EnvironmentID) || utf8.RuneCountInString(s.Container) > 128 ||
				!slices.Contains([]string{"port", "traefik", "caddy", "homepage", "label", "pangolin"}, s.Via) {
				return errors.New("A page's source names a server, a container and how it was found")
			}
		}
		if it.W == 0 {
			it.W = 6
		}
		if it.H == 0 {
			it.H = 8
		}
		if it.W < 2 || it.W > 12 || it.H < 3 || it.H > 20 {
			return errors.New("Tiles are 2 to 12 columns wide and 3 to 20 rows tall")
		}
		if it.Sandbox == "" {
			it.Sandbox = "standard"
		}
		if it.Sandbox != "standard" && it.Sandbox != "isolated" {
			return errors.New("Choose the standard or isolated sandbox")
		}
		// Pages on WeManageIt's own host always run isolated, whatever
		// their port: cookies do not tell ports apart, so a page there
		// framed with its own origin could act as the person.
		if strings.EqualFold(strings.Trim(u.Hostname(), "[]"), p.core) {
			it.Sandbox = "isolated"
		}
		if it.Zoom == 0 {
			it.Zoom = 100
		}
		if it.Zoom < 50 || it.Zoom > 100 {
			return errors.New("Zoom pages from 50 to 100 percent")
		}
		if it.Refresh != 0 && (it.Refresh < 30 || it.Refresh > 86400) {
			return errors.New("Reload pages every 30 seconds to 24 hours, or never")
		}
	}
	return nil
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	var in boardInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	p, err := m.policyFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the embed policy")
		return
	}
	id := r.PathValue("id")
	var previous []Item
	if id != "" {
		b, err := m.own(r.Context(), u, id)
		if err != nil {
			platform.Error(w, 404, "Board not found")
			return
		}
		previous = b.Items
	}
	if err := p.validate(&in, previous); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	version := 1
	if id == "" {
		var count int
		if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM webview_boards WHERE owner_id::text=$1`, u.ID).Scan(&count); err != nil {
			platform.Error(w, 500, "Could not save the board")
			return
		}
		if count >= maxBoards {
			platform.Error(w, 400, "You can keep up to 50 boards")
			return
		}
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO webview_boards(id,owner_id,name,layout,items,position) VALUES($1,$2,$3,$4,$5,$6)`, id, u.ID, in.Name, in.Layout, in.Items, count)
	} else {
		res, e := m.DB.Exec(r.Context(), `UPDATE webview_boards SET name=$3,layout=$4,items=$5,version=version+1,updated_at=now() WHERE id::text=$1 AND owner_id::text=$2 AND version=$6`,
			id, u.ID, in.Name, in.Layout, in.Items, in.Version)
		err = e
		if err == nil && res.RowsAffected() == 0 {
			platform.Error(w, 409, "This board changed in another window; reload it and try again")
			return
		}
		version = in.Version + 1
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the board")
		return
	}
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	res, err := m.DB.Exec(r.Context(), `DELETE FROM webview_boards WHERE id::text=$1 AND owner_id::text=$2`, r.PathValue("id"), platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not remove the board")
		return
	}
	if res.RowsAffected() == 0 {
		platform.Error(w, 404, "Board not found")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) order(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) > maxBoards {
		platform.Error(w, 400, "List at most 50 boards")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not reorder the boards")
		return
	}
	defer tx.Rollback(r.Context())
	for i, id := range in.IDs {
		res, err := tx.Exec(r.Context(), `UPDATE webview_boards SET position=$3 WHERE id::text=$1 AND owner_id::text=$2`, id, platform.CurrentUser(r).ID, i)
		if err != nil {
			platform.Error(w, 500, "Could not reorder the boards")
			return
		}
		if res.RowsAffected() == 0 {
			platform.Error(w, 404, "Board not found")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not reorder the boards")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) settings(w http.ResponseWriter, r *http.Request) {
	s, err := m.Load(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the embed policy")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if roleRank[in.AnyURLRole] == 0 {
		platform.Error(w, 400, "Choose viewer, operator or admin as the lowest role that may embed any address")
		return
	}
	if len(in.AllowedHosts) > 100 {
		platform.Error(w, 400, "List at most 100 allowed hosts")
		return
	}
	hosts := []string{}
	for _, h := range in.AllowedHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || slices.Contains(hosts, h) {
			continue
		}
		if len(h) > 253 || !hostPattern.MatchString(h) {
			platform.Error(w, 400, h+" is not a host name; use example.com or *.example.com")
			return
		}
		hosts = append(hosts, h)
	}
	res, err := m.DB.Exec(r.Context(), `UPDATE webview_settings SET any_url_role=$1,allowed_hosts=$2,allow_http=$3,probe=$4,version=version+1,updated_at=now() WHERE id=1 AND version=$5`,
		in.AnyURLRole, hosts, in.AllowHTTP, in.Probe, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the embed policy")
		return
	}
	if res.RowsAffected() == 0 {
		platform.Error(w, 409, "The embed policy changed since you opened it; reload and try again")
		return
	}
	platform.Audit(m.DB, r, "webviews.settings.save", "embed policy", "ok")
	m.settings(w, r)
}

// address is where browsers reach a server's published ports: the saved
// address, the endpoint's host, or Core's own host for a local socket.
func (m *Module) address(ctx context.Context, r *http.Request, env environments.Environment) (string, string) {
	var saved string
	if err := m.DB.QueryRow(ctx, `SELECT address FROM webview_addresses WHERE environment_id::text=$1`, env.ID).Scan(&saved); err == nil && saved != "" {
		return saved, "saved"
	}
	host, source := endpointHost(env.Endpoint)
	if source == "core" {
		return requestHost(r), "core"
	}
	return host, source
}

// AddressOf is where browsers reach a server's published ports, "" when it
// is not known.
func (m *Module) AddressOf(ctx context.Context, r *http.Request, environmentID string) string {
	env, _, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return ""
	}
	a, _ := m.address(ctx, r, env)
	return a
}

func (m *Module) apps(w http.ResponseWriter, r *http.Request) {
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	out := Discovery{EnvironmentID: env.ID, Environment: env.Name, Apps: []App{}, Notes: []string{}, States: map[string]ContainerState{}}
	out.Address, out.AddressSource = m.address(r.Context(), r, env)
	if env.Kind == "kubernetes" {
		out.Notes = append(out.Notes, "Kubernetes clusters are not searched; add their Ingress addresses by URL")
		platform.JSON(w, 200, out)
		return
	}
	rows, err := m.Containers(r.Context(), env.ID)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	for _, row := range rows {
		if names, ok := row["Names"].([]any); ok && len(names) > 0 {
			out.States[strings.TrimPrefix(str(names[0]), "/")] = ContainerState{State: str(row["State"]), Health: health(str(row["Status"]))}
		}
	}
	details, err := m.ingress(r.Context())
	if err != nil {
		out.Notes = append(out.Notes, "Some Pangolin routes could not be read: "+err.Error())
	}
	out.Apps = discover(rows, strings.Trim(out.Address, "[]"), ingressHosts(env.ID, details))
	p, err := m.policyFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the embed policy")
		return
	}
	for i := range out.Apps {
		for j := range out.Apps[i].URLs {
			l := &out.Apps[i].URLs[j]
			if u, err := checkURL(l.URL); err != nil {
				l.Blocked = err.Error()
			} else {
				l.Blocked = p.allows(u)
			}
			l.Allowed = l.Blocked == ""
		}
	}
	platform.JSON(w, 200, out)
}

// ingress returns plugins' ingress evidence, cached for two minutes since
// gathering it runs every plugin that contributes some.
func (m *Module) ingress(ctx context.Context) (map[string]string, error) {
	if m.Ingress == nil {
		return nil, nil
	}
	m.ingressMu.Lock()
	defer m.ingressMu.Unlock()
	if time.Since(m.ingressAt) > 2*time.Minute {
		m.ingressData, m.ingressErr = m.Ingress(ctx)
		m.ingressAt = time.Now()
	}
	return m.ingressData, m.ingressErr
}

func (m *Module) saveAddress(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Address string `json:"address"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	env, _, err := m.Environments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	a := strings.ToLower(strings.TrimSpace(in.Address))
	if ip := net.ParseIP(a); ip != nil && strings.Contains(a, ":") {
		a = "[" + ip.String() + "]"
	}
	if a == "" {
		_, err = m.DB.Exec(r.Context(), `DELETE FROM webview_addresses WHERE environment_id=$1`, env.ID)
	} else if len(a) > 253 || !addressPattern.MatchString(a) {
		platform.Error(w, 400, "Use the host name or IP address browsers reach the server at, without a scheme or port, such as nas.home.arpa")
		return
	} else {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO webview_addresses(environment_id,address,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(environment_id) DO UPDATE SET address=$2,updated_by=$3,updated_at=now()`, env.ID, a, platform.CurrentUser(r).ID)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the address")
		return
	}
	platform.Audit(m.DB, r, "webviews.address.save", env.Name, "ok")
	platform.JSON(w, 200, map[string]string{"address": a})
}

// allow takes one of a person's 30 checks a minute.
func (m *Module) allow(user string) bool {
	m.limitMu.Lock()
	defer m.limitMu.Unlock()
	now := time.Now()
	recent := m.limits[user][:0]
	for _, t := range m.limits[user] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 30 {
		m.limits[user] = recent
		return false
	}
	m.limits[user] = append(recent, now)
	return true
}

// Allow counts a page check another module makes for a person, against the
// same limit.
func (m *Module) Allow(user string) bool { return m.allow(user) }

// Look opens an address the way the page check does, for the person making
// r: their embed policy and the address guard apply. The error says why
// the policy refuses it. Callers limit how often they ask.
func (m *Module) Look(r *http.Request, address string) (Probe, error) {
	u, err := checkURL(address)
	if err != nil {
		return Probe{}, err
	}
	p, err := m.policyFor(r)
	if err != nil {
		return Probe{}, errors.New("Could not load the embed policy")
	}
	if why := p.allows(u); why != "" {
		return Probe{}, errors.New(why)
	}
	if !p.Probe {
		return Probe{}, errors.New("The embed policy turns Core's page checks off")
	}
	return m.probe(r.Context(), u, "https://"+r.Host, p), nil
}

func (m *Module) check(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL    string `json:"url"`
		Origin string `json:"origin"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	u, err := checkURL(in.URL)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	p, err := m.policyFor(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the embed policy")
		return
	}
	if why := p.allows(u); why != "" {
		platform.Error(w, 403, why)
		return
	}
	if !p.Probe {
		platform.JSON(w, 200, Probe{Framing: "unknown", Reason: "The embed policy turns Core's page checks off"})
		return
	}
	if !m.allow(platform.CurrentUser(r).ID) {
		platform.Error(w, 429, "Too many page checks; wait a minute")
		return
	}
	origin := in.Origin
	if o, err := url.Parse(origin); err != nil || (o.Scheme != "http" && o.Scheme != "https") || o.Host == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	platform.JSON(w, 200, m.probe(r.Context(), u, origin, p))
}
