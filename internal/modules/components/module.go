// Package components is the Component Catalog of the Automation workspaces:
// scripts, Flows, apps and connection types to reuse. Components shared
// here are approved by an administrator, version by version, before others
// add them. Community components come with WeManageIt and from sources an
// administrator adds (docs/COMPONENT-CATALOG.md).
package components

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE components(id uuid PRIMARY KEY,kind text NOT NULL,name text NOT NULL,description text NOT NULL DEFAULT '',
 approved integer NOT NULL DEFAULT 0,source_workspace uuid,source_item uuid,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),archived_at timestamptz);
CREATE UNIQUE INDEX components_name ON components(kind,lower(name)) WHERE archived_at IS NULL;
CREATE TABLE component_versions(component_id uuid NOT NULL REFERENCES components(id) ON DELETE CASCADE,version integer NOT NULL,
 name text NOT NULL,description text NOT NULL,body jsonb NOT NULL,asks text[] NOT NULL DEFAULT '{}',note text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','approved','sent_back','withdrawn')),
 workspace text NOT NULL,shared_by text NOT NULL,shared_by_id text NOT NULL DEFAULT '',shared_at timestamptz NOT NULL DEFAULT now(),
 reviewed_by text NOT NULL DEFAULT '',reviewed_at timestamptz,review_note text NOT NULL DEFAULT '',PRIMARY KEY(component_id,version));
CREATE UNIQUE INDEX component_versions_waiting ON component_versions(component_id) WHERE state='waiting';
CREATE TABLE component_installs(workspace_id uuid NOT NULL,component text NOT NULL,version text NOT NULL,kind text NOT NULL,item_id uuid NOT NULL,
 item_version integer NOT NULL,installed_by text NOT NULL,installed_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,component));
CREATE TABLE component_sources(id uuid PRIMARY KEY,name text NOT NULL,url text NOT NULL UNIQUE,components jsonb NOT NULL DEFAULT '[]',
 fetched_at timestamptz,error text NOT NULL DEFAULT '',updated_by text NOT NULL,updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('components',1);`

// Builtin is the source of the components that come with WeManageIt.
const Builtin = "builtin"

//go:embed community
var communityFiles embed.FS

const (
	maxIndex      = 32 << 20
	maxComponents = 2000
)

type Module struct {
	DB *pgxpool.Pool
	// API is Core's API, in-process: items are read and saved through it,
	// with the caller's own access.
	API http.Handler
	// HTTP overrides the guarded client sources are fetched with, in tests.
	HTTP    *http.Client
	builtin []Community
}

// Community is a component of a community source, as its index holds it.
type Community struct {
	ID          string `json:"id" yaml:"id"`
	Kind        string `json:"kind" yaml:"kind"`
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Version     string `json:"version" yaml:"version"`
	Body        Body   `json:"body" yaml:"-"`
}

// Card is a component in a list.
type Card struct {
	// ID is a component of this installation, or source.component for one
	// of a community source.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Title is a connection type's; other components go by their name.
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Detail      string   `json:"detail"`
	Version     string   `json:"version"`
	Asks        []string `json:"asks"`
	// SharedBy and Workspace say where a shared version comes from.
	SharedBy  string     `json:"sharedBy,omitempty"`
	Workspace string     `json:"workspace,omitempty"`
	SharedAt  *time.Time `json:"sharedAt,omitempty"`
	Note      string     `json:"note,omitempty"`
	// State is waiting or sent_back, in the list of versions to review.
	State      string `json:"state,omitempty"`
	ReviewedBy string `json:"reviewedBy,omitempty"`
	ReviewNote string `json:"reviewNote,omitempty"`
	Mine       bool   `json:"mine,omitempty"`
	// Source is a community component's source.
	Source string `json:"source,omitempty"`
	// Added is the component in this workspace, if it is there.
	Added *Added `json:"added,omitempty"`
}

// Added is a workspace's copy of a component.
type Added struct {
	ItemID  string `json:"itemId"`
	Version string `json:"version"`
	// Update says that the catalog has another version.
	Update bool `json:"update"`
	// Changed says that the copy was edited since.
	Changed bool `json:"changed"`
}

// Source is where community components come from.
type Source struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	URL        string     `json:"url"`
	Components int        `json:"components"`
	FetchedAt  *time.Time `json:"fetchedAt"`
	Error      string     `json:"error"`
}

// Catalog is what a workspace sees.
type Catalog struct {
	Approved  []Card   `json:"approved"`
	Community []Card   `json:"community"`
	Waiting   []Card   `json:"waiting"`
	Sources   []Source `json:"sources"`
	// Reviewer says whether the caller approves components, and CanAdd
	// whether they add and share them.
	Reviewer bool `json:"reviewer"`
	CanAdd   bool `json:"canAdd"`
}

// Detail is one version of a component.
type Detail struct {
	Card
	Files []File   `json:"files"`
	Fill  []string `json:"fill"`
	// Previous is the approved version, when this one is compared with it.
	Previous        []File `json:"previous,omitempty"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	// Dialect is a SQL script's database, whose connection is chosen when
	// it is added.
	Dialect string `json:"dialect,omitempty"`
}

// ShareInput shares an item of the workspace.
type ShareInput struct {
	Kind        string `json:"kind"`
	ItemID      string `json:"itemId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Note        string `json:"note"`
	// Fill lists what somebody sets after adding it.
	Fill []string `json:"fill"`
}

// AddInput adds a component to the workspace, or updates its copy.
type AddInput struct {
	// Name is the item's; the component's when empty.
	Name string `json:"name"`
	// Version is the one that was read, which must be the current one.
	Version string `json:"version"`
	// Connection is a SQL script's.
	Connection string `json:"connection"`
	// Replace updates a copy that was edited here.
	Replace bool `json:"replace"`
}

// AddResult is the item a component became.
type AddResult struct {
	Kind   string `json:"kind"`
	ItemID string `json:"itemId"`
	Name   string `json:"name"`
}

// ReviewInput approves a version or sends it back.
type ReviewInput struct {
	Version string `json:"version"`
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
}

// SourceInput adds or renames a source.
type SourceInput struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.components.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='components' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	m := &Module{DB: db}
	if m.builtin, err = shipped(); err != nil {
		return nil, err
	}
	return m, tx.Commit(ctx)
}

// shipped reads the community folder: one folder for each component, with
// component.yaml and its script, graph.json, or app files.
func shipped() ([]Community, error) {
	entries, err := communityFiles.ReadDir("community")
	if err != nil {
		return nil, err
	}
	var out []Community
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		c, err := readFolder(path.Join("community", e.Name()))
		if err != nil {
			return nil, fmt.Errorf("community component %s: %w", e.Name(), err)
		}
		out = append(out, c)
	}
	return out, nil
}

func readFolder(dir string) (Community, error) {
	c := Community{ID: path.Base(dir)}
	raw, err := communityFiles.ReadFile(dir + "/component.yaml")
	if err != nil {
		return c, err
	}
	var plain map[string]any
	if err = yaml.Unmarshal(raw, &plain); err != nil {
		return c, err
	}
	// The body's fields stand beside the component's.
	flat, _ := json.Marshal(plain)
	if err = json.Unmarshal(flat, &c); err == nil {
		err = json.Unmarshal(flat, &c.Body)
	}
	if err != nil {
		return c, err
	}
	c.ID = path.Base(dir)
	switch c.Kind {
	case Script:
		entries, _ := communityFiles.ReadDir(dir)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "script.") {
				raw, err = communityFiles.ReadFile(dir + "/" + e.Name())
				c.Body.Script = string(raw)
			}
		}
		if c.Body.Schema == nil {
			c.Body.Schema = actions.InferSchema(c.Body.Runtime, c.Body.Script, nil)
		}
	case Flow:
		raw, err = communityFiles.ReadFile(dir + "/graph.json")
		c.Body.Graph = raw
	case App:
		c.Body.Files, err = appFiles(dir + "/app")
	}
	if err != nil {
		return c, err
	}
	return c, c.check()
}

func appFiles(dir string) (map[string]string, error) {
	out := map[string]string{}
	var walk func(string) error
	walk = func(d string) error {
		entries, err := communityFiles.ReadDir(d)
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := d + "/" + e.Name()
			if e.IsDir() {
				if err = walk(p); err != nil {
					return err
				}
				continue
			}
			raw, err := communityFiles.ReadFile(p)
			if err != nil {
				return err
			}
			out[strings.TrimPrefix(p, dir+"/")] = string(raw)
		}
		return nil
	}
	return out, walk(dir)
}

var (
	communityID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
	communityVersion = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,2}$`)
)

func (c *Community) check() error {
	c.Name, c.Description = strings.TrimSpace(c.Name), strings.TrimSpace(c.Description)
	if !communityID.MatchString(c.ID) || !communityVersion.MatchString(c.Version) {
		return errors.New("an ID is small letters, digits and dashes, and a version such as 1.2")
	}
	if err := checkName(c.Kind, c.Name, c.Description); err != nil {
		return err
	}
	_, err := c.Body.clean(c.Kind)
	return err
}

func checkName(kind, name, description string) error {
	switch {
	case !slices.Contains(kinds, kind):
		return errors.New("A component is a script, flow, app or resource_type")
	case name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsAny(name, "/\n"):
		return errors.New("Use a name of 1–80 characters without a slash")
	case kind == ResourceType && !typeName.MatchString(name):
		return errors.New("Connection types are named with small letters, digits and underscores")
	case description == "" || utf8.RuneCountInString(description) > 500:
		return errors.New("Say what the component does in up to 500 characters")
	}
	return nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces/{id}/components", m.list)
	mux.HandleFunc("POST /api/workspaces/{id}/components", m.share)
	mux.HandleFunc("GET /api/workspaces/{id}/components/{component}", m.get)
	mux.HandleFunc("DELETE /api/workspaces/{id}/components/{component}", m.remove)
	mux.HandleFunc("GET /api/workspaces/{id}/components/{component}/export", m.export)
	mux.HandleFunc("POST /api/workspaces/{id}/components/{component}/add", m.add)
	mux.HandleFunc("POST /api/workspaces/{id}/components/{component}/review", m.review)
	mux.HandleFunc("GET /api/component-sources", m.sources)
	mux.HandleFunc("POST /api/component-sources", m.saveSource)
	mux.HandleFunc("PUT /api/component-sources/{id}", m.saveSource)
	mux.HandleFunc("POST /api/component-sources/{id}/refresh", m.refreshSource)
	mux.HandleFunc("DELETE /api/component-sources/{id}", m.deleteSource)
}

func reviewer(r *http.Request) bool { return workspaces.Caller(r.Context()).Role == "admin" }

// member writes 404 unless the caller belongs to the workspace.
func (m *Module) member(w http.ResponseWriter, r *http.Request) (string, bool) {
	ws := r.PathValue("id")
	if workspaces.CallerRole(r.Context(), m.DB, ws) == "" {
		platform.Error(w, 404, "Workspace not found")
		return "", false
	}
	return ws, true
}

func (m *Module) developer(w http.ResponseWriter, r *http.Request) (string, bool) {
	ws, ok := m.member(w, r)
	return ws, ok && workspaces.RequireDeveloper(w, r, m.DB, ws)
}

// community are all sources with their components.
func (m *Module) community(ctx context.Context) ([]Source, map[string][]Community, error) {
	list := []Source{{ID: Builtin, Name: "Comes With WeManageIt", Components: len(m.builtin)}}
	parts := map[string][]Community{Builtin: m.builtin}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,components,fetched_at,error FROM component_sources ORDER BY lower(name)`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s Source
		var raw []byte
		if err = rows.Scan(&s.ID, &s.Name, &s.URL, &raw, &s.FetchedAt, &s.Error); err != nil {
			return nil, nil, err
		}
		var c []Community
		if err = json.Unmarshal(raw, &c); err != nil {
			return nil, nil, err
		}
		s.Components, parts[s.ID] = len(c), c
		list = append(list, s)
	}
	return list, parts, rows.Err()
}

func (c Community) card(source Source) Card {
	body := c.Body
	asks, _ := body.clean(c.Kind)
	return Card{ID: source.ID + "." + c.ID, Kind: c.Kind, Name: c.Name, Title: title(c.Name, c.Body), Description: c.Description, Detail: c.Body.detail(c.Kind), Version: c.Version, Asks: nonNil(asks), Source: source.Name}
}

func title(name string, b Body) string {
	if b.Title != "" {
		return b.Title
	}
	return name
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// itemTables hold the items components become.
var itemTables = map[string]string{Script: "actions", Flow: "flows", App: "apps", ResourceType: "resource_types"}

// added are a workspace's copies, by component.
func (m *Module) added(ctx context.Context, workspace string) (map[string]Added, error) {
	out := map[string]Added{}
	rows, err := m.DB.Query(ctx, `SELECT i.component,i.item_id::text,i.version,i.item_version<>x.version FROM component_installs i JOIN (
 SELECT 'script' AS kind,id,workspace_id,version FROM actions UNION ALL SELECT 'flow',id,workspace_id,version FROM flows
 UNION ALL SELECT 'app',id,workspace_id,version FROM apps UNION ALL SELECT 'resource_type',id,workspace_id,version FROM resource_types
) x ON x.kind=i.kind AND x.id=i.item_id AND x.workspace_id=i.workspace_id WHERE i.workspace_id::text=$1`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var component string
		var a Added
		if err = rows.Scan(&component, &a.ItemID, &a.Version, &a.Changed); err != nil {
			return nil, err
		}
		out[component] = a
	}
	return out, rows.Err()
}

const versionColumns = `c.id::text,c.kind,v.name,v.description,v.version,v.body,v.asks,v.note,v.state,v.workspace,v.shared_by,v.shared_by_id,v.shared_at,v.reviewed_by,v.review_note`

func scanVersion(row pgx.Row, user string) (Card, Body, error) {
	var c Card
	var b Body
	var version int
	var raw []byte
	var by string
	var at time.Time
	err := row.Scan(&c.ID, &c.Kind, &c.Name, &c.Description, &version, &raw, &c.Asks, &c.Note, &c.State, &c.Workspace, &c.SharedBy, &by, &at, &c.ReviewedBy, &c.ReviewNote)
	if err == nil {
		err = json.Unmarshal(raw, &b)
		c.Version, c.SharedAt, c.Mine, c.Title = fmt.Sprint(version), &at, by != "" && by == user, title(c.Name, b)
		c.Detail, c.Asks = b.detail(c.Kind), nonNil(c.Asks)
	}
	return c, b, err
}

func mark(c *Card, added map[string]Added) {
	if a, ok := added[c.ID]; ok {
		a.Update = a.Version != c.Version
		c.Added = &a
	}
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	ws, ok := m.member(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not load the Component Catalog") }
	u := workspaces.Caller(ctx)
	out := Catalog{Approved: []Card{}, Community: []Card{}, Waiting: []Card{}, Reviewer: reviewer(r), CanAdd: workspaces.CallerDevelops(ctx, m.DB, ws)}
	added, err := m.added(ctx, ws)
	if err != nil {
		fail()
		return
	}
	// The approved version of each component, and each one's newest version
	// while it waits or was sent back.
	rows, err := m.DB.Query(ctx, `SELECT `+versionColumns+` FROM components c JOIN component_versions v ON v.component_id=c.id
 WHERE c.archived_at IS NULL AND (v.version=c.approved OR v.state IN ('waiting','sent_back') AND v.version=(SELECT max(version) FROM component_versions WHERE component_id=c.id))
 ORDER BY lower(v.name),v.version`)
	if err != nil {
		fail()
		return
	}
	defer rows.Close()
	for rows.Next() {
		c, _, err := scanVersion(rows, u.ID)
		if err != nil {
			fail()
			return
		}
		if c.State == "approved" {
			c.State, c.ReviewNote = "", ""
			mark(&c, added)
			out.Approved = append(out.Approved, c)
		} else if c.Mine || out.Reviewer && c.State == "waiting" {
			out.Waiting = append(out.Waiting, c)
		}
	}
	if rows.Err() != nil {
		fail()
		return
	}
	sources, parts, err := m.community(ctx)
	if err != nil {
		fail()
		return
	}
	for i, s := range sources {
		for _, c := range parts[s.ID] {
			card := c.card(s)
			mark(&card, added)
			out.Community = append(out.Community, card)
		}
		if !out.Reviewer {
			sources[i].URL, sources[i].Error = "", ""
		}
	}
	sort.SliceStable(out.Community, func(i, j int) bool {
		return strings.ToLower(out.Community[i].Name) < strings.ToLower(out.Community[j].Name)
	})
	out.Sources = sources
	platform.JSON(w, 200, out)
}

var errNotFound = errors.New("Component not found")

// find is a component the caller may read: approved, community, or a
// version they review or shared. version "" is the current one.
func (m *Module) find(r *http.Request, id, version string) (Card, Body, error) {
	ctx := r.Context()
	if source, key, ok := strings.Cut(id, "."); ok {
		sources, parts, err := m.community(ctx)
		if err != nil {
			return Card{}, Body{}, err
		}
		for _, s := range sources {
			if s.ID != source {
				continue
			}
			for _, c := range parts[source] {
				if c.ID == key && (version == "" || version == c.Version) {
					return c.card(s), c.Body, nil
				}
			}
		}
		return Card{}, Body{}, errNotFound
	}
	u := workspaces.Caller(ctx)
	c, b, err := scanVersion(m.DB.QueryRow(ctx, `SELECT `+versionColumns+` FROM components c JOIN component_versions v ON v.component_id=c.id
 WHERE c.id::text=$1 AND c.archived_at IS NULL AND CASE WHEN $2='' THEN v.version=c.approved ELSE v.version::text=$2 END`, id, version), u.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && c.State != "approved" && !c.Mine && !reviewer(r) {
		return Card{}, Body{}, errNotFound
	}
	return c, b, err
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	ws, ok := m.member(w, r)
	if !ok {
		return
	}
	c, b, err := m.find(r, r.PathValue("component"), r.URL.Query().Get("version"))
	if err != nil {
		platform.Error(w, 404, errNotFound.Error())
		return
	}
	d := Detail{Files: b.files(c.Kind), Fill: nonNil(b.Fill), Dialect: b.Dialect}
	if added, err := m.added(r.Context(), ws); err == nil {
		mark(&c, added)
	}
	if c.State == "waiting" || c.State == "sent_back" {
		if p, pb, err := m.find(r, c.ID, ""); err == nil {
			d.Previous, d.PreviousVersion = pb.files(p.Kind), p.Version
		}
	}
	d.Card = c
	platform.JSON(w, 200, d)
}

// export is a component as a community source's index holds it.
func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.member(w, r); !ok {
		return
	}
	c, b, err := m.find(r, r.PathValue("component"), "")
	if err != nil {
		platform.Error(w, 404, errNotFound.Error())
		return
	}
	id := slug(c.Name)
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+`.component.json"`)
	platform.JSON(w, 200, Community{ID: id, Kind: c.Kind, Name: c.Name, Description: c.Description, Version: c.Version, Body: b})
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(name string) string {
	s := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 50 {
		s = strings.Trim(s[:50], "-")
	}
	if s == "" {
		return "component"
	}
	return s
}

// apiError is an answer of Core's API that is not a success.
type apiError struct {
	status int
	text   string
}

func (e apiError) Error() string { return e.text }

// call runs a request against Core's API as the caller.
func (m *Module) call(ctx context.Context, method, path string, body, out any) error {
	raw := []byte{}
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(platform.WithUser(platform.WithoutDelegation(ctx), workspaces.Caller(ctx)), method, "http://core"+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		return apiError{rec.Code, e.Error}
	}
	if out != nil {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}

func refuse(w http.ResponseWriter, err error) {
	var e apiError
	if errors.As(err, &e) {
		platform.Error(w, e.status, e.text)
		return
	}
	platform.Error(w, 400, err.Error())
}

// item is a workspace's item as its API gives it.
type item struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Version     int             `json:"version"`
	Runtime     string          `json:"runtime"`
	Script      string          `json:"script"`
	Codebase    string          `json:"codebase"`
	Arguments   json.RawMessage `json:"arguments"`
	Settings    map[string]any  `json:"settings"`
	Schema      json.RawMessage `json:"schema"`
	Kind        string          `json:"kind"`
	Graph       json.RawMessage `json:"graph"`
	Definition  json.RawMessage `json:"definition"`
	Framework   string          `json:"framework"`
	Files       map[string]string
	Path        string            `json:"path"`
	Access      string            `json:"access"`
	RunAs       string            `json:"runAs"`
	Tables      []json.RawMessage `json:"tables"`
}

var itemPaths = map[string]string{Script: "/api/actions", Flow: "/api/flows", App: "/api/apps", ResourceType: "/api/resource-types"}

func (m *Module) item(ctx context.Context, workspace, kind, id string) (item, error) {
	var out item
	if kind == ResourceType {
		var list []item
		if err := m.call(ctx, "GET", "/api/resource-types?workspaceId="+url.QueryEscape(workspace), nil, &list); err != nil {
			return out, err
		}
		for _, t := range list {
			if t.ID == id && id != "" {
				return t, nil
			}
		}
		return out, apiError{404, "Connection type not found"}
	}
	base := itemPaths[kind]
	if base == "" {
		return out, errors.New("A component is a script, flow, app or resource_type")
	}
	if err := m.call(ctx, "GET", base+"/"+url.PathEscape(id), nil, &out); err != nil {
		return out, err
	}
	if out.WorkspaceID != workspace {
		return out, apiError{404, "That item is not in this workspace"}
	}
	return out, nil
}

// bodyOf is what a component keeps of an item.
func bodyOf(kind string, i item) (Body, error) {
	b := Body{}
	text := func(k string) string { s, _ := i.Settings[k].(string); return s }
	switch kind {
	case Script:
		if i.Codebase != "" {
			return b, errors.New("A script with an uploaded codebase cannot be a component. Bundle it into one file first.")
		}
		b.Runtime, b.Script, b.Dialect, b.Image, b.Command = i.Runtime, i.Script, text("dialect"), text("image"), text("command")
		env, _ := i.Settings["env"].(map[string]any)
		for name := range env {
			b.Fill = append(b.Fill, "The environment variable "+name)
		}
		if text("inventory") != "" {
			b.Fill = append(b.Fill, "The inventory")
		}
		sort.Strings(b.Fill)
	case Flow:
		b.Graph, b.Definition = i.Graph, i.Definition
	case App:
		b.Framework, b.Files = i.Framework, i.Files
		for _, t := range i.Tables {
			var table struct{ Name, Table string }
			_ = json.Unmarshal(t, &table)
			b.Fill = append(b.Fill, "The table "+table.Name+" ("+table.Table+")")
		}
	case ResourceType:
		b.Title = i.Title
	}
	if kind == Script || kind == ResourceType {
		if len(i.Schema) > 0 && string(i.Schema) != "null" {
			if err := json.Unmarshal(i.Schema, &b.Schema); err != nil {
				return b, err
			}
		}
	}
	return b, nil
}

func (m *Module) share(w http.ResponseWriter, r *http.Request) {
	ws, ok := m.developer(w, r)
	if !ok {
		return
	}
	var in ShareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	i, err := m.item(ctx, ws, in.Kind, in.ItemID)
	if err != nil {
		refuse(w, err)
		return
	}
	if in.Kind == ResourceType {
		in.Name = i.Name
	}
	in.Name, in.Description, in.Note = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.Note)
	if err = checkName(in.Kind, in.Name, in.Description); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if utf8.RuneCountInString(in.Note) > 2000 {
		platform.Error(w, 400, "Keep the note to 2,000 characters")
		return
	}
	body, err := bodyOf(in.Kind, i)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for _, f := range in.Fill {
		if f = strings.TrimSpace(f); f != "" && !slices.Contains(body.Fill, f) {
			if utf8.RuneCountInString(f) > 200 {
				platform.Error(w, 400, "Say in up to 200 characters what there is to set")
				return
			}
			body.Fill = append(body.Fill, f)
		}
	}
	asks, err := body.clean(in.Kind)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if found := body.secret(in.Kind); found != "" {
		platform.Error(w, 400, found)
		return
	}
	var from string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM workspaces WHERE id::text=$1`, ws).Scan(&from)
	u := workspaces.Caller(ctx)
	raw, _ := json.Marshal(body)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "The Component Catalog is unavailable")
		return
	}
	defer tx.Rollback(ctx)
	// The same item, or the same name, is the next version.
	var id, sourceItem string
	var version int
	err = tx.QueryRow(ctx, `SELECT id::text,COALESCE(source_item::text,'') FROM components WHERE kind=$1 AND archived_at IS NULL AND (source_item::text=$2 OR lower(name)=lower($3)) ORDER BY (source_item::text=$2) DESC LIMIT 1 FOR UPDATE`,
		in.Kind, in.ItemID, in.Name).Scan(&id, &sourceItem)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO components(id,kind,name,description,source_workspace,source_item,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			id, in.Kind, in.Name, in.Description, ws, in.ItemID, u.Username)
	case err == nil && sourceItem != in.ItemID && !reviewer(r):
		platform.Error(w, 409, "The catalog has another component named "+in.Name)
		return
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE component_versions SET state='withdrawn' WHERE component_id::text=$1 AND state='waiting'`, id)
	}
	if err == nil {
		err = tx.QueryRow(ctx, `INSERT INTO component_versions(component_id,version,name,description,body,asks,note,workspace,shared_by,shared_by_id)
 SELECT $1,COALESCE(max(version),0)+1,$2,$3,$4,$5,$6,$7,$8,$9 FROM component_versions WHERE component_id::text=$10 RETURNING version`,
			id, in.Name, in.Description, raw, nonNil(asks), in.Note, from, u.Username, u.ID, id).Scan(&version)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not share the component")
		return
	}
	platform.Audit(m.DB, r, "component.share", id, "success")
	c, _, err := m.find(r, id, fmt.Sprint(version))
	if err != nil {
		platform.Error(w, 500, "Could not load the component")
		return
	}
	platform.JSON(w, 201, c)
}

func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.member(w, r); !ok {
		return
	}
	if !reviewer(r) {
		platform.Error(w, 403, "Administrators approve components")
		return
	}
	var in ReviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if !in.Approve && in.Note == "" {
		platform.Error(w, 400, "Say what should change")
		return
	}
	if utf8.RuneCountInString(in.Note) > 2000 {
		platform.Error(w, 400, "Keep the note to 2,000 characters")
		return
	}
	ctx, id := r.Context(), r.PathValue("component")
	state, action := "sent_back", "component.send-back"
	if in.Approve {
		state, action = "approved", "component.approve"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "The Component Catalog is unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE component_versions SET state=$3,reviewed_by=$4,reviewed_at=now(),review_note=$5 WHERE component_id::text=$1 AND version::text=$2 AND state='waiting'`,
		id, in.Version, state, workspaces.Caller(ctx).Username, in.Note)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This version is no longer waiting for a review. Reload the page.")
		return
	}
	if err == nil && in.Approve {
		_, err = tx.Exec(ctx, `UPDATE components c SET approved=v.version,name=v.name,description=v.description,updated_at=now() FROM component_versions v
 WHERE c.id::text=$1 AND v.component_id=c.id AND v.version::text=$2`, id, in.Version)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 409, "Another component of this kind has that name")
		return
	}
	platform.Audit(m.DB, r, action, id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// remove takes a component out of the catalog (administrators), or
// withdraws a version that waits or was sent back (whoever shared it).
// Copies in workspaces stay.
func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.member(w, r); !ok {
		return
	}
	ctx, id, version := r.Context(), r.PathValue("component"), r.URL.Query().Get("version")
	if strings.Contains(id, ".") {
		platform.Error(w, 400, "Community components are removed with their source")
		return
	}
	if version == "" {
		if !reviewer(r) {
			platform.Error(w, 403, "Administrators remove components")
			return
		}
		tag, err := m.DB.Exec(ctx, `UPDATE components SET archived_at=now() WHERE id::text=$1 AND archived_at IS NULL`, id)
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 404, errNotFound.Error())
			return
		}
		platform.Audit(m.DB, r, "component.remove", id, "success")
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE component_versions SET state='withdrawn' WHERE component_id::text=$1 AND version::text=$2 AND state IN ('waiting','sent_back') AND ($3 OR shared_by_id=$4)`,
		id, version, reviewer(r), workspaces.Caller(ctx).ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, errNotFound.Error())
		return
	}
	// A component whose only version was withdrawn is gone, and its name free.
	_, _ = m.DB.Exec(ctx, `UPDATE components c SET archived_at=now() WHERE id::text=$1 AND approved=0 AND NOT EXISTS(SELECT 1 FROM component_versions WHERE component_id=c.id AND state IN ('waiting','sent_back'))`, id)
	platform.Audit(m.DB, r, "component.withdraw", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) add(w http.ResponseWriter, r *http.Request) {
	ws, ok := m.developer(w, r)
	if !ok {
		return
	}
	var in AddInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, id := r.Context(), r.PathValue("component")
	c, b, err := m.find(r, id, "")
	if err != nil {
		platform.Error(w, 404, errNotFound.Error())
		return
	}
	if in.Version != c.Version {
		platform.Error(w, 409, "The catalog has version "+c.Version+" now. Read it before you add it.")
		return
	}
	added, err := m.added(ctx, ws)
	if err != nil {
		platform.Error(w, 500, "Could not load the Component Catalog")
		return
	}
	var now *item
	if a, ok := added[c.ID]; ok {
		if a.Changed && !in.Replace {
			platform.Error(w, 409, "The copy in this workspace was edited since it was added. Updating replaces those changes; its earlier versions stay.")
			return
		}
		i, err := m.item(ctx, ws, c.Kind, a.ItemID)
		if err != nil {
			refuse(w, err)
			return
		}
		now = &i
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = c.Name
	}
	input, err := itemInput(c, b, ws, name, in.Connection, now)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var saved item
	if now != nil {
		err = m.call(ctx, "PUT", itemPaths[c.Kind]+"/"+now.ID, input, &saved)
	} else {
		err = m.call(ctx, "POST", itemPaths[c.Kind], input, &saved)
	}
	if err != nil {
		refuse(w, err)
		return
	}
	if now != nil {
		saved.ID = now.ID
	}
	if saved.Version == 0 {
		if i, err := m.item(ctx, ws, c.Kind, saved.ID); err == nil {
			saved = i
		}
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO component_installs(workspace_id,component,version,kind,item_id,item_version,installed_by) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(workspace_id,component) DO UPDATE SET version=$3,item_id=$5,item_version=$6,installed_by=$7,installed_at=now()`,
		ws, c.ID, c.Version, c.Kind, saved.ID, saved.Version, workspaces.Caller(ctx).Username); err != nil {
		platform.Error(w, 500, "The component was added, but the catalog could not note it")
		return
	}
	platform.Audit(m.DB, r, "component.add", c.ID, "success")
	platform.JSON(w, 200, AddResult{Kind: c.Kind, ItemID: saved.ID, Name: name})
}

// itemInput is the request that saves a component as a workspace's item.
// now is the copy it replaces, which keeps what belongs to the workspace.
func itemInput(c Card, b Body, workspace, name, connection string, now *item) (map[string]any, error) {
	in := map[string]any{"workspaceId": workspace, "name": name, "description": c.Description, "version": 0}
	if now != nil {
		in["name"], in["version"] = now.Name, now.Version
	}
	message := "From the Component Catalog, version " + c.Version
	switch c.Kind {
	case Script:
		settings := map[string]any{}
		arguments := json.RawMessage("{}")
		if now != nil {
			settings, arguments = now.Settings, now.Arguments
		}
		for k, v := range map[string]string{"dialect": b.Dialect, "image": b.Image, "command": b.Command, "connection": connection} {
			if v != "" {
				settings[k] = v
			}
		}
		in["runtime"], in["script"], in["settings"], in["arguments"], in["message"] = b.Runtime, b.Script, settings, arguments, message
		if b.Schema != nil {
			in["schema"] = b.Schema
		}
	case Flow:
		in["note"] = message
		if len(b.Graph) > 0 {
			graph := b.Graph
			if now != nil && len(now.Graph) > 0 {
				var err error
				if graph, err = flows.CarryCredentials(graph, now.Graph); err != nil {
					return nil, err
				}
			}
			in["kind"], in["graph"] = flows.KindGraph, graph
		} else {
			in["definition"] = b.Definition
		}
	case App:
		in["framework"], in["files"] = b.Framework, b.Files
		in["path"], in["access"], in["runAs"] = slug(name)+"-"+platform.ID()[:4], "members", "publisher"
		if now != nil {
			in["path"], in["access"], in["runAs"], in["settings"], in["tables"] = now.Path, now.Access, now.RunAs, now.Settings, now.Tables
		}
	case ResourceType:
		in["title"], in["schema"] = b.Title, b.Schema
	}
	return in, nil
}

func (m *Module) sources(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, _, err := m.community(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the sources")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.URL = strings.TrimSpace(in.Name), strings.TrimSpace(in.URL)
	u, err := url.Parse(in.URL)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 60:
		platform.Error(w, 400, "Use a name of 1–60 characters")
		return
	case err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(in.URL) > 1000:
		platform.Error(w, 400, "Enter the https address of the source's index")
		return
	}
	list, err := m.fetch(r.Context(), in.URL)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(list)
	id := r.PathValue("id")
	action := "component.source.update"
	if id == "" {
		id, action = platform.ID(), "component.source.create"
		_, err = m.DB.Exec(r.Context(), `INSERT INTO component_sources(id,name,url,components,fetched_at,updated_by) VALUES($1,$2,$3,$4,now(),$5)`, id, in.Name, in.URL, raw, platform.CurrentUser(r).Username)
	} else {
		tag, e := m.DB.Exec(r.Context(), `UPDATE component_sources SET name=$2,url=$3,components=$4,fetched_at=now(),error='',updated_by=$5,updated_at=now() WHERE id::text=$1`, id, in.Name, in.URL, raw, platform.CurrentUser(r).Username)
		if err = e; e == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 404, "Source not found")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "That source is in the catalog already")
		return
	}
	platform.Audit(m.DB, r, action, id, "success")
	m.sources(w, r)
}

func (m *Module) refreshSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var address string
	if m.DB.QueryRow(ctx, `SELECT url FROM component_sources WHERE id::text=$1`, id).Scan(&address) != nil {
		platform.Error(w, 404, "Source not found")
		return
	}
	list, err := m.fetch(ctx, address)
	if err != nil {
		// What was fetched before stays usable.
		_, _ = m.DB.Exec(ctx, `UPDATE component_sources SET error=$2 WHERE id::text=$1`, id, err.Error())
		platform.Error(w, 502, err.Error())
		return
	}
	raw, _ := json.Marshal(list)
	if _, err = m.DB.Exec(ctx, `UPDATE component_sources SET components=$2,fetched_at=now(),error='' WHERE id::text=$1`, id, raw); err != nil {
		platform.Error(w, 500, "Could not save the source")
		return
	}
	platform.Audit(m.DB, r, "component.source.refresh", id, "success")
	m.sources(w, r)
}

func (m *Module) deleteSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM component_sources WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Source not found")
		return
	}
	platform.Audit(m.DB, r, "component.source.delete", r.PathValue("id"), "success")
	m.sources(w, r)
}

// fetch reads a source's index. It reaches public addresses only.
func (m *Module) fetch(ctx context.Context, address string) ([]Community, error) {
	client := m.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: netguard.GuardedDialer(false, 10*time.Second).DialContext, TLSHandshakeTimeout: 10 * time.Second},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 || req.URL.Scheme != "https" {
					return errors.New("refused redirect")
				}
				return nil
			}}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("The source could not be reached. Its address must be public.")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("The source answered %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxIndex+1))
	if err != nil || len(raw) > maxIndex {
		return nil, fmt.Errorf("The index is unreadable or larger than %d MiB", maxIndex>>20)
	}
	var doc struct {
		Components []Community `json:"components"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil || len(doc.Components) == 0 {
		return nil, errors.New(`That is no component index: it has {"components": […]}`)
	}
	if len(doc.Components) > maxComponents {
		return nil, fmt.Errorf("A source has at most %d components", maxComponents)
	}
	seen := map[string]bool{}
	for i := range doc.Components {
		c := &doc.Components[i]
		if err = c.check(); err != nil {
			return nil, fmt.Errorf("The component %q cannot be used: %w", c.ID, err)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("The index has %q twice", c.ID)
		}
		seen[c.ID] = true
	}
	return doc.Components, nil
}
