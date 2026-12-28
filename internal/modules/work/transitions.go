package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// ApprovalKind is the kind of approval a transition waits for.
const ApprovalKind = "work"

// defaultWorkspace is where transition approvals wait (workspaces.DefaultID).
const defaultWorkspace = "00000000-0000-4000-8000-000000000001"

// AvailableTransition is a transition the caller may use now.
type AvailableTransition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ToID       string `json:"toId"`
	ToName     string `json:"toName"`
	ToCategory string `json:"toCategory"`
	// Approval says it waits for an approval before it happens.
	Approval bool `json:"approval"`
	// Missing lists fields a validator needs that the issue lacks:
	// system fields by name, custom fields as cf:<id>.
	Missing []string `json:"missing"`
}

// Transitions is what the caller may do with an issue's status.
type Transitions struct {
	Transitions []AvailableTransition `json:"transitions"`
	Pending     []Pending             `json:"pending"`
}

// Pending is a transition waiting for an approval.
type Pending struct {
	ID             string     `json:"id"`
	Transition     string     `json:"transition"`
	TransitionName string     `json:"transitionName"`
	ToID           string     `json:"toId"`
	State          string     `json:"state"`
	Message        string     `json:"message"`
	ApprovalID     string     `json:"approvalId"`
	RequestedBy    string     `json:"requestedBy"`
	RequestedName  string     `json:"requestedName"`
	DecidedBy      string     `json:"decidedBy"`
	CreatedAt      time.Time  `json:"createdAt"`
	DecidedAt      *time.Time `json:"decidedAt"`
}

// issueState is what conditions and validators read.
type issueState struct {
	summary, priority, assignee, reporter, resolution, due, description, orig, rem string
	labels, components, fixVersions                                                []string
	workflowID                                                                     string
	custom                                                                         map[string]string
}

func readState(ctx context.Context, q querier, issueID string) (issueState, error) {
	var s issueState
	var wf *string
	err := q.QueryRow(ctx, `SELECT summary,priority,assignee_id,reporter_id,resolution,COALESCE(to_char(due_date,'YYYY-MM-DD'),''),CASE WHEN description='' THEN '' ELSE 'set' END,
 COALESCE(original_estimate::text,''),COALESCE(remaining_estimate::text,''),labels,COALESCE((SELECT array_agg(c::text) FROM unnest(component_ids) c),'{}'),
 COALESCE((SELECT array_agg(c::text) FROM unnest(fix_version_ids) c),'{}'),workflow_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), issueID).
		Scan(&s.summary, &s.priority, &s.assignee, &s.reporter, &s.resolution, &s.due, &s.description, &s.orig, &s.rem, &s.labels, &s.components, &s.fixVersions, &wf)
	if err != nil {
		return s, err
	}
	if wf != nil {
		s.workflowID = *wf
	}
	s.custom = map[string]string{}
	rows, err := q.Query(ctx, `SELECT field_id::text,COALESCE(text_value,value#>>'{}',value::text) FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2`, tenantOf(ctx), issueID)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, val string
		if err := rows.Scan(&id, &val); err != nil {
			return s, err
		}
		s.custom[id] = val
	}
	return s, rows.Err()
}

// values is a field's value as text, none when empty.
func (s issueState) values(field string) []string {
	one := func(v string) []string {
		if v == "" {
			return nil
		}
		return []string{v}
	}
	switch field {
	case "priority":
		return one(s.priority)
	case "assignee":
		return one(s.assignee)
	case "reporter":
		return one(s.reporter)
	case "resolution":
		return one(s.resolution)
	case "dueDate":
		return one(s.due)
	case "description":
		return one(s.description)
	case "originalEstimate":
		return one(s.orig)
	case "remainingEstimate":
		return one(s.rem)
	case "labels":
		return s.labels
	case "components":
		return s.components
	case "fixVersions":
		return s.fixVersions
	}
	if id, ok := strings.CutPrefix(field, "cf:"); ok {
		if v, ok := s.custom[id]; ok && v != "" && v != "null" && v != "[]" {
			return []string{v}
		}
	}
	return nil
}

// allows decides a condition for a person.
func allows(c Step, s issueState, v Viewer, can Can, lead string) bool {
	switch c.Type {
	case "who":
		if len(c.Roles)+len(c.Groups)+len(c.Permissions) == 0 {
			return true
		}
		for _, r := range c.Roles {
			switch {
			case r == "assignee" && v.UserID != "" && v.UserID == s.assignee,
				r == "reporter" && v.UserID != "" && v.UserID == s.reporter,
				r == "lead" && v.UserID != "" && v.UserID == lead,
				r == "admin" && (v.Admin || can["administer"]):
				return true
			}
		}
		for _, g := range c.Groups {
			if v.Groups[g] {
				return true
			}
		}
		for _, p := range c.Permissions {
			if can[p] {
				return true
			}
		}
		return false
	case "field":
		vals := s.values(c.Field)
		has := slices.ContainsFunc(vals, func(x string) bool { return strings.EqualFold(x, c.Value) })
		switch c.Op {
		case "set":
			return len(vals) > 0
		case "empty":
			return len(vals) == 0
		case "eq":
			return has
		case "neq":
			return !has
		}
	}
	return false
}

// leaves says whether a transition leaves from a status: its own list,
// any status when global. From a status the workflow does not have, only
// transitions into its first status leave (so issues are never stuck,
// and never skip the workflow's steps).
func leaves(t Transition, def Definition, status string) bool {
	if !slices.Contains(def.Statuses, status) {
		return t.To == def.Initial && t.To != status
	}
	return t.Global && t.To != status || slices.Contains(t.From, status)
}

// usable is the transitions a person may use from the issue's status.
func usable(def Definition, status string, s issueState, v Viewer, can Can, lead string) []Transition {
	out := []Transition{}
	if !can["transition"] {
		return out
	}
	for _, t := range def.Transitions {
		if !leaves(t, def, status) {
			continue
		}
		ok := true
		for _, c := range t.Conditions {
			if !allows(c, s, v, can, lead) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, t)
		}
	}
	return out
}

// missing is the required fields a transition's validators need.
func missing(t Transition, s issueState) []string {
	out := []string{}
	for _, val := range t.Validators {
		if val.Type != "required" {
			continue
		}
		for _, f := range val.Fields {
			if len(s.values(f)) == 0 && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// issueWorkflow is the workflow an issue follows, placing it when it has
// none yet.
func (m *Module) issueWorkflow(ctx context.Context, v Viewer, x issueRef, s issueState) (string, Definition, error) {
	if s.workflowID == "" {
		err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error { return placeTx(ctx, tx, v, x.id) })
		if err != nil {
			return "", Definition{}, err
		}
		if err := m.DB.QueryRow(ctx, `SELECT workflow_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&s.workflowID); err != nil {
			return "", Definition{}, err
		}
	}
	def, err := projectDefinition(ctx, m.DB, x.projectID, s.workflowID)
	return s.workflowID, normalized(def), err
}

func (m *Module) listTransitions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	s, err := readState(ctx, m.DB, x.id)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	_, def, err := m.issueWorkflow(ctx, v, x, s)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	fields, err := m.fields(ctx)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.settleIssue(ctx, x.id)
	out := Transitions{Transitions: []AvailableTransition{}}
	if writable(x, p) == nil {
		for _, t := range usable(def, x.statusID, s, v, can, p.LeadID) {
			a := AvailableTransition{ID: t.ID, Name: t.Name, ToID: t.To, Approval: t.Approval != nil, Missing: shownMissing(missing(t, s), fields, can)}
			if i := slices.IndexFunc(statuses, func(st Status) bool { return st.ID == t.To }); i >= 0 {
				a.ToName, a.ToCategory = statuses[i].Name, statuses[i].Category
			}
			out.Transitions = append(out.Transitions, a)
		}
	}
	if out.Pending, err = m.pending(ctx, x.id, "waiting"); err != nil {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) pending(ctx context.Context, issueID, state string) ([]Pending, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,transition,transition_name,to_status::text,state,message,approval_id,requested_by,requested_name,decided_by,created_at,decided_at
 FROM work_pending_transitions WHERE tenant_id=$1 AND issue_id::text=$2 AND ($3='' OR state=$3) ORDER BY created_at DESC LIMIT 50`, tenantOf(ctx), issueID, state)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Pending])
	if list == nil {
		list = []Pending{}
	}
	return list, err
}

// transitionIssue uses a transition (transition, or the first usable one
// that leads to statusId). One with an approval answers 202 with the
// pending transition; it happens when someone approves it.
func (m *Module) transitionIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["transition"] {
		platform.Error(w, 403, "You may not change the status of issues in this project")
		return
	}
	var in TransitionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Resolution != "" {
		if err := m.checkResolution(ctx, in.Resolution); err != nil {
			fail(w, err, "Issue")
			return
		}
	}
	if in.Comment, err = clean(in.Comment, 65536, "Comment"); err != nil {
		fail(w, err, "Issue")
		return
	}
	s, err := readState(ctx, m.DB, x.id)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	wf, def, err := m.issueWorkflow(ctx, v, x, s)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	tr, err := m.pick(ctx, usable(def, x.statusID, s, v, can, p.LeadID), in)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if tr == nil {
		platform.Error(w, 409, "That transition is not available from this status")
		return
	}
	values, _, err := m.fieldValues(ctx, r, p, x.typeID, can, in.Fields, false)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if tr.Approval != nil {
		m.requestApproval(w, r, v, x, p, wf, *tr, in, s, can)
		return
	}
	after, err := m.apply(ctx, r, v, can, x, p, *tr, in, values, "", m.chainOf(ctx))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.runAfter(ctx, x, p, after)
	m.respondIssue(w, ctx, v, x.id, 200)
}

// pick finds the transition asked for: by ID, by the status it leads to, or
// by name, its own before its status's, as automation rules write it.
func (m *Module) pick(ctx context.Context, offered []Transition, in TransitionInput) (*Transition, error) {
	find := func(ok func(Transition) bool) *Transition {
		if i := slices.IndexFunc(offered, ok); i >= 0 {
			return &offered[i]
		}
		return nil
	}
	if in.Transition == "" {
		return find(func(t Transition) bool { return in.StatusID != "" && t.To == in.StatusID }), nil
	}
	if t := find(func(t Transition) bool { return t.ID == in.Transition }); t != nil {
		return t, nil
	}
	name := strings.TrimSpace(in.Transition)
	if t := find(func(t Transition) bool { return strings.EqualFold(t.Name, name) }); t != nil {
		return t, nil
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		return nil, err
	}
	return find(func(t Transition) bool {
		return slices.ContainsFunc(statuses, func(s Status) bool { return s.ID == t.To && strings.EqualFold(s.Name, name) })
	}), nil
}

// afterCommit is work a transition does once it has committed: notices,
// and whether webhooks or Flows wait in the queue.
type afterCommit struct {
	notices []Notice
	event   map[string]any
	// actor made the change; done says it ended in a done status.
	actorID, actorName string
	done               bool
	// chain is the Flows that led to the transition; queued actions carry it.
	chain  []string
	queued bool
}

// apply makes a transition in one transaction: field values from the
// request, validators, the status and resolution, in-database actions,
// the comment, history and audit.
func (m *Module) apply(ctx context.Context, r *http.Request, v Viewer, can Can, x issueRef, p projectRow, tr Transition, in TransitionInput, values map[string]*stored, approvedBy string, chain []string) (afterCommit, error) {
	var after afterCommit
	statuses, err := m.statuses(ctx)
	if err != nil {
		return after, err
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return after, err
	}
	find := func(id string) Status {
		if i := slices.IndexFunc(statuses, func(s Status) bool { return s.ID == id }); i >= 0 {
			return statuses[i]
		}
		return Status{}
	}
	from, to := find(x.statusID), find(tr.To)
	if to.ID == "" {
		return after, refuse(409, "The transition leads to a status that no longer exists")
	}
	// The Change Calendar is read as the person, before the transaction.
	for _, val := range tr.Validators {
		if val.Type == "freeze" {
			if err := m.freeze(ctx, r, val, x); err != nil {
				return after, err
			}
		}
	}
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var status string
		var wf *string
		var revision int
		if err := tx.QueryRow(ctx, `SELECT status_id::text,workflow_id::text,revision FROM work_issues WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL FOR UPDATE`, t, x.id).Scan(&status, &wf, &revision); err != nil {
			return errNotFound
		}
		if status != x.statusID || (in.Revision != 0 && in.Revision != revision) {
			return refuse(409, "Someone changed this issue; reload it and try again")
		}
		// The workflow is read again under the lock: a version published
		// meanwhile decides whether the transition still exists.
		if wf == nil {
			return refuse(409, "The workflow changed; reload the issue and try again")
		}
		def, err := projectDefinition(ctx, tx, p.ID, *wf)
		if err != nil {
			return err
		}
		def = normalized(def)
		i := slices.IndexFunc(def.Transitions, func(c Transition) bool { return c.ID == tr.ID })
		if i < 0 || transitionHash(def.Transitions[i]) != transitionHash(tr) || !leaves(def.Transitions[i], def, status) {
			return refuse(409, "The workflow changed; reload the issue and try again")
		}
		for fid, s := range values {
			if s == nil {
				if _, err := tx.Exec(ctx, `DELETE FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2 AND field_id::text=$3`, t, x.id, fid); err != nil {
					return err
				}
			} else if err := writeValue(ctx, tx, x.id, fid, s); err != nil {
				return err
			}
			if err := historyTx(ctx, tx, x.id, v, "cf:"+fid, "", "set during "+tr.Name); err != nil {
				return err
			}
		}
		s, err := readState(ctx, tx, x.id)
		if err != nil {
			return err
		}
		if err := validate(ctx, tx, tr, s, x.id, fields, can); err != nil {
			return err
		}
		resolution := ""
		if to.Category == "done" {
			resolution = in.Resolution
			if resolution == "" {
				resolution = s.resolution
			}
			if resolution == "" {
				resolution = "done"
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET status_id=$3,resolution=$4,resolved_at=CASE WHEN $4='' THEN NULL ELSE COALESCE(resolved_at,now()) END,revision=revision+1,updated_at=now()
 WHERE tenant_id=$1 AND id::text=$2`, t, x.id, to.ID, resolution); err != nil {
			return err
		}
		if from.ID != to.ID {
			if err := historyTx(ctx, tx, x.id, v, "status", from.Name, to.Name); err != nil {
				return err
			}
			if err := enteredTx(ctx, tx, x.id, x.projectID, from.ID, to.ID); err != nil {
				return err
			}
		}
		if s.resolution != resolution {
			if err := historyTx(ctx, tx, x.id, v, "resolution", s.resolution, resolution); err != nil {
				return err
			}
		}
		if approvedBy != "" {
			if err := historyTx(ctx, tx, x.id, v, "approval", "", approvedBy); err != nil {
				return err
			}
		}
		if in.Comment != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name) VALUES($1,$2,$3,$4,'internal',$5,$6)`,
				t, platform.ID(), x.id, in.Comment, v.UserID, v.Name); err != nil {
				return err
			}
		}
		event := map[string]any{"event": "work.transition", "issue": x.key, "summary": s.summary, "transition": tr.Name, "from": from.Name, "to": to.Name, "actor": v.Name}
		after = afterCommit{event: event, chain: chain, actorID: v.UserID, actorName: v.Name, done: to.Category == "done" && from.Category != "done"}
		for _, a := range tr.Actions {
			if err := m.act(ctx, tx, r, v, can, x, p, s, a, &after); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.transition", x.key, "success", map[string]string{"status": from.Name},
			map[string]string{"status": to.Name, "resolution": resolution, "transition": tr.Name, "approvedBy": approvedBy})
	})
	return after, err
}

// validate runs a transition's validators other than freeze. Custom
// fields the person may not see are never named.
func validate(ctx context.Context, tx pgx.Tx, tr Transition, s issueState, issueID string, fields []Field, can Can) error {
	if m := missing(tr, s); len(m) > 0 {
		return refuse(400, "Fill in first: "+missingText(m, fields, can))
	}
	return relations(ctx, tx, tr, issueID)
}

// relations runs a transition's link and child validators.
func relations(ctx context.Context, tx pgx.Tx, tr Transition, issueID string) error {
	t := tenantOf(ctx)
	for _, val := range tr.Validators {
		var open bool
		switch val.Type {
		case "links":
			// Issues the person may not see count too, but are never named.
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_links l JOIN work_issues o ON o.tenant_id=l.tenant_id AND o.deleted_at IS NULL
 AND o.id=CASE WHEN l.source_id::text=$2 THEN l.target_id ELSE l.source_id END JOIN work_statuses st ON st.id=o.status_id AND st.tenant_id=o.tenant_id
 WHERE l.tenant_id=$1 AND l.type_id::text=$3 AND st.category<>$5 AND (($4 IN ('','outward') AND l.source_id::text=$2) OR ($4 IN ('','inward') AND l.target_id::text=$2)))`,
				t, issueID, val.LinkTypeID, val.Direction, val.Category).Scan(&open); err != nil {
				return err
			}
			if open {
				return refuse(409, "Linked issues must be "+categoryName(val.Category)+" first")
			}
		case "children":
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_issues c JOIN work_statuses st ON st.id=c.status_id AND st.tenant_id=c.tenant_id
 WHERE c.tenant_id=$1 AND c.parent_id::text=$2 AND c.deleted_at IS NULL AND st.category<>$3)`, t, issueID, val.Category).Scan(&open); err != nil {
				return err
			}
			if open {
				return refuse(409, "Child issues must be "+categoryName(val.Category)+" first")
			}
		case "review":
			var reviewed bool
			if err := tx.QueryRow(ctx, `SELECT review IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, t, issueID).Scan(&reviewed); err != nil {
				return err
			}
			if !reviewed {
				return refuse(409, "Record the post-implementation review first")
			}
		case "customer_approval":
			if err := customersApproved(ctx, tx, issueID); err != nil {
				return err
			}
		}
	}
	return nil
}

func categoryName(c string) string {
	return map[string]string{"todo": "to do", "in_progress": "in progress", "done": "done"}[c]
}

// freeze asks the Change Calendar, as the person, whether a change may
// start now. When it cannot be asked, the transition is refused.
func (m *Module) freeze(ctx context.Context, r *http.Request, val Step, x issueRef) error {
	code, body, err := m.callJSON(ctx, r, "POST", "/api/changes/check", map[string]any{"class": val.Class, "resource": x.key, "label": "Work issue " + x.key})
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

// act runs one action inside the transition's transaction, or queues it
// for after the commit.
func (m *Module) act(ctx context.Context, tx pgx.Tx, r *http.Request, v Viewer, can Can, x issueRef, p projectRow, s issueState, a Step, after *afterCommit) error {
	t := tenantOf(ctx)
	switch a.Type {
	case "set_field":
		switch a.Field {
		case "priority":
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET priority=$3 WHERE tenant_id=$1 AND id::text=$2`, t, x.id, a.Value); err != nil {
				return err
			}
			return historyTx(ctx, tx, x.id, v, "priority", s.priority, a.Value)
		case "labels":
			if a.Value == "" || slices.Contains(s.labels, a.Value) || len(s.labels) >= 20 || !labelPattern.MatchString(a.Value) {
				return nil
			}
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET labels=array_append(labels,$3) WHERE tenant_id=$1 AND id::text=$2`, t, x.id, a.Value); err != nil {
				return err
			}
			return historyTx(ctx, tx, x.id, v, "labels", "", a.Value)
		case "dueDate":
			var due any
			if a.Value != "" {
				d, err := checkDate(&a.Value)
				if err != nil {
					return nil
				}
				due = *d
			}
			// A due date before the start is left out, as a bad date is.
			tag, err := tx.Exec(ctx, `UPDATE work_issues SET due_date=$3::date WHERE tenant_id=$1 AND id::text=$2 AND (start_date IS NULL OR $3::date IS NULL OR start_date<=$3::date)`, t, x.id, due)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			return historyTx(ctx, tx, x.id, v, "dueDate", s.due, a.Value)
		case "remainingEstimate":
			var rem any
			if n, err := strconv.Atoi(a.Value); err == nil && n >= 0 && n <= 10000000 {
				rem = n
			}
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET remaining_estimate=$3 WHERE tenant_id=$1 AND id::text=$2`, t, x.id, rem); err != nil {
				return err
			}
			return historyTx(ctx, tx, x.id, v, "remainingEstimate", s.rem, a.Value)
		}
		if id, ok := strings.CutPrefix(a.Field, "cf:"); ok {
			fields, err := m.fields(ctx)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(fields, func(f Field) bool { return f.ID == id })
			if i < 0 || fields[i].Archived {
				return nil
			}
			raw := json.RawMessage(a.Value)
			if !json.Valid(raw) {
				raw, _ = json.Marshal(a.Value)
			}
			st, err := fields[i].normalize(raw)
			if err != nil || st == nil || len(st.refs) > 0 {
				return nil
			}
			if err := writeValue(ctx, tx, x.id, id, st); err != nil {
				return err
			}
			return historyTx(ctx, tx, x.id, v, "cf:"+id+":"+fields[i].Name, s.custom[id], string(st.value))
		}
	case "assign":
		target := ""
		switch a.To {
		case "reporter":
			target = s.reporter
		case "lead":
			target = p.LeadID
		case "actor":
			target = v.UserID
		case "none":
		default:
			target = a.To
		}
		name := ""
		if target != "" {
			n, err := m.assignable(ctx, p, target)
			if err != nil {
				// Someone who may not work in the project is never assigned.
				return nil
			}
			name = n
		}
		if target == s.assignee {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET assignee_id=$3,assignee_name=$4 WHERE tenant_id=$1 AND id::text=$2`, t, x.id, target, name); err != nil {
			return err
		}
		if target != "" && target != v.UserID {
			after.notices = append(after.notices, Notice{UserID: target, Kind: "assigned", Title: "Assigned to You: " + x.key, Body: s.summary, Link: "#work/" + x.key})
		}
		return historyTx(ctx, tx, x.id, v, "assignee", s.assignee, name)
	case "clear_resolution":
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET resolution='',resolved_at=NULL WHERE tenant_id=$1 AND id::text=$2`, t, x.id); err != nil {
			return err
		}
		return historyTx(ctx, tx, x.id, v, "resolution", "", "")
	case "comment":
		_, err := tx.Exec(ctx, `INSERT INTO work_comments(tenant_id,id,issue_id,body,visibility,author_id,author_name) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			t, platform.ID(), x.id, a.Text, a.Visibility, v.UserID, v.Name)
		return err
	case "create_linked":
		// With the person's rights: no Create Issues, no follow-up.
		if !can["create"] || !slices.Contains(p.IssueTypeIDs, a.TypeID) {
			return historyTx(ctx, tx, x.id, v, "automation", "", "No follow-up issue: creating one is not allowed here")
		}
		summary := Cut(strings.NewReplacer("{key}", x.key, "{summary}", s.summary).Replace(a.Text), 255)
		key, err := m.newIssueTx(ctx, tx, v, p, a.TypeID, summary)
		if err != nil {
			return err
		}
		var other string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM work_issues WHERE tenant_id=$1 AND key=$2`, t, key).Scan(&other); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) VALUES($1,$2,$3,$4,$5,$6)`, t, platform.ID(), a.LinkTypeID, x.id, other, v.UserID); err != nil {
			return err
		}
		return historyTx(ctx, tx, x.id, v, "link", "", other)
	case "notify":
		for _, who := range a.Recipients {
			var ids []string
			switch who {
			case "assignee":
				ids = []string{s.assignee}
			case "reporter":
				ids = []string{s.reporter}
			case "lead":
				ids = []string{p.LeadID}
			case "watchers":
				rows, err := tx.Query(ctx, `SELECT user_id FROM work_watchers WHERE tenant_id=$1 AND issue_id::text=$2 LIMIT 500`, t, x.id)
				if err != nil {
					return err
				}
				for rows.Next() {
					var id string
					if rows.Scan(&id) == nil {
						ids = append(ids, id)
					}
				}
				rows.Close()
			}
			body := a.Text
			if body == "" {
				body = s.summary
			}
			for _, id := range ids {
				if id != "" && id != v.UserID {
					after.notices = append(after.notices, Notice{UserID: id, Kind: "notified", Title: Cut(after.event["transition"].(string), 60) + ": " + x.key, Body: Cut(body, 500), Link: "#work/" + x.key})
				}
			}
		}
	case "update_related":
		// A change that came from a related issue goes no further.
		if slices.Contains(after.chain, relatedMark) {
			return nil
		}
		return queueAction(ctx, tx, x, v, a, after)
	case "webhook", "flow":
		// They run after the response, from a bounded queue.
		return queueAction(ctx, tx, x, v, a, after)
	}
	return nil
}

// newIssueTx creates an issue with a summary, in its workflow's first
// status, reported by the person.
func (m *Module) newIssueTx(ctx context.Context, tx pgx.Tx, v Viewer, p projectRow, typeID, summary string) (string, error) {
	t := tenantOf(ctx)
	wf, err := workflowOf(ctx, tx, p.ID, typeID)
	if err != nil {
		return "", err
	}
	def, err := projectDefinition(ctx, tx, p.ID, wf)
	if err != nil || def.Initial == "" {
		return "", errors.Join(err, refuse(409, "The workflow has no first status"))
	}
	var number int64
	if err := tx.QueryRow(ctx, `UPDATE work_projects SET next_number=next_number+1 WHERE tenant_id=$1 AND id=$2 AND archived_at IS NULL RETURNING next_number-1`, t, p.ID).Scan(&number); err != nil {
		return "", refuse(409, "The project is archived; restore it first")
	}
	key := p.Key + "-" + strconv.FormatInt(number, 10)
	id := platform.ID()
	if _, err := tx.Exec(ctx, `INSERT INTO work_issues(tenant_id,id,project_id,number,key,type_id,summary,status_id,workflow_id,reporter_id,reporter_name,search)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,setweight(to_tsvector('simple',$5||' '||$7),'A'))`, t, id, p.ID, number, key, typeID, summary, def.Initial, wf, v.UserID, v.Name); err != nil {
		return "", err
	}
	if err := enteredTx(ctx, tx, id, p.ID, "", def.Initial); err != nil {
		return "", err
	}
	if err := rankLastTx(ctx, tx, p.ID, id); err != nil {
		return "", err
	}
	return key, historyTx(ctx, tx, id, v, "created", "", key)
}

// runAfter sends notices once a transition has committed, and wakes the
// queue for its webhooks and Flows: the response never waits for them.
func (m *Module) runAfter(ctx context.Context, x issueRef, p projectRow, a afterCommit) {
	m.send(ctx, p, a.notices)
	if a.event != nil && a.event["from"] != a.event["to"] {
		m.activity(ctx, p, x.id, map[bool]string{true: "resolved", false: "transitioned"}[a.done], a.actorID, a.actorName)
	}
	if a.queued && m.wake != nil {
		select {
		case m.wake <- struct{}{}:
		default:
		}
	}
}

// webhookClient posts to public addresses only, without following
// redirects.
var webhookClient = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{DialContext: probe.GuardedDialer(false, 5*time.Second).DialContext, Proxy: nil, TLSHandshakeTimeout: 5 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func postWebhook(ctx context.Context, address string, event map[string]any) error {
	body, _ := json.Marshal(event)
	return postBody(ctx, address, body, nil)
}

// postBody posts a JSON body with extra headers, through the webhook
// client (https and public addresses only).
func postBody(ctx context.Context, address string, body []byte, headers map[string]string) error {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, "POST", address, bytes.NewReader(body))
	if err != nil {
		return errors.New("bad address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeManageIt-Work")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := webhookClient.Do(req)
	if err != nil {
		return errors.New("the webhook could not be reached")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return errors.New("the webhook answered " + strconv.Itoa(resp.StatusCode))
	}
	return nil
}

// runFlow starts a Flow as the person who used the transition: it runs
// only if they may run it themself, and is skipped otherwise. It answers
// done, failed or skipped with a fixed note.
func (m *Module) runFlow(ctx context.Context, r *http.Request, id string, event map[string]any) (string, string) {
	var flow struct {
		Version int `json:"version"`
	}
	if err := m.read(ctx, r, "/api/flows/"+url.PathEscape(id), &flow); err != nil {
		return "skipped", "flow skipped: the person who used the transition may not run it"
	}
	code, _, err := m.callJSON(ctx, r, "POST", "/api/flows/"+url.PathEscape(id)+"/run", map[string]any{"version": flow.Version, "input": event})
	switch {
	case err != nil:
		return "failed", "flow failed: it could not be started"
	case code == 401 || code == 403 || code == 404:
		return "skipped", "flow skipped: the person who used the transition may not run it"
	case code >= 300:
		return "failed", "flow failed: it did not start"
	}
	return "done", ""
}

// Approvals. A waiting change is bound to what was asked for: the
// workflow and its version, the transition as defined, both statuses and
// the issue's revision (applyApproved, in pending.go, checks them all).

// requestApproval checks a transition as if it happened now, then holds
// it for an approval keyed by the waiting change.
func (m *Module) requestApproval(w http.ResponseWriter, r *http.Request, v Viewer, x issueRef, p projectRow, wf string, tr Transition, in TransitionInput, s issueState, can Can) {
	ctx := r.Context()
	if m.OpenApproval == nil {
		platform.Error(w, 409, "Approvals are not available")
		return
	}
	if ms := missing(tr, s); len(ms) > 0 && len(in.Fields) == 0 {
		fields, err := m.fields(ctx)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		platform.Error(w, 400, "Fill in first: "+missingText(ms, fields, can))
		return
	}
	m.settleIssue(ctx, x.id)
	t := tenantOf(ctx)
	var version int
	if err := m.DB.QueryRow(ctx, `SELECT published FROM work_workflows WHERE tenant_id=$1 AND id::text=$2`, t, wf).Scan(&version); err != nil {
		fail(w, err, "Issue")
		return
	}
	// Links and children are checked now too, not only once approved.
	if err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error { return relations(ctx, tx, tr, x.id) }); err != nil {
		fail(w, err, "Issue")
		return
	}
	var open bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_pending_transitions WHERE tenant_id=$1 AND issue_id::text=$2 AND state IN ('waiting','applying'))`, t, x.id).Scan(&open)
	if open {
		platform.Error(w, 409, "A status change of this issue already waits for an approval")
		return
	}
	id := platform.ID()
	a := tr.Approval
	// The approval names neither the issue nor its project, and lists only
	// for people who may browse the issue (ApprovalHidden).
	approval, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: defaultWorkspace, Kind: ApprovalKind, RunID: id, Key: "change",
		Title: Cut("Work status change: "+tr.Name, 200), Description: Cut("Requested by "+v.Name+". The issue shows on its own page, to those who may see it, with a link here.", 2000), RequireAuth: true, DisallowSelf: !a.AllowSelf,
		Roles: a.Roles, Timeout: time.Duration(a.Hours) * time.Hour, StartedBy: platform.CurrentUser(r)})
	if err != nil {
		platform.Error(w, 400, "The approval could not be opened; check the transition's approval settings")
		return
	}
	raw, _ := json.Marshal(in)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_pending_transitions(tenant_id,id,issue_id,workflow_id,transition,transition_name,from_status,to_status,input,approver_groups,approval_id,requested_by,requested_name,
 workflow_version,transition_hash,issue_revision,chain) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
			t, id, x.id, wf, tr.ID, tr.Name, x.statusID, tr.To, raw, a.Groups, approval.ID, v.UserID, v.Name, version, transitionHash(tr), x.revision, m.chainOf(ctx)); err != nil {
			if isUnique(err) {
				return refuse(409, "A status change of this issue already waits for an approval")
			}
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, "approval", "", "requested for "+tr.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.transition_request", x.key, "success", nil, map[string]string{"transition": tr.Name, "approval": approval.ID})
	})
	if err != nil {
		if m.CloseApproval != nil {
			m.CloseApproval(ctx, ApprovalKind, id)
		}
		fail(w, err, "Issue")
		return
	}
	list, err := m.pending(ctx, x.id, "waiting")
	if err != nil || len(list) == 0 {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, 202, list[0])
}

// cancelPending withdraws a waiting transition: the person who asked, or
// a project administrator.
func (m *Module) cancelPending(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	id := r.PathValue("id")
	var issueID, by string
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT issue_id::text,requested_by FROM work_pending_transitions WHERE tenant_id=$1 AND id::text=$2`,
		tenantOf(ctx), id).Scan(&issueID, &by) != nil {
		fail(w, errNotFound, "Pending change")
		return
	}
	x, _, can, err := m.issue(ctx, v, issueID)
	if err != nil {
		fail(w, err, "Pending change")
		return
	}
	if by != v.UserID && !can["administer"] {
		platform.Error(w, 403, "Only the person who asked or a project administrator withdraws it")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE work_pending_transitions SET state='cancelled',message='Withdrawn',decided_by=$3,decided_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='waiting'`, tenantOf(ctx), id, v.Name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, "It is no longer waiting")
		}
		if err := historyTx(ctx, tx, x.id, v, "approval", "", "withdrawn"); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.transition_cancel", x.key, "success", nil, map[string]string{"pending": id})
	})
	if err != nil {
		fail(w, err, "Pending change")
		return
	}
	if m.CloseApproval != nil {
		m.CloseApproval(ctx, ApprovalKind, id)
	}
	w.WriteHeader(204)
}
