package settings

import (
	"encoding/json"
	"net/http"

	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// SectionPolicies are the administrator's settings for hiding sections.
type SectionPolicies struct {
	Policies []sections.Policy `json:"policies"`
}

// SectionPolicyInput sets sections for one target: the instance, a group
// or a person. Each mode is shown, hidden or choice.
type SectionPolicyInput struct {
	Scope   string            `json:"scope"`
	ScopeID string            `json:"scopeId"`
	Modes   map[string]string `json:"modes"`
}

func (m *Module) registerSections(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me/sections", m.mySections)
	mux.HandleFunc("PUT /api/me/sections", m.saveMySections)
	mux.HandleFunc("GET /api/sections/policies", m.sectionPolicies)
	mux.HandleFunc("PUT /api/sections/policies", m.saveSectionPolicies)
	mux.HandleFunc("GET /api/sections/people/{id}", m.personSections)
}

func (m *Module) mySections(w http.ResponseWriter, r *http.Request) {
	e, err := sections.ForUser(r.Context(), m.DB, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load your sections")
		return
	}
	e.SwitcherDefault = sections.InstanceSwitcher(r.Context(), m.DB)
	platform.JSON(w, 200, e)
}

// saveMySections stores the person's own choices. Locked sections may be
// listed; the lock still decides them. Lists that grouped leaves out, and
// panes that panes leaves out, keep their saved choice, and so do switcher,
// pinnedAreas and added when left out, so a client that does not know them changes
// nothing.
func (m *Module) saveMySections(w http.ResponseWriter, r *http.Request) {
	var in sections.Prefs
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := in.Normalize()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	grouped := p.Grouped
	if grouped == nil {
		grouped = map[string]bool{}
	}
	panes := p.Panes
	if panes == nil {
		panes = map[string]float64{}
	}
	// What was sent of these replaces what is saved; the rest stays.
	own := map[string]any{}
	if p.Switcher != "" {
		own["switcher"] = p.Switcher
	}
	if p.PinnedAreas != nil {
		own["pinnedAreas"] = p.PinnedAreas
	}
	if p.Added != nil {
		own["added"] = p.Added
	}
	p.Grouped, p.Panes, p.Switcher, p.PinnedAreas, p.Added = nil, nil, "", nil, nil
	b, _ := json.Marshal(p)
	g, _ := json.Marshal(grouped)
	s, _ := json.Marshal(panes)
	o, _ := json.Marshal(own)
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(r.Context(), `UPDATE users SET section_prefs=section_prefs||$2::jsonb||$5::jsonb||jsonb_build_object('grouped',COALESCE(section_prefs->'grouped','{}'::jsonb)||$3::jsonb,'panes',COALESCE(section_prefs->'panes','{}'::jsonb)||$4::jsonb) WHERE id::text=$1`, u.ID, b, g, s, o); err != nil {
		platform.Error(w, 500, "Could not save your sections")
		return
	}
	m.mySections(w, r)
}

// scopeExists checks an Applies To target, as Sections and default
// favourites name it: the instance, or a group or person that exists. It
// answers 400 or 404 itself when not.
func (m *Module) scopeExists(w http.ResponseWriter, r *http.Request, scope, id string) bool {
	switch scope {
	case "instance":
		return true
	case "group", "user":
		table := map[string]string{"group": "iam_groups", "user": "users"}[scope]
		var exists bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE id::text=$1)`, id).Scan(&exists)
		if !exists {
			platform.Error(w, 404, map[string]string{"group": "Group not found", "user": "Person not found"}[scope])
		}
		return exists
	}
	platform.Error(w, 400, "scope must be instance, group or user")
	return false
}

func (m *Module) sectionPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := sections.Policies(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the section settings")
		return
	}
	platform.JSON(w, 200, SectionPolicies{Policies: list})
}

// personSections shows an administrator what decides one person's view.
func (m *Module) personSections(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var exists bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`, r.PathValue("id")).Scan(&exists)
	if !exists {
		platform.Error(w, 404, "Person not found")
		return
	}
	e, err := sections.ForUser(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load their sections")
		return
	}
	platform.JSON(w, 200, e)
}

// saveSectionPolicies sets the modes of one target's sections, audited
// with the settings before and after.
func (m *Module) saveSectionPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SectionPolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Scope == "instance" {
		in.ScopeID = ""
	}
	if !m.scopeExists(w, r, in.Scope, in.ScopeID) {
		return
	}
	if len(in.Modes) == 0 || len(in.Modes) > 500 {
		platform.Error(w, 400, "Set from 1 to 500 sections")
		return
	}
	for k, v := range in.Modes {
		if !sections.ValidKey(k) {
			platform.Error(w, 400, sections.ErrKey.Error())
			return
		}
		if v != sections.Shown && v != sections.Hidden && v != sections.Choice {
			platform.Error(w, 400, "Each mode must be shown, hidden or choice")
			return
		}
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the section settings")
		return
	}
	defer tx.Rollback(ctx)
	before := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT section,mode FROM section_policies WHERE scope=$1 AND scope_id=$2`, in.Scope, in.ScopeID)
	if err == nil {
		for rows.Next() {
			var k, v string
			if rows.Scan(&k, &v) == nil {
				if _, asked := in.Modes[k]; asked {
					before[k] = v
				}
			}
		}
		rows.Close()
		err = rows.Err()
	}
	for k, v := range in.Modes {
		if err != nil {
			break
		}
		_, err = tx.Exec(ctx, `INSERT INTO section_policies(scope,scope_id,section,mode,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,now())
 ON CONFLICT(scope,scope_id,section) DO UPDATE SET mode=EXCLUDED.mode,updated_by=EXCLUDED.updated_by,updated_at=now()`,
			in.Scope, in.ScopeID, k, v, platform.CurrentUser(r).ID)
	}
	if err == nil {
		target := in.Scope
		if in.ScopeID != "" {
			target += ":" + in.ScopeID
		}
		err = platform.AuditTx(ctx, tx, r, "settings.sections", target, "success", before, in.Modes)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the section settings")
		return
	}
	m.sectionPolicies(w, r)
}
