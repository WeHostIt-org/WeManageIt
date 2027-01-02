package work

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// This file holds what happens to a whole issue besides editing it: cloning
// it, moving it to another project, flagging it and archiving it.

// schemaV21 keeps the keys an issue had in other projects, flags and
// archived issues.
const schemaV21 = `
CREATE TABLE IF NOT EXISTS work_issue_keys(
 issue_id uuid NOT NULL REFERENCES work_issues(id) ON DELETE RESTRICT,
 old_key text NOT NULL CHECK(length(old_key)<=40),
 moved_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(issue_id,old_key));
CREATE INDEX IF NOT EXISTS work_issue_keys_key ON work_issue_keys(old_key);
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS flagged_at timestamptz;
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS flag_note text NOT NULL DEFAULT '' CHECK(length(flag_note)<=500);
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS archived_at timestamptz;
INSERT INTO module_migrations VALUES('work',21) ON CONFLICT DO NOTHING;`

const (
	maxCloneChildren = 100
	maxCloneBytes    = 200 << 20
	clonesPerMinute  = 20
)

// CloneInput copies an issue. An empty summary keeps the original's.
type CloneInput struct {
	Summary     string `json:"summary"`
	Attachments bool   `json:"attachments"`
	Links       bool   `json:"links"`
	Children    bool   `json:"children"`
}

// carried are the custom field values of an issue that may be written to
// another issue of project p and type typeID by the caller; the names of
// those left behind are answered too.
func (m *Module) carried(ctx context.Context, r *http.Request, p projectRow, typeID string, can Can, held map[string]json.RawMessage) (map[string]*stored, []string, error) {
	fields, err := m.fields(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]*stored{}
	left := []string{}
	for _, f := range fields {
		raw, has := held[f.ID]
		// A calculated field works its value out again.
		if !has || f.Type == "calculated" {
			continue
		}
		s, err := f.normalize(raw)
		if err != nil || s == nil || f.Archived || !f.appliesTo(p.ID, typeID) || !f.settable(can, true) || m.checkRefs(ctx, r, p, f, s) != nil {
			if f.visible(can) {
				left = append(left, f.Name)
			}
			continue
		}
		out[f.ID] = s
	}
	return out, left, nil
}

// cloneIssue copies an issue in its project: its fields as the caller sees
// them, and on request its files, links and child issues. The clone starts
// in its workflow's first status, reported by the caller, and is linked to
// the original. Links to issues the caller may not see are not copied.
func (m *Module) cloneIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["create"] {
		platform.Error(w, 403, "You may not create issues in this project")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	var in CloneInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.allow(ctx, v.UserID, "clone", clonesPerMinute); err != nil {
		fail(w, err, "Issue")
		return
	}
	is, err := m.load(ctx, v, x, p, can)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if len(is.Children) > maxCloneChildren && in.Children {
		platform.Error(w, 409, fmt.Sprintf("Clone at most %d child issues at once", maxCloneChildren))
		return
	}
	if in.Summary != "" {
		is.Summary = in.Summary
	}
	var links []string
	if in.Links {
		cans, _, err := m.browsable(ctx, v)
		if err != nil {
			fail(w, err, "Issue")
			return
		}
		rows, err := m.DB.Query(ctx, `SELECT l.id::text FROM work_links l JOIN work_issues i ON i.tenant_id=l.tenant_id AND i.id=CASE WHEN l.source_id::text=$2 THEN l.target_id ELSE l.source_id END
 WHERE l.tenant_id=$1 AND (l.source_id::text=$2 OR l.target_id::text=$2) AND i.project_id::text=ANY($3) AND i.deleted_at IS NULL AND `+v.sees("i")+` LIMIT 200`, tenantOf(ctx), x.id, browseIDs(cans))
		if err == nil {
			links, err = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		if err != nil {
			fail(w, err, "Issue")
			return
		}
	}
	parent := is.ParentID
	if is.TypeLevel >= 1 && is.Parent == nil {
		// An initiative of another project the person may not see.
		parent = ""
	}
	id, err := m.cloneOne(ctx, r, v, p, can, is, parent, in, links)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if in.Children {
		for _, c := range is.Children {
			cx, cp, ccan, err := m.issue(ctx, v, c.ID)
			// An initiative's epics in other projects are not copied here.
			if err != nil || cp.ID != p.ID {
				continue
			}
			child, err := m.load(ctx, v, cx, cp, ccan)
			if err == nil {
				_, err = m.cloneOne(ctx, r, v, p, can, child, id, CloneInput{Attachments: in.Attachments}, nil)
			}
			if err != nil {
				fail(w, err, "Child issue")
				return
			}
		}
	}
	m.respondIssue(w, ctx, v, id, 201)
}

// cloneOne inserts the copy of one issue under a parent.
func (m *Module) cloneOne(ctx context.Context, r *http.Request, v Viewer, p projectRow, can Can, is Issue, parentID string, in CloneInput, links []string) (string, error) {
	assignee := is.AssigneeID
	if !can["assign"] {
		assignee = ""
	} else if _, err := m.assignable(ctx, p, assignee); err != nil {
		assignee = ""
	}
	current := func(table string, ids []string) []string {
		out := []string{}
		for _, id := range ids {
			if _, err := m.checkIDs(ctx, table, p.ID, []string{id}, "", nil); err == nil {
				out = append(out, id)
			}
		}
		return out
	}
	c, err := m.checkCreate(ctx, v, p, can, IssueInput{TypeID: is.TypeID, Summary: is.Summary, Description: is.Description, Priority: is.Priority, AssigneeID: assignee, Labels: is.Labels,
		ComponentIDs: current("work_components", is.ComponentIDs), FixVersionIDs: current("work_versions", is.FixVersionIDs), AffectedVersionIDs: current("work_versions", is.AffectedVersionIDs),
		DueDate: is.DueDate, OriginalEstimate: is.OriginalEstimate, ParentID: parentID})
	if err != nil {
		return "", err
	}
	// The copy says what the original says, so it keeps its level.
	c.openSecurity = is.SecurityID == ""
	if is.SecurityID != "" {
		c.securityID = &is.SecurityID
	}
	values, _, err := m.carried(ctx, r, p, is.TypeID, can, is.Fields)
	if err != nil {
		return "", err
	}
	id, _, err := m.insertIssue(ctx, r, v, p, c, values, func(tx pgx.Tx, id string) error {
		t := tenantOf(ctx)
		if _, err := tx.Exec(ctx, `UPDATE work_issues n SET story_points=o.story_points,size=o.size,start_date=o.start_date FROM work_issues o WHERE n.tenant_id=$1 AND n.id=$2 AND o.tenant_id=$1 AND o.id=$3`, t, id, is.ID); err != nil {
			return err
		}
		if in.Attachments {
			if err := cloneFilesTx(ctx, tx, v, is.ID, id); err != nil {
				return err
			}
		}
		if len(links) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) SELECT tenant_id,gen_random_uuid(),type_id,CASE WHEN source_id=$3::uuid THEN $2::uuid ELSE source_id END,CASE WHEN target_id=$3::uuid THEN $2::uuid ELSE target_id END,$4::text
 FROM work_links WHERE tenant_id=$1 AND id::text=ANY($5) ON CONFLICT DO NOTHING`, t, id, is.ID, v.UserID, links); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_links(tenant_id,id,type_id,source_id,target_id,created_by) SELECT lt.tenant_id,gen_random_uuid(),lt.id,$2::uuid,$3::uuid,$4::text FROM work_link_types lt
 WHERE lt.tenant_id=$1 AND lower(lt.name)='clones' AND NOT lt.archived LIMIT 1 ON CONFLICT DO NOTHING`, t, id, is.ID, v.UserID); err != nil {
			return err
		}
		return historyTx(ctx, tx, id, v, "clone", "", is.ID)
	})
	return id, err
}

// cloneFilesTx copies an issue's files to another issue, but for drafts and
// those of comments only some people may read.
func cloneFilesTx(ctx context.Context, tx pgx.Tx, v Viewer, from, to string) error {
	t := tenantOf(ctx)
	rows, err := tx.Query(ctx, `SELECT a.id::text,a.size FROM work_attachments a WHERE a.tenant_id=$1 AND a.issue_id::text=$2 AND a.deleted_at IS NULL AND NOT a.draft
 AND NOT EXISTS(SELECT 1 FROM work_comments c WHERE c.tenant_id=a.tenant_id AND c.id=a.comment_id AND c.limit_kind<>'') ORDER BY a.created_at,a.id`, t, from)
	if err != nil {
		return err
	}
	var ids []string
	var total int64
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		ids, total = append(ids, id), total+n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if total > maxCloneBytes {
		return refuse(413, "The issue's files are too large to copy; clone it without them")
	}
	for _, id := range ids {
		next := platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256,created_by,created_by_name,portal)
 SELECT tenant_id,$3::uuid,$4::uuid,name,content_type,size,sha256,$5::text,$6::text,false FROM work_attachments WHERE tenant_id=$1 AND id::text=$2`, t, id, next, to, v.UserID, v.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_attachment_chunks(tenant_id,attachment_id,n,data) SELECT tenant_id,$3::uuid,n,data FROM work_attachment_chunks WHERE tenant_id=$1 AND attachment_id::text=$2`, t, id, next); err != nil {
			return err
		}
	}
	return nil
}

// MoveIssueInput moves an issue to another project. typeId and statusId
// may be left out when the project has the issue's own; securityId names a
// level of the new project, or none, and is needed when the issue has one.
type MoveIssueInput struct {
	ProjectID  string                     `json:"projectId"`
	TypeID     string                     `json:"typeId"`
	StatusID   string                     `json:"statusId"`
	SecurityID string                     `json:"securityId"`
	Fields     map[string]json.RawMessage `json:"fields"`
	Revision   int                        `json:"revision"`
}

// MovePlan is what moving an issue to a project would do: the types and
// statuses to choose from, what it would lose and what it would need.
type MovePlan struct {
	ProjectID string      `json:"projectId"`
	TypeID    string      `json:"typeId"`
	StatusID  string      `json:"statusId"`
	Types     []IssueType `json:"types"`
	Statuses  []Status    `json:"statuses"`
	// Lost names what the new project does not have: components, versions
	// and field values, the sprint and an assignee who may not browse it.
	Lost     []string `json:"lost"`
	Required []Field  `json:"required"`
	// SecurityNeeded says a security level, or none, must be chosen.
	SecurityNeeded bool            `json:"securityNeeded"`
	Levels         []SecurityLevel `json:"levels"`
	// SubTasks move with the issue.
	SubTasks int `json:"subTasks"`
}

type moving struct {
	plan                                      MovePlan
	target                                    projectRow
	can                                       Can
	issue                                     Issue
	components, fixVersions, affectedVersions []string
	assigneeID, assigneeName                  string
	values                                    map[string]*stored
	subTasks                                  []string
}

// planMove works out a move and refuses what cannot move.
func (m *Module) planMove(ctx context.Context, r *http.Request, v Viewer, x issueRef, p projectRow, can Can, in MoveIssueInput) (moving, error) {
	var mv moving
	if err := writable(x, p); err != nil {
		return mv, err
	}
	if !can["delete"] {
		return mv, refuse(403, "Moving an issue out of a project needs Delete Issues there")
	}
	target, tcan, err := m.project(ctx, v, in.ProjectID)
	if err != nil {
		return mv, refuse(400, "Choose a project you may browse")
	}
	if target.ID == p.ID {
		return mv, refuse(400, "The issue is in that project already")
	}
	if target.ArchivedAt != nil {
		return mv, refuse(409, "The project is archived; restore it first")
	}
	if !tcan["create"] {
		return mv, refuse(403, "You may not create issues in "+target.Name)
	}
	is, err := m.load(ctx, v, x, p, can)
	if err != nil {
		return mv, err
	}
	mv.target, mv.can, mv.issue = target, tcan, is
	mv.plan = MovePlan{ProjectID: target.ID, Types: []IssueType{}, Statuses: []Status{}, Lost: []string{}, Required: []Field{}, Levels: []SecurityLevel{}}
	if is.RequestTypeID != "" {
		return mv, refuse(409, "A customer's request stays on its service desk; clone it into the other project instead")
	}
	if is.TypeLevel == -1 {
		return mv, refuse(409, "A sub-task moves with its parent")
	}
	var waiting, blocked bool
	var hidden int
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_pending_transitions WHERE tenant_id=$1 AND issue_id::text=$2 AND state IN ('waiting','applying')),
 EXISTS(SELECT 1 FROM work_issues c JOIN work_issue_types ct ON ct.id=c.type_id AND ct.tenant_id=c.tenant_id WHERE c.tenant_id=$1 AND c.parent_id::text=$2 AND ct.level>=0),
 (SELECT count(*) FROM work_issues c WHERE c.tenant_id=$1 AND c.parent_id::text=$2 AND NOT `+v.sees("c")+`)`, tenantOf(ctx), x.id).Scan(&waiting, &blocked, &hidden); err != nil {
		return mv, err
	}
	switch {
	case waiting:
		return mv, refuse(409, "A status change of this issue waits for an approval; withdraw it first")
	case blocked:
		return mv, refuse(409, "The issue has child issues; take them out of it, or move them, first")
	case hidden > 0:
		return mv, refuse(409, "The issue has sub-tasks you may not see; someone who may see them all can move it")
	}
	types, err := m.issueTypes(ctx)
	if err != nil {
		return mv, err
	}
	for _, t := range types {
		if !t.Archived && t.Level == is.TypeLevel && slices.Contains(target.IssueTypeIDs, t.ID) {
			mv.plan.Types = append(mv.plan.Types, t)
		}
	}
	want := in.TypeID
	if want == "" {
		want = is.TypeID
	}
	if !slices.ContainsFunc(mv.plan.Types, func(t IssueType) bool { return t.ID == want }) {
		if in.TypeID != "" || len(mv.plan.Types) == 0 {
			return mv, refuse(400, "The project has no issue type at this issue's level that fits; choose another type or project")
		}
		want = mv.plan.Types[0].ID
	}
	mv.plan.TypeID = want
	// Sub-tasks need their types too.
	restricted := is.SecurityID != ""
	rows, err := m.DB.Query(ctx, `SELECT id::text,type_id::text,security_id IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND parent_id::text=$2`, tenantOf(ctx), x.id)
	if err != nil {
		return mv, err
	}
	for rows.Next() {
		var id, typ string
		var level bool
		if err := rows.Scan(&id, &typ, &level); err != nil {
			rows.Close()
			return mv, err
		}
		restricted = restricted || level
		if !slices.Contains(target.IssueTypeIDs, typ) {
			rows.Close()
			return mv, refuse(409, target.Name+" does not have the types of this issue's sub-tasks")
		}
		mv.subTasks = append(mv.subTasks, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mv, err
	}
	mv.plan.SubTasks = len(mv.subTasks)
	wf, err := workflowOf(ctx, m.DB, target.ID, want)
	if err != nil {
		return mv, err
	}
	def, err := projectDefinition(ctx, m.DB, target.ID, wf)
	if err != nil {
		return mv, err
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		return mv, err
	}
	for _, s := range statuses {
		if slices.Contains(def.Statuses, s.ID) {
			mv.plan.Statuses = append(mv.plan.Statuses, s)
		}
	}
	switch {
	case in.StatusID != "":
		if !slices.Contains(def.Statuses, in.StatusID) {
			return mv, refuse(400, "Choose a status of the new project's workflow")
		}
		// Only the issue's own status, or the workflow's first: a move is no
		// way around the transitions, their conditions and approvals.
		if in.StatusID != is.StatusID && in.StatusID != def.Initial {
			return mv, refuse(400, "A moved issue keeps its status, or starts in the workflow's first one")
		}
		mv.plan.StatusID = in.StatusID
	case slices.Contains(def.Statuses, is.StatusID):
		mv.plan.StatusID = is.StatusID
	default:
		mv.plan.StatusID = def.Initial
	}
	mv.plan.Statuses = slices.DeleteFunc(mv.plan.Statuses, func(s Status) bool { return s.ID != is.StatusID && s.ID != def.Initial })
	match := func(table, what string, ids []string) ([]string, error) {
		out := []string{}
		for _, id := range ids {
			var name string
			if m.DB.QueryRow(ctx, `SELECT name FROM `+table+` WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id).Scan(&name) != nil {
				continue
			}
			var next string
			err := m.DB.QueryRow(ctx, `SELECT id::text FROM `+table+` WHERE tenant_id=$1 AND project_id::text=$2 AND lower(name)=lower($3) AND NOT archived LIMIT 1`, tenantOf(ctx), target.ID, name).Scan(&next)
			if err == pgx.ErrNoRows {
				mv.plan.Lost = append(mv.plan.Lost, what+" "+name)
				continue
			}
			if err != nil {
				return nil, err
			}
			out = append(out, next)
		}
		return out, nil
	}
	if mv.components, err = match("work_components", "Component", is.ComponentIDs); err != nil {
		return mv, err
	}
	if mv.fixVersions, err = match("work_versions", "Fix version", is.FixVersionIDs); err != nil {
		return mv, err
	}
	if mv.affectedVersions, err = match("work_versions", "Affected version", is.AffectedVersionIDs); err != nil {
		return mv, err
	}
	if is.SprintID != "" {
		mv.plan.Lost = append(mv.plan.Lost, "Sprint")
	}
	// An epic keeps its initiative, which may be of another project.
	if is.ParentID != "" && is.TypeLevel < 1 {
		mv.plan.Lost = append(mv.plan.Lost, "Parent")
	}
	mv.assigneeID, mv.assigneeName = is.AssigneeID, is.AssigneeName
	if is.AssigneeID != "" {
		if _, err := m.assignable(ctx, target, is.AssigneeID); err != nil {
			mv.assigneeID, mv.assigneeName = "", ""
			mv.plan.Lost = append(mv.plan.Lost, "Assignee "+is.AssigneeName)
		}
	}
	held := map[string]json.RawMessage{}
	for k, val := range is.Fields {
		held[k] = val
	}
	for k, val := range in.Fields {
		held[k] = val
	}
	values, left, err := m.carried(ctx, r, target, want, tcan, held)
	if err != nil {
		return mv, err
	}
	mv.values = values
	var stored int
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2`, tenantOf(ctx), x.id).Scan(&stored); err != nil {
		return mv, err
	}
	fields, err := m.fields(ctx)
	if err != nil {
		return mv, err
	}
	shown := len(is.Fields)
	for _, f := range fields {
		if f.Type == "calculated" && is.Fields[f.ID] != nil {
			shown--
		}
	}
	if stored > shown {
		mv.plan.Lost = append(mv.plan.Lost, "Fields you may not see")
	}
	for _, name := range left {
		mv.plan.Lost = append(mv.plan.Lost, "Field "+name)
	}
	for _, f := range fields {
		if f.Required && !f.Archived && f.appliesTo(target.ID, want) && f.settable(tcan, true) && values[f.ID] == nil {
			if len(f.Default) > 0 {
				if s, err := f.normalize(f.Default); err == nil && s != nil {
					mv.values[f.ID] = s
					continue
				}
			}
			mv.plan.Required = append(mv.plan.Required, f)
		}
	}
	levels, err := m.securityLevels(ctx, v, target.ID)
	if err != nil {
		return mv, err
	}
	for _, l := range levels {
		if !l.Archived && v.seesIssue(l.ID, "", "") {
			l.Members, l.Issues, l.Usable = []SecurityMember{}, 0, true
			mv.plan.Levels = append(mv.plan.Levels, l)
		}
	}
	// A sub-task's level counts too: a move never opens it unasked.
	mv.plan.SecurityNeeded = restricted
	return mv, nil
}

// movePlan answers what moving an issue to a project would do. Nothing
// changes.
func (m *Module) movePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	q := r.URL.Query()
	mv, err := m.planMove(ctx, r, v, x, p, can, MoveIssueInput{ProjectID: q.Get("project"), TypeID: q.Get("type")})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	platform.JSON(w, 200, mv.plan)
}

// moveIssue moves an issue, with its sub-tasks, to another project. It
// takes the project's next number; its old key keeps opening it.
func (m *Module) moveIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	var in MoveIssueInput
	if !platform.Decode(w, r, &in) {
		return
	}
	mv, err := m.planMove(ctx, r, v, x, p, can, in)
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if len(mv.plan.Required) > 0 {
		platform.Error(w, 400, mv.plan.Required[0].Name+" is required in "+mv.target.Name)
		return
	}
	var level *string
	switch in.SecurityID {
	case "":
		if mv.plan.SecurityNeeded {
			platform.Error(w, 400, "The issue has a security level: choose one of the new project, or none")
			return
		}
		for _, l := range mv.plan.Levels {
			if l.Default {
				level = &l.ID
			}
		}
	case "none":
	default:
		if !slices.ContainsFunc(mv.plan.Levels, func(l SecurityLevel) bool { return l.ID == in.SecurityID }) {
			platform.Error(w, 400, "Choose a security level of the new project that you belong to")
			return
		}
		level = &in.SecurityID
	}
	t := tenantOf(ctx)
	newKey := ""
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		var revision int
		if err := tx.QueryRow(ctx, `SELECT revision FROM work_issues WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, t, x.id).Scan(&revision); err != nil || revision != in.Revision {
			return refuse(409, "Someone changed this issue; reload it and try again")
		}
		key, err := m.rehomeTx(ctx, tx, v, x.id, mv.target, mv.plan.TypeID, mv.plan.StatusID, level)
		if err != nil {
			return err
		}
		newKey = key
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET component_ids=$3,fix_version_ids=$4,affected_version_ids=$5,assignee_id=$6,assignee_name=$7,parent_id=CASE WHEN $8 THEN parent_id END WHERE tenant_id=$1 AND id::text=$2`,
			t, x.id, mv.components, mv.fixVersions, mv.affectedVersions, mv.assigneeID, mv.assigneeName, mv.issue.TypeLevel >= 1); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_field_values WHERE tenant_id=$1 AND issue_id::text=$2`, t, x.id); err != nil {
			return err
		}
		for id, s := range mv.values {
			if err := writeValue(ctx, tx, x.id, id, s); err != nil {
				return err
			}
		}
		if len(mv.plan.Lost) > 0 {
			if err := historyTx(ctx, tx, x.id, v, "moveLost", strings.Join(mv.plan.Lost, ", "), ""); err != nil {
				return err
			}
		}
		// The audit log keeps the levels a move takes off or gives.
		before := map[string]any{"security": mv.issue.SecurityName}
		subLevels := map[string]string{}
		for _, id := range mv.subTasks {
			var typ, status, subKey, was string
			if err := tx.QueryRow(ctx, `SELECT i.type_id::text,i.status_id::text,i.key,COALESCE((SELECT l.name FROM work_security_levels l WHERE l.tenant_id=i.tenant_id AND l.id=i.security_id),'') FROM work_issues i WHERE i.tenant_id=$1 AND i.id::text=$2 FOR UPDATE OF i`, t, id).Scan(&typ, &status, &subKey, &was); err != nil {
				return err
			}
			if was != "" {
				subLevels[subKey] = was
			}
			if _, err := m.rehomeTx(ctx, tx, v, id, mv.target, typ, status, level); err != nil {
				return err
			}
			// Components and versions belong to the old project.
			if _, err := tx.Exec(ctx, `UPDATE work_issues SET component_ids='{}',fix_version_ids='{}',affected_version_ids='{}' WHERE tenant_id=$1 AND id::text=$2`, t, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM work_field_values fv USING work_field_defs d WHERE fv.tenant_id=$1 AND fv.issue_id::text=$2 AND d.id=fv.field_id AND d.tenant_id=fv.tenant_id
 AND (d.type='version' OR (cardinality(d.project_ids)>0 AND NOT ($3::uuid=ANY(d.project_ids))))`, t, id, mv.target.ID); err != nil {
				return err
			}
		}
		if len(subLevels) > 0 {
			before["subTaskSecurity"] = subLevels
		}
		to := ""
		for _, l := range mv.plan.Levels {
			if level != nil && l.ID == *level {
				to = l.Name
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.move", x.key, "success", before, map[string]any{"to": newKey, "subTasks": len(mv.subTasks), "security": to})
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.activity(ctx, mv.target, x.id, "updated", v.UserID, v.Name, "project")
	m.emitFlows(ctx, x.id, "work.issue.moved", v.Name, map[string]any{"fromKey": x.key})
	m.respondIssue(w, ctx, v, x.id, 200)
}

// rehomeTx gives an issue its place in another project: a number and key
// (the old key stays with it), a type, a workflow and a status in it, the
// last rank, and no sprint.
func (m *Module) rehomeTx(ctx context.Context, tx pgx.Tx, v Viewer, id string, to projectRow, typeID, statusID string, level *string) (string, error) {
	t := tenantOf(ctx)
	if sid := activeSprintOf(ctx, tx, id); sid != "" {
		e, err := readMeasures(ctx, tx, id)
		if err != nil {
			return "", err
		}
		if err := sprintEventTx(ctx, tx, sid, id, "removed", e); err != nil {
			return "", err
		}
	}
	var number int64
	if err := tx.QueryRow(ctx, `UPDATE work_projects SET next_number=next_number+1 WHERE tenant_id=$1 AND id=$2 AND archived_at IS NULL RETURNING next_number-1`, t, to.ID).Scan(&number); err != nil {
		return "", refuse(409, "The project is archived; restore it first")
	}
	key := to.Key + "-" + strconv.FormatInt(number, 10)
	var old, status string
	if err := tx.QueryRow(ctx, `SELECT key,status_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, t, id).Scan(&old, &status); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO work_issue_keys(tenant_id,issue_id,old_key) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, t, id, old); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE work_issues SET project_id=$3,number=$4,key=$5,type_id=$6,security_id=$7,sprint_id=NULL,rank='',revision=revision+1,updated_at=now(),
 search=setweight(to_tsvector('simple',$5||' '||summary),'A')||setweight(to_tsvector('simple',left(description,100000)),'C') WHERE tenant_id=$1 AND id::text=$2`,
		t, id, to.ID, number, key, typeID, level); err != nil {
		return "", err
	}
	if err := historyTx(ctx, tx, id, v, "project", old, key); err != nil {
		return "", err
	}
	// The workflow is the new project's; a status it lacks becomes its first.
	if status != statusID {
		if err := moveStatusTx(ctx, tx, v, id, status, statusID); err != nil {
			return "", err
		}
	} else if err := enteredTx(ctx, tx, id, to.ID, "", status); err != nil {
		return "", err
	}
	if err := placeTx(ctx, tx, v, id); err != nil {
		return "", err
	}
	return key, rankLastTx(ctx, tx, to.ID, id)
}

// FlagInput flags an issue as an impediment, or takes the flag off.
type FlagInput struct {
	Flagged bool   `json:"flagged"`
	Note    string `json:"note"`
}

// flagIssue sets or clears an issue's flag. The flag changes no status: it
// says the issue is stuck, on its page and its card.
func (m *Module) flagIssue(w http.ResponseWriter, r *http.Request) {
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
	if !can["edit"] {
		platform.Error(w, 403, "You may not flag issues in this project")
		return
	}
	var in FlagInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Note, err = clean(in.Note, 500, "Note"); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !in.Flagged {
		in.Note = ""
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		var was bool
		var note string
		if err := tx.QueryRow(ctx, `SELECT flagged_at IS NOT NULL,flag_note FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&was, &note); err != nil {
			return err
		}
		if was == in.Flagged && note == in.Note {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET flagged_at=CASE WHEN $3 THEN COALESCE(flagged_at,now()) END,flag_note=$4,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), x.id, in.Flagged, in.Note); err != nil {
			return err
		}
		word := func(on bool, note string) string {
			if !on {
				return ""
			}
			return strings.TrimSuffix("Flagged: "+note, ": ")
		}
		if err := historyTx(ctx, tx, x.id, v, "flag", word(was, note), word(in.Flagged, in.Note)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.flag", x.key, "success", nil, map[string]bool{"flagged": in.Flagged})
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.activity(ctx, p, x.id, "updated", v.UserID, v.Name, "flag")
	m.respondIssue(w, ctx, v, x.id, 200)
}

func (m *Module) archiveIssue(w http.ResponseWriter, r *http.Request) { m.setIssueArchived(w, r, true) }
func (m *Module) unarchiveIssue(w http.ResponseWriter, r *http.Request) {
	m.setIssueArchived(w, r, false)
}

// setIssueArchived takes a done issue out of lists, boards and searches, or puts
// it back. It stays open by its key and in reports, read-only.
func (m *Module) setIssueArchived(w http.ResponseWriter, r *http.Request, on bool) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["delete"] {
		platform.Error(w, 403, "Archiving issues needs Delete Issues in this project")
		return
	}
	if x.deleted || p.ArchivedAt != nil {
		fail(w, writable(x, p), "Issue")
		return
	}
	if on == x.archived {
		m.respondIssue(w, ctx, v, x.id, 200)
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		if on {
			var done, open bool
			if err := tx.QueryRow(ctx, `SELECT st.category='done',EXISTS(SELECT 1 FROM work_issues c WHERE c.tenant_id=i.tenant_id AND c.parent_id=i.id AND c.deleted_at IS NULL AND c.archived_at IS NULL)
 FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`, tenantOf(ctx), x.id).Scan(&done, &open); err != nil {
				return err
			}
			if !done {
				return refuse(409, "Only issues in a done status are archived")
			}
			if open {
				return refuse(409, "The issue has child issues that are not archived; archive them first")
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET archived_at=CASE WHEN $3 THEN now() END,revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, on); err != nil {
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, map[bool]string{true: "archived", false: "unarchived"}[on], "", ""); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, map[bool]string{true: "work.issue.archive", false: "work.issue.unarchive"}[on], x.key, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	m.respondIssue(w, ctx, v, x.id, 200)
}
