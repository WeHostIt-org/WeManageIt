package work

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Service management (WK6, WMI-1878): problem records linked to the
// incidents they cause, change requests on the Change Calendar, and the
// post-implementation review that closes a change.

// schemaV17 adds what WK6 stores: whether a tenant got the service
// management types once, and a change's review.
const schemaV17 = `
ALTER TABLE work_settings ADD COLUMN IF NOT EXISTS itsm_seeded boolean NOT NULL DEFAULT false;
ALTER TABLE work_issues ADD COLUMN IF NOT EXISTS review jsonb;
INSERT INTO module_migrations VALUES('work',17);`

// Review outcomes, in the order offered.
var reviewOutcomes = []string{"successful", "issues", "failed", "backed_out"}

// ChangeReview is a change's post-implementation review.
type ChangeReview struct {
	// Outcome is successful, issues (successful with issues), failed or
	// backed_out.
	Outcome    string    `json:"outcome"`
	Notes      string    `json:"notes"`
	ReviewedBy string    `json:"reviewedBy"`
	ReviewedAt time.Time `json:"reviewedAt"`
}

// ChangeReviewInput records a change's post-implementation review.
type ChangeReviewInput struct {
	Outcome string `json:"outcome"`
	Notes   string `json:"notes"`
}

// ChangeReviewView says whether an issue is a change request and holds
// its review, if recorded.
type ChangeReviewView struct {
	Change bool          `json:"change"`
	Review *ChangeReview `json:"review"`
}

// changeIssue is the SQL condition for a change request, on work_issues
// i: an issue of the type named Change, or one following a copy of the
// built-in Change workflow.
const changeIssue = `(EXISTS(SELECT 1 FROM work_issue_types ct WHERE ct.tenant_id=i.tenant_id AND ct.id=i.type_id AND lower(ct.name)='change')
 OR EXISTS(SELECT 1 FROM work_workflows cw WHERE cw.tenant_id=i.tenant_id AND cw.id=i.workflow_id AND cw.builtin='change'))`

// seedServiceManagement gives a tenant, once, the Problem and Change
// issue types, the Causes and Fixes link types and the Problem workflow.
// What an administrator later renames, archives or removes stays so.
func seedServiceManagement(ctx context.Context, tx pgx.Tx, t int64) error {
	var done bool
	if err := tx.QueryRow(ctx, `SELECT itsm_seeded FROM work_settings WHERE tenant_id=$1`, t).Scan(&done); err != nil || done {
		return err
	}
	for _, ty := range []IssueType{
		{Name: "Problem", Icon: "search", Description: "The underlying cause of one or more incidents"},
		{Name: "Change", Icon: "git-compare", Description: "A planned change, approved, scheduled and reviewed"},
	} {
		if _, err := tx.Exec(ctx, `INSERT INTO work_issue_types(tenant_id,id,name,description,icon,level,position)
 SELECT $1,$2,$3,$4,$5,0,(SELECT COALESCE(max(position)+1,0) FROM work_issue_types WHERE tenant_id=$1)
 WHERE NOT EXISTS(SELECT 1 FROM work_issue_types WHERE tenant_id=$1 AND lower(name)=lower($3))`, t, platform.ID(), ty.Name, ty.Description, ty.Icon); err != nil {
			return err
		}
	}
	for _, l := range []LinkType{{Name: "Causes", Outward: "causes", Inward: "is caused by"}, {Name: "Fixes", Outward: "fixes", Inward: "is fixed by"}} {
		if _, err := tx.Exec(ctx, `INSERT INTO work_link_types(tenant_id,id,name,outward,inward) SELECT $1,$2,$3,$4,$5
 WHERE NOT EXISTS(SELECT 1 FROM work_link_types WHERE tenant_id=$1 AND lower(name)=lower($3))`, t, platform.ID(), l.Name, l.Outward, l.Inward); err != nil {
			return err
		}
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
		if !laterBuiltins[b.key] {
			continue
		}
		var have bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_workflows WHERE tenant_id=$1 AND project_id IS NULL AND (builtin=$2 OR lower(name)=lower($3)))`, t, b.key, b.name).Scan(&have); err != nil {
			return err
		}
		if !have {
			if err := seedBuiltin(ctx, tx, t, b, ids, &position); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE work_settings SET itsm_seeded=true WHERE tenant_id=$1`, t)
	return err
}

// assignTypeWorkflows gives a new project's Problem and Change issue types
// the built-in Problem and Change workflows.
func assignTypeWorkflows(ctx context.Context, tx pgx.Tx, projectID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO work_workflow_assignments(tenant_id,id,project_id,type_id,workflow_id)
 SELECT p.tenant_id,gen_random_uuid(),p.id,ty.id,w.id FROM work_projects p
 JOIN work_issue_types ty ON ty.tenant_id=p.tenant_id AND ty.id=ANY(p.issue_type_ids) AND lower(ty.name) IN ('problem','change')
 JOIN work_workflows w ON w.tenant_id=p.tenant_id AND w.builtin=lower(ty.name) AND w.published>0 AND NOT w.archived AND (w.project_id IS NULL OR w.project_id=p.id)
 WHERE p.tenant_id=$1 AND p.id::text=$2`, tenantOf(ctx), projectID)
	return err
}

func (m *Module) changeReview(ctx context.Context, issueID string) (ChangeReviewView, error) {
	var out ChangeReviewView
	var raw []byte
	err := m.DB.QueryRow(ctx, `SELECT `+changeIssue+`,review FROM work_issues i WHERE i.tenant_id=$1 AND i.id::text=$2`, tenantOf(ctx), issueID).Scan(&out.Change, &raw)
	if err == nil && raw != nil {
		out.Review = &ChangeReview{}
		err = json.Unmarshal(raw, out.Review)
	}
	return out, err
}

func (m *Module) getReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, _, _, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	out, err := m.changeReview(ctx, x.id)
	if err != nil {
		fail(w, err, "Review")
		return
	}
	platform.JSON(w, 200, out)
}

// putReview records a change's post-implementation review, with history
// and an audit entry. It is part of the change: people who may edit the
// issue record it; AI clients do not.
func (m *Module) putReview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		platform.Error(w, 403, "AI clients may not record reviews")
		return
	}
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
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	var in ChangeReviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(reviewOutcomes, in.Outcome) {
		platform.Error(w, 400, "Choose the outcome: successful, issues, failed or backed_out")
		return
	}
	notes, err := clean(in.Notes, 4000, "The notes")
	if err != nil {
		fail(w, err, "Review")
		return
	}
	review := ChangeReview{Outcome: in.Outcome, Notes: notes, ReviewedBy: v.Name, ReviewedAt: time.Now().UTC()}
	raw, _ := json.Marshal(review)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var change bool
		var before []byte
		if err := tx.QueryRow(ctx, `SELECT `+changeIssue+`,review FROM work_issues i WHERE i.tenant_id=$1 AND i.id::text=$2 AND i.deleted_at IS NULL FOR UPDATE`,
			tenantOf(ctx), x.id).Scan(&change, &before); err != nil {
			return err
		}
		if !change {
			return refuse(409, "Only change requests have a post-implementation review")
		}
		var wfID, assignee *string
		if err := tx.QueryRow(ctx, `SELECT workflow_id::text,assignee_id::text FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&wfID, &assignee); err != nil {
			return err
		}
		if wfID != nil && assignee != nil && *assignee == v.UserID {
			if def, err := definition(ctx, tx, *wfID); err == nil && def.ReviewBySomeoneElse {
				return refuse(403, "This workflow asks someone other than the assignee to record the review")
			}
		}
		from := ""
		if before != nil {
			var old ChangeReview
			_ = json.Unmarshal(before, &old)
			from = old.Outcome
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET review=$3,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, raw); err != nil {
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, "review", reviewName(from), reviewName(in.Outcome)); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.issue.review", x.key, "success", map[string]string{"outcome": from}, map[string]string{"outcome": in.Outcome})
	})
	if err != nil {
		fail(w, err, "Review")
		return
	}
	platform.JSON(w, 200, ChangeReviewView{Change: true, Review: &review})
}

func reviewName(outcome string) string {
	return map[string]string{"successful": "Successful", "issues": "Successful With Issues", "failed": "Failed", "backed_out": "Backed Out"}[outcome]
}

// PlannedChange is an open change request with a planned date.
type PlannedChange struct {
	ID, Key, Summary string
	At               time.Time
}

// PlannedChanges lists open change requests whose start date (or, without
// one, due date) falls in [from, to), for the Change Calendar (where only
// administrators see changes of no Server or Stack). The calendar has its
// own readers, so requests with a security level stay out of it.
func (m *Module) PlannedChanges(ctx context.Context, from, to time.Time) ([]PlannedChange, error) {
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.key,i.summary,COALESCE(i.start_date,i.due_date)::timestamptz FROM work_issues i
 JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.deleted_at IS NULL AND i.security_id IS NULL AND p.archived_at IS NULL AND st.category<>'done' AND `+changeIssue+`
 AND COALESCE(i.start_date,i.due_date)>=$2::date AND COALESCE(i.start_date,i.due_date)<$3::date ORDER BY 4 LIMIT 500`, tenantOf(ctx), from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlannedChange
	for rows.Next() {
		var x PlannedChange
		if err := rows.Scan(&x.ID, &x.Key, &x.Summary, &x.At); err != nil {
			return nil, err
		}
		x.Summary = Cut(strings.TrimSpace(x.Summary), 120)
		out = append(out, x)
	}
	return out, rows.Err()
}
