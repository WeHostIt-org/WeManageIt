package tenancy

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// entry writes one audit entry into a tenant's trail (audit.tenant_id).
// The platform's trail is tenant 1, which sees every tenant's entries as
// well; a tenant's Activity shows only rows of its own ID, so what is
// written there is chosen with care: never a platform secret or another
// tenant's name.
func entry(ctx context.Context, q platform.Execer, to tenant.ID, e platform.AuditEntry) error {
	if e.Category == "" {
		e.Category = "identity"
	}
	var details any
	if e.Details != nil {
		b, err := json.Marshal(platform.Redact(e.Details))
		if err != nil {
			return err
		}
		details = string(b)
	}
	_, err := q.Exec(ctx, `INSERT INTO audit(actor,actor_id,action,resource,outcome,category,address,details,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9)`,
		e.Actor, e.ActorID, e.Action, e.Resource, e.Outcome, e.Category, e.Address, details, int64(to))
	return err
}

// both records a platform action on a tenant in the platform's trail and
// in the tenant's own.
func both(ctx context.Context, q platform.Execer, to tenant.ID, e platform.AuditEntry) error {
	if err := entry(ctx, q, tenant.Platform, e); err != nil {
		return err
	}
	if to == tenant.Platform {
		return nil
	}
	return entry(ctx, q, to, e)
}

// RecordBoth writes an entry to the platform's trail and the tenant's own, for a
// confined module, whose own work cannot reach the audit table. ctx must be
// the platform's.
func RecordBoth(ctx context.Context, q platform.Execer, to tenant.ID, e platform.AuditEntry) error {
	return both(ctx, q, to, e)
}

// Event is one row of a tenant's Activity.
type Event struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	Actor    string    `json:"actor"`
	Action   string    `json:"action"`
	Resource string    `json:"resource"`
	Outcome  string    `json:"outcome"`
	Details  any       `json:"details,omitempty"`
}

// activity answers a page of a tenant's trail, newest first: 100 rows
// before ?before=<id>.
func (m *Module) activity(w http.ResponseWriter, r *http.Request, id tenant.ID) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	if before <= 0 {
		before = 1<<62 - 1
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,created_at,COALESCE(actor,''),action,resource,outcome,details FROM audit WHERE tenant_id=$1 AND tenant_id<>1 AND id<$2 ORDER BY id DESC LIMIT 100`, int64(id), before)
	if err != nil {
		platform.Error(w, 500, "Could not load activity")
		return
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var details []byte
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Resource, &e.Outcome, &details); err != nil {
			platform.Error(w, 500, "Could not read activity")
			return
		}
		if len(details) > 0 {
			_ = json.Unmarshal(details, &e.Details)
		}
		out = append(out, e)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load activity")
		return
	}
	platform.JSON(w, 200, out)
}
