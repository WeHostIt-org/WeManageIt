package work

// What a project owns (docs/WORK.md, A Project's Own Setup): statuses, custom
// fields and workflows that belong to one project and are run by its
// administrators, beside the shared ones that administrators run.

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV42 lets statuses, fields and workflows belong to a project. Names
// are unique among the shared ones and within a project (indexesV42).
const schemaV42 = `
ALTER TABLE work_statuses ADD COLUMN IF NOT EXISTS project_id uuid REFERENCES work_projects(id) ON DELETE CASCADE;
ALTER TABLE work_field_defs ADD COLUMN IF NOT EXISTS project_id uuid REFERENCES work_projects(id) ON DELETE CASCADE;
ALTER TABLE work_workflows ADD COLUMN IF NOT EXISTS project_id uuid REFERENCES work_projects(id) ON DELETE CASCADE;
INSERT INTO module_migrations VALUES('work',42) ON CONFLICT DO NOTHING;`

// indexesV42 replaces the names' rules; it runs once tenant_id is there.
const indexesV42 = `
DROP INDEX IF EXISTS work_statuses_name;
CREATE UNIQUE INDEX work_statuses_name ON work_statuses(tenant_id,COALESCE(project_id,'00000000-0000-0000-0000-000000000000'::uuid),lower(name));
DROP INDEX IF EXISTS work_workflows_name;
CREATE UNIQUE INDEX work_workflows_name ON work_workflows(tenant_id,COALESCE(project_id,'00000000-0000-0000-0000-000000000000'::uuid),lower(name));`

// maxOwned bounds each kind of thing a project owns.
const maxOwned = 100

// mayOwn says whether a person changes the setup of an owner: a project's
// administrators theirs, administrators the shared one (owner empty) too.
func (m *Module) mayOwn(ctx context.Context, v Viewer, owner string) error {
	if owner == "" {
		if !v.Admin {
			return refuse(403, "Only administrators change what every project shares")
		}
		return nil
	}
	p, can, err := m.project(ctx, v, owner)
	if err != nil {
		return err
	}
	if p.ID != owner {
		return refuse(400, "ownerProjectId is a project's ID")
	}
	if !can["administer"] {
		return refuse(403, "Only project administrators change what the project owns")
	}
	if p.ArchivedAt != nil {
		return refuse(409, "The project is archived; restore it first")
	}
	return nil
}

// mayChange checks who may change a status or field that exists.
func (m *Module) mayChange(ctx context.Context, tx pgx.Tx, r *http.Request, table, id string) error {
	v := m.viewer(r)
	var owner string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(project_id::text,'') FROM `+table+` WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&owner); err != nil {
		if !v.Admin {
			return refuse(403, "Only administrators change what every project shares")
		}
		return errNotFound
	}
	return m.mayOwn(ctx, v, owner)
}

// roomForOwned refuses a project more than maxOwned rows of a table.
func roomForOwned(ctx context.Context, tx pgx.Tx, table, owner string) error {
	if owner == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM work_projects WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, tenantOf(ctx), owner); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE tenant_id=$1 AND project_id::text=$2`, tenantOf(ctx), owner).Scan(&n); err != nil {
		return err
	}
	if n >= maxOwned {
		return refuse(409, "A project owns at most 100 of these; archived ones count")
	}
	return nil
}

// ownWorkflow reads the workflow a request names and checks that the person
// may change it, answering the request otherwise.
func (m *Module) ownWorkflow(w http.ResponseWriter, r *http.Request, what string) (Workflow, Viewer, bool) {
	ctx, v := r.Context(), m.viewer(r)
	wf, err := m.workflow(ctx, r.PathValue("id"))
	if err != nil && !v.Admin {
		// What does not exist and what someone may not change look alike.
		platform.Error(w, 403, "Only administrators "+what)
		return wf, v, false
	}
	if err == nil {
		err = m.mayOwn(ctx, v, wf.OwnerID)
	}
	if err != nil {
		if !v.Admin {
			platform.Error(w, 403, "Only administrators "+what)
		} else {
			fail(w, err, "Workflow")
		}
		return wf, v, false
	}
	return wf, v, true
}

// outside are the actions that reach outside the project: only
// administrators add them.
var outside = []string{"webhook", "flow"}

// withoutOutside drops them from a definition.
func withoutOutside(d Definition) Definition {
	raw, _ := json.Marshal(d)
	var out Definition
	_ = json.Unmarshal(raw, &out)
	for i := range out.Transitions {
		out.Transitions[i].Actions = slices.DeleteFunc(out.Transitions[i].Actions, func(s Step) bool { return slices.Contains(outside, s.Type) })
	}
	return normalized(out)
}

// addsOutside says whether d has such an action that no known definition has
// on the same transition. Moving a transition's start or changing what must
// hold for it counts as new too: the action would run at other times.
func addsOutside(d Definition, known ...Definition) bool {
	type key struct{ transition, step string }
	had := map[key]int{}
	shape := func(t Transition) string {
		t.Name, t.Actions = "", nil
		raw, _ := json.Marshal(t)
		return string(raw)
	}
	for _, k := range known {
		seen := map[key]int{}
		for _, t := range k.Transitions {
			for _, s := range t.Actions {
				raw, _ := json.Marshal(s)
				seen[key{shape(t), string(raw)}]++
			}
		}
		for x, n := range seen {
			had[x] = max(had[x], n)
		}
	}
	for _, t := range d.Transitions {
		for _, s := range t.Actions {
			if !slices.Contains(outside, s.Type) {
				continue
			}
			raw, _ := json.Marshal(s)
			k := key{shape(t), string(raw)}
			if had[k]--; had[k] < 0 {
				return true
			}
		}
	}
	return false
}

// savedOwned is what a saved template keeps of what its project owned; a
// new project gets its own copies.
type savedOwned struct {
	Statuses  []Status   `json:"statuses"`
	Fields    []Field    `json:"fields"`
	Workflows []Workflow `json:"workflows"`
}

func (m *Module) captureOwned(ctx context.Context, projectID string, statuses []Status, fields []Field) (*savedOwned, error) {
	o := &savedOwned{Statuses: []Status{}, Fields: []Field{}, Workflows: []Workflow{}}
	for _, s := range statuses {
		if s.OwnerID == projectID {
			o.Statuses = append(o.Statuses, s)
		}
	}
	for _, f := range fields {
		if f.OwnerID == projectID && !f.Archived {
			f.Formula = f.formula
			o.Fields = append(o.Fields, f)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT `+workflowColumns+` FROM work_workflows WHERE tenant_id=$1 AND project_id::text=$2 AND published>0 AND NOT archived ORDER BY created_at,id`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Workflow, error) { return scanWorkflow(row) })
	if err != nil {
		return nil, err
	}
	for _, w := range list {
		w.Draft, w.DraftBy, w.DraftAt = nil, "", nil
		w.Definition = withoutOutside(w.Definition)
		o.Workflows = append(o.Workflows, w)
	}
	if len(o.Statuses)+len(o.Fields)+len(o.Workflows) == 0 {
		return nil, nil
	}
	return o, nil
}

// copyOwnedTx gives a new project copies of what a template's project owned,
// and answers the template naming the copies instead.
func copyOwnedTx(ctx context.Context, tx pgx.Tx, c savedTemplate, projectID, by string) (savedTemplate, error) {
	if c.Owned == nil {
		return c, nil
	}
	t, swap := tenantOf(ctx), []string{}
	for _, x := range c.Owned.Statuses {
		swap = append(swap, x.ID, platform.ID())
	}
	for _, x := range c.Owned.Fields {
		swap = append(swap, x.ID, platform.ID())
	}
	for _, x := range c.Owned.Workflows {
		swap = append(swap, x.ID, platform.ID())
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	var out savedTemplate
	if err := json.Unmarshal([]byte(strings.NewReplacer(swap...).Replace(string(raw))), &out); err != nil {
		return c, err
	}
	for _, s := range out.Owned.Statuses {
		if _, err := tx.Exec(ctx, `INSERT INTO work_statuses(tenant_id,id,name,category,position,archived,project_id) VALUES($1,$2,$3,$4,$5,$6,$7)`, t, s.ID, s.Name, s.Category, s.Position, s.Archived, projectID); err != nil {
			return c, err
		}
	}
	for _, f := range out.Owned.Fields {
		if err := insertField(ctx, tx, f, projectID, by); err != nil {
			return c, err
		}
	}
	for _, w := range out.Owned.Workflows {
		def, _ := json.Marshal(w.Definition)
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflows(tenant_id,id,name,description,published,definition,created_by,project_id) VALUES($1,$2,$3,$4,1,$5,$6,$7)`, t, w.ID, w.Name, w.Description, def, by, projectID); err != nil {
			return c, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_versions(tenant_id,id,workflow_id,number,definition,note,published_by) VALUES($1,$2,$3,1,$4,'From a project template',$5)`, t, platform.ID(), w.ID, def, by); err != nil {
			return c, err
		}
	}
	return out, nil
}

// insertField adds a custom field that belongs to a project.
func insertField(ctx context.Context, tx pgx.Tx, f Field, projectID, by string) error {
	opts, _ := json.Marshal(f.Options)
	val, _ := json.Marshal(f.Validation)
	_, err := tx.Exec(ctx, `INSERT INTO work_field_defs(tenant_id,id,name,description,type,options,project_ids,type_ids,default_value,required,validation,view_access,edit_access,position,archived,created_by,plugin_type,project_id,formula)
 VALUES($1,$2,$3,$4,$5,$6,ARRAY[$7::uuid],$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$7::uuid,$18)`, tenantOf(ctx), f.ID, f.Name, f.Description, f.Type, opts, projectID, f.TypeIDs,
		nullJSON(f.Default), f.Required, val, f.ViewAccess, f.EditAccess, f.Position, f.Archived, by, f.PluginType, f.Formula)
	return err
}

// seenOwners keeps what is shared or owned by a project in cans.
func seenOwners[T any](list []T, owner func(T) string, cans map[string]Can) []T {
	return slices.DeleteFunc(list, func(x T) bool { return owner(x) != "" && !cans[owner(x)]["browse"] })
}
