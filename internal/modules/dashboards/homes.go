package dashboards

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// homeSchema (version 5) adds the home page administrators choose: a
// dashboard for everyone (group_id NULL), others for the members of a
// group, and whether people may choose a home page of their own.
const homeSchema = `CREATE TABLE dashboard_homes(id bigserial PRIMARY KEY,group_id uuid UNIQUE,
 dashboard_id uuid NOT NULL REFERENCES dashboards(id) ON DELETE CASCADE,position integer NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX dashboard_homes_everyone ON dashboard_homes((true)) WHERE group_id IS NULL;
CREATE INDEX dashboard_homes_dashboard ON dashboard_homes(dashboard_id);
CREATE TABLE dashboard_home_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 own_pages boolean NOT NULL DEFAULT true,updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO dashboard_home_settings DEFAULT VALUES;`

const maxHomeGroups = 50

// Home is the home page an administrator chose for the caller.
type Home struct {
	DashboardID string `json:"dashboardId"`
	Name        string `json:"name"`
}

// PreferencesView is a person's preferences, with the home page an
// administrator chose for them.
type PreferencesView struct {
	Preferences
	// Home is absent when no administrator chose one.
	Home *Home `json:"home,omitempty"`
	// OwnHome is false when everyone keeps the administrator's home page;
	// administrators themselves always choose.
	OwnHome bool `json:"ownHome"`
}

// HomeGroup is the home page of a group's members. Group and Dashboard are
// their names, set when read.
type HomeGroup struct {
	GroupID     string `json:"groupId"`
	Group       string `json:"group,omitempty"`
	DashboardID string `json:"dashboardId"`
	Dashboard   string `json:"dashboard,omitempty"`
	// Members counts the group's people, set when read.
	Members int `json:"members,omitempty"`
}

// HomeSettings are the home pages people have until they choose their own.
type HomeSettings struct {
	// Everyone is a dashboard's ID; empty leaves people on the start page
	// the Start page settings name.
	Everyone string `json:"everyone"`
	// EveryoneName is that dashboard's name, set when read.
	EveryoneName string `json:"everyoneName,omitempty"`
	// Groups go before Everyone; someone in several gets the first.
	Groups []HomeGroup `json:"groups"`
	// OwnPages lets people choose a home page of their own.
	OwnPages bool `json:"ownPages"`
}

// home is the home page chosen for a person, or nil.
func (m *Module) home(ctx context.Context, user string) (*Home, error) {
	groups, err := m.groupsOf(ctx, user)
	if err != nil {
		return nil, err
	}
	if groups == nil {
		groups = []string{}
	}
	var h Home
	err = m.DB.QueryRow(ctx, `SELECT d.id::text,d.name FROM dashboard_homes h JOIN dashboards d ON d.id=h.dashboard_id
 WHERE h.group_id IS NULL OR h.group_id::text=ANY($1) ORDER BY h.group_id IS NULL,h.position,h.id LIMIT 1`, groups).Scan(&h.DashboardID, &h.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

func (m *Module) ownPages(ctx context.Context) (bool, error) {
	var own bool
	err := m.DB.QueryRow(ctx, `SELECT own_pages FROM dashboard_home_settings`).Scan(&own)
	return own, err
}

// preferencesOf is what a person's preferences come to: their own choice,
// else the home page chosen for them, else the instance's start page.
func (m *Module) preferencesOf(ctx context.Context, u platform.User) (PreferencesView, error) {
	p, chose, err := m.loadPreferences(ctx, u.ID)
	if err != nil {
		return PreferencesView{}, err
	}
	out := PreferencesView{Preferences: p, OwnHome: true}
	if out.Home, err = m.home(ctx, u.ID); err != nil || out.Home == nil {
		return out, err
	}
	if u.Role != "admin" {
		if out.OwnHome, err = m.ownPages(ctx); err != nil {
			return out, err
		}
	}
	switch {
	case !chose || !out.OwnHome:
		out.Preferences = Preferences{DefaultDashboardID: out.Home.DashboardID, StartPage: "dashboard"}
	case out.DefaultDashboardID == "":
		// They start on a dashboard they have since deleted, or never named.
		out.DefaultDashboardID = out.Home.DashboardID
	}
	return out, nil
}

func (m *Module) homeSettings(ctx context.Context) (HomeSettings, error) {
	out := HomeSettings{Groups: []HomeGroup{}}
	var err error
	if out.OwnPages, err = m.ownPages(ctx); err != nil {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(h.group_id::text,''),d.id::text,d.name FROM dashboard_homes h JOIN dashboards d ON d.id=h.dashboard_id ORDER BY h.position,h.id`)
	if err != nil {
		return out, err
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (HomeGroup, error) {
		var g HomeGroup
		return g, r.Scan(&g.GroupID, &g.DashboardID, &g.Dashboard)
	})
	if err != nil {
		return out, err
	}
	names := map[string]HomeGroup{}
	var present bool
	if err = m.DB.QueryRow(ctx, `SELECT to_regclass('iam_groups') IS NOT NULL`).Scan(&present); err != nil {
		return out, err
	}
	if present {
		rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.name,CASE WHEN g.everyone THEN (SELECT count(*) FROM users) ELSE count(x.user_id) END
 FROM iam_groups g LEFT JOIN iam_group_members x ON x.group_id=g.id GROUP BY g.id,g.name,g.everyone`)
		if err != nil {
			return out, err
		}
		groups, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (HomeGroup, error) {
			var g HomeGroup
			return g, r.Scan(&g.GroupID, &g.Group, &g.Members)
		})
		if err != nil {
			return out, err
		}
		for _, g := range groups {
			names[g.GroupID] = g
		}
	}
	for _, g := range all {
		if g.GroupID == "" {
			out.Everyone, out.EveryoneName = g.DashboardID, g.Dashboard
			continue
		}
		// A group that was deleted has nobody to choose for.
		if n, ok := names[g.GroupID]; ok {
			g.Group, g.Members = n.Group, n.Members
			out.Groups = append(out.Groups, g)
		}
	}
	return out, nil
}

func (m *Module) readHomes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.homeSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the home pages")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveHomes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in HomeSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Groups) > maxHomeGroups {
		platform.Error(w, 400, "Choose a home page for up to "+strconv.Itoa(maxHomeGroups)+" groups")
		return
	}
	u, ctx := platform.CurrentUser(r), r.Context()
	homes, seen := []HomeGroup{}, []string{}
	if in.Everyone != "" {
		homes = append(homes, HomeGroup{DashboardID: in.Everyone})
	}
	for _, g := range in.Groups {
		if !uuidish.MatchString(g.GroupID) || slices.Contains(seen, g.GroupID) {
			platform.Error(w, 400, "Name each group once")
			return
		}
		seen = append(seen, g.GroupID)
		homes = append(homes, g)
	}
	for i := range homes {
		d, _, err := m.find(ctx, u, homes[i].DashboardID)
		if err != nil {
			platform.Error(w, 404, "Dashboard not found")
			return
		}
		homes[i].DashboardID = d.ID
	}
	if len(seen) > 0 {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM iam_groups WHERE id::text=ANY($1)`, seen).Scan(&n); err != nil || n != len(seen) {
			platform.Error(w, 404, "Group not found")
			return
		}
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE dashboard_home_settings SET own_pages=$1,updated_by=$2,updated_at=now()`, in.OwnPages, u.Username); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM dashboard_homes`); err != nil {
			return err
		}
		for i, h := range homes {
			var group *string
			if h.GroupID != "" {
				group = &h.GroupID
			}
			if _, err := tx.Exec(ctx, `INSERT INTO dashboard_homes(group_id,dashboard_id,position) VALUES($1,$2,$3)`, group, h.DashboardID, i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		platform.Error(w, 500, "Could not save the home pages")
		return
	}
	platform.Audit(m.DB, r, "dashboards.home.update", strconv.Itoa(len(homes)), "success")
	m.readHomes(w, r)
}

// startFrom fills a dashboard's content from a template, keeping the
// widgets the person may add.
func (m *Module) startFrom(role string, t Template, in *Input) {
	in.Widgets, in.Layouts = m.allowed(role, t.Widgets, t.Layouts)
	if len(t.Time) > 0 {
		in.Time = t.Time
	}
	if len(t.Variables) > 0 {
		in.Variables = t.Variables
	}
}

// copyFrom fills a dashboard's content from another, keeping the widgets
// the person may add.
func (m *Module) copyFrom(role string, d Dashboard, in *Input) {
	in.Widgets, in.Layouts = m.allowed(role, d.Widgets, d.Layouts)
	in.Look, in.Compact, in.Columns, in.Time, in.Variables = d.Look, &d.Compact, d.Columns, d.Time, d.Variables
	in.Annotations, in.Links, in.KeepColours = d.Annotations, d.Links, &d.KeepColours
}

// allowed keeps the widgets the role may add in this edition, and their
// places. A widget kind that is not in the catalog is left for validate.
func (m *Module) allowed(role string, widgets []Widget, layouts Layouts) ([]Widget, Layouts) {
	may := func(kind string) bool {
		s, ok := spec(kind)
		return !ok || (roleRank[role] >= roleRank[s.Role] && m.widgetServed(s))
	}
	out := []Widget{}
	for _, w := range widgets {
		if !may(w.Type) {
			continue
		}
		kids, err := w.children()
		if err == nil && slices.ContainsFunc(kids, func(k Widget) bool { return !may(k.Type) }) {
			continue
		}
		out = append(out, w)
	}
	return out, layouts.only(out)
}

// reset puts a dashboard back to the home page chosen for its owner, or to
// what Overview shows when none is. It is saved as a new version, so the
// one before can be restored.
func (m *Module) reset(w http.ResponseWriter, r *http.Request) {
	u, ctx := platform.CurrentUser(r), r.Context()
	d, level, err := m.find(ctx, u, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if d.OwnerID != u.ID || d.FolderID != "" {
		platform.Error(w, 403, "Only a dashboard of your own can go back to the default")
		return
	}
	h, err := m.home(ctx, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the default home page")
		return
	}
	in := Input{Name: d.Name, Description: d.Description, Look: d.Look, Compact: &d.Compact, Version: d.Version, Tags: d.Tags, Message: "Reset to the default"}
	if h != nil && h.DashboardID == d.ID {
		platform.Error(w, 409, "This dashboard is the default itself")
		return
	}
	if h != nil {
		from, _, err := m.find(ctx, u, h.DashboardID)
		if err != nil {
			platform.Error(w, 500, "Could not load the default home page")
			return
		}
		m.copyFrom(u.Role, from, &in)
	} else if t, ok := template(homeTemplate); ok {
		m.startFrom(u.Role, t, &in)
	}
	d, err = m.save(ctx, u, d, level, in)
	if err != nil {
		answer(w, err, "Could not reset the dashboard")
		return
	}
	platform.JSON(w, 200, d)
}

// homeTemplate shows what Overview shows.
const homeTemplate = "overview"
