package incidents

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// viewer is what the visibility rules need to know about the person
// making a request (§7.1).
type viewer struct {
	user       platform.User
	reach      platform.Reach
	everything bool
	teams      map[string]bool // IAM groups they belong to
	manages    map[string]bool // IAM groups they manage
	workspaces map[string]bool // Automation workspaces they belong to
	manager    bool            // Incident management right
	tenant     bool            // inside a tenant
}

func (m *Module) viewerOf(r *http.Request) viewer {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	v := viewer{user: u, reach: platform.Reaching(r, "read"), teams: map[string]bool{}, manages: map[string]bool{}, workspaces: map[string]bool{}}
	v.everything = platform.Everything(v.reach)
	if u.Role == "admin" {
		v.manager = true
		return v
	}
	if inTenant(ctx) {
		// A tenant has no teams or workspaces: every member reads its
		// incidents, Operators act on them, Owners and Admins manage them.
		v.tenant, v.manager = true, tenant.Manages(ctx, u.Role)
		return v
	}
	if rows, err := m.DB.Query(ctx, `SELECT g.id::text,$1::uuid=ANY(g.managers) FROM iam_groups g WHERE g.everyone OR EXISTS(SELECT 1 FROM iam_group_members x WHERE x.group_id=g.id AND x.user_id=$1::uuid)
 UNION SELECT g.id::text,true FROM iam_groups g WHERE $1::uuid=ANY(g.managers)`, u.ID); err == nil {
		for rows.Next() {
			var id string
			var manages bool
			if rows.Scan(&id, &manages) == nil {
				v.teams[id] = true
				if manages {
					v.manages[id] = true
				}
			}
		}
		rows.Close()
	}
	if rows, err := m.DB.Query(ctx, `SELECT workspace_id::text FROM workspace_members WHERE user_id::text=$1`, u.ID); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				v.workspaces[id] = true
			}
		}
		rows.Close()
	}
	if m.HasRight != nil {
		v.manager = m.HasRight(ctx, u.ID, ManageRight)
	}
	return v
}

func (v viewer) admin() bool { return v.user.Role == "admin" }

// teamsOf are the IAM groups that own an incident: its escalation
// policy's team.
func (m *Module) teamsOf(ctx context.Context, list []*Incident) map[string][]string {
	out := map[string][]string{}
	ids := []string{}
	for _, i := range list {
		ids = append(ids, i.ID)
	}
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,p.team_id::text FROM incidents i JOIN escalation_policies p ON p.id=i.escalation_policy_id WHERE i.id::text=ANY($1) AND p.team_id IS NOT NULL`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, team string
		if rows.Scan(&id, &team) == nil {
			out[id] = append(out[id], team)
		}
	}
	return out
}

// readable reports whether every resource an incident names passes the
// viewer's reach. Workspace items need membership of their workspace.
func (v viewer) readable(i *Incident) bool {
	if i.WorkspaceID != "" && !v.workspaces[i.WorkspaceID] {
		return false
	}
	if len(i.Resources) == 0 {
		return v.everything || v.tenant
	}
	for _, r := range i.Resources {
		switch r.Kind {
		case "workspace_item":
			if i.WorkspaceID == "" || !v.workspaces[i.WorkspaceID] {
				return false
			}
		case "container":
			if r.EnvironmentID != "" && !v.reach("server", r.EnvironmentID) {
				return false
			}
		case "asset":
			// Inventory assets are guarded by their underlying resource,
			// which the incident names too.
		default:
			if !v.reach(r.Kind, r.ID) {
				return false
			}
		}
	}
	return true
}

func (v viewer) responder(i *Incident) bool {
	return slices.ContainsFunc(i.Responders, func(p Responder) bool { return p.UserID == v.user.ID })
}

// filter keeps the incidents the viewer may read and fills in Can.
func (m *Module) filter(r *http.Request, v viewer, list []*Incident) []*Incident {
	teams := m.teamsOf(r.Context(), list)
	out := []*Incident{}
	for _, i := range list {
		team, manages := false, false
		for _, t := range teams[i.ID] {
			team = team || v.teams[t]
			manages = manages || v.manages[t]
		}
		if !(v.admin() || v.responder(i) || team || v.readable(i)) {
			continue
		}
		i.Can = v.can(i, manages)
		out = append(out, i)
	}
	return out
}

// can lists what the viewer may do on a readable incident (§7.2).
func (v viewer) can(i *Incident, manages bool) []string {
	operator := v.user.Role == "operator" || v.admin()
	act := operator || v.responder(i) || manages || v.manager
	out := []string{}
	if act {
		out = append(out, "acknowledge", "resolve", "edit", "note", "review")
	}
	if operator || manages || v.manager {
		out = append(out, "merge", "statuspage")
	}
	if v.manager {
		out = append(out, "manage")
	}
	return out
}

func has(list []string, s string) bool { return slices.Contains(list, s) }

// load reads one incident the viewer may read, or answers 404.
func (m *Module) load(w http.ResponseWriter, r *http.Request) (*Incident, viewer, bool) {
	v := m.viewerOf(r)
	i, err := m.byRef(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		if err == errNotFound {
			platform.Error(w, 404, "Incident not found")
		} else {
			platform.Error(w, 500, "Could not load the incident")
		}
		return nil, v, false
	}
	list := m.filter(r, v, []*Incident{&i})
	if len(list) == 0 {
		platform.Error(w, 404, "Incident not found")
		return nil, v, false
	}
	return list[0], v, true
}

// loadFor reads an incident the viewer may do something on.
func (m *Module) loadFor(w http.ResponseWriter, r *http.Request, what string) (*Incident, viewer, bool) {
	i, v, ok := m.load(w, r)
	if !ok {
		return nil, v, false
	}
	if !has(i.Can, what) {
		platform.Error(w, 403, "You may not "+strings.ReplaceAll(what, "statuspage", "link a status page to")+" this incident")
		return nil, v, false
	}
	return i, v, true
}

// Visible reports which of these incidents the person making r may read,
// for search and other modules that list incidents.
func (m *Module) Visible(r *http.Request, ids []string) map[string]bool {
	r = r.WithContext(own(r.Context()))
	out := map[string]bool{}
	list := []*Incident{}
	for _, id := range ids {
		i, err := m.byRef(r.Context(), m.DB, id)
		if err == nil {
			list = append(list, &i)
		}
	}
	for _, i := range m.filter(r, m.viewerOf(r), list) {
		out[i.ID] = true
	}
	return out
}
