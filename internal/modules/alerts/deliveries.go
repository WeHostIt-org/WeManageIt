package alerts

import (
	"net/http"
	"time"

	"wemanageit/internal/platform"
)

// MaxAttempts bounds a delivery's attempts. After a failed attempt the next
// waits 30 seconds, doubling each time up to an hour; after the last, the
// delivery is exhausted until an administrator retries it.
const MaxAttempts = 8

// backoff is the wait after a delivery's attempts-th failure.
func backoff(attempts int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempts && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

const deliverySchema = `ALTER TABLE alert_deliveries DROP CONSTRAINT IF EXISTS alert_deliveries_state_check;
UPDATE alert_deliveries SET state='exhausted' WHERE state='failed';
ALTER TABLE alert_deliveries ADD CONSTRAINT alert_deliveries_state_check CHECK(state IN ('pending','failed','exhausted','sent'));
DROP INDEX IF EXISTS alert_deliveries_due;
CREATE INDEX alert_deliveries_due ON alert_deliveries(next_attempt) WHERE state IN ('pending','failed');
INSERT INTO module_migrations VALUES('alerts',4);`

// DeliveryRecord is one notification of an alert through an Alerter, for
// administrators: pending (not tried yet), failed (retrying after
// NextAttempt), exhausted (gave up) or sent.
type DeliveryRecord struct {
	ID int64 `json:"id"`
	// AlertID is 0 for a Notifications event's delivery, which has EventID.
	AlertID     int64      `json:"alertId"`
	EventID     int64      `json:"eventId"`
	AlertTitle  string     `json:"alertTitle"`
	Level       string     `json:"level"`
	Alerter     string     `json:"alerter"`
	AlerterID   string     `json:"alerterId"`
	Event       string     `json:"event"`
	State       string     `json:"state"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"maxAttempts"`
	NextAttempt *time.Time `json:"nextAttempt"`
	LastError   string     `json:"lastError"`
	CreatedAt   time.Time  `json:"createdAt"`
	SentAt      *time.Time `json:"sentAt"`
}

// DeliveryList is deliveries of one state (or every unsent one) with the
// counts of each unsent state.
type DeliveryList struct {
	Pending    int              `json:"pending"`
	Failed     int              `json:"failed"`
	Exhausted  int              `json:"exhausted"`
	Deliveries []DeliveryRecord `json:"deliveries"`
}

func (m *Module) listDeliveries(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "unsent"
	}
	if state != "unsent" && state != "pending" && state != "failed" && state != "exhausted" && state != "sent" {
		platform.Error(w, 400, "state must be unsent, pending, failed, exhausted or sent")
		return
	}
	ctx := r.Context()
	out := DeliveryList{Deliveries: []DeliveryRecord{}}
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='pending'),count(*) FILTER (WHERE state='failed'),count(*) FILTER (WHERE state='exhausted') FROM alert_deliveries`).
		Scan(&out.Pending, &out.Failed, &out.Exhausted); err != nil {
		platform.Error(w, 500, "Could not load deliveries")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT d.id,coalesce(a.id,0),coalesce(d.event_id,0),coalesce(a.title,d.rendered->'alert'->>'title',''),coalesce(a.level,d.rendered->'alert'->>'level','info'),x.name,x.id::text,d.event,d.state,d.attempts,CASE WHEN d.state IN ('pending','failed') THEN d.next_attempt END,d.last_error,d.created_at,d.sent_at
 FROM alert_deliveries d LEFT JOIN alerts a ON a.id=d.alert_id JOIN alerters x ON x.id=d.alerter_id
 WHERE ($1='unsent' AND d.state<>'sent') OR d.state=$1 ORDER BY d.created_at DESC,d.id DESC LIMIT 200`, state)
	if err != nil {
		platform.Error(w, 500, "Could not load deliveries")
		return
	}
	defer rows.Close()
	for rows.Next() {
		d := DeliveryRecord{MaxAttempts: MaxAttempts}
		if err = rows.Scan(&d.ID, &d.AlertID, &d.EventID, &d.AlertTitle, &d.Level, &d.Alerter, &d.AlerterID, &d.Event, &d.State, &d.Attempts, &d.NextAttempt, &d.LastError, &d.CreatedAt, &d.SentAt); err != nil {
			platform.Error(w, 500, "Could not load deliveries")
			return
		}
		out.Deliveries = append(out.Deliveries, d)
	}
	platform.JSON(w, 200, out)
}

// retryDelivery sends a failed or exhausted delivery again now, with a
// fresh set of attempts.
func (m *Module) retryDelivery(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE alert_deliveries SET state='pending',attempts=0,next_attempt=now() WHERE id::text=$1 AND state IN ('failed','exhausted')`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only failed or exhausted deliveries can be retried")
		return
	}
	m.signal()
	platform.Audit(m.DB, r, "alert.delivery.retry", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
