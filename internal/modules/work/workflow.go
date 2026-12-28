package work

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
)

// Workflows (WK2). A workflow is the statuses an issue moves through and
// the transitions between them. Administrators edit a draft and publish
// it as a numbered version; every issue follows the published version of
// the workflow its project assigns to its type, and publishing moves the
// issues of statuses a version drops to the statuses the publisher maps
// them to (the first status when they map none).

// Definition is one version of a workflow.
type Definition struct {
	// Initial is the status a new issue starts in.
	Initial     string       `json:"initial"`
	Statuses    []string     `json:"statuses"`
	Transitions []Transition `json:"transitions"`
	// ReviewBySomeoneElse refuses a post-implementation review recorded
	// by the issue's assignee (by default the implementer may record it).
	ReviewBySomeoneElse bool `json:"reviewBySomeoneElse,omitempty"`
}

// Transition moves an issue from one of its statuses (or from any status,
// when global) to another.
type Transition struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	From   []string `json:"from"`
	Global bool     `json:"global"`
	To     string   `json:"to"`
	// Conditions decide who sees the transition; all must hold.
	Conditions []Step `json:"conditions"`
	// Validators must pass when it is used; all must hold.
	Validators []Step `json:"validators"`
	// Actions run when it is used (post-functions).
	Actions []Step `json:"actions"`
	// Approval, when set, holds the transition until someone approves it
	// in Approvals.
	Approval *TransitionApproval `json:"approval,omitempty"`
}

// TransitionApproval is who approves a transition before it happens.
type TransitionApproval struct {
	// Roles may approve (admin, operator, viewer); admin and operator
	// when empty.
	Roles []string `json:"roles"`
	// Groups, when set, limit approvers to members of these groups.
	Groups []string `json:"groups"`
	// AllowSelf lets the person asking approve their own request.
	AllowSelf bool `json:"allowSelf"`
	// Hours until the request expires, 1 to 336 (72 by default).
	Hours int `json:"hours"`
}

// Step is a condition, validator or action. Type decides which other
// fields it reads.
//
// Conditions: who (roles assignee, reporter, lead, admin; groups;
// permissions), field (field, op eq, neq, set or empty, value).
// Validators: required (fields), links (linkTypeId, direction, category),
// children (category), freeze (class: checked against the Change Calendar).
// Actions: set_field (field, value), assign (to: reporter, lead, actor,
// none or a person's ID), clear_resolution, comment (text, visibility),
// create_linked (typeId, linkTypeId, text), update_related (relation parent,
// children or links with linkTypeId and direction; field and value, or
// statusId), notify (recipients: assignee,
// reporter, watchers, lead; text), webhook (url), flow (flowId).
type Step struct {
	Type        string   `json:"type"`
	Roles       []string `json:"roles,omitempty"`
	Groups      []string `json:"groups,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Field       string   `json:"field,omitempty"`
	Op          string   `json:"op,omitempty"`
	Value       string   `json:"value,omitempty"`
	Fields      []string `json:"fields,omitempty"`
	LinkTypeID  string   `json:"linkTypeId,omitempty"`
	Direction   string   `json:"direction,omitempty"`
	Category    string   `json:"category,omitempty"`
	Class       string   `json:"class,omitempty"`
	To          string   `json:"to,omitempty"`
	Recipients  []string `json:"recipients,omitempty"`
	Text        string   `json:"text,omitempty"`
	Visibility  string   `json:"visibility,omitempty"`
	TypeID      string   `json:"typeId,omitempty"`
	URL         string   `json:"url,omitempty"`
	FlowID      string   `json:"flowId,omitempty"`
	Relation    string   `json:"relation,omitempty"`
	StatusID    string   `json:"statusId,omitempty"`
}

// Workflow is a workflow with its published version and draft.
type Workflow struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Builtin     string      `json:"builtin"`
	Published   int         `json:"published"`
	Definition  Definition  `json:"definition"`
	Draft       *Definition `json:"draft"`
	DraftBy     string      `json:"draftBy"`
	DraftAt     *time.Time  `json:"draftAt"`
	Version     int         `json:"version"`
	Archived    bool        `json:"archived"`
	UpdatedAt   time.Time   `json:"updatedAt"`
	// Projects and Issues use it.
	Projects int               `json:"projects"`
	Issues   int               `json:"issues"`
	Versions []WorkflowVersion `json:"versions,omitempty"`
	// Counts is the number of issues in each status (administrators).
	Counts map[string]int `json:"counts,omitempty"`
	// OwnerID is the project it belongs to; empty when it is shared.
	OwnerID string `json:"ownerProjectId"`
}

// WorkflowVersion is a published version.
type WorkflowVersion struct {
	Number      int       `json:"number"`
	Note        string    `json:"note"`
	Moved       int       `json:"moved"`
	PublishedBy string    `json:"publishedBy"`
	PublishedAt time.Time `json:"publishedAt"`
}

// WorkflowInput creates a workflow (copyFrom: another workflow's ID, whose
// published version starts the draft) or changes its name, description
// and whether it is archived.
type WorkflowInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	CopyFrom    string `json:"copyFrom"`
	Archived    bool   `json:"archived"`
	Version     int    `json:"version"`
	// OwnerID makes the workflow one project's own when creating; it does
	// not change after.
	OwnerID string `json:"ownerProjectId,omitempty"`
}

// DraftInput saves a workflow's draft.
type DraftInput struct {
	Definition Definition `json:"definition"`
	Version    int        `json:"version"`
}

// PublishInput publishes the draft. statusMap moves issues of statuses the
// new version drops: old status ID to new; unmapped ones go to the
// initial status.
type PublishInput struct {
	Version   int               `json:"version"`
	Note      string            `json:"note"`
	StatusMap map[string]string `json:"statusMap"`
}

// SimulateInput walks a path of statuses through the draft (draft true)
// or the published version.
type SimulateInput struct {
	Path  []string `json:"path"`
	Draft bool     `json:"draft"`
}

// SimulatedStep is one step of a simulated path.
type SimulatedStep struct {
	From       string   `json:"from"`
	To         string   `json:"to"`
	OK         bool     `json:"ok"`
	Transition string   `json:"transition"`
	Notes      []string `json:"notes"`
}

// ProjectWorkflows is the workflow a project uses for each issue type:
// default for types without their own.
type ProjectWorkflows struct {
	Default string               `json:"default"`
	Types   []WorkflowAssignment `json:"types"`
	// Free turns the workflows' limits off: issues move from any status to
	// any other the project uses. Left out of a change, it stays as it is.
	Free *bool `json:"free,omitempty"`
}

// WorkflowAssignment assigns a workflow to an issue type in a project.
type WorkflowAssignment struct {
	TypeID     string `json:"typeId"`
	WorkflowID string `json:"workflowId"`
}

// querier is a pool or a transaction.
type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// Step types, by where they go.
var (
	conditionTypes = []string{"who", "field"}
	validatorTypes = []string{"required", "links", "children", "freeze", "review", "customer_approval"}
	actionTypes    = []string{"set_field", "assign", "clear_resolution", "comment", "create_linked", "update_related", "notify", "webhook", "flow"}
	whoRoles       = []string{"assignee", "reporter", "lead", "admin"}
	fieldOps       = []string{"eq", "neq", "set", "empty"}
	recipientKinds = []string{"assignee", "reporter", "watchers", "lead"}
	conditionField = []string{"priority", "assignee", "reporter", "labels", "components", "fixVersions", "dueDate", "description", "resolution",
		"originalEstimate", "remainingEstimate"}
	regexpID      = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)
	setFields     = []string{"priority", "labels", "dueDate", "remainingEstimate"}
	changeClasses = []string{"deploys", "updates", "remediation", "restores", "automation", "runbooks", "other"}
)

type builtinTransition struct {
	name   string
	from   []string
	global bool
	to     string
	edit   func(*Transition)
}

type builtinWorkflow struct {
	key, name, description string
	statuses               [][2]string
	transitions            []builtinTransition
}

// laterBuiltins are added to every tenant once, by seedServiceManagement,
// rather than with the first workflows.
var laterBuiltins = map[string]bool{"problem": true}

func globals(names ...string) []builtinTransition {
	out := []builtinTransition{}
	for _, n := range names {
		out = append(out, builtinTransition{name: n, global: true, to: n})
	}
	return out
}

// builtins are the workflows every tenant starts with. They are ordinary
// workflows: administrators change, copy and archive them.
var builtins = []builtinWorkflow{
	{"simple", "Simple", "To do, in progress and done, each reachable from any status.",
		[][2]string{{"To Do", "todo"}, {"In Progress", "in_progress"}, {"Done", "done"}}, globals("To Do", "In Progress", "Done")},
	{"scrum", "Scrum", "Stories and tasks through review, for sprints.",
		[][2]string{{"To Do", "todo"}, {"In Progress", "in_progress"}, {"In Review", "in_progress"}, {"Done", "done"}}, globals("To Do", "In Progress", "In Review", "Done")},
	{"kanban", "Kanban", "A backlog, work selected for development, and flow to done.",
		[][2]string{{"Backlog", "todo"}, {"Selected for Development", "todo"}, {"In Progress", "in_progress"}, {"Done", "done"}},
		globals("Backlog", "Selected for Development", "In Progress", "Done")},
	{"bug-triage", "Bug Triage", "New bugs are triaged before work starts.",
		[][2]string{{"New", "todo"}, {"Triaged", "todo"}, {"In Progress", "in_progress"}, {"Resolved", "done"}, {"Closed", "done"}},
		[]builtinTransition{{name: "Triage", from: []string{"New"}, to: "Triaged"}, {name: "Start Work", from: []string{"Triaged"}, to: "In Progress"},
			{name: "Resolve", from: []string{"In Progress"}, to: "Resolved"}, {name: "Reopen", from: []string{"Resolved", "Closed"}, to: "New"},
			{name: "Close", global: true, to: "Closed"}}},
	{"incident", "Incident", "Detected, mitigating, resolved, then the postmortem.",
		[][2]string{{"Detected", "todo"}, {"Mitigating", "in_progress"}, {"Resolved", "done"}, {"Postmortem", "done"}},
		[]builtinTransition{{name: "Mitigate", from: []string{"Detected"}, to: "Mitigating"}, {name: "Resolve", from: []string{"Detected", "Mitigating"}, to: "Resolved"},
			{name: "Start Postmortem", from: []string{"Resolved"}, to: "Postmortem"}, {name: "Reopen", from: []string{"Resolved"}, to: "Mitigating"}}},
	{"change", "Change", "A change is approved and scheduled, then implemented outside change freezes and verified.",
		[][2]string{{"Draft", "todo"}, {"Awaiting Approval", "todo"}, {"Scheduled", "todo"}, {"Implementing", "in_progress"}, {"Verifying", "in_progress"}, {"Closed", "done"}},
		[]builtinTransition{{name: "Submit", from: []string{"Draft"}, to: "Awaiting Approval"},
			{name: "Approve", from: []string{"Awaiting Approval"}, to: "Scheduled", edit: func(t *Transition) {
				t.Approval = &TransitionApproval{Roles: []string{"admin", "operator"}, Hours: 72}
			}},
			{name: "Back To Draft", from: []string{"Awaiting Approval", "Scheduled"}, to: "Draft"},
			{name: "Start Implementing", from: []string{"Scheduled"}, to: "Implementing", edit: func(t *Transition) {
				t.Validators = []Step{{Type: "freeze", Class: "other"}}
			}},
			{name: "Verify", from: []string{"Implementing"}, to: "Verifying"},
			{name: "Close", from: []string{"Verifying"}, to: "Closed", edit: func(t *Transition) {
				t.Validators = []Step{{Type: "review"}}
			}},
			{name: "Cancel", from: []string{"Draft", "Awaiting Approval", "Scheduled"}, to: "Closed"},
			// A change that was started is closed only with its review.
			{name: "Back Out", from: []string{"Implementing", "Verifying"}, to: "Closed", edit: func(t *Transition) {
				t.Validators = []Step{{Type: "review"}}
			}}}},
	{"problem", "Problem", "A problem is investigated, recorded as a known error with its workaround, then resolved by a change.",
		[][2]string{{"Open", "todo"}, {"Investigating", "in_progress"}, {"Known Error", "in_progress"}, {"Resolved", "done"}, {"Closed", "done"}},
		[]builtinTransition{{name: "Investigate", from: []string{"Open"}, to: "Investigating"},
			{name: "Record Known Error", from: []string{"Investigating"}, to: "Known Error"},
			{name: "Resolve", from: []string{"Investigating", "Known Error"}, to: "Resolved"},
			{name: "Close", from: []string{"Resolved"}, to: "Closed"}, {name: "Reopen", from: []string{"Resolved", "Closed"}, to: "Investigating"}}},
	{"service-request", "Service Request", "Requests wait for support or for the customer until resolved.",
		[][2]string{{"Waiting for Support", "todo"}, {"In Progress", "in_progress"}, {"Waiting for Customer", "in_progress"}, {"Resolved", "done"}, {"Closed", "done"}},
		[]builtinTransition{{name: "Start Work", from: []string{"Waiting for Support"}, to: "In Progress"},
			{name: "Ask Customer", from: []string{"In Progress"}, to: "Waiting for Customer"},
			{name: "Customer Replied", from: []string{"Waiting for Customer"}, to: "Waiting for Support"},
			{name: "Resolve", from: []string{"Waiting for Support", "In Progress", "Waiting for Customer"}, to: "Resolved"},
			{name: "Close", from: []string{"Resolved"}, to: "Closed"}, {name: "Reopen", from: []string{"Resolved"}, to: "Waiting for Support"}}},
}

// seedWorkflows creates the built-in workflows, the statuses they need,
// and assigns workflows to projects and issues made before workflows.
func seedWorkflows(ctx context.Context, tx pgx.Tx, t int64) error {
	var done bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_workflows WHERE tenant_id=$1)`, t).Scan(&done); err != nil || done {
		return err
	}
	ids := map[string]string{}
	rows, err := tx.Query(ctx, `SELECT id::text,lower(name) FROM work_statuses WHERE tenant_id=$1 AND project_id IS NULL`, t)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		ids[name] = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	position := len(ids)
	for _, b := range builtins {
		if laterBuiltins[b.key] {
			continue
		}
		if err := seedBuiltin(ctx, tx, t, b, ids, &position); err != nil {
			return err
		}
	}
	return seedAssignments(ctx, tx, t)
}

// seedBuiltin adds one built-in workflow, with the statuses it needs
// (statuses of the same name are shared).
func seedBuiltin(ctx context.Context, tx pgx.Tx, t int64, b builtinWorkflow, ids map[string]string, position *int) error {
	{
		def := Definition{Statuses: []string{}, Transitions: []Transition{}}
		for _, s := range b.statuses {
			id, ok := ids[strings.ToLower(s[0])]
			if !ok {
				id = platform.ID()
				if _, err := tx.Exec(ctx, `INSERT INTO work_statuses(tenant_id,id,name,category,position) VALUES($1,$2,$3,$4,$5)`, t, id, s[0], s[1], *position); err != nil {
					return err
				}
				*position++
				ids[strings.ToLower(s[0])] = id
			}
			def.Statuses = append(def.Statuses, id)
		}
		def.Initial = def.Statuses[0]
		for i, bt := range b.transitions {
			tr := Transition{ID: slug(bt.name) + "-" + strconv.Itoa(i+1), Name: bt.name, Global: bt.global, To: ids[strings.ToLower(bt.to)],
				From: []string{}, Conditions: []Step{}, Validators: []Step{}, Actions: []Step{}}
			for _, f := range bt.from {
				tr.From = append(tr.From, ids[strings.ToLower(f)])
			}
			if bt.edit != nil {
				bt.edit(&tr)
			}
			def.Transitions = append(def.Transitions, tr)
		}
		raw, _ := json.Marshal(def)
		id := platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflows(tenant_id,id,name,description,builtin,published,definition) VALUES($1,$2,$3,$4,$5,1,$6)`,
			t, id, b.name, b.description, b.key, raw); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_versions(tenant_id,id,workflow_id,number,definition,note,published_by) VALUES($1,$2,$3,1,$4,'Built in','WeManageIt')`,
			t, platform.ID(), id, raw); err != nil {
			return err
		}
	}
	return nil
}

// seedAssignments gives projects and issues made before workflows their
// template's workflow.
func seedAssignments(ctx context.Context, tx pgx.Tx, t int64) error {
	// Projects made before workflows get their template's.
	if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,workflow_id)
 SELECT p.tenant_id,gen_random_uuid(),p.id,w.id FROM work_projects p JOIN work_workflows w ON w.tenant_id=p.tenant_id AND w.builtin=CASE p.template WHEN 'software' THEN 'scrum' WHEN 'kanban' THEN 'kanban' WHEN 'incident' THEN 'incident' ELSE 'simple' END
 WHERE p.tenant_id=$1`, t); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues i SET workflow_id=a.workflow_id FROM work_workflow_assignments a WHERE a.tenant_id=i.tenant_id AND a.project_id=i.project_id AND a.type_id IS NULL
 AND i.tenant_id=$1 AND i.workflow_id IS NULL`, t); err != nil {
		return err
	}
	// Issues in a status their workflow lacks move to its first status,
	// with history, as publishing does.
	wrows, err := tx.Query(ctx, `SELECT id::text,definition FROM work_workflows WHERE tenant_id=$1`, t)
	if err != nil {
		return err
	}
	defs := map[string]Definition{}
	for wrows.Next() {
		var id string
		var raw []byte
		if err := wrows.Scan(&id, &raw); err != nil {
			wrows.Close()
			return err
		}
		var def Definition
		if json.Unmarshal(raw, &def) == nil {
			defs[id] = normalized(def)
		}
	}
	wrows.Close()
	if err := wrows.Err(); err != nil {
		return err
	}
	for id, def := range defs {
		if def.Initial == "" {
			continue
		}
		if _, err := moveAwayTx(ctx, tx, t, Viewer{Name: "WeManageIt"}, `workflow_id::text=$3`, []any{id}, def, nil, false); err != nil {
			return err
		}
	}
	return nil
}

// workflowOf is the workflow a project uses for an issue type: the type's
// own, the project's default, or the tenant's Simple workflow.
func workflowOf(ctx context.Context, q querier, projectID, typeID string) (string, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT workflow_id::text FROM work_workflow_assignments WHERE tenant_id=$1 AND project_id::text=$2 AND (type_id::text=$3 OR type_id IS NULL)
 ORDER BY type_id IS NULL LIMIT 1`, tenantOf(ctx), projectID, typeID).Scan(&id)
	if err == nil {
		return id, nil
	}
	err = q.QueryRow(ctx, `SELECT id::text FROM work_workflows WHERE tenant_id=$1 AND published>0 AND project_id IS NULL ORDER BY archived,builtin<>'simple',created_at LIMIT 1`, tenantOf(ctx)).Scan(&id)
	return id, err
}

// definition is a workflow's published version.
func definition(ctx context.Context, q querier, id string) (Definition, error) {
	var def Definition
	var raw []byte
	if err := q.QueryRow(ctx, `SELECT definition FROM work_workflows WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&raw); err != nil {
		return def, err
	}
	err := json.Unmarshal(raw, &def)
	return def, err
}

// placeTx puts an issue on the workflow its project and type use, and
// into that workflow's first status when its status is not in it.
func placeTx(ctx context.Context, tx pgx.Tx, v Viewer, issueID string) error {
	var projectID, typeID, statusID string
	if err := tx.QueryRow(ctx, `SELECT project_id::text,type_id::text,status_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID).Scan(&projectID, &typeID, &statusID); err != nil {
		return err
	}
	wf, err := workflowOf(ctx, tx, projectID, typeID)
	if err != nil {
		return err
	}
	def, err := projectDefinition(ctx, tx, projectID, wf)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET workflow_id=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID, wf); err != nil {
		return err
	}
	if slices.Contains(def.Statuses, statusID) || def.Initial == "" {
		return nil
	}
	return moveStatusTx(ctx, tx, v, issueID, statusID, def.Initial)
}

// moveStatusTx changes an issue's status outside a transition (its
// workflow changed), with the resolution its new category implies.
func moveStatusTx(ctx context.Context, tx pgx.Tx, v Viewer, issueID, from, to string) error {
	var fromName, toName, toCategory string
	_ = tx.QueryRow(ctx, `SELECT name FROM work_statuses WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), from).Scan(&fromName)
	if err := tx.QueryRow(ctx, `SELECT name,category FROM work_statuses WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), to).Scan(&toName, &toCategory); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET status_id=$3,resolution=CASE WHEN $4='done' THEN CASE WHEN resolution='' THEN 'done' ELSE resolution END ELSE '' END,
 resolved_at=CASE WHEN $4='done' THEN COALESCE(resolved_at,now()) ELSE NULL END,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`,
		tenantOf(ctx), issueID, to, toCategory); err != nil {
		return err
	}
	var projectID string
	if err := tx.QueryRow(ctx, `SELECT project_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID).Scan(&projectID); err != nil {
		return err
	}
	if err := enteredTx(ctx, tx, issueID, projectID, from, to); err != nil {
		return err
	}
	return historyTx(ctx, tx, issueID, v, "status", fromName, toName)
}

// Reading and editing workflows.

const workflowColumns = `id::text,name,description,builtin,published,definition,draft,draft_by,draft_at,version,archived,updated_at,COALESCE(project_id::text,'')`

func scanWorkflow(row pgx.Row) (Workflow, error) {
	var w Workflow
	var def, draft []byte
	err := row.Scan(&w.ID, &w.Name, &w.Description, &w.Builtin, &w.Published, &def, &draft, &w.DraftBy, &w.DraftAt, &w.Version, &w.Archived, &w.UpdatedAt, &w.OwnerID)
	if err != nil {
		return w, err
	}
	_ = json.Unmarshal(def, &w.Definition)
	w.Definition = normalized(w.Definition)
	if len(draft) > 0 && string(draft) != "null" {
		var d Definition
		if json.Unmarshal(draft, &d) == nil {
			d = normalized(d)
			w.Draft = &d
		}
	}
	return w, nil
}

// normalized gives a definition empty lists instead of nulls.
func normalized(d Definition) Definition {
	if d.Statuses == nil {
		d.Statuses = []string{}
	}
	if d.Transitions == nil {
		d.Transitions = []Transition{}
	}
	for i := range d.Transitions {
		t := &d.Transitions[i]
		for _, l := range []*[]Step{&t.Conditions, &t.Validators, &t.Actions} {
			if *l == nil {
				*l = []Step{}
			}
		}
		if t.From == nil {
			t.From = []string{}
		}
	}
	return d
}

// mayAdminWork is an instance administrator: they run what every project
// shares.
func mayAdminWork(v Viewer) bool { return v.Admin }

func (m *Module) listWorkflows(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Workflows")
		return
	}
	v := m.viewer(r)
	rows, err := m.DB.Query(ctx, `SELECT `+workflowColumns+` FROM work_workflows WHERE tenant_id=$1 ORDER BY archived,lower(name)`, tenantOf(ctx))
	if err != nil {
		fail(w, err, "Workflows")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Workflow, error) { return scanWorkflow(row) })
	if err != nil {
		fail(w, err, "Workflows")
		return
	}
	counts := map[string][2]int{}
	crow, err := m.DB.Query(ctx, `SELECT w.id::text,(SELECT count(DISTINCT project_id) FROM work_workflow_assignments a WHERE a.tenant_id=w.tenant_id AND a.workflow_id=w.id),
 (SELECT count(*) FROM work_issues i WHERE i.tenant_id=w.tenant_id AND i.workflow_id=w.id AND i.deleted_at IS NULL) FROM work_workflows w WHERE w.tenant_id=$1`, tenantOf(ctx))
	if err == nil {
		for crow.Next() {
			var id string
			var p, i int
			if crow.Scan(&id, &p, &i) == nil {
				counts[id] = [2]int{p, i}
			}
		}
		crow.Close()
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Workflows")
		return
	}
	list = seenOwners(list, func(wf Workflow) string { return wf.OwnerID }, cans)
	out := []Workflow{}
	for _, wf := range list {
		if mayAdminWork(v) || wf.OwnerID != "" && cans[wf.OwnerID]["administer"] {
			wf.Projects, wf.Issues = counts[wf.ID][0], counts[wf.ID][1]
		} else {
			// Others see names to choose from, not how workflows are built.
			if wf.Archived {
				continue
			}
			wf = Workflow{ID: wf.ID, Name: wf.Name, Description: wf.Description, Builtin: wf.Builtin, Published: wf.Published,
				Definition: Definition{Statuses: wf.Definition.Statuses, Initial: wf.Definition.Initial, Transitions: []Transition{}}, UpdatedAt: wf.UpdatedAt, OwnerID: wf.OwnerID}
		}
		out = append(out, wf)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) workflow(ctx context.Context, id string) (Workflow, error) {
	if !uuidPattern.MatchString(id) {
		return Workflow{}, errNotFound
	}
	return scanWorkflow(m.DB.QueryRow(ctx, `SELECT `+workflowColumns+` FROM work_workflows WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id))
}

func (m *Module) getWorkflow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, _, ok := m.ownWorkflow(w, r, "read how workflows are built")
	if !ok {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT number,note,moved,published_by,published_at FROM work_workflow_versions WHERE tenant_id=$1 AND workflow_id::text=$2 ORDER BY number DESC LIMIT 100`, tenantOf(ctx), wf.ID)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	if wf.Versions, err = pgx.CollectRows(rows, pgx.RowToStructByPos[WorkflowVersion]); err != nil {
		fail(w, err, "Workflow")
		return
	}
	_ = m.DB.QueryRow(ctx, `SELECT (SELECT count(DISTINCT project_id) FROM work_workflow_assignments WHERE tenant_id=$1 AND workflow_id::text=$2),
 (SELECT count(*) FROM work_issues WHERE tenant_id=$1 AND workflow_id::text=$2 AND deleted_at IS NULL)`, tenantOf(ctx), wf.ID).Scan(&wf.Projects, &wf.Issues)
	wf.Counts = map[string]int{}
	crow, err := m.DB.Query(ctx, `SELECT status_id::text,count(*) FROM work_issues WHERE tenant_id=$1 AND workflow_id::text=$2 GROUP BY 1`, tenantOf(ctx), wf.ID)
	if err == nil {
		for crow.Next() {
			var s string
			var n int
			if crow.Scan(&s, &n) == nil {
				wf.Counts[s] = n
			}
		}
		crow.Close()
	}
	platform.JSON(w, 200, wf)
}

func workflowMeta(in WorkflowInput) (WorkflowInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "A workflow needs a name")
	}
	in.Description, err = clean(in.Description, 1000, "Description")
	return in, err
}

func (m *Module) createWorkflow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	var in WorkflowInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in, err = workflowMeta(in); err != nil {
		fail(w, err, "Workflow")
		return
	}
	if err := m.mayOwn(ctx, v, in.OwnerID); err != nil {
		fail(w, err, "Workflow")
		return
	}
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Workflow")
		return
	}
	draft := Definition{}
	if in.CopyFrom != "" {
		src, err := m.workflow(ctx, in.CopyFrom)
		if err == nil && src.OwnerID != "" {
			err = m.mayOwn(ctx, v, src.OwnerID)
		}
		if err != nil {
			fail(w, err, "Workflow to copy")
			return
		}
		if src.OwnerID != "" && src.OwnerID != in.OwnerID {
			platform.Error(w, 400, "Another project owns this workflow, and its statuses; copy a shared one")
			return
		}
		draft = src.Definition
		if !v.Admin {
			draft = withoutOutside(draft)
		}
	} else {
		// To do, in progress and done, from the tenant's statuses.
		statuses, err := m.statuses(ctx)
		if err != nil {
			fail(w, err, "Workflow")
			return
		}
		for _, cat := range []string{"todo", "in_progress", "done"} {
			for _, s := range statuses {
				if s.Category == cat && !s.Archived && (s.OwnerID == "" || s.OwnerID == in.OwnerID) {
					draft.Statuses = append(draft.Statuses, s.ID)
					draft.Transitions = append(draft.Transitions, Transition{ID: slug(s.Name) + "-" + strconv.Itoa(len(draft.Transitions)+1), Name: s.Name, Global: true, To: s.ID})
					break
				}
			}
		}
		if len(draft.Statuses) > 0 {
			draft.Initial = draft.Statuses[0]
		}
	}
	draft = normalized(draft)
	raw, _ := json.Marshal(draft)
	id := platform.ID()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := roomForOwned(ctx, tx, "work_workflows", in.OwnerID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflows(tenant_id,id,name,description,draft,draft_by,draft_at,created_by,project_id) VALUES($1,$2,$3,$4,$5,$6,now(),$6,NULLIF($7,'')::uuid)`,
			tenantOf(ctx), id, in.Name, in.Description, raw, v.Name, in.OwnerID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.workflow.create", id, "success", nil, map[string]string{"name": in.Name, "copyFrom": in.CopyFrom, "project": in.OwnerID})
	})
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	wf, err := m.workflow(ctx, id)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	platform.JSON(w, 201, wf)
}

func (m *Module) updateWorkflow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, _, ok := m.ownWorkflow(w, r, "change workflows")
	if !ok {
		return
	}
	var in WorkflowInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in, err = workflowMeta(in); err != nil {
		fail(w, err, "Workflow")
		return
	}
	if in.Archived && !wf.Archived {
		var used bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_workflow_assignments WHERE tenant_id=$1 AND workflow_id::text=$2)`, tenantOf(ctx), wf.ID).Scan(&used)
		if used {
			platform.Error(w, 409, "Projects use this workflow; assign them another first")
			return
		}
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_workflows SET name=$4,description=$5,archived=$6,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$3`,
			tenantOf(ctx), wf.ID, in.Version, in.Name, in.Description, in.Archived)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this workflow; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.workflow.update", wf.ID, "success", map[string]any{"name": wf.Name, "archived": wf.Archived}, map[string]any{"name": in.Name, "archived": in.Archived})
	})
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	wf, err = m.workflow(ctx, wf.ID)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	platform.JSON(w, 200, wf)
}

// checkDefinition checks a definition against the shared statuses and its owner's,
// issue types, link types and fields. strict (publishing) also needs at
// least one status and transition targets inside the workflow.
func (m *Module) checkDefinition(ctx context.Context, d Definition, owner string, strict bool) (Definition, error) {
	d = normalized(d)
	statuses, err := m.statuses(ctx)
	if err != nil {
		return d, err
	}
	known := map[string]Status{}
	for _, s := range statuses {
		if s.OwnerID == "" || s.OwnerID == owner {
			known[s.ID] = s
		}
	}
	if len(d.Statuses) > 50 || len(d.Transitions) > 200 {
		return d, refuse(400, "A workflow has at most 50 statuses and 200 transitions")
	}
	in := map[string]bool{}
	for _, s := range d.Statuses {
		if _, ok := known[s]; !ok || in[s] {
			return d, refuse(400, "Unknown or repeated status "+s)
		}
		in[s] = true
	}
	if strict && len(d.Statuses) == 0 {
		return d, refuse(400, "A workflow needs at least one status")
	}
	if d.Initial == "" && len(d.Statuses) > 0 {
		d.Initial = d.Statuses[0]
	}
	if d.Initial != "" && !in[d.Initial] {
		return d, refuse(400, "The first status must be one of the workflow's statuses")
	}
	ids := map[string]bool{}
	for i := range d.Transitions {
		t := &d.Transitions[i]
		if t.Name, err = line(t.Name, 60, "Transition name"); err != nil {
			return d, err
		}
		if t.Name == "" {
			return d, refuse(400, "Every transition needs a name")
		}
		if t.ID == "" {
			t.ID = slug(t.Name) + "-" + strconv.Itoa(i+1)
		}
		if !regexpID.MatchString(t.ID) || ids[t.ID] {
			return d, refuse(400, "Transition IDs are unique, of letters, digits and dashes: "+t.Name)
		}
		ids[t.ID] = true
		if !in[t.To] {
			return d, refuse(400, t.Name+": the target status is not in the workflow")
		}
		if t.Global {
			t.From = []string{}
		} else {
			if len(t.From) == 0 {
				return d, refuse(400, t.Name+": choose the statuses it leaves from, or any status")
			}
			for _, f := range t.From {
				if !in[f] {
					return d, refuse(400, t.Name+": a status it leaves from is not in the workflow")
				}
			}
		}
		if len(t.Conditions)+len(t.Validators)+len(t.Actions) > 30 {
			return d, refuse(400, t.Name+": at most 30 rules")
		}
		for _, list := range []struct {
			steps []Step
			types []string
			what  string
		}{{t.Conditions, conditionTypes, "condition"}, {t.Validators, validatorTypes, "validator"}, {t.Actions, actionTypes, "action"}} {
			for j := range list.steps {
				if err := m.checkStep(ctx, &list.steps[j], list.types, known); err != nil {
					return d, refuse(400, t.Name+": "+list.what+" "+strconv.Itoa(j+1)+": "+err.Error())
				}
			}
		}
		if a := t.Approval; a != nil {
			if a.Hours == 0 {
				a.Hours = 72
			}
			if a.Hours < 1 || a.Hours > 336 {
				return d, refuse(400, t.Name+": an approval waits 1 to 336 hours")
			}
			if len(a.Roles) == 0 {
				a.Roles = []string{"admin", "operator"}
			}
			for _, role := range a.Roles {
				if !slices.Contains([]string{"admin", "operator", "viewer"}, role) {
					return d, refuse(400, t.Name+": approver roles are admin, operator and viewer")
				}
			}
			if a.Groups == nil {
				a.Groups = []string{}
			}
			for _, g := range a.Groups {
				if !uuidPattern.MatchString(g) {
					return d, refuse(400, t.Name+": unknown approver group")
				}
			}
		}
	}
	return d, nil
}

func (m *Module) checkStep(ctx context.Context, s *Step, types []string, statuses map[string]Status) error {
	if !slices.Contains(types, s.Type) {
		return fmt.Errorf("type must be one of %s", strings.Join(types, ", "))
	}
	var err error
	if s.Text, err = clean(s.Text, 2000, "Text"); err != nil {
		return err
	}
	if s.Value, err = line(s.Value, 500, "Value"); err != nil {
		return err
	}
	field := func(f string, list []string) error {
		if slices.Contains(list, f) {
			return nil
		}
		if id, ok := strings.CutPrefix(f, "cf:"); ok && uuidPattern.MatchString(id) {
			var exists bool
			_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_field_defs WHERE tenant_id=$1 AND id::text=$2 AND type<>'calculated')`, tenantOf(ctx), id).Scan(&exists)
			if exists {
				return nil
			}
		}
		return fmt.Errorf("unknown field %q", f)
	}
	category := func() error {
		if s.Category == "" {
			s.Category = "done"
		}
		if !slices.Contains([]string{"todo", "in_progress", "done"}, s.Category) {
			return fmt.Errorf("category must be todo, in_progress or done")
		}
		return nil
	}
	switch s.Type {
	case "who":
		for _, r := range s.Roles {
			if !slices.Contains(whoRoles, r) {
				return fmt.Errorf("roles are assignee, reporter, lead and admin")
			}
		}
		for _, p := range s.Permissions {
			if !knownPermission(p) {
				return fmt.Errorf("unknown permission %q", p)
			}
		}
		for _, g := range s.Groups {
			if !uuidPattern.MatchString(g) {
				return fmt.Errorf("unknown group")
			}
		}
	case "field":
		if !slices.Contains(fieldOps, s.Op) {
			return fmt.Errorf("op must be eq, neq, set or empty")
		}
		return field(s.Field, conditionField)
	case "required":
		if len(s.Fields) == 0 || len(s.Fields) > 30 {
			return fmt.Errorf("name 1 to 30 fields")
		}
		for _, f := range s.Fields {
			if err := field(f, conditionField); err != nil {
				return err
			}
		}
	case "links":
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_link_types WHERE tenant_id=$1 AND id::text=$2)`, tenantOf(ctx), s.LinkTypeID).Scan(&ok)
		if !uuidPattern.MatchString(s.LinkTypeID) || !ok {
			return fmt.Errorf("unknown link type")
		}
		if !slices.Contains([]string{"", "outward", "inward"}, s.Direction) {
			return fmt.Errorf("direction must be outward, inward or empty for both")
		}
		return category()
	case "children":
		return category()
	case "review", "customer_approval":
		// A change's review, or the customer's approval, must be recorded.
	case "freeze":
		if s.Class == "" {
			s.Class = "other"
		}
		if !slices.Contains(changeClasses, s.Class) {
			return fmt.Errorf("class must be one of %s", strings.Join(changeClasses, ", "))
		}
	case "set_field":
		if err := field(s.Field, setFields); err != nil {
			return err
		}
		if s.Field == "priority" {
			c, err := m.choices(ctx)
			if err != nil {
				return err
			}
			if ids := idsOf(c.Priorities, true); !slices.Contains(ids, s.Value) {
				return fmt.Errorf("priority must be one of %s", strings.Join(ids, ", "))
			}
		}
	case "assign":
		if !slices.Contains([]string{"reporter", "lead", "actor", "none"}, s.To) && !uuidPattern.MatchString(s.To) {
			return fmt.Errorf("to is reporter, lead, actor, none or a person's ID")
		}
	case "comment":
		if s.Text == "" {
			return fmt.Errorf("the comment is empty")
		}
		if s.Visibility == "" {
			s.Visibility = "internal"
		}
		if s.Visibility != "internal" && s.Visibility != "public" {
			return fmt.Errorf("visibility must be internal or public")
		}
	case "create_linked":
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issue_types WHERE tenant_id=$1 AND id::text=$2 AND level>=0)
 AND EXISTS(SELECT 1 FROM work_link_types WHERE tenant_id=$1 AND id::text=$3)`, tenantOf(ctx), s.TypeID, s.LinkTypeID).Scan(&ok)
		if !uuidPattern.MatchString(s.TypeID) || !uuidPattern.MatchString(s.LinkTypeID) || !ok {
			return fmt.Errorf("choose an issue type (not a sub-task) and a link type")
		}
		if s.Text == "" {
			s.Text = "Follow-up: {summary}"
		}
	case "update_related":
		return m.checkRelated(ctx, s, statuses, field)
	case "notify":
		if len(s.Recipients) == 0 {
			return fmt.Errorf("choose who is told")
		}
		for _, r := range s.Recipients {
			if !slices.Contains(recipientKinds, r) {
				return fmt.Errorf("recipients are assignee, reporter, watchers and lead")
			}
		}
	case "webhook":
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(s.URL) > 2000 {
			return fmt.Errorf("the webhook address must be https")
		}
	case "flow":
		if !uuidPattern.MatchString(s.FlowID) {
			return fmt.Errorf("choose a Flow")
		}
	}
	return nil
}

func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, v, ok := m.ownWorkflow(w, r, "change workflows")
	if !ok {
		return
	}
	var in DraftInput
	if !platform.Decode(w, r, &in) {
		return
	}
	def, err := m.checkDefinition(ctx, in.Definition, wf.OwnerID, false)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	if known := []Definition{wf.Definition}; !v.Admin {
		if wf.Draft != nil {
			known = append(known, *wf.Draft)
		}
		if addsOutside(def, known...) {
			platform.Error(w, 403, "Only administrators add webhooks and Flows to a workflow, or change the transition they are on")
			return
		}
	}
	raw, _ := json.Marshal(def)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_workflows SET draft=$4,draft_by=$5,draft_at=now(),version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$3`,
			tenantOf(ctx), wf.ID, in.Version, raw, v.Name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this workflow; reload it and try again")
		}
		return platform.AuditTx(ctx, tx, r, "work.workflow.draft", wf.ID, "success", nil, map[string]int{"statuses": len(def.Statuses), "transitions": len(def.Transitions)})
	})
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	wf, _ = m.workflow(ctx, wf.ID)
	platform.JSON(w, 200, wf)
}

func (m *Module) discardDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, _, ok := m.ownWorkflow(w, r, "change workflows")
	if !ok {
		return
	}
	if wf.Published == 0 {
		platform.Error(w, 409, "A workflow never published keeps its draft; archive it instead")
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_workflows SET draft=NULL,draft_by='',draft_at=NULL,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), wf.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.workflow.discard", wf.ID, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	wf, _ = m.workflow(ctx, wf.ID)
	platform.JSON(w, 200, wf)
}

// publishFreeze asks the Change Calendar, as the person, whether the
// workflow may change now. An edition without the Change Calendar does
// not stop it; a calendar that cannot be asked does.
func (m *Module) publishFreeze(ctx context.Context, r *http.Request, wf Workflow) error {
	if m.API == nil {
		return nil
	}
	code, body, err := m.callJSON(ctx, r, "POST", "/api/changes/check", map[string]any{"class": "other", "resource": "work-workflow:" + wf.ID, "label": "Work workflow " + wf.Name})
	if err == nil && code == 404 {
		return nil
	}
	if err != nil || code != 200 {
		return refuse(409, "The Change Calendar could not be checked; try again later")
	}
	var d struct{ Outcome, Reason string }
	if json.Unmarshal(body, &d) != nil {
		return refuse(409, "The Change Calendar could not be checked; try again later")
	}
	if d.Outcome == "block" || d.Outcome == "approval" || d.Outcome == "defer" {
		reason := Cut(d.Reason, 300)
		if reason == "" {
			reason = "a change freeze is on"
		}
		return refuse(409, "Not now: "+reason)
	}
	return nil
}

// publish makes the draft the published version and moves the issues of
// statuses it drops, in one transaction.
func (m *Module) publish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, v, ok := m.ownWorkflow(w, r, "publish workflows")
	if !ok {
		return
	}
	var in PublishInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in.Note, err = line(in.Note, 500, "Note"); err != nil {
		fail(w, err, "Workflow")
		return
	}
	if wf.Draft == nil {
		platform.Error(w, 409, "There is no draft to publish")
		return
	}
	def, err := m.checkDefinition(ctx, *wf.Draft, wf.OwnerID, true)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	for from, to := range in.StatusMap {
		if !uuidPattern.MatchString(from) || !slices.Contains(def.Statuses, to) {
			platform.Error(w, 400, "Every status is mapped to one of the new version's statuses")
			return
		}
	}
	// Publishing changes how every issue on the workflow moves: it asks
	// for a recent sign-in, and waits out change freezes (a freeze that
	// would need an approval refuses it too).
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	if err := m.publishFreeze(ctx, r, wf); err != nil {
		fail(w, err, "Workflow")
		return
	}
	raw, _ := json.Marshal(def)
	moved := 0
	number := wf.Published + 1
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_workflows SET definition=$4,published=$5,draft=NULL,draft_by='',draft_at=NULL,version=version+1,updated_at=now()
 WHERE tenant_id=$1 AND id::text=$2 AND version=$3`, tenantOf(ctx), wf.ID, in.Version, raw, number)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "Someone changed this workflow; reload it and try again")
		}
		// Issues in statuses the new version drops move, with history, in
		// batches and up to maxMoves. Those of projects that move freely
		// may stay in any status.
		n, err := moveAwayTx(ctx, tx, tenantOf(ctx), v, `workflow_id::text=$3 AND NOT EXISTS(SELECT 1 FROM work_projects p WHERE p.tenant_id=$1 AND p.id=work_issues.project_id AND p.free_moves)`, []any{wf.ID}, def, in.StatusMap, true)
		if err != nil {
			return err
		}
		moved = n
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_versions(tenant_id,id,workflow_id,number,definition,note,moved,published_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			tenantOf(ctx), platform.ID(), wf.ID, number, raw, in.Note, moved, v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.workflow.publish", wf.ID, "success", map[string]int{"version": wf.Published}, map[string]any{"version": number, "moved": moved, "note": in.Note})
	})
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	wf, _ = m.workflow(ctx, wf.ID)
	platform.JSON(w, 200, wf)
}

// simulate walks a path of statuses and says which transition each step
// would use and what it would check.
func (m *Module) simulate(w http.ResponseWriter, r *http.Request) {
	wf, _, ok := m.ownWorkflow(w, r, "simulate workflows")
	if !ok {
		return
	}
	var in SimulateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Path) < 2 || len(in.Path) > 50 {
		platform.Error(w, 400, "A path has 2 to 50 statuses")
		return
	}
	def := wf.Definition
	if in.Draft && wf.Draft != nil {
		def = *wf.Draft
	}
	platform.JSON(w, 200, Simulate(def, in.Path))
}

// Simulate walks a path through a definition.
func Simulate(def Definition, path []string) []SimulatedStep {
	out := []SimulatedStep{}
	for i := 1; i < len(path); i++ {
		from, to := path[i-1], path[i]
		step := SimulatedStep{From: from, To: to, Notes: []string{}}
		if i == 1 && from != def.Initial {
			step.Notes = append(step.Notes, "New issues start in another status")
		}
		for _, t := range def.Transitions {
			if t.To != to || !(t.Global || slices.Contains(t.From, from)) {
				continue
			}
			step.OK, step.Transition = true, t.Name
			if len(t.Conditions) > 0 {
				step.Notes = append(step.Notes, strconv.Itoa(len(t.Conditions))+" conditions decide who may use it")
			}
			if len(t.Validators) > 0 {
				step.Notes = append(step.Notes, strconv.Itoa(len(t.Validators))+" validators must pass")
			}
			if t.Approval != nil {
				step.Notes = append(step.Notes, "Waits for an approval")
			}
			if len(t.Actions) > 0 {
				step.Notes = append(step.Notes, strconv.Itoa(len(t.Actions))+" actions run")
			}
			break
		}
		if !step.OK {
			step.Notes = append(step.Notes, "No transition leads here from the previous status")
		}
		out = append(out, step)
	}
	return out
}

// exportWorkflow answers the published version (or the draft) as Markdown,
// for docs: statuses and transitions in tables. Webhook addresses show
// their host only, since they may carry credentials.
func (m *Module) exportWorkflow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wf, _, ok := m.ownWorkflow(w, r, "export workflows")
	if !ok {
		return
	}
	def := wf.Definition
	if r.URL.Query().Get("draft") == "true" && wf.Draft != nil {
		def = *wf.Draft
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		fail(w, err, "Workflow")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="workflow.md"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(Markdown(wf.Name, wf.Description, def, statuses)))
}

// Markdown describes a workflow for docs.
func Markdown(name, description string, def Definition, statuses []Status) string {
	names := map[string]Status{}
	for _, s := range statuses {
		names[s.ID] = s
	}
	cell := func(s string) string {
		return strings.NewReplacer("|", "\\|", "\n", " ", "\r", " ").Replace(s)
	}
	status := func(id string) string {
		if s, ok := names[id]; ok {
			return cell(s.Name)
		}
		return "?"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Workflow: %s\n\n", cell(name))
	if description != "" {
		fmt.Fprintf(&b, "%s\n\n", cell(description))
	}
	b.WriteString("## Statuses\n\n| Status | Category | |\n| --- | --- | --- |\n")
	for _, id := range def.Statuses {
		first := ""
		if id == def.Initial {
			first = "Issues start here"
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", status(id), strings.ReplaceAll(names[id].Category, "_", " "), first)
	}
	b.WriteString("\n## Transitions\n\n| Transition | From | To | Rules |\n| --- | --- | --- | --- |\n")
	for _, t := range def.Transitions {
		from := "Any status"
		if !t.Global {
			parts := []string{}
			for _, f := range t.From {
				parts = append(parts, status(f))
			}
			from = strings.Join(parts, ", ")
		}
		rules := []string{}
		for _, s := range t.Conditions {
			rules = append(rules, "Condition: "+s.Type)
		}
		for _, s := range t.Validators {
			rules = append(rules, "Validator: "+s.Type)
		}
		if t.Approval != nil {
			rules = append(rules, "Approval by "+strings.Join(t.Approval.Roles, " or "))
		}
		for _, s := range t.Actions {
			label := "Action: " + s.Type
			if s.Type == "webhook" {
				if u, err := url.Parse(s.URL); err == nil {
					label += " to " + u.Host
				}
			}
			rules = append(rules, cell(label))
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", cell(t.Name), from, status(t.To), strings.Join(rules, "; "))
	}
	return b.String()
}

// Project assignments.

func (m *Module) projectWorkflows(ctx context.Context, projectID string) (ProjectWorkflows, error) {
	out := ProjectWorkflows{Types: []WorkflowAssignment{}}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(type_id::text,''),workflow_id::text FROM work_workflow_assignments WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY type_id NULLS FIRST`, tenantOf(ctx), projectID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var a WorkflowAssignment
		if err := rows.Scan(&a.TypeID, &a.WorkflowID); err != nil {
			return out, err
		}
		if a.TypeID == "" {
			out.Default = a.WorkflowID
		} else {
			out.Types = append(out.Types, a)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if out.Default == "" {
		out.Default, _ = workflowOf(ctx, m.DB, projectID, "")
	}
	return out, m.DB.QueryRow(ctx, `SELECT free_moves FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&out.Free)
}

func (m *Module) getProjectWorkflows(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	out, err := m.projectWorkflows(ctx, p.ID)
	if err != nil {
		fail(w, err, "Workflows")
		return
	}
	platform.JSON(w, 200, out)
}

// putProjectWorkflows sets a project's workflows (project administrators)
// and moves its issues onto them: an issue whose status the new workflow
// lacks goes to its first status.
func (m *Module) putProjectWorkflows(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, can, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators choose its workflows")
		return
	}
	if p.ArchivedAt != nil {
		platform.Error(w, 409, "The project is archived; restore it first")
		return
	}
	var in ProjectWorkflows
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Types) > 50 {
		platform.Error(w, 400, "Too many issue types")
		return
	}
	check := func(id string) bool {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_workflows WHERE tenant_id=$1 AND id::text=$2 AND published>0 AND NOT archived AND (project_id IS NULL OR project_id=$3))`, tenantOf(ctx), id, p.ID).Scan(&ok)
		return uuidPattern.MatchString(id) && ok
	}
	if !check(in.Default) {
		platform.Error(w, 400, "Choose a published workflow for the project")
		return
	}
	seen := map[string]bool{}
	for _, a := range in.Types {
		if seen[a.TypeID] || !slices.Contains(p.IssueTypeIDs, a.TypeID) || !check(a.WorkflowID) {
			platform.Error(w, 400, "Each issue type of the project takes one published workflow")
			return
		}
		seen[a.TypeID] = true
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if _, err := tx.Exec(ctx, `DELETE FROM work_workflow_assignments WHERE tenant_id=$1 AND project_id=$2`, t, p.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,workflow_id) VALUES($1,$2,$3,$4)`, t, platform.ID(), p.ID, in.Default); err != nil {
			return err
		}
		for _, a := range in.Types {
			if _, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,type_id,workflow_id) VALUES($1,$2,$3,$4,$5)`, t, platform.ID(), p.ID, a.TypeID, a.WorkflowID); err != nil {
				return err
			}
		}
		if in.Free != nil {
			if _, err := tx.Exec(ctx, `UPDATE work_projects SET free_moves=$3 WHERE tenant_id=$1 AND id=$2`, t, p.ID, *in.Free); err != nil {
				return err
			}
		}
		if err := replaceProjectTx(ctx, tx, v, p.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.project.workflows", p.Key, "success", nil, in)
	})
	if err != nil {
		fail(w, err, "Workflows")
		return
	}
	out, err := m.projectWorkflows(ctx, p.ID)
	if err != nil {
		fail(w, err, "Workflows")
		return
	}
	platform.JSON(w, 200, out)
}

// replaceProjectTx puts every issue of a project on the workflow of its
// type, moving those whose status the workflow lacks.
func replaceProjectTx(ctx context.Context, tx pgx.Tx, v Viewer, projectID string) error {
	t := tenantOf(ctx)
	rows, err := tx.Query(ctx, `SELECT DISTINCT type_id::text FROM work_issues WHERE tenant_id=$1 AND project_id=$2`, t, projectID)
	if err != nil {
		return err
	}
	var types []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		types = append(types, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	moved := 0
	for _, ty := range types {
		wf, err := workflowOf(ctx, tx, projectID, ty)
		if err != nil {
			return err
		}
		def, err := projectDefinition(ctx, tx, projectID, wf)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET workflow_id=$4 WHERE tenant_id=$1 AND project_id=$2 AND type_id::text=$3`, t, projectID, ty, wf); err != nil {
			return err
		}
		// In batches; more than maxMoves in all is refused.
		n, err := moveAwayTx(ctx, tx, t, v, `project_id::text=$3 AND type_id::text=$4`, []any{projectID, ty}, normalized(def), nil, true)
		if err != nil {
			return err
		}
		if moved += n; moved > maxMoves {
			return refuse(409, "This would move more than "+strconv.Itoa(maxMoves)+" issues at once; keep more of their statuses in the workflow")
		}
	}
	return nil
}
