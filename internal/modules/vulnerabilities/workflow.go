package vulnerabilities

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Workflow states a person sets. accepted and mitigated come only from an
// approved risk acceptance or mitigation; verified needs a scan that no
// longer reports the finding.
var workflowStates = []string{"new", "investigating", "fix_pending", "mitigated", "verified"}

// WorkflowUpdate changes a finding's state, owner or due date. ownerId ""
// clears the owner and a missing one keeps it; resetDue returns the due date to the priority's
// remediation target.
type WorkflowUpdate struct {
	State    string     `json:"state"`
	OwnerID  *string    `json:"ownerId"`
	DueAt    *time.Time `json:"dueAt"`
	ResetDue bool       `json:"resetDue"`
	Note     string     `json:"note"`
}

// Person is someone findings can be assigned to.
type Person struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

func (m *Module) people(ctx context.Context) ([]Person, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,username FROM users WHERE status='active' ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err = rows.Scan(&p.ID, &p.Username); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func label(state string) string { return strings.ReplaceAll(state, "_", " ") }

func (m *Module) updateWorkflow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in WorkflowUpdate
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 2000 {
		platform.Error(w, 400, "Notes are limited to 2000 characters")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Finding storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var artifact, state, owner string
	var resolved bool
	var due *time.Time
	err = tx.QueryRow(ctx, `SELECT artifact_id::text,workflow,COALESCE(owner_id::text,''),resolved_at IS NOT NULL,due_at FROM vuln_findings WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).
		Scan(&artifact, &state, &owner, &resolved, &due)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the finding")
		return
	}
	if in.State == "" {
		in.State = state
	}
	switch {
	case in.State == "accepted" && state != "accepted":
		platform.Error(w, 400, "Request a risk acceptance; an approved one marks the finding accepted")
		return
	case in.State == "mitigated" && state != "mitigated":
		platform.Error(w, 400, "Ask for a mitigation, with what was done and the residual risk; an approved one marks the finding mitigated")
		return
	case in.State != state && !slices.Contains(workflowStates, in.State):
		platform.Error(w, 400, "State is new, investigating, fix_pending, mitigated or verified")
		return
	case in.State == "verified" && state != "verified" && !resolved:
		platform.Error(w, 400, "Verified closure needs a scan that no longer reports this finding; scan again after the fix")
		return
	}
	newOwner := owner
	if in.OwnerID != nil {
		newOwner = *in.OwnerID
	}
	if newOwner != "" && newOwner != owner {
		var active bool
		if tx.QueryRow(ctx, `SELECT status='active' FROM users WHERE id::text=$1`, newOwner).Scan(&active) != nil || !active {
			platform.Error(w, 400, "Assign the finding to an active user")
			return
		}
	}
	u := platform.CurrentUser(r)
	event := func(kind, detail string) error {
		if in.Note != "" && kind == "workflow" {
			detail += ": " + in.Note
		}
		_, err := tx.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,$2,$3,$4)`, r.PathValue("id"), kind, detail, u.Username)
		return err
	}
	changes := 0
	if in.State != state {
		changes++
		if err = event("workflow", fmt.Sprintf("%s → %s", label(state), label(in.State))); err != nil {
			platform.Error(w, 500, "Could not save the finding")
			return
		}
	} else if in.Note != "" {
		changes++
		if err = event("note", in.Note); err != nil {
			platform.Error(w, 500, "Could not save the finding")
			return
		}
	}
	if newOwner != owner {
		changes++
		detail := "Unassigned"
		if newOwner != "" {
			var name string
			_ = tx.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, newOwner).Scan(&name)
			detail = "Assigned to " + name
		}
		if err = event("assigned", detail); err != nil {
			platform.Error(w, 500, "Could not save the finding")
			return
		}
	}
	var owned any
	if newOwner != "" {
		owned = newOwner
	}
	if _, err = tx.Exec(ctx, `UPDATE vuln_findings SET workflow=$2,owner_id=$3,workflow_note=CASE WHEN $4<>'' THEN $4 ELSE workflow_note END WHERE id::text=$1`, r.PathValue("id"), in.State, owned, in.Note); err != nil {
		platform.Error(w, 500, "Could not save the finding")
		return
	}
	if in.DueAt != nil {
		changes++
		if _, err = tx.Exec(ctx, `UPDATE vuln_findings SET due_at=$2,due_manual=true WHERE id::text=$1`, r.PathValue("id"), *in.DueAt); err == nil {
			err = event("due", "Due "+in.DueAt.Format("2006-01-02"))
		}
	} else if in.ResetDue {
		changes++
		if _, err = tx.Exec(ctx, `UPDATE vuln_findings SET due_manual=false WHERE id::text=$1`, r.PathValue("id")); err == nil {
			err = event("due", "Due date follows the remediation target again")
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err == nil && in.ResetDue {
		err = m.reprioritize(ctx, []string{artifact})
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the finding")
		return
	}
	if changes > 0 {
		platform.Audit(m.DB, r, "vulnerability.finding.workflow", r.PathValue("id"), "success")
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
