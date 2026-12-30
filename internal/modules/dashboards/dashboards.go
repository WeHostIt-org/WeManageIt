// Package dashboards keeps people's dashboards: boxes (widgets) that show
// any data WeManageIt has, arranged on a grid with a layout for each screen
// width. A dashboard stores only its configuration; every widget reads its
// data as the person looking at it, through the same API and permission
// checks as every other page (see data.go).
//
// Dashboards are personal: the owner (and admins) may do everything with
// them. A dashboard placed in a folder is also visible to, or editable by,
// the people and groups the folder's permissions name (see folders.go).
// Observability panels (obs.* widgets, panels.go) keep a Grafana-shaped
// panel model, and Grafana dashboards import and export (grafana.go).
package dashboards

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
)

type Module struct {
	// Landing is the page people who never chose one open after signing in;
	// nil is the Overview.
	Landing func(ctx context.Context) string
	DB      *pgxpool.Pool
	// API serves widget data reads in process, with the viewer's
	// credentials and the full authorization chain.
	API http.Handler
	// FetchGrafanaCom downloads dashboard id at revision (0: the latest)
	// from grafana.com, through the outbound guard and the external fetch
	// setting. Nil turns importing by gnetId off.
	FetchGrafanaCom func(ctx context.Context, id, revision int) ([]byte, error)
	// Serves says whether Core's edition serves a module (internal/edition);
	// nil serves every module. Widgets that read an absent module's data
	// are not offered and cannot be added (edition.go).
	Serves func(module string) bool
}

// Dashboard is one arrangement of widgets.
type Dashboard struct {
	ID string `json:"id"`
	// UID is the stable identifier kept across export and import (a
	// Grafana dashboard keeps its uid).
	UID         string `json:"uid"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	// Owner is user for a personal dashboard.
	Owner string `json:"owner"`
	// OwnerID is the owning user's ID.
	OwnerID string `json:"ownerId"`
	// FolderID is the folder the dashboard is in; empty for none.
	FolderID string `json:"folderId"`
	// Columns is the grid width of the wide layouts: 12, or 24 for
	// Grafana's grid.
	Columns int `json:"columns"`
	// Look holds the theme, accent, density and background.
	Look    json.RawMessage `json:"look"`
	Widgets []Widget        `json:"widgets"`
	Layouts Layouts         `json:"layouts"`
	// Time holds from, to, timezone, refresh, hidePicker, weekStart,
	// refreshIntervals and fiscalYearStartMonth.
	Time        json.RawMessage `json:"time"`
	Variables   json.RawMessage `json:"variables"`
	Annotations json.RawMessage `json:"annotations"`
	Links       json.RawMessage `json:"links"`
	Tags        []string        `json:"tags"`
	// Provenance says where an imported dashboard came from:
	// {source, uid, id, revision, importedAt, report}.
	Provenance      json.RawMessage `json:"provenance,omitempty"`
	ProvisionedFrom string          `json:"provisionedFrom,omitempty"`
	// KeepColours keeps imported colours instead of the Graphite palette.
	KeepColours bool `json:"keepColours"`
	// Locked dashboards cannot be edited until unlocked; Compact pulls
	// widgets up to fill gaps.
	Locked   bool   `json:"locked"`
	Compact  bool   `json:"compact"`
	Template string `json:"template"`
	Position int    `json:"position"`
	Version  int    `json:"version"`
	// Access is the caller's level: view, edit or admin (owner, admin or
	// folder admin).
	Access    string    `json:"access"`
	CanEdit   bool      `json:"canEdit"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Preferences are a person's default dashboard and start page.
type Preferences struct {
	DefaultDashboardID string `json:"defaultDashboardId"`
	// StartPage is overview, dashboard or start. Someone who never chose has
	// the instance's (Landing).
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

// observabilitySchema (version 2) adds folders, folder permissions, library
// panels, version history and the Grafana-grade dashboard settings.
// Existing dashboards keep 12 columns and no folder.
const observabilitySchema = `CREATE TABLE dashboard_folders(id uuid PRIMARY KEY,uid text NOT NULL UNIQUE,
 parent_id uuid REFERENCES dashboard_folders(id),title text NOT NULL,
 owner_kind text NOT NULL DEFAULT 'user' CHECK(owner_kind IN ('user','organization')),owner_id uuid REFERENCES users(id) ON DELETE SET NULL,
 provisioned_from text,version integer NOT NULL DEFAULT 1,created_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX dashboard_folders_title ON dashboard_folders(COALESCE(parent_id,'00000000-0000-0000-0000-000000000000'::uuid),lower(title));
CREATE TABLE dashboard_folder_permissions(folder_id uuid NOT NULL REFERENCES dashboard_folders(id) ON DELETE CASCADE,
 principal_kind text NOT NULL CHECK(principal_kind IN ('user','group')),principal_id uuid NOT NULL,
 level text NOT NULL CHECK(level IN ('view','edit','admin')),created_by uuid,created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(folder_id,principal_kind,principal_id));
CREATE INDEX dashboard_folder_permissions_principal ON dashboard_folder_permissions(principal_id);
ALTER TABLE dashboards ADD COLUMN uid text,ADD COLUMN folder_id uuid REFERENCES dashboard_folders(id),
 ADD COLUMN columns smallint NOT NULL DEFAULT 12 CHECK(columns IN (12,24)),
 ADD COLUMN time jsonb NOT NULL DEFAULT '{}',ADD COLUMN variables jsonb NOT NULL DEFAULT '[]',
 ADD COLUMN annotations jsonb NOT NULL DEFAULT '[]',ADD COLUMN links jsonb NOT NULL DEFAULT '[]',
 ADD COLUMN tags text[] NOT NULL DEFAULT '{}',ADD COLUMN provenance jsonb,ADD COLUMN provisioned_from text,
 ADD COLUMN keep_colours boolean NOT NULL DEFAULT false;
UPDATE dashboards SET uid=id::text;
ALTER TABLE dashboards ALTER COLUMN uid SET NOT NULL;
CREATE UNIQUE INDEX dashboards_uid ON dashboards(uid);
CREATE INDEX dashboards_folder ON dashboards(folder_id) WHERE folder_id IS NOT NULL;
CREATE TABLE dashboard_library_panels(id uuid PRIMARY KEY,uid text NOT NULL UNIQUE,folder_id uuid REFERENCES dashboard_folders(id),
 name text NOT NULL,type text NOT NULL,model jsonb NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,updated_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX dashboard_library_panels_folder ON dashboard_library_panels(folder_id);
CREATE TABLE dashboard_versions(dashboard_id uuid NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,version integer NOT NULL,
 data jsonb NOT NULL,message text NOT NULL DEFAULT '',created_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(dashboard_id,version));
INSERT INTO dashboard_versions(dashboard_id,version,data,message,created_by,created_at)
 SELECT id,version,jsonb_build_object('name',name,'description',description,'look',look,'widgets',widgets,'layouts',layouts,
  'locked',locked,'compact',compact,'columns',12,'time','{}'::jsonb,'variables','[]'::jsonb,'annotations','[]'::jsonb,
  'links','[]'::jsonb,'tags','[]'::jsonb,'keepColours',false),'Saved before version history',created_by,updated_at FROM dashboards;`

// startSchema (version 4) lets people start on the Start page.
const startSchema = `ALTER TABLE dashboard_preferences DROP CONSTRAINT dashboard_preferences_start_page_check,
 ADD CONSTRAINT dashboard_preferences_start_page_check CHECK(start_page IN ('overview','dashboard','start'));`

var migrations = []string{schema, observabilitySchema, playlistSchema, startSchema, homeSchema}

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
				return nil, fmt.Errorf("dashboards migration %d: %w", i+1, err)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('dashboards',$1)`, i+1); err != nil {
				return nil, err
			}
		}
	}
	return &Module{DB: db}, tx.Commit(ctx)
}

// Register adds the routes, each with its literal pattern. Folders,
// library panels and Grafana import have prefixes of their own so they do
// not overlap the /api/dashboards/{id}/… routes.
func (m *Module) Register(mux *http.ServeMux) {
	m.registerPlaylists(mux)
	mux.HandleFunc("GET /api/dashboards", m.list)
	mux.HandleFunc("POST /api/dashboards", m.create)
	mux.HandleFunc("GET /api/dashboards/{id}", m.read)
	mux.HandleFunc("PUT /api/dashboards/{id}", m.update)
	mux.HandleFunc("DELETE /api/dashboards/{id}", m.remove)
	mux.HandleFunc("PUT /api/dashboards/order", m.order)
	mux.HandleFunc("GET /api/dashboards/preferences", m.preferences)
	mux.HandleFunc("PUT /api/dashboards/preferences", m.savePreferences)
	mux.HandleFunc("GET /api/dashboards/home", m.readHomes)
	mux.HandleFunc("PUT /api/dashboards/home", m.saveHomes)
	mux.HandleFunc("POST /api/dashboards/{id}/reset", m.reset)
	mux.HandleFunc("GET /api/dashboards/widgets", m.widgets)
	mux.HandleFunc("GET /api/dashboards/templates", m.templates)
	mux.HandleFunc("GET /api/dashboards/data", m.data)
	mux.HandleFunc("GET /api/dashboards/{id}/data", m.data)
	mux.HandleFunc("GET /api/dashboards/{id}/versions", m.listVersions)
	mux.HandleFunc("GET /api/dashboards/{id}/versions/{version}", m.readVersion)
	mux.HandleFunc("POST /api/dashboards/{id}/versions/{version}/restore", m.restoreVersion)
	mux.HandleFunc("GET /api/dashboards/{id}/export", m.export)
	mux.HandleFunc("GET /api/dashboard-folders", m.listFolders)
	mux.HandleFunc("POST /api/dashboard-folders", m.createFolder)
	mux.HandleFunc("PUT /api/dashboard-folders/{id}", m.updateFolder)
	mux.HandleFunc("DELETE /api/dashboard-folders/{id}", m.deleteFolder)
	mux.HandleFunc("GET /api/dashboard-folders/{id}/permissions", m.folderPermissions)
	mux.HandleFunc("PUT /api/dashboard-folders/{id}/permissions", m.saveFolderPermissions)
	mux.HandleFunc("GET /api/dashboard-library-panels", m.listLibrary)
	mux.HandleFunc("POST /api/dashboard-library-panels", m.createLibrary)
	mux.HandleFunc("GET /api/dashboard-library-panels/{uid}", m.readLibrary)
	mux.HandleFunc("PUT /api/dashboard-library-panels/{uid}", m.updateLibrary)
	mux.HandleFunc("DELETE /api/dashboard-library-panels/{uid}", m.deleteLibrary)
	mux.HandleFunc("GET /api/dashboard-library-panels/{uid}/connections", m.libraryConnections)
	mux.HandleFunc("POST /api/dashboard-import/grafana", m.importGrafana)
}

const (
	maxDashboards = 100
	maxWidgets    = 150
	// maxWidgets24 is the widget limit of 24-column dashboards, which
	// imported Grafana dashboards use.
	maxWidgets24 = 300
	maxBytes     = 512 << 10
	maxBytes24   = 2 << 20
	maxVersions  = 50
)

var (
	slugPattern = regexp.MustCompile(`[^a-z0-9]+`)
	uidPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	varName     = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
)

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

// newUID makes a short random uid.
func newUID() string { return strings.ReplaceAll(platform.ID(), "-", "")[:14] }

const dashColumns = `id,uid,name,slug,description,owner_kind,COALESCE(owner_user::text,''),COALESCE(folder_id::text,''),columns,look,widgets,layouts,
 time,variables,annotations,links,tags,provenance,COALESCE(provisioned_from,''),keep_colours,locked,compact,template,position,version,updated_at`

func scan(row pgx.Row) (Dashboard, error) {
	var d Dashboard
	var columns int16
	err := row.Scan(&d.ID, &d.UID, &d.Name, &d.Slug, &d.Description, &d.Owner, &d.OwnerID, &d.FolderID, &columns, &d.Look, &d.Widgets, &d.Layouts,
		&d.Time, &d.Variables, &d.Annotations, &d.Links, &d.Tags, &d.Provenance, &d.ProvisionedFrom, &d.KeepColours,
		&d.Locked, &d.Compact, &d.Template, &d.Position, &d.Version, &d.UpdatedAt)
	d.Columns = int(columns)
	if d.Widgets == nil {
		d.Widgets = []Widget{}
	}
	if d.Layouts == nil {
		d.Layouts = Layouts{}
	}
	if d.Tags == nil {
		d.Tags = []string{}
	}
	if string(d.Provenance) == "null" {
		d.Provenance = nil
	}
	return d, err
}

// find loads a dashboard the caller may open, by ID, by the link name of
// one of their own dashboards, or by uid, with the caller's access level.
// It answers pgx.ErrNoRows when there is none or the caller may not see it.
func (m *Module) find(ctx context.Context, u platform.User, ref string) (Dashboard, int, error) {
	var d Dashboard
	var err error
	if uuidish.MatchString(ref) {
		d, err = scan(m.DB.QueryRow(ctx, `SELECT `+dashColumns+` FROM dashboards WHERE id::text=$1`, ref))
	} else {
		d, err = scan(m.DB.QueryRow(ctx, `SELECT `+dashColumns+` FROM dashboards WHERE owner_kind='user' AND owner_user::text=$1 AND slug=$2`, u.ID, ref))
		if errors.Is(err, pgx.ErrNoRows) {
			d, err = scan(m.DB.QueryRow(ctx, `SELECT `+dashColumns+` FROM dashboards WHERE uid=$1`, ref))
		}
	}
	if err != nil {
		return Dashboard{}, levelNone, err
	}
	level := levelNone
	switch {
	case u.Role == "admin", d.Owner == "user" && d.OwnerID == u.ID:
		level = levelAdmin
	case d.FolderID != "":
		levels, err := m.folderLevels(ctx, u)
		if err != nil {
			return Dashboard{}, levelNone, err
		}
		level = levels[d.FolderID]
	}
	if level == levelNone {
		// The home page chosen for someone is theirs to view.
		h, err := m.home(ctx, u.ID)
		if err != nil {
			return Dashboard{}, levelNone, err
		}
		if h != nil && h.DashboardID == d.ID {
			level = levelView
		}
	}
	if level == levelNone {
		return Dashboard{}, levelNone, pgx.ErrNoRows
	}
	d.Access, d.CanEdit = levelNames[level], level >= levelEdit && d.ProvisionedFrom == ""
	return d, level, nil
}

// Summary is a dashboard without its widgets, for lists.
type Summary struct {
	ID   string `json:"id"`
	UID  string `json:"uid"`
	Name string `json:"name"`
	// Slug is the name in the dashboard's link; the uid for one that
	// someone else owns.
	Slug        string    `json:"slug"`
	Description string    `json:"description"`
	Owner       string    `json:"owner"`
	OwnerID     string    `json:"ownerId"`
	FolderID    string    `json:"folderId"`
	Columns     int       `json:"columns"`
	Tags        []string  `json:"tags"`
	Widgets     int       `json:"widgets"`
	Position    int       `json:"position"`
	Version     int       `json:"version"`
	Access      string    `json:"access"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// ProvisionedFrom names the bundle that made it.
	ProvisionedFrom string `json:"provisionedFrom,omitempty"`
}

const summaryColumns = `id,uid,name,slug,description,owner_kind,COALESCE(owner_user::text,''),COALESCE(folder_id::text,''),columns,tags,jsonb_array_length(widgets),position,version,updated_at,COALESCE(provisioned_from,'')`

func scanSummary(row pgx.Row) (Summary, error) {
	var s Summary
	var columns int16
	err := row.Scan(&s.ID, &s.UID, &s.Name, &s.Slug, &s.Description, &s.Owner, &s.OwnerID, &s.FolderID, &columns, &s.Tags, &s.Widgets, &s.Position, &s.Version, &s.UpdatedAt, &s.ProvisionedFrom)
	s.Columns = int(columns)
	if s.Tags == nil {
		s.Tags = []string{}
	}
	return s, err
}

// list answers the caller's own dashboards in their order, then the
// dashboards in folders they may view, by name.
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	levels, err := m.folderLevels(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not load dashboards")
		return
	}
	folders := []string{}
	for id, l := range levels {
		if l >= levelView {
			folders = append(folders, id)
		}
	}
	home, err := m.home(r.Context(), u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load dashboards")
		return
	}
	homeID := ""
	if home != nil {
		homeID = home.DashboardID
	}
	query := `SELECT ` + summaryColumns + ` FROM dashboards WHERE (owner_kind='user' AND owner_user::text=$1) OR folder_id::text=ANY($2) OR id::text=$3
 ORDER BY (owner_kind='user' AND owner_user::text=$1) DESC,CASE WHEN owner_kind='user' AND owner_user::text=$1 THEN position END,lower(name),created_at`
	args := []any{u.ID, folders, homeID}
	if f := r.URL.Query().Get("folderId"); f != "" {
		query = `SELECT ` + summaryColumns + ` FROM dashboards WHERE folder_id::text=$2 AND ((owner_kind='user' AND owner_user::text=$1) OR folder_id::text=ANY($3)) ORDER BY lower(name),created_at`
		args = []any{u.ID, f, folders}
	}
	rows, err := m.DB.Query(r.Context(), query, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load dashboards")
		return
	}
	defer rows.Close()
	out := []Summary{}
	tag := r.URL.Query().Get("tag")
	for rows.Next() {
		s, err := scanSummary(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load dashboards")
			return
		}
		level := levels[s.FolderID]
		if u.Role == "admin" || (s.Owner == "user" && s.OwnerID == u.ID) {
			level = levelAdmin
		}
		if level == levelNone && s.ID == homeID {
			level = levelView
		}
		s.Access = levelNames[level]
		if s.OwnerID != u.ID {
			// Link names are each owner's, so another person's dashboard
			// opens by its uid.
			s.Slug = s.UID
		}
		if tag != "" && !slices.Contains(s.Tags, tag) {
			continue
		}
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load dashboards")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) read(w http.ResponseWriter, r *http.Request) {
	d, _, err := m.find(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	platform.JSON(w, 200, d)
}

// Input is a dashboard as it is saved. On update, the fields added for
// observability (folderId, columns, time, variables, annotations, links,
// tags, keepColours) keep their saved value when they are left out.
type Input struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Look        json.RawMessage `json:"look"`
	Widgets     []Widget        `json:"widgets"`
	Layouts     Layouts         `json:"layouts"`
	Locked      bool            `json:"locked"`
	Compact     *bool           `json:"compact"`
	Version     int             `json:"version"`
	// UID is the stable identifier; empty keeps it (or makes one).
	UID string `json:"uid,omitempty"`
	// FolderID moves the dashboard into a folder; "" takes it out.
	FolderID *string `json:"folderId,omitempty"`
	// Columns is 12 or 24.
	Columns     int             `json:"columns,omitempty"`
	Time        json.RawMessage `json:"time,omitempty"`
	Variables   json.RawMessage `json:"variables,omitempty"`
	Annotations json.RawMessage `json:"annotations,omitempty"`
	Links       json.RawMessage `json:"links,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	KeepColours *bool           `json:"keepColours,omitempty"`
	// Message describes the change in the version history.
	Message string `json:"message,omitempty"`
	// Template starts a new dashboard from a template; From copies a
	// dashboard the caller can view. Both are only read on create.
	Template string `json:"template,omitempty"`
	From     string `json:"from,omitempty"`
}

// inherit fills the fields left out of an update from the saved dashboard.
func (in *Input) inherit(d Dashboard) {
	if in.FolderID == nil {
		in.FolderID = &d.FolderID
	}
	if in.Columns == 0 {
		in.Columns = d.Columns
	}
	if in.Time == nil {
		in.Time = d.Time
	}
	if in.Variables == nil {
		in.Variables = d.Variables
	}
	if in.Annotations == nil {
		in.Annotations = d.Annotations
	}
	if in.Links == nil {
		in.Links = d.Links
	}
	if in.Tags == nil {
		in.Tags = d.Tags
	}
	if in.KeepColours == nil {
		in.KeepColours = &d.KeepColours
	}
	if in.UID == "" {
		in.UID = d.UID
	}
}

func emptyJSON(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

// jsonList checks a JSON array of up to max objects and returns them.
func jsonList(raw json.RawMessage, name string, max int) ([]map[string]any, error) {
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s must be a list of JSON objects", name)
	}
	if len(list) > max {
		return nil, fmt.Errorf("%s holds up to %d entries", name, max)
	}
	for _, it := range list {
		if it == nil {
			return nil, fmt.Errorf("%s must be a list of JSON objects", name)
		}
	}
	return list, nil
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
	if emptyJSON(in.Look) {
		in.Look = json.RawMessage(`{}`)
	}
	var look map[string]any
	if len(in.Look) > 8192 || json.Unmarshal(in.Look, &look) != nil || look == nil {
		return errors.New("look must be a JSON object of up to 8 KiB")
	}
	if err := checkLook(look); err != nil {
		return err
	}
	if in.UID != "" && !uidPattern.MatchString(in.UID) {
		return errors.New("uid holds up to 40 letters, digits, dashes and underscores")
	}
	if in.FolderID != nil && *in.FolderID != "" && !uuidish.MatchString(*in.FolderID) {
		return errors.New("folderId must be a folder's ID")
	}
	if in.Columns == 0 {
		in.Columns = 12
	}
	if in.Columns != 12 && in.Columns != 24 {
		return errors.New("columns is 12 or 24")
	}
	if utf8.RuneCountInString(in.Message) > 240 {
		return errors.New("The version message holds up to 240 characters")
	}
	if err := checkSettings(in); err != nil {
		return err
	}
	if in.Widgets == nil {
		in.Widgets = []Widget{}
	}
	limit := maxWidgets
	if in.Columns == 24 {
		limit = maxWidgets24
	}
	if len(in.Widgets) > limit {
		return fmt.Errorf("A dashboard holds up to %d widgets", limit)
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
	if err := checkRows(in.Widgets); err != nil {
		return err
	}
	if in.Layouts == nil {
		in.Layouts = Layouts{}
	}
	if err := in.Layouts.check(in.Widgets, in.Columns); err != nil {
		return err
	}
	if in.Compact == nil {
		yes := true
		in.Compact = &yes
	}
	if in.KeepColours == nil {
		no := false
		in.KeepColours = &no
	}
	b, _ := json.Marshal(in)
	if in.Columns == 24 && len(b) > maxBytes24 {
		return errors.New("A 24-column dashboard holds up to 2 MiB of settings")
	}
	if in.Columns == 12 && len(b) > maxBytes {
		return errors.New("A dashboard holds up to 512 KiB of settings")
	}
	return nil
}

// checkSettings checks time, variables, annotations, links and tags.
func checkSettings(in *Input) error {
	if emptyJSON(in.Time) {
		in.Time = json.RawMessage(`{}`)
	}
	var t map[string]any
	if len(in.Time) > 4096 || json.Unmarshal(in.Time, &t) != nil || t == nil {
		return errors.New("time must be a JSON object of up to 4 KiB")
	}
	tc := config(t)
	if err := checkQuickRanges(t["quickRanges"]); err != nil {
		return fmt.Errorf("time: %w", err)
	}
	if err := checkAll(tc.allow("from", "to", "timezone", "refresh", "hidePicker", "weekStart", "refreshIntervals", "fiscalYearStartMonth", "nowDelay", "quickRanges"),
		ignore(tc.text("from", 64)), ignore(tc.text("to", 64)), ignore(tc.text("timezone", 64)), ignore(tc.text("refresh", 16)),
		tc.flag("hidePicker"), ignore(tc.text("weekStart", 16)), ignore(tc.list("refreshIntervals", 20)),
		ignore(tc.number("fiscalYearStartMonth", 0, 11, 0)), ignore(tc.text("nowDelay", 16))); err != nil {
		return fmt.Errorf("time: %w", err)
	}
	if emptyJSON(in.Variables) {
		in.Variables = json.RawMessage(`[]`)
	}
	vars, err := jsonList(in.Variables, "variables", 100)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, v := range vars {
		n, _ := v["name"].(string)
		if !varName.MatchString(n) {
			return errors.New("Each variable needs a name of up to 64 letters, digits and underscores")
		}
		if names[n] {
			return fmt.Errorf("Two variables are named %s", n)
		}
		names[n] = true
	}
	if emptyJSON(in.Annotations) {
		in.Annotations = json.RawMessage(`[]`)
	}
	if _, err := jsonList(in.Annotations, "annotations", 50); err != nil {
		return err
	}
	if emptyJSON(in.Links) {
		in.Links = json.RawMessage(`[]`)
	}
	links, err := jsonList(in.Links, "links", 50)
	if err != nil {
		return err
	}
	for _, l := range links {
		if u, ok := l["url"].(string); ok {
			if err := safeLink(u); err != nil {
				return fmt.Errorf("links: %w", err)
			}
		}
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	tags := []string{}
	for _, tag := range in.Tags {
		tag = strings.TrimSpace(tag)
		if !tagPattern.MatchString(tag) {
			return errors.New("tags hold up to 64 characters each")
		}
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	if len(tags) > 50 {
		return errors.New("A dashboard has up to 50 tags")
	}
	in.Tags = tags
	return nil
}

// snapshot is a dashboard's content as kept in its version history.
type snapshot struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Look        json.RawMessage `json:"look"`
	Widgets     []Widget        `json:"widgets"`
	Layouts     Layouts         `json:"layouts"`
	Locked      bool            `json:"locked"`
	Compact     bool            `json:"compact"`
	Columns     int             `json:"columns"`
	Time        json.RawMessage `json:"time"`
	Variables   json.RawMessage `json:"variables"`
	Annotations json.RawMessage `json:"annotations"`
	Links       json.RawMessage `json:"links"`
	Tags        []string        `json:"tags"`
	KeepColours bool            `json:"keepColours"`
}

func snapshotOf(in Input) snapshot {
	return snapshot{Name: in.Name, Description: in.Description, Look: in.Look, Widgets: in.Widgets, Layouts: in.Layouts, Locked: in.Locked,
		Compact: *in.Compact, Columns: in.Columns, Time: in.Time, Variables: in.Variables, Annotations: in.Annotations, Links: in.Links,
		Tags: in.Tags, KeepColours: *in.KeepColours}
}

// writeVersion records a saved dashboard in its history and keeps the last
// 50 versions.
func writeVersion(ctx context.Context, tx pgx.Tx, id string, version int, in Input, user string) error {
	data, err := json.Marshal(snapshotOf(in))
	if err != nil {
		return err
	}
	var by *string
	if uuidish.MatchString(user) {
		by = &user
	}
	if _, err := tx.Exec(ctx, `INSERT INTO dashboard_versions(dashboard_id,version,data,message,created_by) VALUES($1,$2,$3,$4,
 (SELECT id FROM users WHERE id::text=$5)) ON CONFLICT(dashboard_id,version) DO UPDATE SET data=EXCLUDED.data,message=EXCLUDED.message,created_by=EXCLUDED.created_by,created_at=now()`,
		id, version, data, in.Message, by); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM dashboard_versions WHERE dashboard_id=$1 AND version<=$2`, id, version-maxVersions)
	return err
}

// httpError is an error with the status to answer.
type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return e.msg }

func fail(status int, msg string) error { return &httpError{status, msg} }

func answer(w http.ResponseWriter, err error, fallback string) {
	var he *httpError
	if errors.As(err, &he) {
		platform.Error(w, he.status, he.msg)
		return
	}
	platform.Error(w, 500, fallback)
}

func uniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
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
		// What a home page starts from says nothing once it is rearranged.
		if in.Description == "" && t.Key != homeTemplate {
			in.Description = t.Description
		}
		m.startFrom(u.Role, t, &in)
	}
	if in.From != "" {
		d, _, err := m.find(r.Context(), u, in.From)
		if err != nil {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
		if strings.TrimSpace(in.Name) == "" {
			in.Name = d.Name + " (copy)"
			if utf8.RuneCountInString(in.Name) > 60 {
				in.Name = d.Name
			}
		}
		in.Description, in.Tags = d.Description, d.Tags
		m.copyFrom(u.Role, d, &in)
		in.UID = ""
	}
	d, err := m.insert(r.Context(), u, in, nil)
	if err != nil {
		answer(w, err, "Could not create the dashboard")
		return
	}
	platform.JSON(w, 201, d)
}

// insert creates a dashboard owned by u, with its first version.
func (m *Module) insert(ctx context.Context, u platform.User, in Input, provenance json.RawMessage) (Dashboard, error) {
	if err := validate(&in); err != nil {
		return Dashboard{}, fail(400, err.Error())
	}
	if err := allowedFor(u.Role, in.Widgets, nil); err != nil {
		return Dashboard{}, fail(403, err.Error())
	}
	if err := m.servedFor(in.Widgets, nil); err != nil {
		return Dashboard{}, fail(400, err.Error())
	}
	var folder *string
	if in.FolderID != nil && *in.FolderID != "" {
		if err := m.needFolder(ctx, u, *in.FolderID, levelEdit); err != nil {
			return Dashboard{}, err
		}
		folder = in.FolderID
	}
	if err := m.checkLibraryRefs(ctx, in.Widgets); err != nil {
		return Dashboard{}, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	defer tx.Rollback(ctx)
	// One person's dashboards are created one at a time, so the count and
	// the link names stay right.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.dashboards.user:' || $1))`, u.ID); err != nil {
		return Dashboard{}, err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM dashboards WHERE owner_kind='user' AND owner_user::text=$1`, u.ID).Scan(&count); err != nil {
		return Dashboard{}, err
	}
	if count >= maxDashboards {
		return Dashboard{}, fail(400, fmt.Sprintf("You can keep up to %d dashboards", maxDashboards))
	}
	slug, err := freeSlug(ctx, tx, u.ID, slugify(in.Name), "")
	if err != nil {
		return Dashboard{}, err
	}
	id := platform.ID()
	if in.UID == "" {
		in.UID = newUID()
	}
	if len(provenance) == 0 {
		provenance = nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO dashboards(id,owner_kind,owner_user,name,slug,description,look,widgets,layouts,locked,compact,template,position,created_by,
 uid,folder_id,columns,time,variables,annotations,links,tags,keep_colours,provenance)
 VALUES($1,'user',$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$2,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
		id, u.ID, in.Name, slug, in.Description, in.Look, in.Widgets, in.Layouts, in.Locked, *in.Compact, in.Template, count,
		in.UID, folder, in.Columns, in.Time, in.Variables, in.Annotations, in.Links, in.Tags, *in.KeepColours, provenance); err != nil {
		if uniqueViolation(err) {
			return Dashboard{}, fail(409, "Another dashboard has the uid "+strconv.Quote(in.UID))
		}
		return Dashboard{}, err
	}
	if in.Message == "" {
		in.Message = "Created"
	}
	if err := writeVersion(ctx, tx, id, 1, in, u.ID); err != nil {
		return Dashboard{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Dashboard{}, err
	}
	d, _, err := m.find(ctx, u, id)
	return d, err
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
	d, level, err := m.find(r.Context(), u, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if in.Template != "" || in.From != "" {
		platform.Error(w, 400, "template and from are only used when creating a dashboard")
		return
	}
	d, err = m.save(r.Context(), u, d, level, in)
	if err != nil {
		answer(w, err, "Could not save the dashboard")
		return
	}
	platform.JSON(w, 200, d)
}

// save replaces a dashboard's content as u, who has level on it, and
// records the new version.
func (m *Module) save(ctx context.Context, u platform.User, d Dashboard, level int, in Input) (Dashboard, error) {
	if level < levelEdit {
		return Dashboard{}, fail(403, "You may view this dashboard but not change it")
	}
	if d.ProvisionedFrom != "" {
		return Dashboard{}, fail(409, "This dashboard is provisioned from "+d.ProvisionedFrom+"; copy it to make changes")
	}
	in.inherit(d)
	if err := validate(&in); err != nil {
		return Dashboard{}, fail(400, err.Error())
	}
	if err := allowedFor(u.Role, in.Widgets, d.Widgets); err != nil {
		return Dashboard{}, fail(403, err.Error())
	}
	if err := m.servedFor(in.Widgets, d.Widgets); err != nil {
		return Dashboard{}, fail(400, err.Error())
	}
	if *in.FolderID != d.FolderID {
		if level < levelAdmin {
			return Dashboard{}, fail(403, "Only the owner, a folder admin or an administrator can move this dashboard")
		}
		if *in.FolderID != "" {
			if err := m.needFolder(ctx, u, *in.FolderID, levelEdit); err != nil {
				return Dashboard{}, err
			}
		}
	}
	var folder *string
	if *in.FolderID != "" {
		folder = in.FolderID
	}
	if err := m.checkLibraryRefs(ctx, in.Widgets); err != nil {
		return Dashboard{}, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.dashboards.user:' || $1))`, d.OwnerID); err != nil {
		return Dashboard{}, err
	}
	slug := d.Slug
	if in.Name != d.Name {
		if slug, err = freeSlug(ctx, tx, d.OwnerID, slugify(in.Name), d.ID); err != nil {
			return Dashboard{}, err
		}
	}
	var version int
	err = tx.QueryRow(ctx, `UPDATE dashboards SET name=$2,slug=$3,description=$4,look=$5,widgets=$6,layouts=$7,locked=$8,compact=$9,
 uid=$11,folder_id=$12,columns=$13,time=$14,variables=$15,annotations=$16,links=$17,tags=$18,keep_colours=$19,version=version+1,updated_at=now()
 WHERE id=$1 AND version=$10 RETURNING version`, d.ID, in.Name, slug, in.Description, in.Look, in.Widgets, in.Layouts, in.Locked, *in.Compact, in.Version,
		in.UID, folder, in.Columns, in.Time, in.Variables, in.Annotations, in.Links, in.Tags, *in.KeepColours).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, fail(409, "This dashboard changed in another window; reload it and try again")
	}
	if err != nil {
		if uniqueViolation(err) {
			return Dashboard{}, fail(409, "Another dashboard has the uid "+strconv.Quote(in.UID))
		}
		return Dashboard{}, err
	}
	if err := writeVersion(ctx, tx, d.ID, version, in, u.ID); err != nil {
		return Dashboard{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Dashboard{}, err
	}
	d, _, err = m.find(ctx, u, d.ID)
	return d, err
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	d, level, err := m.find(r.Context(), u, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if level < levelAdmin {
		platform.Error(w, 403, "Only the owner, a folder admin or an administrator can delete this dashboard")
		return
	}
	if d.ProvisionedFrom != "" {
		platform.Error(w, 409, "This dashboard is provisioned from "+d.ProvisionedFrom+"; remove it there")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM dashboards WHERE id=$1`, d.ID); err != nil {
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

// loadPreferences reads a person's own choice, and whether they made one.
func (m *Module) loadPreferences(ctx context.Context, user string) (Preferences, bool, error) {
	p := Preferences{StartPage: "overview"}
	var id *string
	err := m.DB.QueryRow(ctx, `SELECT default_dashboard_id::text,start_page FROM dashboard_preferences WHERE user_id::text=$1`, user).Scan(&id, &p.StartPage)
	chose := err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
		if m.Landing != nil {
			p.StartPage = m.Landing(ctx)
		}
	}
	if id != nil {
		p.DefaultDashboardID = *id
	}
	return p, chose, err
}

func (m *Module) preferences(w http.ResponseWriter, r *http.Request) {
	p, err := m.preferencesOf(r.Context(), platform.CurrentUser(r))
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
	if in.StartPage != "overview" && in.StartPage != "dashboard" && in.StartPage != "start" {
		platform.Error(w, 400, "The start page is overview, dashboard or start")
		return
	}
	if u.Role != "admin" {
		if p, err := m.preferencesOf(r.Context(), u); err == nil && !p.OwnHome {
			platform.Error(w, 403, "An administrator chose the home page for everyone")
			return
		}
	}
	var def *string
	if in.DefaultDashboardID != "" {
		d, _, err := m.find(r.Context(), u, in.DefaultDashboardID)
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
	platform.JSON(w, 200, WidgetCatalog{Categories: Categories, Widgets: m.catalog(platform.CurrentUser(r).Role)})
}

// Template is a starter dashboard.
type Template struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Widgets     []Widget `json:"widgets"`
	Layouts     Layouts  `json:"layouts"`
	// Time and Variables, when set, are the new dashboard's time range and
	// variables (observability templates).
	Time      json.RawMessage `json:"time,omitempty"`
	Variables json.RawMessage `json:"variables,omitempty"`
}

//go:embed templates/*.json
var templateFiles embed.FS

// Templates are the starter dashboards, in the order they are offered.
func Templates() ([]Template, error) {
	out := []Template{}
	for _, key := range []string{"overview", "operator-home", "flow-insights", "postgres", "valkey", "crowdsec", "host-health", "docker-host", "game-host", "small-business", "blank"} {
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
		all[i].Widgets = m.catalog(role).only(all[i].Widgets)
		all[i].Layouts = all[i].Layouts.only(all[i].Widgets)
	}
	platform.JSON(w, 200, all)
}
