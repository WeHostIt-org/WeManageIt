package actions

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// scheduledHost starts one host run per Schedule occurrence (or route,
// trigger or handler run), in the
// occurrence's transaction, so it starts once however many Cores poll. The
// run waits for its Approval unless Run Without Approval covers the
// deployed version; its execution starts only then. The ref is
// hostrun:<run>; the job is empty while the run waits.
func (m *Module) scheduledHost(p payload, workspaceID string) Starter {
	return func(ctx context.Context, tx pgx.Tx, u platform.User, _ bool) (string, string, error) {
		s, err := m.prepareHost(ctx, u, p, workspaceID, automatedTrigger(ctx))
		if err != nil {
			return "", "", err
		}
		id, job, err := m.beginHost(ctx, tx, u, s)
		if err != nil {
			return "", "", err
		}
		// The Approval opens once the occurrence commits: following the
		// run (HostRunOutcome) opens it.
		return job, "hostrun:" + id, nil
	}
}

// automatedTrigger is what started an automated host run: only Schedules
// may use Run Without Approval; HTTP routes, triggers and handlers started
// the same way (automation) always wait for an Approval.
func automatedTrigger(ctx context.Context) string {
	if platform.ChangeOrigin(ctx) == platform.OriginSchedule {
		return "schedule"
	}
	return "automation"
}

// HostRunOutcome is how a host run is going, for Schedules: state is ""
// while it waits or runs, else succeeded or failed; summary counts its
// Servers ("5 Succeeded, 1 Failed, 1 Offline").
func (m *Module) HostRunOutcome(ctx context.Context, id string) (string, string) {
	h, err := m.hostRun(ctx, id, false)
	if err != nil {
		return "failed", "The host run is missing"
	}
	summary := h.SummaryText
	if h.Error != "" && (len(h.Targets) == 0 || h.State != "succeeded") {
		summary += ". " + h.Error
	}
	switch h.State {
	case "waiting":
		return "", "Waiting for Approval"
	case "queued", "running":
		return "", summary
	case "succeeded":
		return "succeeded", summary
	}
	return "failed", summary
}

// openStoredApprovals opens the Approval of waiting runs that have none
// yet: those a Schedule started, whose transaction was the Schedule's.
// Opening is idempotent, so several Cores may do it.
func (m *Module) openStoredApprovals(ctx context.Context) {
	if m.Approvals == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM action_host_runs WHERE state='waiting' AND approval_id IS NULL LIMIT 50`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		s, u, sha, err := m.storedStart(ctx, id)
		if err != nil {
			m.failHost(ctx, id, "Could not read the run to ask for its Approval")
			continue
		}
		_ = m.openHostApproval(ctx, u, id, s, sha)
	}
}

// storedStart reads back what a stored run asks to be approved for.
func (m *Module) storedStart(ctx context.Context, id string) (hostStart, platform.User, string, error) {
	var s hostStart
	var u platform.User
	var sha string
	var approvers []byte
	err := m.DB.QueryRow(ctx, `SELECT r.action_id::text,r.workspace_id::text,r.name,r.runtime,r.version,r.test,r.run_as,r.trigger,r.script_sha256,r.approvers,r.allow_starter,
 r.actor_id::text,r.actor FROM action_host_runs r WHERE r.id::text=$1`, id).Scan(&s.ActionID, &s.WorkspaceID, &s.Name, &s.Runtime, &s.Version, &s.Test, &s.Host.RunAs, &s.Trigger,
		&sha, &approvers, &s.Host.AllowStarterApproval, &u.ID, &u.Username)
	if err != nil {
		return s, u, "", err
	}
	_ = json.Unmarshal(approvers, &s.Host.Approvers)
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,server,status,reason FROM action_host_targets WHERE run_id::text=$1 ORDER BY position`, id)
	if err != nil {
		return s, u, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var t HostTarget
		var status string
		if err := rows.Scan(&t.ID, &t.Name, &status, &t.Reason); err != nil {
			return s, u, "", err
		}
		if status == "skipped" {
			s.Skipped = append(s.Skipped, t)
		} else {
			s.Run = append(s.Run, t)
		}
	}
	return s, u, sha, rows.Err()
}
