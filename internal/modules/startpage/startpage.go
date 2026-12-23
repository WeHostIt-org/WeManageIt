// Package startpage serves the Start page: the apps and links a person
// opens every day, with the state of each (docs/START-PAGE.md).
// Administrators keep shared pages and choose who sees each; everyone may
// keep pages of their own. What a page shows of WeManageIt (monitors,
// alerts, changes, backups) is read through Core's own API as the viewer,
// so it never shows more than they may open.
package startpage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

// App is an installed app that wants a tile.
type App struct {
	Name, App, URL, Icon, EnvironmentID, MonitorID string
}

// Module serves the Start page. A nil function leaves its part out.
type Module struct {
	DB *pgxpool.Pool
	// API is Core's API behind its authorization, called as the viewer.
	API http.Handler
	// Apps are the installed apps with a tile.
	Apps func(ctx context.Context) ([]App, error)
	// Look opens a page from Core through the web view guard and says
	// whether it answers and what its icon is.
	Look func(r *http.Request, address string) (Look, error)
	// Allow counts a look against what a person may ask for in a minute.
	Allow func(user string) bool
	// Base is the instance's public address.
	Base func(ctx context.Context) string

	cacheMu sync.Mutex
	cache   map[string]cached

	checkMu  sync.Mutex
	checking map[string]bool
	// reads and misses count the public routes' requests by address.
	reads, misses window
}

// Look is what Core saw at an address.
type Look struct {
	Reachable bool
	Status    int
	Title     string
	Icon      string
	Error     string
}

const schema = `CREATE TABLE start_pages(id uuid PRIMARY KEY,owner_id uuid REFERENCES users(id) ON DELETE CASCADE,
 name text NOT NULL,everyone boolean NOT NULL DEFAULT false,user_ids text[] NOT NULL DEFAULT '{}',group_ids text[] NOT NULL DEFAULT '{}',
 definition jsonb NOT NULL,position integer NOT NULL DEFAULT 0,version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX start_pages_owner ON start_pages(owner_id);
CREATE TABLE start_links(id uuid PRIMARY KEY,page_id uuid NOT NULL REFERENCES start_pages(id) ON DELETE CASCADE,
 name text NOT NULL,digest text NOT NULL UNIQUE,addresses boolean NOT NULL DEFAULT false,
 created_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,seen_at timestamptz);
CREATE INDEX start_links_page ON start_links(page_id);
CREATE TABLE start_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 landing text NOT NULL DEFAULT 'overview' CHECK(landing IN ('overview','start')),own_pages boolean NOT NULL DEFAULT true,
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO start_settings DEFAULT VALUES;
CREATE TABLE start_tenants(scope bigint PRIMARY KEY,definition jsonb NOT NULL,version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());`

var migrations = []string{schema}

// New creates the module's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.startpage.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='startpage' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, sql); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('startpage',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, cache: map[string]cached{}, checking: map[string]bool{}}, tx.Commit(ctx)
}

// Register adds the routes. A wall link's two are public: the token is
// what lets them in.
func (m *Module) Register(mux, public *http.ServeMux) {
	mux.HandleFunc("GET /api/start", m.overview)
	mux.HandleFunc("GET /api/start/discover", m.discover)
	mux.HandleFunc("GET /api/start/search", m.search)
	mux.HandleFunc("POST /api/start/look", m.look)
	mux.HandleFunc("POST /api/start/import", m.importPage)
	mux.HandleFunc("GET /api/start/settings", m.getSettings)
	mux.HandleFunc("PUT /api/start/settings", m.putSettings)
	mux.HandleFunc("POST /api/start/pages", m.create)
	mux.HandleFunc("GET /api/start/pages/{id}", m.get)
	mux.HandleFunc("PUT /api/start/pages/{id}", m.update)
	mux.HandleFunc("DELETE /api/start/pages/{id}", m.remove)
	mux.HandleFunc("GET /api/start/pages/{id}/live", m.live)
	mux.HandleFunc("GET /api/start/pages/{id}/export", m.export)
	mux.HandleFunc("POST /api/start/pages/{id}/check", m.checkLinks)
	mux.HandleFunc("GET /api/start/pages/{id}/links", m.links)
	mux.HandleFunc("POST /api/start/pages/{id}/links", m.addLink)
	mux.HandleFunc("DELETE /api/start/links/{id}", m.removeLink)
	public.HandleFunc("GET /start-links/{token}", m.wall)
	public.HandleFunc("GET /start-links/{token}/live", m.wallLive)
}

// Page is one Start page.
type Page struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Shared pages are kept by administrators; the others belong to one
	// person and only they see them.
	Shared bool `json:"shared"`
	// Everyone, Users and Groups are who a shared page applies to; only
	// administrators read them.
	Everyone   bool       `json:"everyone"`
	Users      []string   `json:"users"`
	Groups     []string   `json:"groups"`
	Position   int        `json:"position"`
	Version    int        `json:"version"`
	CanEdit    bool       `json:"canEdit"`
	UpdatedBy  string     `json:"updatedBy"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	Definition Definition `json:"definition"`
}

// PageInput creates or changes a page.
type PageInput struct {
	Name       string     `json:"name"`
	Shared     bool       `json:"shared"`
	Everyone   bool       `json:"everyone"`
	Users      []string   `json:"users"`
	Groups     []string   `json:"groups"`
	Position   int        `json:"position"`
	Definition Definition `json:"definition"`
	// Version is the version read, so two people do not overwrite each
	// other.
	Version int `json:"version"`
}

// Summary is a page in the list.
type Summary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Shared  bool   `json:"shared"`
	CanEdit bool   `json:"canEdit"`
	Tiles   int    `json:"tiles"`
	Version int    `json:"version"`
}

// Overview is the pages a person has.
type Overview struct {
	Pages []Summary `json:"pages"`
	// OwnPages says whether people may keep pages of their own.
	OwnPages bool `json:"ownPages"`
}

// Settings are the administrator's choices.
type Settings struct {
	// Landing is the page people without a choice of their own open after
	// signing in: overview or start.
	Landing  string `json:"landing"`
	OwnPages bool   `json:"ownPages"`
}

// applies selects the pages person $1 may open; $2 is whether they are an
// administrator. Another person's own page is never among them, not even
// for an administrator.
const applies = `((p.owner_id::text=$1) OR (p.owner_id IS NULL AND ($2 OR p.everyone OR $1=ANY(p.user_ids)
 OR p.group_ids && ARRAY(SELECT group_id::text FROM iam_group_members WHERE user_id::text=$1))))`

const columns = `p.id::text,p.name,p.owner_id IS NULL,p.everyone,p.user_ids,p.group_ids,p.position,p.version,p.updated_by,p.updated_at,p.definition`

func scan(row pgx.Row, u platform.User) (Page, error) {
	var p Page
	err := row.Scan(&p.ID, &p.Name, &p.Shared, &p.Everyone, &p.Users, &p.Groups, &p.Position, &p.Version, &p.UpdatedBy, &p.UpdatedAt, &p.Definition)
	p.CanEdit = !p.Shared || u.Role == "admin"
	if u.Role != "admin" {
		p.Users, p.Groups = []string{}, []string{}
	}
	if p.Definition.Groups == nil {
		p.Definition.Groups = []Group{}
	}
	if p.Definition.Widgets == nil {
		p.Definition.Widgets = []Widget{}
	}
	return p, err
}

func (m *Module) find(ctx context.Context, u platform.User, id string) (Page, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM start_pages p WHERE p.id::text=$3 AND `+applies, u.ID, u.Role == "admin", id), u)
}

// open answers with the page of the path, or 404 for one the person may
// not see. edit also needs the right to change it.
func (m *Module) open(w http.ResponseWriter, r *http.Request, edit bool) (Page, bool) {
	p, err := m.find(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Start page not found")
		return p, false
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the Start page")
		return p, false
	}
	if edit && !p.CanEdit {
		platform.Error(w, 403, "Administrators change shared Start pages")
		return p, false
	}
	return p, true
}

func (m *Module) pages(ctx context.Context, u platform.User) ([]Page, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM start_pages p WHERE `+applies+` ORDER BY p.owner_id IS NOT NULL,p.position,lower(p.name),p.id`, u.ID, u.Role == "admin")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Page, error) { return scan(row, u) })
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT landing,own_pages FROM start_settings`).Scan(&s.Landing, &s.OwnPages)
	return s, err
}

// Landing is the page people without a choice of their own open first.
func (m *Module) Landing(ctx context.Context) string {
	s, err := m.settings(ctx)
	if err != nil {
		return "overview"
	}
	return s.Landing
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	list, err := m.pages(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not load your Start pages")
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Start page settings")
		return
	}
	out := Overview{[]Summary{}, s.OwnPages}
	for _, p := range list {
		n := 0
		for _, g := range p.Definition.Groups {
			n += len(g.Tiles)
		}
		out.Pages = append(out.Pages, Summary{p.ID, p.Name, p.Shared, p.CanEdit, n, p.Version})
	}
	platform.JSON(w, 200, out)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if p, ok := m.open(w, r, false); ok {
		platform.JSON(w, 200, p)
	}
}

const maxOwn, maxShared = 10, 100

// check validates what someone wants to save.
func (m *Module) check(ctx context.Context, in *PageInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return errors.New("Give the page a name")
	}
	if err := checkText("The name", in.Name, 60, false); err != nil {
		return err
	}
	if in.Position < 0 || in.Position > 10000 {
		return errors.New("The position is from 0 to 10,000")
	}
	if !in.Shared {
		in.Everyone, in.Users, in.Groups = false, nil, nil
	}
	if in.Users == nil {
		in.Users = []string{}
	}
	if in.Groups == nil {
		in.Groups = []string{}
	}
	if len(in.Users)+len(in.Groups) > 500 {
		return errors.New("Choose at most 500 people and groups")
	}
	slices.Sort(in.Users)
	slices.Sort(in.Groups)
	in.Users, in.Groups = slices.Compact(in.Users), slices.Compact(in.Groups)
	var users, groups int
	if err := m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM users WHERE id::text=ANY($1)),(SELECT count(*) FROM iam_groups WHERE id::text=ANY($2))`, in.Users, in.Groups).Scan(&users, &groups); err != nil {
		return errors.New("Could not check who the page applies to")
	}
	if users != len(in.Users) || groups != len(in.Groups) {
		return errors.New("Someone the page applies to is no longer there")
	}
	return in.Definition.clean(false)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	var in PageInput
	if platform.Decode(w, r, &in) {
		m.insert(w, r, in)
	}
}

func (m *Module) insert(w http.ResponseWriter, r *http.Request, in PageInput) {
	u := platform.CurrentUser(r)
	if in.Shared && !platform.RequireRole(w, r, "admin") {
		return
	}
	if err := m.check(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var owner *string
	most := maxShared
	if !in.Shared {
		s, err := m.settings(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not load the Start page settings")
			return
		}
		if !s.OwnPages {
			platform.Error(w, 403, "Administrators turned own Start pages off")
			return
		}
		owner, most = &u.ID, maxOwn
	}
	id := platform.ID()
	tag, err := m.DB.Exec(r.Context(), `INSERT INTO start_pages(id,owner_id,name,everyone,user_ids,group_ids,definition,position,updated_by)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9 WHERE (SELECT count(*) FROM start_pages WHERE owner_id IS NOT DISTINCT FROM $2::uuid)<$10`,
		id, owner, in.Name, in.Everyone, in.Users, in.Groups, in.Definition, in.Position, u.Username, most)
	if err != nil {
		platform.Error(w, 500, "Could not save the Start page")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "There are too many Start pages; remove one first")
		return
	}
	platform.Audit(m.DB, r, "start.page.create", id, "success")
	m.answer(w, r, id, 201)
}

func (m *Module) answer(w http.ResponseWriter, r *http.Request, id string, code int) {
	p, err := m.find(r.Context(), platform.CurrentUser(r), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the Start page")
		return
	}
	platform.JSON(w, code, p)
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	p, ok := m.open(w, r, true)
	if !ok {
		return
	}
	var in PageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// A page stays shared or someone's own.
	in.Shared = p.Shared
	if err := m.check(r.Context(), &in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE start_pages SET name=$2,everyone=$3,user_ids=$4,group_ids=$5,definition=$6,position=$7,updated_by=$8,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$9`,
		p.ID, in.Name, in.Everyone, in.Users, in.Groups, in.Definition, in.Position, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the Start page")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The Start page changed since you opened it; load it again")
		return
	}
	platform.Audit(m.DB, r, "start.page.update", p.ID, "success")
	m.answer(w, r, p.ID, 200)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	p, ok := m.open(w, r, true)
	if !ok {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM start_pages WHERE id::text=$1`, p.ID); err != nil {
		platform.Error(w, 500, "Could not remove the Start page")
		return
	}
	platform.Audit(m.DB, r, "start.page.remove", p.ID+" "+p.Name, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	p, ok := m.open(w, r, false)
	if !ok {
		return
	}
	b, err := encode(p.Name, p.Definition)
	if err != nil {
		platform.Error(w, 500, "Could not write the file")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="start-`+strings.Trim(unsafeName.ReplaceAllString(p.Name, "-"), "-")+`.yaml"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

// ImportInput adds a page from an exported file. A shared page starts with
// nobody but administrators seeing it.
type ImportInput struct {
	Text   string `json:"text"`
	Shared bool   `json:"shared"`
}

func (m *Module) importPage(w http.ResponseWriter, r *http.Request) {
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	doc, err := parse(in.Text)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.insert(w, r, PageInput{Name: doc.Name, Shared: in.Shared, Definition: doc.Definition})
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the Start page settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Landing != "overview" && in.Landing != "start" {
		platform.Error(w, 400, "People start on the Overview or the Start page")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE start_settings SET landing=$1,own_pages=$2,updated_by=$3,updated_at=now()`, in.Landing, in.OwnPages, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the Start page settings")
		return
	}
	platform.Audit(m.DB, r, "start.settings.update", in.Landing, "success")
	platform.JSON(w, 200, in)
}

// TenantPage is a tenant's own Start page.
type TenantPage struct {
	Definition Definition `json:"definition"`
	Version    int        `json:"version"`
	UpdatedBy  string     `json:"updatedBy"`
}

// TenantInput changes it.
type TenantInput struct {
	Definition Definition `json:"definition"`
	Version    int        `json:"version"`
}

// ErrChanged is a page someone else changed first.
var ErrChanged = errors.New("The Start page changed since you opened it; load it again")

// Tenant reads tenant t's page; one never saved is empty, at version 0.
func (m *Module) Tenant(ctx context.Context, t int64) (any, error) {
	p := TenantPage{Definition: Definition{Density: "comfortable", Groups: []Group{}, Widgets: []Widget{}}}
	err := m.DB.QueryRow(ctx, `SELECT definition,version,updated_by FROM start_tenants WHERE scope=$1`, t).Scan(&p.Definition, &p.Version, &p.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return p, err
}

// SaveTenant changes tenant t's page. Its error is what the person did
// wrong; failed is set when it is not.
func (m *Module) SaveTenant(ctx context.Context, t int64, raw json.RawMessage, by string) (out any, failed bool, err error) {
	var in TenantInput
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil {
		return nil, false, errors.New("Invalid request body")
	}
	if err = in.Definition.clean(true); err != nil {
		return nil, false, err
	}
	var tag pgconn.CommandTag
	if in.Version == 0 {
		tag, err = m.DB.Exec(ctx, `INSERT INTO start_tenants(scope,definition,updated_by) VALUES($1,$2,$3) ON CONFLICT(scope) DO NOTHING`, t, in.Definition, by)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE start_tenants SET definition=$2,updated_by=$3,version=version+1,updated_at=now() WHERE scope=$1 AND version=$4`, t, in.Definition, by, in.Version)
	}
	if err != nil {
		return nil, true, errors.New("Could not save the Start page")
	}
	if tag.RowsAffected() == 0 {
		return nil, false, ErrChanged
	}
	out, err = m.Tenant(ctx, t)
	return out, err != nil, err
}
