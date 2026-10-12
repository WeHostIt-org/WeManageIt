package actions

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// openApproval starts waiting for an approval a replay asked for. Bad
// options fail the call, so the replay sees the error there.
func (m *Module) openApproval(ctx context.Context, tx pgx.Tx, u platform.User, runID string, replay int, p payload, r workflowRequest,
	insert func(state string, job *string, wake *time.Time, message string) error) error {
	if m.Approvals == nil {
		return insert("failed", nil, nil, "Approvals are unavailable")
	}
	o := approvalOptions{}
	if r.Approval != nil {
		o = *r.Approval
	}
	var dup bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workflow_tasks WHERE run_id::text=$1 AND kind='approval' AND name=$2)`, runID, r.Name).Scan(&dup)
	if dup || len(r.Name) > 200 {
		return insert("failed", nil, nil, "Give each approval of a run its own name of up to 200 characters")
	}
	form := json.RawMessage(nil)
	if len(o.Form) > 0 && string(o.Form) != "null" {
		var s Schema
		if err := json.Unmarshal(o.Form, &s); err != nil {
			return insert("failed", nil, nil, "The approval form is not an input schema")
		}
		if s.Type == "" {
			s.Type = "object"
		}
		if err := s.Validate(); err != nil {
			return insert("failed", nil, nil, "The approval form: "+err.Error())
		}
		form, _ = json.Marshal(s)
	}
	var workspace, actor, actorName string
	_ = tx.QueryRow(ctx, `SELECT workspace_id::text,actor_id::text,actor FROM workflow_runs WHERE id::text=$1`, runID).Scan(&workspace, &actor, &actorName)
	_, err := m.Approvals.Open(ctx, approvals.Request{
		WorkspaceID: workspace, Kind: "workflow", RunID: runID, Key: r.Name, SourceID: p.ActionID, SourceName: p.Name,
		Title: o.Title, Description: o.Description, Form: form, RequireAuth: o.RequireAuth, DisallowSelf: o.DisallowSelf, Groups: o.Groups,
		Timeout: time.Duration(o.TimeoutSeconds * float64(time.Second)), StartedBy: platform.User{ID: actor, Username: actorName},
	})
	if err != nil {
		return insert("failed", nil, nil, err.Error())
	}
	return insert("waiting", nil, nil, "")
}
