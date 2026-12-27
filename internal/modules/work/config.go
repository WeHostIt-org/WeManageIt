package work

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Settings are the tenant's Work settings.
type Settings struct {
	CreateRole      string   `json:"createRole"`
	MaxAttachmentMb int      `json:"maxAttachmentMb"`
	AttachmentTypes []string `json:"attachmentTypes"`
	MaxLevel        int      `json:"maxLevel"`
	// AbsenceVisibility says who sees the dates of a person's absences:
	// team (the person, administrators and people sharing a team with
	// them) or everyone. Notes stay private either way.
	AbsenceVisibility string `json:"absenceVisibility"`
	// AIInternalComments lets cloud models read internal comments in AI
	// helpers; off, only local models see them.
	AIInternalComments bool `json:"aiInternalComments"`
	// ImportKeepDays is how long an import keeps its source data (1 to
	// 365 days; 14 by default).
	ImportKeepDays int `json:"importKeepDays"`
	// PanelPlugins are the plugins granted a panel on Work issues.
	PanelPlugins []string `json:"panelPlugins"`
	// PluginGrants are the plugins granted each other Work extension
	// (plugin API 16).
	PluginGrants PluginGrants `json:"pluginGrants"`
	// HoursPerDay and DaysPerWeek are what 1d and 1w mean in estimates.
	HoursPerDay int       `json:"hoursPerDay"`
	DaysPerWeek int       `json:"daysPerWeek"`
	Version     int       `json:"version"`
	UpdatedBy   string    `json:"updatedBy"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// What the caller may do.
	CanCreateProjects bool `json:"canCreateProjects"`
	CanAdminister     bool `json:"canAdminister"`
}

// SettingsInput changes the settings (administrators).
type SettingsInput struct {
	CreateRole      string   `json:"createRole"`
	MaxAttachmentMb int      `json:"maxAttachmentMb"`
	AttachmentTypes []string `json:"attachmentTypes"`
	MaxLevel        int      `json:"maxLevel"`
	// AbsenceVisibility is team (the default) or everyone.
	AbsenceVisibility string `json:"absenceVisibility"`
	// AIInternalComments lets cloud models read internal comments.
	AIInternalComments bool `json:"aiInternalComments"`
	// ImportKeepDays is 1 to 365; 0 keeps 14.
	ImportKeepDays int `json:"importKeepDays"`
	// PanelPlugins are plugin IDs granted a Work issue panel, and
	// PluginGrants those granted each other Work extension; left out, the
	// stored lists stay as they are.
	PanelPlugins []string      `json:"panelPlugins"`
	PluginGrants *PluginGrants `json:"pluginGrants"`
	// HoursPerDay is 1 to 24 and DaysPerWeek 1 to 7; 0 keeps them.
	HoursPerDay int `json:"hoursPerDay"`
	DaysPerWeek int `json:"daysPerWeek"`
	Version     int `json:"version"`
}

// IssueType is a kind of issue at a level of the hierarchy: -1 for
// sub-tasks, 0 for standard issues (story, task, bug), 1 for epics and
// higher levels above them, up to the settings' maxLevel.
type IssueType struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Level       int    `json:"level"`
	Position    int    `json:"position"`
	Archived    bool   `json:"archived"`
}

// IssueTypeInput creates or changes an issue type (administrators).
type IssueTypeInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Level       int    `json:"level"`
	Position    int    `json:"position"`
	Archived    bool   `json:"archived"`
}

// Status is a state an issue is in, in one of three categories.
type Status struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Position int    `json:"position"`
	Archived bool   `json:"archived"`
	// OwnerID is the project it belongs to; empty when it is shared.
	OwnerID string `json:"ownerProjectId"`
}

// StatusInput creates or changes a status (administrators).
type StatusInput struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Position int    `json:"position"`
	Archived bool   `json:"archived"`
	// OwnerID makes the status one project's own when creating; it does not
	// change after.
	OwnerID string `json:"ownerProjectId,omitempty"`
}

// LinkType is a kind of link between issues, read one way (outward, "blocks")
// and the other (inward, "is blocked by").
type LinkType struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Outward  string `json:"outward"`
	Inward   string `json:"inward"`
	Archived bool   `json:"archived"`
}

// LinkTypeInput creates or changes a link type (administrators).
type LinkTypeInput struct {
	Name     string `json:"name"`
	Outward  string `json:"outward"`
	Inward   string `json:"inward"`
	Archived bool   `json:"archived"`
}

// Screen lists the fields a form shows, in order: system fields by name
// and custom fields as cf:<id>.
type Screen struct {
	ProjectID string   `json:"projectId"`
	TypeID    string   `json:"typeId"`
	Kind      string   `json:"kind"`
	Fields    []string `json:"fields"`
	// Explicit is false for the built-in screen, used when none is set.
	Explicit bool `json:"explicit"`
}

// ScreenInput sets a screen for a project, an issue type, both, or every
// issue (neither). Empty fields return the scope to the one above it.
type ScreenInput struct {
	ProjectID string   `json:"projectId"`
	TypeID    string   `json:"typeId"`
	Kind      string   `json:"kind"`
	Fields    []string `json:"fields"`
}

// SystemFields are the issue fields every screen may name.
var SystemFields = []string{"summary", "description", "type", "priority", "assignee", "reporter", "labels", "components",
	"fixVersions", "affectedVersions", "startDate", "dueDate", "storyPoints", "originalEstimate", "remainingEstimate", "parent", "sprint", "status", "resolution"}

// Principal is a person or a group that rules and pickers name.
type Principal struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Principals are the people and groups a picker offers.
type Principals struct {
	People []Principal `json:"people"`
	Groups []Principal `json:"groups"`
	// Roles are the project roles, for those who write rules.
	Roles []Principal `json:"roles"`
}

const seedLockKey = ":wmi.work.seed"

// ensure creates the tenant's defaults the first time Work is used in it:
// settings, the built-in issue types, statuses and link types. They are
// ordinary rows, changed and archived like any other.
func (m *Module) ensure(ctx context.Context) error {
	t := tenantOf(ctx)
	if _, ok := m.seeded.Load(t); ok {
		return nil
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || $1))`, seedLockKey+strconv.FormatInt(t, 10)); err != nil {
			return err
		}
		var done bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_settings WHERE tenant_id=$1)`, t).Scan(&done); err != nil {
			return err
		}
		if done {
			if err := seedWorkflows(ctx, tx, t); err != nil {
				return err
			}
			return seedServiceManagement(ctx, tx, t)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_settings(tenant_id,id) VALUES($1,$2)`, t, platform.ID()); err != nil {
			return err
		}
		for i, ty := range []IssueType{
			{Name: "Initiative", Icon: "mountain", Level: 2, Description: "A large goal made of epics"},
			{Name: "Epic", Icon: "zap", Level: 1, Description: "A body of work made of stories, tasks and bugs"},
			{Name: "Story", Icon: "bookmark", Level: 0, Description: "Something a user needs"},
			{Name: "Task", Icon: "square-check", Level: 0, Description: "Work to do"},
			{Name: "Bug", Icon: "bug", Level: 0, Description: "Something that does not work as it should"},
			{Name: "Incident", Icon: "siren", Level: 0, Description: "An interruption of a service"},
			{Name: "Sub-task", Icon: "list-checks", Level: -1, Description: "A part of an issue"},
		} {
			if _, err := tx.Exec(ctx, `INSERT INTO work_issue_types(tenant_id,id,name,description,icon,level,position) VALUES($1,$2,$3,$4,$5,$6,$7)`,
				t, platform.ID(), ty.Name, ty.Description, ty.Icon, ty.Level, i); err != nil {
				return err
			}
		}
		for i, s := range []Status{{Name: "To Do", Category: "todo"}, {Name: "In Progress", Category: "in_progress"}, {Name: "Done", Category: "done"}} {
			if _, err := tx.Exec(ctx, `INSERT INTO work_statuses(tenant_id,id,name,category,position) VALUES($1,$2,$3,$4,$5)`, t, platform.ID(), s.Name, s.Category, i); err != nil {
				return err
			}
		}
		for _, l := range []LinkType{{Name: "Blocks", Outward: "blocks", Inward: "is blocked by"}, {Name: "Relates", Outward: "relates to", Inward: "relates to"},
			{Name: "Duplicates", Outward: "duplicates", Inward: "is duplicated by"}, {Name: "Clones", Outward: "clones", Inward: "is cloned by"}} {
			if _, err := tx.Exec(ctx, `INSERT INTO work_link_types(tenant_id,id,name,outward,inward) VALUES($1,$2,$3,$4,$5)`, t, platform.ID(), l.Name, l.Outward, l.Inward); err != nil {
				return err
			}
		}
		if err := seedWorkflows(ctx, tx, t); err != nil {
			return err
		}
		return seedServiceManagement(ctx, tx, t)
	})
	if err == nil {
		m.seeded.Store(t, true)
	}
	return err
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	if err := m.ensure(ctx); err != nil {
		return Settings{}, err
	}
	var s Settings
	var grants []byte
	err := m.DB.QueryRow(ctx, `SELECT create_role,max_attachment_mb,attachment_types,max_level,absence_visibility,ai_internal_comments,import_keep_days,panel_plugins,plugin_grants,hours_per_day,days_per_week,version,updated_by,updated_at FROM work_settings WHERE tenant_id=$1`,
		tenantOf(ctx)).Scan(&s.CreateRole, &s.MaxAttachmentMb, &s.AttachmentTypes, &s.MaxLevel, &s.AbsenceVisibility, &s.AIInternalComments, &s.ImportKeepDays, &s.PanelPlugins, &grants, &s.HoursPerDay, &s.DaysPerWeek, &s.Version, &s.UpdatedBy, &s.UpdatedAt)
	_ = json.Unmarshal(grants, &s.PluginGrants)
	s.PluginGrants, _ = s.PluginGrants.clean()
	return s, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context())
	if err != nil {
		fail(w, err, "Settings")
		return
	}
	v := m.viewer(r)
	s.CanCreateProjects = mayCreateProjects(v, s.CreateRole)
	s.CanAdminister = v.Admin
	platform.JSON(w, 200, s)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only administrators change Work settings")
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains([]string{"viewer", "operator", "admin"}, in.CreateRole) {
		platform.Error(w, 400, "createRole must be viewer, operator or admin")
		return
	}
	if in.MaxAttachmentMb < 1 || in.MaxAttachmentMb > 100 {
		platform.Error(w, 400, "maxAttachmentMb must be between 1 and 100")
		return
	}
	if in.MaxLevel < 1 || in.MaxLevel > 5 {
		platform.Error(w, 400, "maxLevel must be between 1 and 5")
		return
	}
	if in.AbsenceVisibility == "" {
		in.AbsenceVisibility = "team"
	}
	if in.AbsenceVisibility != "team" && in.AbsenceVisibility != "everyone" {
		platform.Error(w, 400, "absenceVisibility must be team or everyone")
		return
	}
	if in.ImportKeepDays == 0 {
		in.ImportKeepDays = 14
	}
	if in.ImportKeepDays < 1 || in.ImportKeepDays > 365 {
		platform.Error(w, 400, "importKeepDays must be between 1 and 365")
		return
	}
	if in.HoursPerDay < 0 || in.HoursPerDay > 24 || in.DaysPerWeek < 0 || in.DaysPerWeek > 7 {
		platform.Error(w, 400, "hoursPerDay is 1 to 24 and daysPerWeek 1 to 7")
		return
	}
	plugins := []string{}
	for _, id := range in.PanelPlugins {
		if !pluginIDPattern.MatchString(id) {
			platform.Error(w, 400, "panelPlugins holds a plugin ID that is not valid")
			return
		}
		if !slices.Contains(plugins, id) {
			plugins = append(plugins, id)
		}
	}
	if len(plugins) > 50 {
		platform.Error(w, 400, "At most 50 plugins have issue panels")
		return
	}
	var panels []string // nil keeps the stored list
	if in.PanelPlugins != nil {
		panels = plugins
	}
	var grantsJSON []byte // nil keeps the stored grants
	if in.PluginGrants != nil {
		grants, err := in.PluginGrants.clean()
		if err != nil {
			fail(w, err, "Settings")
			return
		}
		grantsJSON, _ = json.Marshal(grants)
	}
	types := []string{}
	for _, t := range in.AttachmentTypes {
		t = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "."))
		if t == "" {
			continue
		}
		if !extPattern.MatchString(t) || slices.Contains(blockedTypes, t) {
			platform.Error(w, 400, "File type "+t+" is not allowed")
			return
		}
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	if len(types) > 50 {
		platform.Error(w, 400, "At most 50 file types")
		return
	}
	if _, err := m.settings(ctx); err != nil {
		fail(w, err, "Settings")
		return
	}
	u := platform.CurrentUser(r)
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var top int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(max(level),0) FROM work_issue_types WHERE tenant_id=$1 AND NOT archived`, tenantOf(ctx)).Scan(&top); err != nil {
			return err
		}
		if top > in.MaxLevel {
			return refuse(409, "An issue type uses a higher level; archive it or lower its level first")
		}
		tag, err := tx.Exec(ctx, `UPDATE work_settings SET create_role=$2,max_attachment_mb=$3,attachment_types=$4,max_level=$5,absence_visibility=$8,ai_internal_comments=$9,import_keep_days=$10,panel_plugins=COALESCE($11,panel_plugins),plugin_grants=COALESCE($12::jsonb,plugin_grants),hours_per_day=COALESCE(NULLIF($13::int,0),hours_per_day),days_per_week=COALESCE(NULLIF($14::int,0),days_per_week),version=version+1,updated_by=$6,updated_at=now()
 WHERE tenant_id=$1 AND version=$7`, tenantOf(ctx), in.CreateRole, in.MaxAttachmentMb, types, in.MaxLevel, u.Username, in.Version, in.AbsenceVisibility, in.AIInternalComments, in.ImportKeepDays, panels, grantsJSON, in.HoursPerDay, in.DaysPerWeek)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed the settings; reload them and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.settings.update", "work", "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Settings")
		return
	}
	m.getSettings(w, r)
}

func (m *Module) issueTypes(ctx context.Context) ([]IssueType, error) {
	if err := m.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,icon,level,position,archived FROM work_issue_types WHERE tenant_id=$1 ORDER BY level DESC,position,name`, tenantOf(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[IssueType])
}

func (m *Module) listIssueTypes(w http.ResponseWriter, r *http.Request) {
	list, err := m.issueTypes(r.Context())
	if err != nil {
		fail(w, err, "Issue types")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) issueTypeInput(ctx context.Context, in IssueTypeInput) (IssueTypeInput, error) {
	var err error
	if in.Name, err = line(in.Name, 60, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, err
	}
	if in.Icon == "" {
		in.Icon = "square-check"
	}
	if !iconPattern.MatchString(in.Icon) {
		return in, refuse(400, "Icon is not one of the offered icons")
	}
	s, err := m.settings(ctx)
	if err != nil {
		return in, err
	}
	if in.Level < -1 || in.Level > s.MaxLevel {
		return in, refuse(400, "Level must be between -1 (sub-task) and the highest level in the settings")
	}
	return in, nil
}

func (m *Module) createIssueType(w http.ResponseWriter, r *http.Request) {
	m.saveConfig(w, r, "Issue type", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in IssueTypeInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := m.issueTypeInput(ctx, in)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO work_issue_types(tenant_id,id,name,description,icon,level,position,archived) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			tenantOf(ctx), id, in.Name, in.Description, in.Icon, in.Level, in.Position, in.Archived)
		return in, err
	}, "work.issue_type.create")
}

func (m *Module) updateIssueType(w http.ResponseWriter, r *http.Request) {
	m.saveConfig(w, r, "Issue type", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in IssueTypeInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := m.issueTypeInput(ctx, in)
		if err != nil {
			return nil, err
		}
		var old int
		if err := tx.QueryRow(ctx, `SELECT level FROM work_issue_types WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, tenantOf(ctx), id).Scan(&old); err != nil {
			return nil, errNotFound
		}
		if old != in.Level {
			var used bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues WHERE tenant_id=$1 AND type_id::text=$2)`, tenantOf(ctx), id).Scan(&used); err != nil {
				return nil, err
			}
			if used {
				return nil, refuse(409, "Issues of this type exist; its level cannot change")
			}
		}
		_, err = tx.Exec(ctx, `UPDATE work_issue_types SET name=$3,description=$4,icon=$5,level=$6,position=$7,archived=$8 WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), id, in.Name, in.Description, in.Icon, in.Level, in.Position, in.Archived)
		return in, err
	}, "work.issue_type.update")
}

const statusColumns = `id::text,name,category,position,archived,COALESCE(project_id::text,'')`

func (m *Module) statuses(ctx context.Context) ([]Status, error) {
	if err := m.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT `+statusColumns+` FROM work_statuses WHERE tenant_id=$1 ORDER BY position,name`, tenantOf(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Status])
}

func (m *Module) listStatuses(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := m.statuses(ctx)
	if err != nil {
		fail(w, err, "Statuses")
		return
	}
	cans, _, err := m.browsable(ctx, m.viewer(r))
	if err != nil {
		fail(w, err, "Statuses")
		return
	}
	list = seenOwners(list, func(s Status) string { return s.OwnerID }, cans)
	platform.JSON(w, 200, list)
}

func statusInput(in StatusInput) (StatusInput, error) {
	var err error
	if in.Name, err = line(in.Name, 60, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if !slices.Contains([]string{"todo", "in_progress", "done"}, in.Category) {
		return in, refuse(400, "category must be todo, in_progress or done")
	}
	return in, nil
}

func (m *Module) createStatus(w http.ResponseWriter, r *http.Request) {
	m.saveOwned(w, r, "Status", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in StatusInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := statusInput(in)
		if err != nil {
			return nil, err
		}
		if err := m.mayOwn(ctx, m.viewer(r), in.OwnerID); err != nil {
			return nil, err
		}
		if err := roomForOwned(ctx, tx, "work_statuses", in.OwnerID); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO work_statuses(tenant_id,id,name,category,position,archived,project_id) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid)`, tenantOf(ctx), id, in.Name, in.Category, in.Position, in.Archived, in.OwnerID)
		return in, err
	}, "work.status.create")
}

func (m *Module) updateStatus(w http.ResponseWriter, r *http.Request) {
	m.saveOwned(w, r, "Status", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in StatusInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := statusInput(in)
		if err != nil {
			return nil, err
		}
		if err := m.mayChange(ctx, tx, r, "work_statuses", id); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE work_statuses SET name=$3,category=$4,position=$5,archived=$6 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, in.Name, in.Category, in.Position, in.Archived)
		if err == nil && tag.RowsAffected() == 0 {
			return nil, errNotFound
		}
		if err == nil && in.Archived {
			var live int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_statuses WHERE tenant_id=$1 AND NOT archived AND project_id IS NULL`, tenantOf(ctx)).Scan(&live); err != nil {
				return nil, err
			}
			if live == 0 {
				return nil, refuse(409, "Keep at least one status")
			}
		}
		return in, err
	}, "work.status.update")
}

func (m *Module) linkTypes(ctx context.Context) ([]LinkType, error) {
	if err := m.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,outward,inward,archived FROM work_link_types WHERE tenant_id=$1 ORDER BY name`, tenantOf(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LinkType])
}

func (m *Module) listLinkTypes(w http.ResponseWriter, r *http.Request) {
	list, err := m.linkTypes(r.Context())
	if err != nil {
		fail(w, err, "Link types")
		return
	}
	platform.JSON(w, 200, list)
}

func linkTypeInput(in LinkTypeInput) (LinkTypeInput, error) {
	var err error
	if in.Name, err = line(in.Name, 60, "Name"); err != nil {
		return in, err
	}
	if in.Outward, err = line(in.Outward, 60, "Outward"); err != nil {
		return in, err
	}
	if in.Inward, err = line(in.Inward, 60, "Inward"); err != nil {
		return in, err
	}
	if in.Name == "" || in.Outward == "" || in.Inward == "" {
		return in, refuse(400, "Name, outward and inward are required")
	}
	return in, nil
}

func (m *Module) createLinkType(w http.ResponseWriter, r *http.Request) {
	m.saveConfig(w, r, "Link type", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in LinkTypeInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := linkTypeInput(in)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO work_link_types(tenant_id,id,name,outward,inward,archived) VALUES($1,$2,$3,$4,$5,$6)`, tenantOf(ctx), id, in.Name, in.Outward, in.Inward, in.Archived)
		return in, err
	}, "work.link_type.create")
}

func (m *Module) updateLinkType(w http.ResponseWriter, r *http.Request) {
	m.saveConfig(w, r, "Link type", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in LinkTypeInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		in, err := linkTypeInput(in)
		if err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE work_link_types SET name=$3,outward=$4,inward=$5,archived=$6 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, in.Name, in.Outward, in.Inward, in.Archived)
		if err == nil && tag.RowsAffected() == 0 {
			return nil, errNotFound
		}
		return in, err
	}, "work.link_type.update")
}

// saveConfig runs a tenant-wide configuration change for administrators,
// audited, and answers the changed list's item ID.
func (m *Module) saveConfig(w http.ResponseWriter, r *http.Request, what string, apply func(ctx context.Context, tx pgx.Tx, id string) (any, error), action string) {
	if platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only administrators change "+strings.ToLower(what)+"s")
		return
	}
	m.saveOwned(w, r, what, apply, action)
}

// saveOwned is saveConfig for what a project may own too: apply checks who
// may change it (mayOwn).
func (m *Module) saveOwned(w http.ResponseWriter, r *http.Request, what string, apply func(ctx context.Context, tx pgx.Tx, id string) (any, error), action string) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, what)
		return
	}
	id, status := r.PathValue("id"), 200
	if id == "" {
		id, status = platform.ID(), 201
	} else if !uuidPattern.MatchString(id) {
		fail(w, errNotFound, what)
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		after, err := apply(ctx, tx, id)
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", nil, after)
	})
	if err != nil {
		fail(w, err, what)
		return
	}
	platform.JSON(w, status, map[string]string{"id": id})
}

// decodeInto reads a JSON body for helpers that answer errors themselves.
func decodeInto(r *http.Request, v any) error {
	rec := &discard{header: http.Header{}}
	if !platform.Decode(rec, r, v) {
		return refuse(400, "The request body is not valid JSON for this operation")
	}
	return nil
}

type discard struct{ header http.Header }

func (d *discard) Header() http.Header         { return d.header }
func (d *discard) WriteHeader(int)             {}
func (d *discard) Write(p []byte) (int, error) { return len(p), nil }

// Screens.

func (m *Module) screenFor(ctx context.Context, projectID, typeID, kind string) (Screen, error) {
	s := Screen{ProjectID: projectID, TypeID: typeID, Kind: kind}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(project_id::text,''),COALESCE(type_id::text,''),fields FROM work_screens
 WHERE tenant_id=$1 AND kind=$2 AND (project_id IS NULL OR project_id::text=$3) AND (type_id IS NULL OR type_id::text=$4)
 ORDER BY (project_id IS NOT NULL) DESC,(type_id IS NOT NULL) DESC LIMIT 1`, tenantOf(ctx), kind, projectID, typeID)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	if rows.Next() {
		var p, t string
		if err := rows.Scan(&p, &t, &s.Fields); err != nil {
			return s, err
		}
		s.Explicit = p == projectID && t == typeID
		return s, nil
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	// The built-in screen: every system field the form uses, then every
	// custom field that applies.
	switch kind {
	case "create":
		s.Fields = []string{"summary", "type", "priority", "assignee", "description", "labels", "components", "fixVersions", "affectedVersions", "startDate", "dueDate", "storyPoints", "originalEstimate", "parent", "sprint"}
	case "transition":
		s.Fields = []string{"resolution", "assignee"}
	default:
		s.Fields = []string{"summary", "type", "status", "priority", "assignee", "reporter", "description", "labels", "components", "fixVersions", "affectedVersions", "startDate", "dueDate", "storyPoints", "originalEstimate", "remainingEstimate", "parent", "sprint"}
	}
	if kind != "transition" {
		fields, err := m.fields(ctx)
		if err != nil {
			return s, err
		}
		for _, f := range fields {
			if !f.Archived && f.appliesTo(projectID, typeID) && (kind != "create" || f.Type != "calculated") {
				s.Fields = append(s.Fields, "cf:"+f.ID)
			}
		}
	}
	return s, nil
}

func (m *Module) getScreen(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	kind := q.Get("kind")
	if !slices.Contains([]string{"create", "edit", "view", "transition"}, kind) {
		platform.Error(w, 400, "kind must be create, edit, view or transition")
		return
	}
	projectID := ""
	if ref := q.Get("project"); ref != "" {
		p, _, err := m.project(ctx, m.viewer(r), ref)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		projectID = p.ID
	}
	typeID := q.Get("type")
	if typeID != "" && !uuidPattern.MatchString(typeID) {
		platform.Error(w, 400, "type must be an issue type ID")
		return
	}
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Screen")
		return
	}
	s, err := m.screenFor(ctx, projectID, typeID, kind)
	if err != nil {
		fail(w, err, "Screen")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putScreen(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in ScreenInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains([]string{"create", "edit", "view", "transition"}, in.Kind) {
		platform.Error(w, 400, "kind must be create, edit, view or transition")
		return
	}
	v := m.viewer(r)
	var projectID, typeID any
	if in.ProjectID != "" {
		p, can, err := m.project(ctx, v, in.ProjectID)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		if !can["administer"] {
			platform.Error(w, 403, "Only project administrators change its screens")
			return
		}
		projectID = p.ID
	} else if !v.Admin {
		platform.Error(w, 403, "Only administrators change screens for every project")
		return
	}
	if in.TypeID != "" {
		if !uuidPattern.MatchString(in.TypeID) {
			platform.Error(w, 400, "typeId must be an issue type ID")
			return
		}
		typeID = in.TypeID
	}
	if len(in.Fields) > 100 {
		platform.Error(w, 400, "A screen holds at most 100 fields")
		return
	}
	fields, err := m.fields(ctx)
	if err != nil {
		fail(w, err, "Screen")
		return
	}
	seen := map[string]bool{}
	for _, f := range in.Fields {
		ok := slices.Contains(SystemFields, f)
		if id, cf := strings.CutPrefix(f, "cf:"); cf {
			ok = slices.ContainsFunc(fields, func(d Field) bool { return d.ID == id && (d.OwnerID == "" || d.OwnerID == projectID) })
		}
		if !ok || seen[f] {
			platform.Error(w, 400, "Unknown or repeated field "+f)
			return
		}
		seen[f] = true
	}
	if in.Kind == "create" && len(in.Fields) > 0 && !seen["summary"] {
		platform.Error(w, 400, "A create screen needs the summary")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if typeID != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issue_types WHERE tenant_id=$1 AND id::text=$2)`, tenantOf(ctx), in.TypeID).Scan(&ok); err != nil || !ok {
				return refuse(400, "Unknown issue type")
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_screens WHERE tenant_id=$1 AND project_id IS NOT DISTINCT FROM $2::uuid AND type_id IS NOT DISTINCT FROM $3::uuid AND kind=$4`,
			tenantOf(ctx), projectID, typeID, in.Kind); err != nil {
			return err
		}
		if len(in.Fields) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO work_screens(tenant_id,id,project_id,type_id,kind,fields,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
				tenantOf(ctx), platform.ID(), projectID, typeID, in.Kind, in.Fields, v.Name); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.screen.update", in.Kind, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Screen")
		return
	}
	s, err := m.screenFor(ctx, in.ProjectID, in.TypeID, in.Kind)
	if err != nil {
		fail(w, err, "Screen")
		return
	}
	platform.JSON(w, 200, s)
}

// Principals.

// memberOf limits a query of users u to the people of tenant $1: members
// of a tenant, or for the platform, people who are not only members of
// other tenants.
const memberOf = `(CASE WHEN $1::bigint=1 THEN NOT EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id<>1) OR EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id=1)
 ELSE EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=u.id AND x.removed_at IS NULL AND x.tenant_id=$1) END)`

// principals offers people and groups to pickers. With project=, people who
// may browse that project (for assignees and mentions), to anyone who may
// browse it. Without, people and groups for rules, to administrators and
// project administrators. q narrows by name; at most 50 of each.
func (m *Module) principals(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	q = Cut(q, 64)
	out := Principals{People: []Principal{}, Groups: []Principal{}, Roles: []Principal{}}
	type person struct {
		id, name, role string
		groups         []string
	}
	people := func() ([]person, error) {
		rows, err := m.DB.Query(ctx, `SELECT u.id::text,u.username,u.role,COALESCE((SELECT array_agg(g.group_id::text) FROM iam_group_members g WHERE g.user_id=u.id AND g.tenant_id=$1),'{}')
 FROM users u WHERE u.status='active' AND COALESCE(to_jsonb(u)->>'kind','person')='person' AND `+memberOf+` AND ($2='' OR strpos(lower(u.username),$2)>0)
 ORDER BY lower(u.username) LIMIT 500`, tenantOf(ctx), q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var list []person
		for rows.Next() {
			var p person
			if err := rows.Scan(&p.id, &p.name, &p.role, &p.groups); err != nil {
				return nil, err
			}
			list = append(list, p)
		}
		return list, rows.Err()
	}
	if ref := r.URL.Query().Get("project"); ref != "" {
		p, _, err := m.project(ctx, v, ref)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		list, err := people()
		if err != nil {
			fail(w, err, "People")
			return
		}
		for _, x := range list {
			pv := Viewer{UserID: x.id, Admin: x.role == "admin", Groups: map[string]bool{}}
			for _, g := range x.groups {
				pv.Groups[g] = true
			}
			if Evaluate(pv, p.LeadID, p.rules)["browse"] {
				out.People = append(out.People, Principal{ID: x.id, Name: x.name})
				if len(out.People) == 50 {
					break
				}
			}
		}
		platform.JSON(w, 200, out)
		return
	}
	allowed := v.Admin
	if !allowed {
		cans, _, err := m.browsable(ctx, v)
		if err != nil {
			fail(w, err, "People")
			return
		}
		for _, c := range cans {
			allowed = allowed || c["administer"]
		}
		if s, err := m.settings(ctx); err == nil && mayCreateProjects(v, s.CreateRole) {
			allowed = true
		}
	}
	if !allowed {
		platform.Error(w, 403, "Only project administrators choose who rules apply to")
		return
	}
	list, err := people()
	if err != nil {
		fail(w, err, "People")
		return
	}
	for _, x := range list {
		out.People = append(out.People, Principal{ID: x.id, Name: x.name})
		if len(out.People) == 50 {
			break
		}
	}
	if rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM iam_groups WHERE tenant_id=$1 AND ($2='' OR strpos(lower(name),$2)>0) ORDER BY lower(name) LIMIT 50`, tenantOf(ctx), q); err == nil {
		if g, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Principal]); err == nil && g != nil {
			out.Groups = g
		}
	}
	if roles, err := m.roles(ctx); err == nil {
		for _, x := range roles {
			out.Roles = append(out.Roles, Principal{ID: x.ID, Name: x.Name})
		}
	}
	platform.JSON(w, 200, out)
}
