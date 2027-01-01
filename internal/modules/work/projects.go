package work

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Project is a set of issues with one key, its rules and its settings.
type Project struct {
	ID           string     `json:"id"`
	Key          string     `json:"key"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	Template     string     `json:"template"`
	Category     string     `json:"category"`
	Icon         string     `json:"icon"`
	LeadID       string     `json:"leadId"`
	LeadName     string     `json:"leadName"`
	IssueTypeIDs []string   `json:"issueTypeIds"`
	Version      int        `json:"version"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	ArchivedAt   *time.Time `json:"archivedAt"`
	// Workspaces are the ids of the other workspaces its issues list in, such
	// as infrastructure.
	Workspaces []string `json:"workspaces"`
	// Can is what the caller may do in the project.
	Can []string `json:"can"`
	// Open and Total count the project's issues (not in the trash).
	Open  int `json:"open"`
	Total int `json:"total"`
	// Desk marks a service project: one whose service desk is on.
	Desk bool `json:"desk"`
	// FreeMoves says that its workflows' limits are off.
	FreeMoves bool `json:"freeMoves"`
	// View is the tab the project opens on, from its template.
	View string `json:"view"`
	// TemplateName is the template as people read it.
	TemplateName string `json:"templateName"`
	// Starred and ViewedAt are the caller's own: whether they starred the
	// project, and when they last opened it.
	Starred  bool       `json:"starred"`
	ViewedAt *time.Time `json:"viewedAt"`
}

// ProjectInput creates or changes a project. key and template are set
// when it is created and do not change; template is a built-in one's name or
// a saved one's ID.
type ProjectInput struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Template     string   `json:"template"`
	Category     string   `json:"category"`
	Icon         string   `json:"icon"`
	LeadID       string   `json:"leadId"`
	IssueTypeIDs []string `json:"issueTypeIds"`
	Version      int      `json:"version"`
	// Workspaces are the ids of the workspaces its issues list in too, such
	// as infrastructure; a change that leaves them out keeps them.
	Workspaces *[]string `json:"workspaces,omitempty"`
	// Custom is the set-up of a new project whose template is custom.
	Custom *CustomProject `json:"custom,omitempty"`
}

// schemaV35 leaves which project templates exist to builtinTemplates, so
// adding one needs no change of the table.
const schemaV35 = `
ALTER TABLE work_projects DROP CONSTRAINT IF EXISTS work_projects_template_check;
ALTER TABLE work_projects ADD CONSTRAINT work_projects_template_check CHECK(template ~ '^[a-z][a-z-]{1,39}$');
INSERT INTO module_migrations VALUES('work',35) ON CONFLICT DO NOTHING;`

// Rules are a project's rights with the fingerprint to send when changing
// them.
type Rules struct {
	Rules       []Rule   `json:"rules"`
	Fingerprint string   `json:"fingerprint"`
	Permissions []string `json:"permissions"`
	// Parts are the narrower permissions a wide one includes, and OnIssues
	// the ones a rule for the reporter or the assignee can give.
	Parts    map[string][]string `json:"parts"`
	OnIssues []string            `json:"onIssues"`
}

// RulesInput replaces a project's rules.
type RulesInput struct {
	Rules       []Rule `json:"rules"`
	Fingerprint string `json:"fingerprint"`
}

// Component is a part of a project issues can name.
type Component struct {
	ID          string `json:"id"`
	ProjectID   string `json:"projectId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	LeadID      string `json:"leadId"`
	LeadName    string `json:"leadName"`
	Archived    bool   `json:"archived"`
	// TeamID names the team that owns the component; empty for none.
	TeamID string `json:"teamId"`
	// AssignLead gives the lead new issues that nobody was chosen for.
	AssignLead bool `json:"assignLead"`
}

// ComponentInput creates or changes a component.
type ComponentInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	LeadID      string `json:"leadId"`
	TeamID      string `json:"teamId"`
	Archived    bool   `json:"archived"`
	// AssignLead stays as it is when left out.
	AssignLead *bool `json:"assignLead"`
}

// Version is a release of a project: issues name it as the version that
// fixes them or that they affect.
type Version struct {
	ID          string  `json:"id"`
	ProjectID   string  `json:"projectId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	StartDate   *string `json:"startDate"`
	ReleaseDate *string `json:"releaseDate"`
	Released    bool    `json:"released"`
	Archived    bool    `json:"archived"`
}

// VersionInput creates or changes a version.
type VersionInput struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	StartDate   *string `json:"startDate"`
	ReleaseDate *string `json:"releaseDate"`
	Released    bool    `json:"released"`
	Archived    bool    `json:"archived"`
}

// person checks a person of the caller's tenant and answers their name.
func (m *Module) person(ctx context.Context, id string) (string, bool) {
	if !uuidPattern.MatchString(id) {
		return "", false
	}
	var name string
	err := m.DB.QueryRow(ctx, `SELECT u.username FROM users u WHERE u.id::text=$2 AND u.status='active' AND `+memberOf, tenantOf(ctx), id).Scan(&name)
	return name, err == nil
}

func (m *Module) counts(ctx context.Context, v Viewer, ids []string) (map[string][2]int, error) {
	out := map[string][2]int{}
	rows, err := m.DB.Query(ctx, `SELECT i.project_id::text,count(*) FILTER (WHERE s.category<>'done'),count(*) FROM work_issues i JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id=ANY($2::uuid[]) AND i.deleted_at IS NULL AND `+v.sees("i")+` GROUP BY 1`, tenantOf(ctx), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var open, total int
		if err := rows.Scan(&id, &open, &total); err != nil {
			return nil, err
		}
		out[id] = [2]int{open, total}
	}
	return out, rows.Err()
}

func (m *Module) listProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Projects")
		return
	}
	v := m.viewer(r)
	cans, list, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Projects")
		return
	}
	archived := r.URL.Query().Get("archived") == "true"
	out := []Project{}
	var ids []string
	for _, p := range list {
		if (p.ArchivedAt != nil) != archived {
			continue
		}
		p.Can = cans[p.ID].List()
		out = append(out, p.Project)
		ids = append(ids, p.ID)
	}
	n, err := m.counts(ctx, v, ids)
	if err != nil {
		fail(w, err, "Projects")
		return
	}
	marks, err := m.marks(ctx, platform.CurrentUser(r).ID)
	if err != nil {
		fail(w, err, "Projects")
		return
	}
	for i := range out {
		out[i].Open, out[i].Total = n[out[i].ID][0], n[out[i].ID][1]
		out[i].Starred, out[i].ViewedAt = marks[out[i].ID].Starred, marks[out[i].ID].ViewedAt
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Project")
		return
	}
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	p.Can = can.List()
	n, err := m.counts(ctx, v, []string{p.ID})
	if err != nil {
		fail(w, err, "Project")
		return
	}
	p.Open, p.Total = n[p.ID][0], n[p.ID][1]
	m.marked(ctx, platform.CurrentUser(r).ID, &p.Project)
	platform.JSON(w, 200, p.Project)
}

func (m *Module) projectInput(ctx context.Context, in ProjectInput) (ProjectInput, error) {
	var err error
	if in.Name, err = line(in.Name, 120, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 2000, "Description"); err != nil {
		return in, err
	}
	if in.Category, err = line(in.Category, 60, "Category"); err != nil {
		return in, err
	}
	if in.Icon == "" {
		in.Icon = "folder-kanban"
	}
	if !iconPattern.MatchString(in.Icon) {
		return in, refuse(400, "Icon is not one of the offered icons")
	}
	if in.LeadID != "" {
		if _, ok := m.person(ctx, in.LeadID); !ok {
			return in, refuse(400, "The lead is not a person here")
		}
	}
	types, err := m.issueTypes(ctx)
	if err != nil {
		return in, err
	}
	in.IssueTypeIDs = unique(in.IssueTypeIDs)
	for _, id := range in.IssueTypeIDs {
		if !slices.ContainsFunc(types, func(t IssueType) bool { return t.ID == id }) {
			return in, refuse(400, "Unknown issue type "+id)
		}
	}
	return in, nil
}

func (m *Module) createProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	s, err := m.settings(ctx)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !mayCreateProjects(v, s.CreateRole) {
		platform.Error(w, 403, "Your role may not create projects")
		return
	}
	var in ProjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Key = strings.ToUpper(strings.TrimSpace(in.Key))
	if !projectKeyPat.MatchString(in.Key) {
		platform.Error(w, 400, "The key is 2 to 10 capital letters and digits, starting with a letter")
		return
	}
	base, saved, err := m.chosenTemplate(ctx, in.Template)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	in.Template = base.id
	if saved != nil {
		in.Icon, in.Category = cmp.Or(in.Icon, saved.Icon), cmp.Or(in.Category, saved.Category)
	}
	if in.LeadID == "" {
		in.LeadID = v.UserID
	}
	if in, err = m.projectInput(ctx, in); err != nil {
		fail(w, err, "Project")
		return
	}
	if (in.Template == customID && saved == nil) != (in.Custom != nil) {
		platform.Error(w, 400, "custom goes with the template custom, and only with it")
		return
	}
	var fields []Field
	if in.Custom != nil {
		if len(in.IssueTypeIDs) > 0 {
			platform.Error(w, 400, "Name a custom project's issue types in custom.issueTypes")
			return
		}
		custom, own, err := m.customInput(ctx, v, *in.Custom, s.MaxLevel)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		in.Custom, fields = &custom, own
	}
	areas, err := workspacesOf(in.Workspaces, nil)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	leadName, _ := m.person(ctx, in.LeadID)
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if len(in.IssueTypeIDs) == 0 {
			var err error
			if in.Custom != nil {
				in.IssueTypeIDs, err = customTypesTx(ctx, tx, *in.Custom, s.MaxLevel)
			} else if saved != nil {
				in.IssueTypeIDs, err = savedTypesTx(ctx, tx, *saved)
			} else {
				in.IssueTypeIDs, err = templateTypesTx(ctx, tx, base, s.MaxLevel)
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_projects(tenant_id,id,key,name,description,template,category,icon,lead_id,lead_name,issue_type_ids,created_by,workspaces)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, tenantOf(ctx), id, in.Key, in.Name, in.Description, in.Template, in.Category, in.Icon, in.LeadID, leadName, in.IssueTypeIDs, v.UserID, areas); err != nil {
			return err
		}
		if in.Custom != nil {
			if err := applyCustomTx(ctx, tx, *in.Custom, fields, id, v.Name); err != nil {
				return err
			}
		} else if saved != nil {
			if err := applySavedTx(ctx, tx, *saved, id, in.Key, v.Name); err != nil {
				return err
			}
		} else if err := applyBuiltinTx(ctx, tx, base, id, v.Name); err != nil {
			return err
		}
		// The creator administers the project they made, also when they
		// name someone else its lead.
		if in.LeadID != v.UserID && v.UserID != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO work_project_rules(tenant_id,id,project_id,principal_kind,principal_id,principal_name,permissions,created_by) VALUES($1,$2,$3,'user',$4,$5,$6,$4)`,
				tenantOf(ctx), platform.ID(), id, v.UserID, v.Name, []string{"browse", "administer"}); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.project.create", id, "success", nil, in)
	})
	if isUnique(err) {
		// One answer whether the project using the key is one the caller
		// may see or not: keys are reserved, projects are not confirmed.
		platform.Error(w, 409, "This key is not available; choose another")
		return
	}
	if err != nil {
		fail(w, err, "Project")
		return
	}
	p, can, err := m.project(ctx, v, id)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	p.Can = can.List()
	platform.JSON(w, 201, p.Project)
}

func (m *Module) updateProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change the project")
		return
	}
	var in ProjectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.LeadID == "" {
		in.LeadID = p.LeadID
	}
	if in, err = m.projectInput(ctx, in); err != nil {
		fail(w, err, "Project")
		return
	}
	if len(in.IssueTypeIDs) == 0 {
		platform.Error(w, 400, "Enable at least one issue type")
		return
	}
	areas, err := workspacesOf(in.Workspaces, p.Workspaces)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	leadName, _ := m.person(ctx, in.LeadID)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_projects SET name=$3,description=$4,category=$5,icon=$6,lead_id=$7,lead_name=$8,issue_type_ids=$9,workspaces=$11,version=version+1,updated_at=now()
 WHERE tenant_id=$1 AND id=$2 AND version=$10`, tenantOf(ctx), p.ID, in.Name, in.Description, in.Category, in.Icon, in.LeadID, leadName, in.IssueTypeIDs, in.Version, areas)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this project; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.project.update", p.ID, "success", p.Project, in)
	})
	if err != nil {
		fail(w, err, "Project")
		return
	}
	m.getProjectByID(w, r, v, p.ID)
}

func (m *Module) getProjectByID(w http.ResponseWriter, r *http.Request, v Viewer, id string) {
	p, can, err := m.project(r.Context(), v, id)
	if err != nil {
		fail(w, err, "Project")
		return
	}
	p.Can = can.List()
	m.marked(r.Context(), platform.CurrentUser(r).ID, &p.Project)
	platform.JSON(w, 200, p.Project)
}

func (m *Module) archiveProject(w http.ResponseWriter, r *http.Request) { m.setArchived(w, r, true) }
func (m *Module) restoreProject(w http.ResponseWriter, r *http.Request) { m.setArchived(w, r, false) }

// setArchived archives a project (its issues stay, read-only) or restores
// it. Nothing is deleted.
func (m *Module) setArchived(w http.ResponseWriter, r *http.Request, archive bool) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators archive or restore the project")
		return
	}
	action := "work.project.restore"
	if archive {
		action = "work.project.archive"
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if archive {
			_, err = tx.Exec(ctx, `UPDATE work_projects SET archived_at=COALESCE(archived_at,now()),archived_by=$3,version=version+1 WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), p.ID, v.Name)
		} else {
			_, err = tx.Exec(ctx, `UPDATE work_projects SET archived_at=NULL,archived_by='',version=version+1 WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), p.ID)
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, p.ID, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Project")
		return
	}
	m.getProjectByID(w, r, v, p.ID)
}

func (m *Module) getRules(w http.ResponseWriter, r *http.Request) {
	p, can, err := m.project(r.Context(), m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators read its rules")
		return
	}
	rules := p.rules
	if rules == nil {
		rules = []Rule{}
	}
	platform.JSON(w, 200, Rules{Rules: rules, Fingerprint: fingerprint(rules), Permissions: Permissions, Parts: permissionParts, OnIssues: onIssues})
}

func (m *Module) putRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change its rules")
		return
	}
	var in RulesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Fingerprint != fingerprint(p.rules) {
		platform.Error(w, 409, "Someone changed the rules; reload them and try again")
		return
	}
	if len(in.Rules) > 200 {
		platform.Error(w, 400, "At most 200 rules")
		return
	}
	seen := map[string]bool{}
	for i := range in.Rules {
		x := &in.Rules[i]
		switch x.PrincipalKind {
		case "everyone":
			x.PrincipalID, x.PrincipalName = "", "Everyone"
		case "user":
			name, ok := m.person(ctx, x.PrincipalID)
			if !ok {
				platform.Error(w, 400, "A rule names someone who is not a person here")
				return
			}
			x.PrincipalName = name
		case "group":
			if !uuidPattern.MatchString(x.PrincipalID) || m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.PrincipalID).Scan(&x.PrincipalName) != nil {
				platform.Error(w, 400, "A rule names a group that does not exist")
				return
			}
		case "role":
			if !uuidPattern.MatchString(x.PrincipalID) || m.DB.QueryRow(ctx, `SELECT name FROM work_roles WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.PrincipalID).Scan(&x.PrincipalName) != nil {
				platform.Error(w, 400, "A rule names a project role that does not exist")
				return
			}
		case "reporter", "assignee":
			x.PrincipalID, x.PrincipalName = "", map[string]string{"reporter": "Reporter", "assignee": "Assignee"}[x.PrincipalKind]
			if x.Deny {
				platform.Error(w, 400, "A rule for the reporter or the assignee gives rights; it does not deny them")
				return
			}
		default:
			platform.Error(w, 400, "principalKind must be everyone, group, user, role, reporter or assignee")
			return
		}
		key := x.PrincipalKind + ":" + x.PrincipalID
		if seen[key] {
			platform.Error(w, 400, "Each person, group or role has one rule")
			return
		}
		seen[key] = true
		x.Permissions = unique(x.Permissions)
		for _, perm := range x.Permissions {
			if !knownPermission(perm) {
				platform.Error(w, 400, "Unknown permission "+perm)
				return
			}
			if onIssue(x.PrincipalKind) && !slices.Contains(onIssues, perm) {
				platform.Error(w, 400, "A rule for the reporter or the assignee is about their own issues; it cannot give "+perm)
				return
			}
		}
		if x.Deny {
			x.Permissions = []string{}
		} else if len(x.Permissions) > 0 && !onIssue(x.PrincipalKind) && !slices.Contains(x.Permissions, "browse") {
			platform.Error(w, 400, "Every permission needs browse")
			return
		}
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM work_projects WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, tenantOf(ctx), p.ID); err != nil {
			return err
		}
		current, err := m.rules(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if fingerprint(current[p.ID]) != in.Fingerprint {
			return refuse(409, "Someone changed the rules; reload them and try again")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_project_rules WHERE tenant_id=$1 AND project_id=$2`, tenantOf(ctx), p.ID); err != nil {
			return err
		}
		for _, x := range in.Rules {
			if _, err := tx.Exec(ctx, `INSERT INTO work_project_rules(tenant_id,id,project_id,principal_kind,principal_id,principal_name,permissions,deny,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				tenantOf(ctx), platform.ID(), p.ID, x.PrincipalKind, x.PrincipalID, x.PrincipalName, x.Permissions, x.Deny, v.UserID); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.project.rules", p.ID, "success", current[p.ID], in.Rules)
	})
	if err != nil {
		fail(w, err, "Rules")
		return
	}
	m.getRules(w, r)
}

// Components and versions.

func (m *Module) components(ctx context.Context, projectID string) ([]Component, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,name,description,lead_id,lead_name,archived,COALESCE(team_id::text,''),assign_lead FROM work_components WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY lower(name)`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Component])
}

func (m *Module) listComponents(w http.ResponseWriter, r *http.Request) {
	p, _, err := m.project(r.Context(), m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.components(r.Context(), p.ID)
	if err != nil {
		fail(w, err, "Components")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) componentInput(ctx context.Context, in ComponentInput) (ComponentInput, string, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, "", err
	}
	if in.Name == "" {
		return in, "", refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, "", err
	}
	lead := ""
	if in.LeadID != "" {
		var ok bool
		if lead, ok = m.person(ctx, in.LeadID); !ok {
			return in, "", refuse(400, "The lead is not a person here")
		}
	}
	if in.TeamID != "" {
		var ok bool
		if !uuidPattern.MatchString(in.TeamID) || m.DB.QueryRow(ctx, `SELECT true FROM work_teams WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), in.TeamID).Scan(&ok) != nil {
			return in, "", refuse(400, "The team is not known")
		}
	}
	return in, lead, nil
}

func (m *Module) createComponent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["components"] {
		platform.Error(w, 403, "You may not manage components in this project")
		return
	}
	var in ComponentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, lead, err := m.componentInput(ctx, in)
	if err != nil {
		fail(w, err, "Component")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_components(tenant_id,id,project_id,name,description,lead_id,lead_name,archived,team_id,assign_lead) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid,COALESCE($10::boolean,false))`,
			tenantOf(ctx), id, p.ID, in.Name, in.Description, in.LeadID, lead, in.Archived, in.TeamID, in.AssignLead); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.component.create", id, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Component")
		return
	}
	platform.JSON(w, 201, Component{ID: id, ProjectID: p.ID, Name: in.Name, Description: in.Description, LeadID: in.LeadID, LeadName: lead, Archived: in.Archived, TeamID: in.TeamID, AssignLead: in.AssignLead != nil && *in.AssignLead})
}

// owning finds the project that owns a row of table by its ID and checks
// the caller holds a right in it.
func (m *Module) owning(r *http.Request, table, id, right string) (projectRow, error) {
	ctx := r.Context()
	if !uuidPattern.MatchString(id) {
		return projectRow{}, errNotFound
	}
	var pid string
	if err := m.DB.QueryRow(ctx, `SELECT project_id::text FROM `+table+` WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&pid); err != nil {
		return projectRow{}, errNotFound
	}
	p, can, err := m.project(ctx, m.viewer(r), pid)
	if err != nil {
		return p, err
	}
	if !can[right] {
		return p, refuse(403, "You may not change this in this project")
	}
	return p, nil
}

func (m *Module) updateComponent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := m.owning(r, "work_components", id, "components"); err != nil {
		fail(w, err, "Component")
		return
	}
	var in ComponentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, lead, err := m.componentInput(ctx, in)
	if err != nil {
		fail(w, err, "Component")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_components SET name=$3,description=$4,lead_id=$5,lead_name=$6,archived=$7,team_id=NULLIF($8,'')::uuid,assign_lead=COALESCE($9::boolean,assign_lead) WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), id, in.Name, in.Description, in.LeadID, lead, in.Archived, in.TeamID, in.AssignLead); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.component.update", id, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Component")
		return
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) versions(ctx context.Context, projectID string) ([]Version, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,project_id::text,name,description,to_char(start_date,'YYYY-MM-DD'),to_char(release_date,'YYYY-MM-DD'),released,archived
 FROM work_versions WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY released,release_date NULLS LAST,lower(name)`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Version])
}

func (m *Module) listVersions(w http.ResponseWriter, r *http.Request) {
	p, _, err := m.project(r.Context(), m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.versions(r.Context(), p.ID)
	if err != nil {
		fail(w, err, "Versions")
		return
	}
	platform.JSON(w, 200, list)
}

func versionInput(in VersionInput) (VersionInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, err
	}
	for _, d := range []*string{in.StartDate, in.ReleaseDate} {
		if d != nil && *d != "" {
			if _, ok := parseDay(*d); !ok {
				return in, refuse(400, "Dates are written 2006-01-02, between 1970 and 2200")
			}
		}
	}
	if in.StartDate != nil && *in.StartDate == "" {
		in.StartDate = nil
	}
	if in.ReleaseDate != nil && *in.ReleaseDate == "" {
		in.ReleaseDate = nil
	}
	if in.StartDate != nil && in.ReleaseDate != nil && *in.StartDate > *in.ReleaseDate {
		return in, refuse(400, "The start date is after the release date")
	}
	return in, nil
}

func (m *Module) createVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["versions"] {
		platform.Error(w, 403, "You may not manage versions in this project")
		return
	}
	var in VersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in, err = versionInput(in); err != nil {
		fail(w, err, "Version")
		return
	}
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_versions(tenant_id,id,project_id,name,description,start_date,release_date,released,archived) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			tenantOf(ctx), id, p.ID, in.Name, in.Description, in.StartDate, in.ReleaseDate, in.Released, in.Archived); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.version.create", id, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Version")
		return
	}
	m.emitVersion(ctx, id, "created", m.viewer(r).Name)
	platform.JSON(w, 201, Version{ID: id, ProjectID: p.ID, Name: in.Name, Description: in.Description, StartDate: in.StartDate, ReleaseDate: in.ReleaseDate, Released: in.Released, Archived: in.Archived})
}

func (m *Module) updateVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := m.owning(r, "work_versions", id, "versions"); err != nil {
		fail(w, err, "Version")
		return
	}
	var in VersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := versionInput(in)
	if err != nil {
		fail(w, err, "Version")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_versions SET name=$3,description=$4,start_date=$5,release_date=$6,released=$7,archived=$8 WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), id, in.Name, in.Description, in.StartDate, in.ReleaseDate, in.Released, in.Archived); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.version.update", id, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Version")
		return
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}
