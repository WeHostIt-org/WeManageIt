package actions

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Schedules, HTTP routes, triggers and promotions run an Action or a Flow
// as an administrator (the Schedule's owner, the route's publisher), but
// workspace developers edit Actions and Flows. A run as an administrator
// therefore starts only when everyone who last saved the code it runs (the
// Action, the shared modules it imports, a Flow and its steps) is that
// administrator or another active administrator. Otherwise it stops with
// an UnreviewedError until an administrator reviews the change and saves
// or deploys it again.

// UnreviewedError refuses a run whose code a non-administrator changed.
type UnreviewedError struct{ Editor string }

func (e UnreviewedError) Error() string {
	return fmt.Sprintf("%s, who is not an administrator, changed what this runs; an administrator must review and deploy it again", e.Editor)
}

// Unreviewed marks the error for callers that cannot import this package.
func (UnreviewedError) Unreviewed() bool { return true }

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// CheckReviewed returns an UnreviewedError when someone in editors is
// neither actor nor an active administrator. Executions by people who
// are not administrators run with their own access and are not checked.
func CheckReviewed(ctx context.Context, db querier, actor platform.User, editors []string) error {
	// A raised owner (a Schedule's or Route's, see platform.Delegation) is
	// checked with their own role.
	if d, ok := platform.DelegationFrom(ctx); ok {
		actor.Role = d.Role
	}
	if actor.Role != "admin" {
		return nil
	}
	for _, name := range editors {
		if name == "" || strings.EqualFold(name, actor.Username) {
			continue
		}
		var admin bool
		_ = db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username=$1 AND role='admin' AND status='active')`, name).Scan(&admin)
		if !admin {
			return UnreviewedError{Editor: name}
		}
	}
	return nil
}

// Editors are who last saved an Action and the shared modules a snapshot
// of it imports.
func (m *Module) Editors(ctx context.Context, workspaceID, actionID, runtime string, shared map[string]string) []string {
	return ActionEditors(ctx, m.DB, workspaceID, actionID, SharedNames(runtime, shared))
}

// SharedNames are the Actions a snapshot's shared modules come from.
func SharedNames(runtime string, shared map[string]string) []string {
	names := []string{}
	if r := sharedRuleFor(runtime); r != nil {
		for file := range shared {
			names = append(names, strings.TrimSuffix(file, r.ext))
		}
	}
	return names
}

// ActionEditors are who last saved an Action and the workspace's Actions
// named in shared.
func ActionEditors(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, actionID string, shared []string) []string {
	out := []string{}
	rows, err := db.Query(ctx, `SELECT DISTINCT updated_by FROM actions WHERE id::text=$1 OR (workspace_id::text=$2 AND name=ANY($3))`, actionID, workspaceID, shared)
	if err != nil {
		// Unknown editors refuse the run rather than allow it.
		return []string{"(unknown)"}
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
