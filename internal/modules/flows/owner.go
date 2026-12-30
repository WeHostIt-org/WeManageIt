package flows

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A run acts with its owner's rights, never more. The owner is who
// started it: the person who ran, called, tested or restarted it, the
// original run's owner for a resume, retry or Error Flow, and whoever last
// saved the Flow for its own triggers (Webhook, Form and WeManageIt Event
// nodes). The owner needs run access to the Flow when the run starts and
// again whenever it continues. A run owned by someone who is not an
// administrator is queued as administrator with the delegation
// flow:<id>:execute, which Jobs checks again before every execution, so
// its steps stop when the owner loses access. Inside the run,
// infrastructure nodes, Credentials and Run Action still check the owner's
// own rights.

// querier is a pool or transaction.
type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// errNoRunAccess is why a run cannot start or continue for its owner.
var errNoRunAccess = errors.New("its owner can no longer run this Flow")

// runOwner loads a run's owner by ID and checks they may run the Flow. It
// returns the context and user to queue the run with. A test of an unsaved
// definition has no Flow: it keeps the delegation it was queued with
// (grant), while that holds.
func (m *Module) runOwner(ctx context.Context, q querier, userID, flowID, grant string) (context.Context, platform.User, error) {
	var u platform.User
	if q.QueryRow(ctx, `SELECT id,username,role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, userID).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return ctx, u, errNoRunAccess
	}
	if u.Role != "admin" && grant != "" && !m.saved(ctx, q, flowID) {
		if m.Jobs == nil || m.Jobs.Delegated == nil || !m.Jobs.Delegated(ctx, u.ID, grant) {
			return ctx, u, errNoRunAccess
		}
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grant, Role: u.Role})
		u.Role = "admin"
		return ctx, u, nil
	}
	return m.ownerContext(ctx, q, u, flowID)
}

// saved reports whether a Flow is saved.
func (m *Module) saved(ctx context.Context, q querier, flowID string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM flows WHERE id::text=$1)`, flowID).Scan(&ok)
	return ok
}

// runOwnerNamed loads a run's owner by username, for a Flow's own triggers.
func (m *Module) runOwnerNamed(ctx context.Context, q querier, username, flowID string) (context.Context, platform.User, error) {
	var u platform.User
	if username == "" || q.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE username=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, username).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return ctx, u, errNoRunAccess
	}
	return m.ownerContext(ctx, q, u, flowID)
}

// TenantOwner is ownerContext for a Schedule of the tenant ctx works for.
func (m *Module) TenantOwner(ctx context.Context, q pgx.Tx, owner platform.User, flowID string) (context.Context, platform.User, error) {
	return m.ownerContext(ctx, q, owner, flowID)
}

func (m *Module) ownerContext(ctx context.Context, q querier, u platform.User, flowID string) (context.Context, platform.User, error) {
	// Every run, whoever owns it, is the Flow's tenant's work (tenant.go).
	ctx, err := asFlowTenant(ctx, q, flowID)
	if err != nil {
		return ctx, u, err
	}
	if inTenant(ctx) {
		// In a tenant the owner is a member who may run its Flows, whatever
		// they are on the platform. An administrator may start one for the
		// tenant; it still reaches only what a tenant's run does.
		if u.Role != "admin" {
			if !m.operates(ctx, tenant.Of(ctx), u.ID) {
				return ctx, u, errNoRunAccess
			}
			ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: grantOf(ctx), Role: u.Role})
			u.Role = "admin"
		}
		return platform.WithChangeChecked(ctx), u, nil
	}
	if u.Role == "admin" {
		return ctx, u, nil
	}
	if level, _ := workspaces.ItemLevel(ctx, q, u, "flow", flowID); level < 2 {
		return ctx, u, errNoRunAccess
	}
	ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: "flow:" + flowID + ":execute", Role: u.Role})
	u.Role = "admin"
	return ctx, u, nil
}

// ownRole is a raised owner with their own role, for checks that depend on
// it (actions.CheckReviewed).
func ownRole(ctx context.Context, u platform.User) platform.User {
	if d, ok := platform.DelegationFrom(ctx); ok {
		u.Role = d.Role
	}
	return u
}

// callerMayRunFlow records a sub-Flow a plan runs and checks a raised
// caller's own run access to it, as actions checks an Action's (runs
// without a request check their owner with subFlowsAllowed).
func (m *Module) callerMayRunFlow(ctx context.Context, p *plan, sub Flow) error {
	if !slices.Contains(p.SubFlowIDs, sub.ID) {
		p.SubFlowIDs = append(p.SubFlowIDs, sub.ID)
	}
	if !workspaces.Delegated(ctx) || platform.ContextUser(ctx).ID == "" {
		return nil
	}
	if m.callerLevel(ctx, sub.ID) < 2 {
		return fmt.Errorf("You may not run Flow %s", sub.Name)
	}
	return nil
}

// subFlowsAllowed checks a run's owner may run every sub-Flow it runs.
func (m *Module) subFlowsAllowed(ctx context.Context, q querier, owner platform.User, p plan) error {
	for _, id := range p.SubFlowIDs {
		if !m.mayRun(ctx, q, owner, id) {
			return errors.New("its owner may not run a Flow it runs with Run Flow")
		}
	}
	return nil
}

// mayRun reports whether someone may run a Flow, for Run Flow nodes: an
// active administrator, or run access (level 2) to it.
func (m *Module) mayRun(ctx context.Context, q querier, u platform.User, flowID string) bool {
	if u.Role == "admin" {
		return true
	}
	if inTenant(ctx) {
		return m.operates(ctx, tenant.Of(ctx), u.ID)
	}
	level, _ := workspaces.ItemLevel(ctx, q, u, "flow", flowID)
	return level >= 2
}

// blocked records that a run could not start or continue.
func (m *Module) blocked(ctx context.Context, owner platform.User, flowID, run, why string) {
	slog.WarnContext(ctx, "Flow run blocked", "flow_id", flowID, "run_id", run, "reason", why)
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: owner.Username, ActorID: owner.ID, Action: "flow.run.blocked", Resource: flowID, Outcome: "denied",
		Details: map[string]any{"run": run, "reason": why}})
}

// reviewedStart checks a start that acts as owner without a request (an
// Error Flow, a Run Flow node that does not wait, a Git webhook): every
// sub-Flow it runs is one the owner may run, and everyone who last saved
// what it runs is the owner or an active administrator
// (actions.CheckReviewed). A refused start is recorded as blocked and
// alerts the owner (alerts.RunBlocked).
func (m *Module) reviewedStart(ctx context.Context, q querier, owner platform.User, f Flow, p plan, run, by string) error {
	own := ownRole(ctx, owner)
	err := m.subFlowsAllowed(ctx, q, own, p)
	if err == nil {
		err = actions.CheckReviewed(ctx, q, owner, m.editors(ctx, f, p))
	}
	if err == nil {
		return nil
	}
	m.blocked(ctx, own, f.ID, run, by+": "+err.Error())
	if m.Alert != nil && !inTenant(ctx) {
		_ = m.Alert(context.WithoutCancel(ctx), alerts.Event{Key: "run_blocked:" + f.ID, Type: alerts.RunBlocked, Level: "warning",
			ResourceKind: "flow", ResourceID: f.ID, ResourceName: f.Name,
			Title:   "Flow " + f.Name + " did not start (" + by + ")",
			Message: err.Error(),
			Details: map[string]string{"owner": owner.Username, "item": f.Name, "by": by, "reason": err.Error()}})
	}
	return err
}

// started records a run that started without a request: a trigger, an
// event, a retry, an Error Flow or a resume.
func (m *Module) started(ctx context.Context, q platform.Execer, owner platform.User, flowID, job, by string) {
	_ = platform.WriteAudit(context.WithoutCancel(ctx), q, platform.AuditEntry{Actor: owner.Username, ActorID: owner.ID, Action: "flow.run.start", Resource: flowID, Outcome: "success",
		Details: map[string]any{"run": job, "by": by}})
}

// callerAccess is what the caller may do with a Flow, for the Builder and
// the Flows list: read, run or write.
func (m *Module) callerAccess(ctx context.Context, flowID string) string {
	level := m.callerLevel(ctx, flowID)
	switch {
	case level >= 3:
		return "write"
	case level == 2:
		return "run"
	case level == 1:
		return "read"
	}
	return ""
}
