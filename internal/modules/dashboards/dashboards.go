// Package dashboards keeps people's dashboards: boxes (widgets) that show
// any data WeManageIt has, arranged on a grid with a layout for each screen
// width. A dashboard stores only its configuration; every widget reads its
// data as the person looking at it, through the same API and permission
// checks as every other page (see data.go).
package dashboards

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

type Module struct {
	DB *pgxpool.Pool
	// API serves widget data reads in process, with the viewer's
	// credentials and the full authorization chain.
	API http.Handler
}

// Dashboard is one arrangement of widgets.
type Dashboard struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	// Owner is user for a personal dashboard.
	Owner string `json:"owner"`
	// Look holds the theme, accent, density and background.
	Look    json.RawMessage `json:"look"`
	Widgets []Widget        `json:"widgets"`
	Layouts Layouts         `json:"layouts"`
	// Locked dashboards cannot be edited until unlocked; Compact pulls
	// widgets up to fill gaps.
	Locked    bool      `json:"locked"`
	Compact   bool      `json:"compact"`
	Template  string    `json:"template"`
	Position  int       `json:"position"`
	Version   int       `json:"version"`
	CanEdit   bool      `json:"canEdit"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Preferences are a person's default dashboard and start page.
type Preferences struct {
	DefaultDashboardID string `json:"defaultDashboardId"`
	// StartPage is overview or dashboard.
	StartPage string `json:"startPage"`
}

const schema = `CREATE TABLE dashboards(id uuid PRIMARY KEY,
 owner_kind text NOT NULL DEFAULT 'user' CHECK(owner_kind IN ('user','group','organization')),
 owner_user uuid REFERENCES users(id) ON DELETE CASCADE,owner_group uuid,
 name text NOT NULL,slug text NOT NULL,description text NOT NULL DEFAULT '',
 look jsonb NOT NULL DEFAULT '{}',widgets jsonb NOT NULL DEFAULT '[]',layouts jsonb NOT NULL DEFAULT '{}',
 locked boolean NOT NULL DEFAULT false,compact boolean NOT NULL DEFAULT true,template text NOT NULL DEFAULT '',
 position integer NOT NULL DEFAULT 0,version integer NOT NULL DEFAULT 1,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK((owner_kind='user' AND owner_user IS NOT NULL AND owner_group IS NULL) OR (owner_kind='group' AND owner_group IS NOT NULL AND owner_user IS NULL)
  OR (owner_kind='organization' AND owner_user IS NULL AND owner_group IS NULL)));
CREATE UNIQUE INDEX dashboards_slug ON dashboards(owner_kind,COALESCE(owner_user,owner_group,'00000000-0000-0000-0000-000000000000'::uuid),slug);
CREATE INDEX dashboards_user ON dashboards(owner_user,position);
CREATE TABLE dashboard_preferences(user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 default_dashboard_id uuid REFERENCES dashboards(id) ON DELETE SET NULL,
 start_page text NOT NULL DEFAULT 'overview' CHECK(start_page IN ('overview','dashboard')),updated_at timestamptz NOT NULL DEFAULT now());`

var migrations = []string{schema}

func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.dashboards.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='dashboards' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if !applied {
			if _, err = tx.Exec(ctx, sql); err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('dashboards',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/dashboards", m.list)
	mux.HandleFunc("POST /api/dashboards", m.create)
	mux.HandleFunc("GET /api/dashboards/{id}", m.read)
	mux.HandleFunc("PUT /api/dashboards/{id}", m.update)
	mux.HandleFunc("DELETE /api/dashboards/{id}", m.remove)
	mux.HandleFunc("PUT /api/dashboards/order", m.order)
	mux.HandleFunc("GET /api/dashboards/preferences", m.preferences)
	mux.HandleFunc("PUT /api/dashboards/preferences", m.savePreferences)
	mux.HandleFunc("GET /api/dashboards/widgets", m.widgets)
	mux.HandleFunc("GET /api/dashboards/templates", m.templates)
	mux.HandleFunc("GET /api/dashboards/data", m.data)
	mux.HandleFunc("GET /api/dashboards/{id}/data", m.data)
}

const (
	maxDashboards = 100
	maxWidgets    = 150
	maxBytes      = 512 << 10
)

var slugPattern = regexp.MustCompile(`[^a-z0-9]+`)

// slugify makes a link name from a dashboard's name.
func slugify(name string) string {
	s := strings.Trim(slugPattern.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	if s == "" {
		s = "dashboard"
	}
	return s
}

const columns = `id,name,slug,description,owner_kind,look,widgets,layouts,locked,compact,template,position,version,updated_at`

func scan(row pgx.Row) (Dashboard, error) {
	var d Dashboard
	err := row.Scan(&d.ID, &d.Name, &d.Slug, &d.Description, &d.Owner, &d.Look, &d.Widgets, &d.Layouts, &d.Locked, &d.Compact, &d.Template, &d.Position, &d.Version, &d.UpdatedAt)
	if d.Widgets == nil {
		d.Widgets = []Widget{}
	}
	if d.Layouts == nil {
		d.Layouts = Layouts{}
	}
	return d, err
}

// own finds one of the caller's dashboards by ID or link name.
func (m *Module) own(ctx context.Context, user, ref string) (Dashboard, error) {
	field := "slug"
	if uuidish.MatchString(ref) {
		field = "id::text"
	}
	d, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM dashboards WHERE owner_kind='user' AND owner_user::text=$1 AND `+field+`=$2`, user, ref))
	d.CanEdit = err == nil
	return d, err
}

// Summary is a dashboard without its widgets, for lists.
type Summary struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Description string    `json:"description"`
	Owner       string    `json:"owner"`
	Widgets     int       `json:"widgets"`
	Position    int       `json:"position"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,slug,description,owner_kind,jsonb_array_length(widgets),position,version,updated_at FROM dashboards
 WHERE owner_kind='user' AND owner_user::text=$1 ORDER BY position,created_at`, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load dashboards")
		return
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		var s Summary
		if err := rows.Scan(&s.ID, &s.Name, &s.Slug, &s.Description, &s.Owner, &s.Widgets, &s.Position, &s.Version, &s.UpdatedAt); err != nil {
			platform.Error(w, 500, "Could not load dashboards")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) read(w http.ResponseWriter, r *http.Request) {
	d, err := m.own(r.Context(), platform.CurrentUser(r).ID, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	platform.JSON(w, 200, d)
}

// Input is a dashboard as it is saved.
type Input struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Look        json.RawMessage `json:"look"`
	Widgets     []Widget        `json:"widgets"`
	Layouts     Layouts         `json:"layouts"`
	Locked      bool            `json:"locked"`
	Compact     *bool           `json:"compact"`
	Version     int             `json:"version"`
	// Template starts a new dashboard from a template; From copies one of
	// the caller's dashboards. Both are only read on create.
	Template string `json:"template,omitempty"`
	From     string `json:"from,omitempty"`
}

// validate checks and normalizes a dashboard.
func validate(in *Input) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
		return errors.New("Name the dashboard in up to 60 characters")
	}
	in.Description = strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(in.Description) > 240 {
		return errors.New("Describe the dashboard in up to 240 characters")
	}
	if len(in.Look) == 0 || string(in.Look) == "null" {
		in.Look = json.RawMessage(`{}`)
	}
	var look map[string]any
	if len(in.Look) > 8192 || json.Unmarshal(in.Look, &look) != nil || look == nil {
		return errors.New("look must be a JSON object of up to 8 KiB")
	}
	if in.Widgets == nil {
		in.Widgets = []Widget{}
	}
	if len(in.Widgets) > maxWidgets {
		return fmt.Errorf("A dashboard holds up to %d widgets", maxWidgets)
	}
	seen := map[string]bool{}
	for i := range in.Widgets {
		if seen[in.Widgets[i].ID] {
			return errors.New("Each widget needs its own ID")
		}
		seen[in.Widgets[i].ID] = true
		if err := checkWidget(&in.Widgets[i], false); err != nil {
			return err
		}
	}
	if in.Layouts == nil {
		in.Layouts = Layouts{}
	}
	if err := in.Layouts.check(in.Widgets); err != nil {
		return err
	}
	if in.Compact == nil {
		yes := true
		in.Compact = &yes
	}
	b, _ := json.Marshal(in)
	if len(b) > maxBytes {
		return errors.New("A dashboard holds up to 512 KiB of settings")
	}
	return nil
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	if in.Template != "" && in.From != "" {
		platform.Error(w, 400, "Start from a template or from a dashboard, not both")
		return
	}
	if in.Template != "" {
		t, ok := template(in.Template)
		if !ok {
			platform.Error(w, 400, "There is no template "+strconv.Quote(in.Template))
			return
		}
		if strings.TrimSpace(in.Name) == "" {
			in.Name = t.Name
		}
		if in.Description == "" {
			in.Description = t.Description
		}
		in.Widgets, in.Layouts = t.Widgets, t.Layouts
		in.Widgets = Catalog(u.Role).only(in.Widgets)
		in.Layouts = in.Layouts.only(in.Widgets)
	}
	if in.From != "" {
		d, err := m.own(r.Context(), u.ID, in.From)
		if err != nil {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
		if strings.TrimSpace(in.Name) == "" {
			in.Name = d.Name + " (copy)"
		}
		in.Description, in.Look, in.Widgets, in.Layouts, in.Compact = d.Description, d.Look, d.Widgets, d.Layouts, &d.Compact
	}
	if err := validate(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := allowedFor(u.Role, in.Widgets, nil); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not create the dashboard")
		return
	}
	defer tx.Rollback(r.Context())
	// One person's dashboards are created one at a time, so the count and
	// the link names stay right.
	if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext('wmi.dashboards.user:' || $1))`, u.ID); err != nil {
		platform.Error(w, 500, "Could not create the dashboard")
		return
	}
	var count int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM dashboards WHERE owner_kind='user' AND owner_user::text=$1`, u.ID).Scan(&count); err != nil {
		platform.Error(w, 500, "Could not create the dashboard")
		return
	}
	if count >= maxDashboards {
		platform.Error(w, 400, fmt.Sprintf("You can keep up to %d dashboards", maxDashboards))
		return
	}
	slug, err := freeSlug(r.Context(), tx, u.ID, slugify(in.Name), "")
	if err != nil {
		platform.Error(w, 500, "Could not create the dashboard")
		return
	}
	id := platform.ID()
	if _, err := tx.Exec(r.Context(), `INSERT INTO dashboards(id,owner_kind,owner_user,name,slug,description,look,widgets,layouts,locked,compact,template,position,created_by)
 VALUES($1,'user',$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$2)`, id, u.ID, in.Name, slug, in.Description, in.Look, in.Widgets, in.Layouts, in.Locked, *in.Compact, in.Template, count); err != nil {
		platform.Error(w, 500, "Could not create the dashboard")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not create the dashboard")
		return
	}
	d, err := m.own(r.Context(), u.ID, id)
	if err != nil {
		platform.Error(w, 500, "Could not read the new dashboard")
		return
	}
	platform.JSON(w, 201, d)
}

// freeSlug finds an unused link name among the person's dashboards.
func freeSlug(ctx context.Context, tx pgx.Tx, user, base, except string) (string, error) {
	for i := 1; ; i++ {
		slug := base
		if i > 1 {
			slug = base + "-" + strconv.Itoa(i)
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dashboards WHERE owner_kind='user' AND owner_user::text=$1 AND slug=$2 AND id::text<>$3)`, user, slug, except).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return slug, nil
		}
	}
}

// allowedFor refuses widgets the role may not add. Widgets already on the
// dashboard (previous) stay, so a role change does not block saving.
func allowedFor(role string, widgets, previous []Widget) error {
	had := map[string]string{}
	for _, w := range previous {
		had[w.ID] = w.Type
	}
	for _, w := range widgets {
		s, _ := spec(w.Type)
		if had[w.ID] != w.Type && roleRank[role] < roleRank[s.Role] {
			return fmt.Errorf("%s needs the %s role", s.Name, s.Role)
		}
	}
	return nil
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	d, err := m.own(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if in.Template != "" || in.From != "" {
		platform.Error(w, 400, "template and from are only used when creating a dashboard")
		return
	}
	if err := validate(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := allowedFor(u.Role, in.Widgets, d.Widgets); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save the dashboard")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext('wmi.dashboards.user:' || $1))`, u.ID); err != nil {
		platform.Error(w, 500, "Could not save the dashboard")
		return
	}
	slug := d.Slug
	if in.Name != d.Name {
		if slug, err = freeSlug(r.Context(), tx, u.ID, slugify(in.Name), d.ID); err != nil {
			platform.Error(w, 500, "Could not save the dashboard")
			return
		}
	}
	res, err := tx.Exec(r.Context(), `UPDATE dashboards SET name=$3,slug=$4,description=$5,look=$6,widgets=$7,layouts=$8,locked=$9,compact=$10,version=version+1,updated_at=now()
 WHERE id=$1 AND owner_user::text=$2 AND version=$11`, d.ID, u.ID, in.Name, slug, in.Description, in.Look, in.Widgets, in.Layouts, in.Locked, *in.Compact, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the dashboard")
		return
	}
	if res.RowsAffected() == 0 {
		platform.Error(w, 409, "This dashboard changed in another window; reload it and try again")
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save the dashboard")
		return
	}
	d, err = m.own(r.Context(), u.ID, d.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the dashboard")
		return
	}
	platform.JSON(w, 200, d)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	d, err := m.own(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM dashboards WHERE id=$1 AND owner_user::text=$2`, d.ID, u.ID); err != nil {
		platform.Error(w, 500, "Could not delete the dashboard")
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
	if len(in.IDs) > maxDashboards {
		platform.Error(w, 400, fmt.Sprintf("List at most %d dashboards", maxDashboards))
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not reorder the dashboards")
		return
	}
	defer tx.Rollback(r.Context())
	for i, id := range in.IDs {
		res, err := tx.Exec(r.Context(), `UPDATE dashboards SET position=$3 WHERE id::text=$1 AND owner_kind='user' AND owner_user::text=$2`, id, platform.CurrentUser(r).ID, i)
		if err != nil {
			platform.Error(w, 500, "Could not reorder the dashboards")
			return
		}
		if res.RowsAffected() == 0 {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not reorder the dashboards")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) loadPreferences(ctx context.Context, user string) (Preferences, error) {
	p := Preferences{StartPage: "overview"}
	var id *string
	err := m.DB.QueryRow(ctx, `SELECT default_dashboard_id::text,start_page FROM dashboard_preferences WHERE user_id::text=$1`, user).Scan(&id, &p.StartPage)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	if id != nil {
		p.DefaultDashboardID = *id
	}
	return p, err
}

func (m *Module) preferences(w http.ResponseWriter, r *http.Request) {
	p, err := m.loadPreferences(r.Context(), platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load your dashboard preferences")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) savePreferences(w http.ResponseWriter, r *http.Request) {
	var in Preferences
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	if in.StartPage == "" {
		in.StartPage = "overview"
	}
	if in.StartPage != "overview" && in.StartPage != "dashboard" {
		platform.Error(w, 400, "The start page is overview or dashboard")
		return
	}
	var def *string
	if in.DefaultDashboardID != "" {
		d, err := m.own(r.Context(), u.ID, in.DefaultDashboardID)
		if err != nil {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
		def = &d.ID
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO dashboard_preferences(user_id,default_dashboard_id,start_page) VALUES($1,$2,$3)
 ON CONFLICT(user_id) DO UPDATE SET default_dashboard_id=$2,start_page=$3,updated_at=now()`, u.ID, def, in.StartPage); err != nil {
		platform.Error(w, 500, "Could not save your dashboard preferences")
		return
	}
	m.preferences(w, r)
}

// WidgetCatalog is the widgets the caller may add, and their categories.
type WidgetCatalog struct {
	Categories []string `json:"categories"`
	Widgets    []Spec   `json:"widgets"`
}

func (m *Module) widgets(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, WidgetCatalog{Categories: Categories, Widgets: Catalog(platform.CurrentUser(r).Role)})
}

// Template is a starter dashboard.
type Template struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Widgets     []Widget `json:"widgets"`
	Layouts     Layouts  `json:"layouts"`
}

//go:embed templates/*.json
var templateFiles embed.FS

// Templates are the starter dashboards, in the order they are offered.
func Templates() ([]Template, error) {
	out := []Template{}
	for _, key := range []string{"operator-home", "blank"} {
		b, err := templateFiles.ReadFile("templates/" + key + ".json")
		if err != nil {
			return nil, err
		}
		var t Template
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("template %s: %w", key, err)
		}
		t.Key = key
		if t.Widgets == nil {
			t.Widgets = []Widget{}
		}
		if t.Layouts == nil {
			t.Layouts = Layouts{}
		}
		out = append(out, t)
	}
	return out, nil
}

func template(key string) (Template, bool) {
	all, _ := Templates()
	for _, t := range all {
		if t.Key == key {
			return t, true
		}
	}
	return Template{}, false
}

// only keeps the widgets in the catalog.
func (c catalogList) only(widgets []Widget) []Widget {
	out := []Widget{}
	for _, w := range widgets {
		for _, s := range c {
			if s.Type == w.Type {
				out = append(out, w)
				break
			}
		}
	}
	return out
}

type catalogList []Spec

func (m *Module) templates(w http.ResponseWriter, r *http.Request) {
	all, err := Templates()
	if err != nil {
		platform.Error(w, 500, "Could not load the templates")
		return
	}
	role := platform.CurrentUser(r).Role
	for i := range all {
		all[i].Widgets = Catalog(role).only(all[i].Widgets)
		all[i].Layouts = all[i].Layouts.only(all[i].Widgets)
	}
	platform.JSON(w, 200, all)
}
