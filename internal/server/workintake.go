package server

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/secanalytics"
	"wemanageit/internal/modules/work"
	"wemanageit/internal/platform/tenant"
)

// wireWorkIntake lets Work projects open issues for alerts (security
// detections included) and recovery runs that need someone, once each
// change has committed. A signal goes to projects of the tenant it was
// raised in, on Work's bounded intake queue; Work then checks that the
// acting person may read it.
func wireWorkIntake(db *pgxpool.Pool, w *work.Module, a *auth.Module, alertModule *alerts.Module, recoveryModule *recovery.Module, cases *secanalytics.Module) {
	w.CanReadAlert = func(ctx context.Context, userID string, ref work.AlertRef) bool {
		u, ok := a.ActiveUser(ctx, userID)
		if !ok {
			return false
		}
		// Account security and quota alerts are for instance administrators.
		if ref.Type == alerts.Identity || ref.Type == alerts.TenantQuota {
			return u.Role == "admin"
		}
		reach := func(kind, id string) bool {
			return kind != "" && id != "" && a.CanRead(ctx, userID, kind, id)
		}
		return alerts.Reachable(reach, u.Role == "admin", ref.EnvironmentID, ref.ResourceKind, ref.ResourceID)
	}
	if alertModule != nil {
		previous := alertModule.OnChange
		alertModule.OnChange = func(ctx context.Context, tx pgx.Tx, id int64, event string) error {
			if previous != nil {
				if err := previous(ctx, tx, id, event); err != nil {
					return err
				}
			}
			origin := tenant.With(context.WithoutCancel(ctx), alerts.Origin(ctx))
			w.QueueIntake(func() { intakeAlert(origin, db, w, id, event) })
			return nil
		}
	}
	if cases != nil {
		previous := cases.OnCase
		cases.OnCase = func(ctx context.Context, c secanalytics.CaseChange) {
			if previous != nil {
				previous(ctx, c)
			}
			level := map[string]string{"critical": "critical", "high": "critical", "medium": "warning"}[c.Severity]
			if level == "" {
				level = "info"
			}
			s := work.Signal{Source: "case", Key: "case:" + c.ID, Event: c.Event, Level: level, Type: "security_case",
				Title: fmt.Sprintf("CASE-%d %s", c.Number, c.Title), Body: c.Summary, CaseID: c.ID, Status: c.Status,
				Link: "#Cases?case=" + strconv.FormatInt(c.Number, 10)}
			w.QueueIntake(func() { w.Intake(ctx, s) })
		}
	}
	if recoveryModule != nil {
		previous := recoveryModule.Notify
		recoveryModule.Notify = func(ctx context.Context, n recovery.Notice) {
			if previous != nil {
				previous(ctx, n)
			}
			if n.RunID == "" {
				return
			}
			s := work.Signal{Source: "recovery", Key: "recovery:" + n.RunID, Title: n.Title, Body: n.Body, Level: "critical",
				Link: "#Recovery%20runs?run=" + n.RunID, RunID: n.RunID}
			switch n.Type {
			case "recovery.run.attention", "recovery.step.waiting":
				s.Event = "open"
			case "recovery.run.finished":
				s.Event = "resolve"
			default:
				return
			}
			c := context.WithoutCancel(ctx)
			w.QueueIntake(func() { w.Intake(c, s) })
		}
	}
}

// intakeAlert reads an alert once its change is visible and hands it to
// Work's intake. Alert keys are their own namespace (alert:), apart from
// recovery runs (recovery:).
func intakeAlert(ctx context.Context, db *pgxpool.Pool, w *work.Module, id int64, event string) {
	if event != "open" && event != "escalate" && event != "resolve" {
		return
	}
	for range 20 {
		var key, kind, level, title, message, resource, env, rkind, rid string
		var resolved bool
		// Alerts are the platform's records, whoever raised them.
		err := db.QueryRow(tenant.With(ctx, tenant.Platform), `SELECT key,type,level,title,message,resource_name,COALESCE(environment_id::text,''),resource_kind,resource_id,resolved_at IS NOT NULL FROM alerts WHERE id=$1`, id).
			Scan(&key, &kind, &level, &title, &message, &resource, &env, &rkind, &rid, &resolved)
		if err == nil && (event != "resolve" || resolved) {
			w.Intake(ctx, work.Signal{Source: "alert", Key: "alert:" + key, Event: event, Type: kind, Level: level, Title: title, Body: message,
				AlertID: strconv.FormatInt(id, 10), ResourceName: resource, EnvironmentID: env, ResourceKind: rkind, ResourceID: rid})
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
