package work

// Custom projects (docs/WORK.md, Custom Projects): Create Project's own
// choice beside the templates, where the person says which issue types,
// statuses, fields and options the project has. Its statuses, fields and
// workflow are the project's own, so its administrators change them later
// without touching other projects.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV46 keeps the tab a project opens on when its template does not say.
const schemaV46 = `
ALTER TABLE work_projects ADD COLUMN IF NOT EXISTS view text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('work',46) ON CONFLICT DO NOTHING;`

const (
	customID = "custom"
	// A board shows at most 20 columns, one for each status.
	maxCustomStatuses = 20
	maxCustomTypes    = 30
	maxCustomFields   = 50
)

// customTemplate is what a custom project counts as. Create Project offers it
// apart from the templates, so builtinTemplates leaves it out.
var customTemplate = builtinTemplate{id: customID, name: "Custom", workflow: "simple", board: "kanban", view: "board"}

// customViews are the tabs a custom project may open on.
var customViews = []string{"summary", "timeline", "backlog", "board", "list", "calendar", "queues"}

// customFieldTypes are those that need no more than a name and options.
var customFieldTypes = []string{"text", "longtext", "number", "date", "datetime", "select", "multiselect", "checkbox", "user", "group", "label", "url", "money", "duration"}

// CustomProject is the set-up of a project made without a template.
type CustomProject struct {
	// IssueTypes are named; one Work lacks is made with its icon, which
	// needs an administrator unless a built-in template brings it.
	IssueTypes []TemplateType `json:"issueTypes"`
	// Statuses are the board's columns, in order; issues start in the first.
	Statuses []TemplateStatus     `json:"statuses"`
	Fields   []CustomProjectField `json:"fields"`
	// Board is scrum, with sprints and a backlog, or kanban.
	Board string `json:"board"`
	// View is the tab the project opens on.
	View string `json:"view"`
	// FreeMoves turns workflow limits off; true when left out.
	FreeMoves *bool `json:"freeMoves,omitempty"`
	// Desk turns the service desk and its portal on.
	Desk bool `json:"desk"`
}

// CustomProjectField is a field the new project owns.
type CustomProjectField struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Options are the choices of a select, multiselect or checkbox field.
	Options []string `json:"options"`
}

// customInput checks a custom set-up and fills what was left out.
func (m *Module) customInput(ctx context.Context, v Viewer, in CustomProject, maxLevel int) (CustomProject, []Field, error) {
	bad := func(err error) (CustomProject, []Field, error) { return in, nil, err }
	var err error
	if len(in.IssueTypes) == 0 || len(in.IssueTypes) > maxCustomTypes {
		return bad(refuse(400, fmt.Sprintf("Choose 1 to %d issue types", maxCustomTypes)))
	}
	known, err := m.issueTypes(ctx)
	if err != nil {
		return bad(err)
	}
	seen, standard := map[string]bool{}, false
	for i := range in.IssueTypes {
		t := &in.IssueTypes[i]
		if t.Name, err = line(t.Name, 60, "Issue type"); err != nil {
			return bad(err)
		}
		key := strings.ToLower(t.Name)
		if t.Name == "" || seen[key] {
			return bad(refuse(400, "Every issue type needs a name of its own"))
		}
		seen[key] = true
		if j := slices.IndexFunc(known, func(x IssueType) bool { return strings.EqualFold(x.Name, t.Name) }); j >= 0 {
			if known[j].Archived || known[j].Level > maxLevel {
				return bad(refuse(409, "The issue type "+known[j].Name+" is archived; choose another, or restore it in Work Settings"))
			}
			standard = standard || known[j].Level >= 0
			continue
		}
		standard = true
		if slices.ContainsFunc(templateTypes, func(x IssueType) bool { return strings.EqualFold(x.Name, t.Name) }) {
			continue
		}
		if !v.Admin {
			return bad(refuse(403, "Only administrators add new issue types; choose from those Work has"))
		}
		if t.Icon == "" {
			t.Icon = "square-check"
		}
		if !iconPattern.MatchString(t.Icon) {
			return bad(refuse(400, "Icon is not one of the offered icons"))
		}
	}
	if !standard {
		return bad(refuse(400, "Sub-tasks need an issue to be part of; choose another issue type too"))
	}

	if len(in.Statuses) == 0 || len(in.Statuses) > maxCustomStatuses {
		return bad(refuse(400, fmt.Sprintf("Add 1 to %d statuses", maxCustomStatuses)))
	}
	seen = map[string]bool{}
	for i := range in.Statuses {
		s := &in.Statuses[i]
		if s.Name, err = line(s.Name, 60, "Status"); err != nil {
			return bad(err)
		}
		key := strings.ToLower(s.Name)
		if s.Name == "" || seen[key] {
			return bad(refuse(400, "Every status needs a name of its own"))
		}
		seen[key] = true
		if !slices.Contains([]string{stTodo, stDoing, stDone}, s.Category) {
			return bad(refuse(400, "A status counts as todo, in_progress or done"))
		}
	}

	if len(in.Fields) > maxCustomFields {
		return bad(refuse(400, fmt.Sprintf("At most %d fields; add more later in Project Settings", maxCustomFields)))
	}
	seen = map[string]bool{}
	fields := make([]Field, 0, len(in.Fields))
	for i := range in.Fields {
		f := &in.Fields[i]
		if !slices.Contains(customFieldTypes, f.Type) {
			return bad(refuse(400, "A field's type must be one of "+strings.Join(customFieldTypes, ", ")))
		}
		checked, err := m.fieldInput(ctx, FieldInput{Name: f.Name, Type: f.Type, Options: customOptions(f.Options), Position: i}, nil)
		if err != nil {
			return bad(err)
		}
		f.Name = checked.Name
		key := strings.ToLower(f.Name)
		if seen[key] {
			return bad(refuse(400, "Every field needs a name of its own"))
		}
		seen[key] = true
		fields = append(fields, Field{ID: platform.ID(), Name: checked.Name, Type: checked.Type, Options: checked.Options, TypeIDs: checked.TypeIDs,
			Validation: checked.Validation, ViewAccess: checked.ViewAccess, EditAccess: checked.EditAccess, Position: i})
	}

	if in.Board == "" {
		in.Board = "kanban"
	}
	if in.Board != "kanban" && in.Board != "scrum" {
		return bad(refuse(400, "board is kanban or scrum"))
	}
	if in.View == "" {
		in.View = "board"
	}
	if !slices.Contains(customViews, in.View) {
		return bad(refuse(400, "view must be one of "+strings.Join(customViews, ", ")))
	}
	if in.View == "backlog" && in.Board != "scrum" || in.View == "queues" && !in.Desk {
		return bad(refuse(400, "The project would open on a tab it does not have"))
	}
	if in.FreeMoves == nil {
		free := true
		in.FreeMoves = &free
	}
	return in, fields, nil
}

// customOptions gives each choice an ID; two that read alike as IDs, such as
// names in another script, are numbered.
func customOptions(values []string) []Option {
	out, used := []Option{}, map[string]bool{}
	for _, v := range values {
		id := slug(v)
		for n := 2; used[id]; n++ {
			id = strings.Trim(slug(v)[:min(len(slug(v)), 36)], "-") + "-" + strconv.Itoa(n)
		}
		used[id] = true
		out = append(out, Option{ID: id, Value: v})
	}
	return out
}

// customTypesTx are the issue types of a custom project, made when missing.
func customTypesTx(ctx context.Context, tx pgx.Tx, in CustomProject, maxLevel int) ([]string, error) {
	names := make([]string, len(in.IssueTypes))
	for i, t := range in.IssueTypes {
		names[i] = t.Name
	}
	// The ones built-in templates bring keep their icon and description.
	if _, err := templateTypesTx(ctx, tx, builtinTemplate{types: canonicalTypes(names)}, maxLevel); err != nil {
		return nil, err
	}
	for _, ty := range in.IssueTypes {
		if _, err := tx.Exec(ctx, `INSERT INTO work_issue_types(tenant_id,id,name,icon,level,position)
 SELECT $1::bigint,$2,$3::text,$4,0,COALESCE((SELECT max(position)+1 FROM work_issue_types WHERE tenant_id=$1),0)
 WHERE NOT EXISTS(SELECT 1 FROM work_issue_types WHERE tenant_id=$1 AND lower(name)=lower($3))`, tenantOf(ctx), platform.ID(), ty.Name, ty.Icon); err != nil {
			return nil, err
		}
	}
	return templateTypesTx(ctx, tx, builtinTemplate{types: names}, maxLevel)
}

// canonicalTypes spells names as templateTypes does.
func canonicalTypes(names []string) []string {
	out := slices.Clone(names)
	for i, n := range out {
		if j := slices.IndexFunc(templateTypes, func(t IssueType) bool { return strings.EqualFold(t.Name, n) }); j >= 0 {
			out[i] = templateTypes[j].Name
		}
	}
	return out
}

// applyCustomTx gives a new project, whose issue types are set, the rest of
// its custom set-up.
func applyCustomTx(ctx context.Context, tx pgx.Tx, in CustomProject, fields []Field, projectID, by string) error {
	t := tenantOf(ctx)
	if _, err := tx.Exec(ctx, `UPDATE work_projects SET view=$3,free_moves=$4,desk=CASE WHEN $5 THEN jsonb_build_object('enabled',true) ELSE desk END WHERE tenant_id=$1 AND id::text=$2`,
		t, projectID, in.View, *in.FreeMoves, in.Desk); err != nil {
		return err
	}
	// Until someone adds rules, each status is reached from any other, also
	// with free moves off.
	def := Definition{Statuses: []string{}, Transitions: []Transition{}}
	for i, s := range in.Statuses {
		id := platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO work_statuses(tenant_id,id,name,category,position,project_id) VALUES($1,$2,$3,$4,$5,$6)`, t, id, s.Name, s.Category, i, projectID); err != nil {
			return err
		}
		def.Statuses = append(def.Statuses, id)
		def.Transitions = append(def.Transitions, Transition{ID: slug(s.Name) + "-" + strconv.Itoa(i+1), Name: s.Name, Global: true, To: id})
	}
	def.Initial = def.Statuses[0]
	raw, err := json.Marshal(normalized(def))
	if err != nil {
		return err
	}
	wf := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO work_workflows(tenant_id,id,name,description,published,definition,created_by,project_id) VALUES($1,$2,'Project Workflow','Every status is reached from any other.',1,$3,$4,$5)`, t, wf, raw, by, projectID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_versions(tenant_id,id,workflow_id,number,definition,note,published_by) VALUES($1,$2,$3,1,$4,'From Create Project',$5)`, t, platform.ID(), wf, raw, by); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,workflow_id) VALUES($1,$2,$3,$4)`, t, platform.ID(), projectID, wf); err != nil {
		return err
	}
	for _, f := range fields {
		if err := insertField(ctx, tx, f, projectID, by); err != nil {
			return err
		}
	}
	return templateBoardTx(ctx, tx, projectID, in.Board, by)
}
