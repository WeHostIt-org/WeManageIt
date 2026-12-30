package schedules

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A graph Flow's Schedule nodes own Schedules: saving the Flow syncs one
// Schedule per node in the save transaction (SyncManaged), so the Flow's
// last saver owns them, a disabled node's Schedule is off, and removing
// the node or deleting the Flow removes its Schedule. They run through the
// same worker as every other Schedule, starting the Flow at their node
// (PrepareNode). They are changed only in their Flow.

// ManagedSchedule is the Schedule a Flow's Schedule node wants.
type ManagedSchedule struct {
	NodeID string
	// Name is the node's name, shown after the Flow's.
	Name         string
	Expression   string
	Timezone     string
	MissedPolicy string
	EndsAt       *time.Time
	Enabled      bool
}

// Check checks a cron expression and time zone as Schedules do, for nodes.
func Check(expression, timezone string) error {
	_, err := upcoming(expression, timezone, time.Now())
	return err
}

// Upcoming lists the next n occurrences of a cron expression, for previews.
func UpcomingTimes(expression, timezone string, now time.Time, n int) ([]time.Time, error) {
	return upcomingN(expression, timezone, now, n)
}

// managedName is a node's Schedule name: the Flow's and the node's,
// numbered when another Schedule of the workspace has it.
func managedName(ctx context.Context, tx pgx.Tx, workspaceID, flowID, nodeID, flowName, nodeName string) (string, error) {
	base := flowName + ": " + nodeName
	for i := 1; i < 100; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		if utf8.RuneCountInString(name) > 80 {
			suffix := ""
			if i > 1 {
				suffix = fmt.Sprintf(" (%d)", i)
			}
			name = string([]rune(base)[:79-utf8.RuneCountInString(suffix)]) + "…" + suffix
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schedules WHERE workspace_id::text=$1 AND name=$2 AND NOT (flow_id IS NOT NULL AND flow_id::text=$3 AND node_id=$4))`,
			workspaceID, name, flowID, nodeID).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return name, nil
		}
	}
	return "", errors.New("could not find a free Schedule name")
}

// SyncManaged makes a Flow's node Schedules the ones it wants, in the
// Flow's save transaction. A Schedule whose timing and state are unchanged
// keeps its next run; a changed one starts from now.
func (m *Module) SyncManaged(ctx context.Context, tx pgx.Tx, flowID, workspaceID, flowName, ownerID string, want []ManagedSchedule) error {
	keep := []string{}
	now := time.Now().UTC()
	for _, ms := range want {
		if ms.MissedPolicy != "once" {
			ms.MissedPolicy = "skip"
		}
		times, err := upcoming(ms.Expression, ms.Timezone, now)
		if err != nil {
			return fmt.Errorf("%s: %w", ms.Name, err)
		}
		name, err := managedName(ctx, tx, workspaceID, flowID, ms.NodeID, flowName, ms.Name)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO schedules(id,name,flow_id,kind,expression,timezone,missed_policy,enabled,next_run,owner_id,args,workspace_id,node_id,ends_at)
 VALUES($1,$2,$3::uuid,'cron',$4,$5,$6,$7,$8,$9::uuid,'{}',$10::uuid,$11,$12)
 ON CONFLICT (flow_id,node_id) WHERE node_id<>'' DO UPDATE SET name=EXCLUDED.name,workspace_id=EXCLUDED.workspace_id,owner_id=EXCLUDED.owner_id,
 missed_policy=EXCLUDED.missed_policy,ends_at=EXCLUDED.ends_at,
 next_run=CASE WHEN schedules.expression=EXCLUDED.expression AND schedules.timezone=EXCLUDED.timezone AND schedules.enabled AND EXCLUDED.enabled THEN schedules.next_run ELSE EXCLUDED.next_run END,
 expression=EXCLUDED.expression,timezone=EXCLUDED.timezone,enabled=EXCLUDED.enabled,
 folder_id=CASE WHEN schedules.workspace_id=EXCLUDED.workspace_id THEN schedules.folder_id END,version=schedules.version+1,updated_at=now()`,
			platform.ID(), name, flowID, ms.Expression, ms.Timezone, ms.MissedPolicy, ms.Enabled && (ms.EndsAt == nil || !times[0].After(*ms.EndsAt)), times[0], ownerID, workspaceID, ms.NodeID, ms.EndsAt); err != nil {
			return fmt.Errorf("%s: could not save its Schedule: %w", ms.Name, err)
		}
		keep = append(keep, ms.NodeID)
	}
	_, err := tx.Exec(ctx, `DELETE FROM schedules WHERE flow_id::text=$1 AND node_id<>'' AND NOT node_id=ANY($2)`, flowID, keep)
	return err
}

// RemoveManaged removes a Flow's node Schedules, when the Flow is deleted.
func (m *Module) RemoveManaged(ctx context.Context, tx pgx.Tx, flowID string) error {
	_, err := tx.Exec(ctx, `DELETE FROM schedules WHERE flow_id::text=$1 AND node_id<>''`, flowID)
	return err
}

// Managed reports the Schedule a Flow's node owns, for the node's status.
func (m *Module) Managed(ctx context.Context, flowID string) ([]Schedule, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id WHERE s.flow_id::text=$1 AND s.node_id<>'' ORDER BY s.name`, flowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// errOwner is why an occurrence cannot start for its Schedule's owner.
type errOwner struct{ msg string }

func (e errOwner) Error() string { return e.msg }

// raise checks a Schedule's owner may run what an occurrence starts, and
// returns the context and user to start it with. Administrators run as
// themselves. Anyone else needs run access to the Flow or Action, and the
// run is raised for that item only with the delegation <kind>:<id>:execute,
// which Jobs checks again before every execution. Procedures run only for
// administrators.
func (m *Module) raise(ctx context.Context, q pgx.Tx, owner platform.User, kind, id string) (context.Context, platform.User, error) {
	if kind == "flow" && tenant.Of(ctx) != tenant.Platform {
		if m.TenantOwner == nil {
			return ctx, owner, errOwner{"This Schedule cannot run in its tenant"}
		}
		tctx, as, err := m.TenantOwner(ctx, q, owner, id)
		if err != nil {
			return ctx, owner, errOwner{"Schedule owner " + owner.Username + " can no longer run this Flow"}
		}
		return tctx, as, nil
	}
	if owner.Role == "admin" {
		return ctx, owner, nil
	}
	if kind == "procedure" {
		return ctx, owner, errOwner{"Schedule owner is not an administrator, who alone may run Procedures"}
	}
	if level, _ := workspaces.ItemLevel(ctx, q, owner, kind, id); level < 2 {
		return ctx, owner, errOwner{"Schedule owner " + owner.Username + " can no longer run this " + title(kind)}
	}
	ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: kind + ":" + id + ":execute", Role: owner.Role})
	owner.Role = "admin"
	return ctx, owner, nil
}
