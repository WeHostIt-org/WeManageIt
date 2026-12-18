package work

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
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
// any status when global, and any transition from a status the workflow
// does not have (so issues are never stuck).
func leaves(t Transition, def Definition, status string) bool {
	if !slices.Contains(def.Statuses, status) {
		return t.To != status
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
	def, err := definition(ctx, m.DB, s.workflowID)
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
	out := Transitions{Transitions: []AvailableTransition{}}
	if writable(x, p) == nil {
		for _, t := range usable(def, x.statusID, s, v, can, p.LeadID) {
			a := AvailableTransition{ID: t.ID, Name: t.Name, ToID: t.To, Approval: t.Approval != nil, Missing: missing(t, s)}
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
	if in.Resolution != "" && !slices.Contains(Resolutions, in.Resolution) {
		platform.Error(w, 400, "resolution must be one of "+strings.Join(Resolutions, ", "))
		return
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
	var tr *Transition
	for _, t := range usable(def, x.statusID, s, v, can, p.LeadID) {
		if (in.Transition != "" && t.ID == in.Transition) || (in.Transition == "" && in.StatusID != "" && t.To == in.StatusID) {
			tr = &t
			break
		}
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
		m.requestApproval(w, r, v, x, p, wf, *tr, in, s)
		return
	}
	after, err := m.apply(ctx, r, v, can, x, p, *tr, in, values, "")
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.runAfter(ctx, r, v, x, p, after)
	m.respondIssue(w, ctx, v, x.id, 200)
}

// afterCommit is work a transition does once it has committed: notices,
// webhooks and Flows.
type afterCommit struct {
	notices []Notice
	steps   []Step
	event   map[string]any
}

// apply makes a transition in one transaction: field values from the
// request, validators, the status and resolution, in-database actions,
// the comment, history and audit.
func (m *Module) apply(ctx context.Context, r *http.Request, v Viewer, can Can, x issueRef, p projectRow, tr Transition, in TransitionInput, values map[string]*stored, approvedBy string) (afterCommit, error) {
	var after afterCommit
	statuses, err := m.statuses(ctx)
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
		var revision int
		if err := tx.QueryRow(ctx, `SELECT status_id::text,revision FROM work_issues WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL FOR UPDATE`, t, x.id).Scan(&status, &revision); err != nil {
			return errNotFound
		}
		if status != x.statusID || (in.Revision != 0 && in.Revision != revision) {
			return refuse(409, "Someone changed this issue; reload it and try again")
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
		if err := validate(ctx, tx, tr, s, x.id); err != nil {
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
		after = afterCommit{event: event}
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

// validate runs a transition's validators other than freeze.
func validate(ctx context.Context, tx pgx.Tx, tr Transition, s issueState, issueID string) error {
	if m := missing(tr, s); len(m) > 0 {
		return refuse(400, "Fill in first: "+strings.Join(m, ", "))
	}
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
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET due_date=$3 WHERE tenant_id=$1 AND id::text=$2`, t, x.id, due); err != nil {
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
			after.notices = append(after.notices, Notice{UserID: target, Title: "Assigned To You: " + x.key, Body: s.summary, Link: "#work/" + x.key})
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
					after.notices = append(after.notices, Notice{UserID: id, Title: Cut(after.event["transition"].(string), 60) + ": " + x.key, Body: Cut(body, 500), Link: "#work/" + x.key})
				}
			}
		}
	case "webhook", "flow":
		after.steps = append(after.steps, a)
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
	def, err := definition(ctx, tx, wf)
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
	return key, historyTx(ctx, tx, id, v, "created", "", key)
}

// runAfter sends notices and runs webhooks and Flows once a transition
// has committed. Failures are noted in the issue's history.
func (m *Module) runAfter(ctx context.Context, r *http.Request, v Viewer, x issueRef, p projectRow, a afterCommit) {
	m.send(ctx, p, a.notices)
	for _, s := range a.steps {
		var err error
		switch s.Type {
		case "webhook":
			err = postWebhook(ctx, s.URL, a.event)
		case "flow":
			err = m.runFlow(ctx, r, s.FlowID, a.event)
		}
		if err != nil {
			slog.Warn("work: transition action failed", "issue", x.key, "action", s.Type, "error", err)
			_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
				return historyTx(ctx, tx, x.id, v, "automation", "", Cut(s.Type+" failed: "+err.Error(), 300))
			})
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
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, "POST", address, bytes.NewReader(body))
	if err != nil {
		return errors.New("bad address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeManageIt-Work")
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

// runFlow starts a Flow as the person who used the transition: their
// rights decide whether it may run.
func (m *Module) runFlow(ctx context.Context, r *http.Request, id string, event map[string]any) error {
	var flow struct {
		Version int `json:"version"`
	}
	if err := m.read(ctx, r, "/api/flows/"+url.PathEscape(id), &flow); err != nil {
		return errors.New("the Flow is not available to this person")
	}
	code, body, err := m.callJSON(ctx, r, "POST", "/api/flows/"+url.PathEscape(id)+"/run", map[string]any{"version": flow.Version, "input": event})
	if err != nil {
		return err
	}
	if code >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(body, &e)
		return errors.New("the Flow did not start: " + Cut(e.Error, 200))
	}
	return nil
}

// Approvals.

// requestApproval checks a transition as if it happened now, then holds
// it for an approval.
func (m *Module) requestApproval(w http.ResponseWriter, r *http.Request, v Viewer, x issueRef, p projectRow, wf string, tr Transition, in TransitionInput, s issueState) {
	ctx := r.Context()
	if m.OpenApproval == nil {
		platform.Error(w, 409, "Approvals are not available")
		return
	}
	if ms := missing(tr, s); len(ms) > 0 && len(in.Fields) == 0 {
		platform.Error(w, 400, "Fill in first: "+strings.Join(ms, ", "))
		return
	}
	var open bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_pending_transitions WHERE tenant_id=$1 AND issue_id::text=$2 AND state='waiting')`, tenantOf(ctx), x.id).Scan(&open)
	if open {
		platform.Error(w, 409, "A status change of this issue already waits for an approval")
		return
	}
	id := platform.ID()
	a := tr.Approval
	approval, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: defaultWorkspace, Kind: ApprovalKind, RunID: x.id, Key: id, SourceID: x.id, SourceName: x.key,
		// The title names no issue: not everyone who lists approvals may see it.
		// Approvers who may see it find it from the issue's page.
		Title: Cut("Work status change: "+tr.Name, 200), Description: Cut("Requested by "+v.Name+". The issue shows on its own page, to those who may see it, with a link here.", 2000), RequireAuth: true, DisallowSelf: !a.AllowSelf,
		Roles: a.Roles, Timeout: time.Duration(a.Hours) * time.Hour, StartedBy: platform.CurrentUser(r)})
	if err != nil {
		platform.Error(w, 400, Cut(err.Error(), 300))
		return
	}
	raw, _ := json.Marshal(in)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_pending_transitions(tenant_id,id,issue_id,workflow_id,transition,transition_name,from_status,to_status,input,approver_groups,approval_id,requested_by,requested_name)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, tenantOf(ctx), id, x.id, wf, tr.ID, tr.Name, x.statusID, tr.To, raw, a.Groups, approval.ID, v.UserID, v.Name); err != nil {
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, "approval", "", "requested for "+tr.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.transition_request", x.key, "success", nil, map[string]string{"transition": tr.Name, "approval": approval.ID})
	})
	if err != nil {
		if m.CloseApproval != nil {
			m.CloseApproval(ctx, ApprovalKind, x.id)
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
	var issueID, by, state string
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT issue_id::text,requested_by,state FROM work_pending_transitions WHERE tenant_id=$1 AND id::text=$2`,
		tenantOf(ctx), id).Scan(&issueID, &by, &state) != nil {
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
	if state != "waiting" {
		platform.Error(w, 409, "It is no longer waiting")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_pending_transitions SET state='cancelled',decided_by=$3,decided_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='waiting'`, tenantOf(ctx), id, v.Name); err != nil {
			return err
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
		m.CloseApproval(ctx, ApprovalKind, x.id)
	}
	w.WriteHeader(204)
}

// pendingFor finds the pending transition of an approval, in its tenant.
func (m *Module) pendingFor(ctx context.Context, a approvals.Approval) (context.Context, string, []string, error) {
	var t int64
	var id string
	var groups []string
	if err := m.DB.QueryRow(ctx, `SELECT tenant_id,id::text,approver_groups FROM work_pending_transitions WHERE approval_id=$1 AND id::text=$2`, a.ID, a.Key).Scan(&t, &id, &groups); err != nil {
		return ctx, "", nil, err
	}
	return tenant.With(ctx, tenant.ID(t)), id, groups, nil
}

// PermitApproval lets someone approve only when they may browse the
// issue's project, and are in the transition's approver groups if it
// names any.
func (m *Module) PermitApproval(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	ctx, _, groups, err := m.pendingFor(ctx, a)
	if err != nil {
		return false, "This request is gone"
	}
	v := m.viewerOf(ctx, u)
	if _, _, _, err := m.issue(ctx, v, a.RunID); err != nil {
		return false, "You may not see this issue"
	}
	if len(groups) > 0 && !slices.ContainsFunc(groups, func(g string) bool { return v.Groups[g] }) {
		return false, "Only members of the transition's approver groups may respond"
	}
	return true, ""
}

// ApprovalResolved makes an approved transition happen, as the person who
// asked and with their rights at that time; a refused or expired one is
// closed.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	ctx, id, _, err := m.pendingFor(ctx, a)
	if err != nil {
		return
	}
	var issueID, trID, fromStatus, by string
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT issue_id::text,transition,from_status::text,requested_by,input FROM work_pending_transitions WHERE tenant_id=$1 AND id::text=$2 AND state='waiting'`,
		tenantOf(ctx), id).Scan(&issueID, &trID, &fromStatus, &by, &raw); err != nil {
		return
	}
	finish := func(state, message string) {
		_, _ = m.DB.Exec(ctx, `UPDATE work_pending_transitions SET state=$3,message=$4,decided_by=$5,decided_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='waiting'`,
			tenantOf(ctx), id, state, Cut(message, 500), a.Responder)
		_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			return historyTx(ctx, tx, issueID, Viewer{Name: a.Responder}, "approval", "", Cut(state+": "+message, 300))
		})
	}
	if a.State != "approved" {
		finish(map[string]string{"rejected": "rejected", "expired": "expired"}[a.State]+"", a.State)
		return
	}
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, by).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		finish("failed", "The person who asked is no longer active")
		return
	}
	r, _ := http.NewRequestWithContext(platform.WithUser(ctx, u), "POST", "http://core/api/approvals", nil)
	v := m.viewerOf(ctx, u)
	x, p, can, err := m.issue(r.Context(), v, issueID)
	if err != nil || writable(x, p) != nil || !can["transition"] {
		finish("failed", "The person who asked may no longer change this issue's status")
		return
	}
	if x.statusID != fromStatus {
		finish("failed", "The issue's status changed while it waited")
		return
	}
	var in TransitionInput
	_ = json.Unmarshal(raw, &in)
	in.Revision = 0
	s, err := readState(r.Context(), m.DB, x.id)
	if err != nil {
		finish("failed", "The issue could not be read")
		return
	}
	_, def, err := m.issueWorkflow(r.Context(), v, x, s)
	if err != nil {
		finish("failed", "The workflow could not be read")
		return
	}
	var tr *Transition
	for _, t := range usable(def, x.statusID, s, v, can, p.LeadID) {
		if t.ID == trID {
			tr = &t
			break
		}
	}
	if tr == nil {
		finish("failed", "The transition is no longer available")
		return
	}
	values, _, err := m.fieldValues(r.Context(), r, p, x.typeID, can, in.Fields, false)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	after, err := m.apply(r.Context(), r, v, can, x, p, *tr, in, values, a.Responder)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE work_pending_transitions SET state='applied',decided_by=$3,decided_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, a.Responder)
	m.runAfter(r.Context(), r, v, x, p, after)
}
