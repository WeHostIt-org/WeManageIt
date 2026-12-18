package server

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/modules/work"
)

// wireWorkIntake lets Work projects open issues for alerts (security
// detections included) and recovery runs that need someone, once each
// change has committed.
func wireWorkIntake(db *pgxpool.Pool, w *work.Module, alertModule *alerts.Module, recoveryModule *recovery.Module) {
	if alertModule != nil {
		previous := alertModule.OnChange
		alertModule.OnChange = func(ctx context.Context, tx pgx.Tx, id int64, event string) error {
			if previous != nil {
				if err := previous(ctx, tx, id, event); err != nil {
					return err
				}
			}
			go intakeAlert(context.WithoutCancel(ctx), db, w, id, event)
			return nil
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
				Link: "#Recovery%20runs?run=" + n.RunID}
			switch n.Type {
			case "recovery.run.attention", "recovery.step.waiting":
				s.Event = "open"
			case "recovery.run.finished":
				s.Event = "resolve"
			default:
				return
			}
			go w.Intake(context.WithoutCancel(ctx), s)
		}
	}
}

// intakeAlert reads an alert once its change is visible and hands it to
// Work's intake.
func intakeAlert(ctx context.Context, db *pgxpool.Pool, w *work.Module, id int64, event string) {
	if event != "open" && event != "escalate" && event != "resolve" {
		return
	}
	for range 20 {
		var key, kind, level, title, message, resource string
		var resolved bool
		err := db.QueryRow(ctx, `SELECT key,type,level,title,message,resource_name,resolved_at IS NOT NULL FROM alerts WHERE id=$1`, id).
			Scan(&key, &kind, &level, &title, &message, &resource, &resolved)
		if err == nil && (event != "resolve" || resolved) {
			w.Intake(ctx, work.Signal{Source: "alert", Key: key, Event: event, Type: kind, Level: level, Title: title, Body: message,
				AlertID: strconv.FormatInt(id, 10), ResourceName: resource})
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
