package notify

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// What the Subscribers page shows beyond the subscriber and audience
// records (docs/NOTIFICATIONS.md#subscribers): each subscriber's verified
// contact method kinds, quiet hours, mute and audiences; an external
// subscriber's unsubscribed methods, which an administrator can turn back
// on; a subscriber's deliveries; and what an audience follows, by name.

// SubscriberSummary is a subscriber's row on the People tab.
type SubscriberSummary struct {
	// Contacts are the kinds of verified contact methods still sent to,
	// oldest first. Addresses are never shown.
	Contacts []string `json:"contacts"`
	// Unsubscribed counts the methods an external subscriber turned off.
	Unsubscribed int `json:"unsubscribed"`
	// QuietHours is "22:00–07:00", or empty for none.
	QuietHours string     `json:"quietHours"`
	MutedUntil *time.Time `json:"mutedUntil"`
	// Audiences are the audiences reaching the subscriber now, such as
	// "List · Example Shop Customers".
	Audiences []string `json:"audiences"`
	// Reachable is false for an external subscriber with no verified
	// contact method still sent to (people always have the Inbox).
	Reachable bool `json:"reachable"`
}

// Unsubscribe is a contact method an external subscriber turned off.
type Unsubscribe struct {
	ContactMethodID string    `json:"contactMethodId"`
	At              time.Time `json:"at"`
}

// SubscriberDelivery is one message to a subscriber's contact method.
type SubscriberDelivery struct {
	ID         int64      `json:"id"`
	EventID    int64      `json:"eventId"`
	Title      string     `json:"title"`
	Target     string     `json:"target"`
	TargetKind string     `json:"targetKind"`
	State      string     `json:"state"`
	Attempts   int        `json:"attempts"`
	LastError  string     `json:"lastError"`
	CreatedAt  time.Time  `json:"createdAt"`
	SentAt     *time.Time `json:"sentAt"`
}

var audienceKindNames = map[string]string{"list": "List", "group": "Group", "oncall": "On Call", "resource": "Resource"}

func (m *Module) registerSubscribersPage(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/subscriber-summaries", m.subscriberSummaries)
	mux.HandleFunc("GET /api/notify/subscribers/{id}/unsubscribes", m.listUnsubscribes)
	mux.HandleFunc("POST /api/notify/subscribers/{id}/unsubscribes/{cid}/undo", m.resubscribe)
	mux.HandleFunc("GET /api/notify/subscribers/{id}/deliveries", m.subscriberDeliveries)
}

// subscriberSummaries maps subscriber IDs to their People tab rows.
func (m *Module) subscriberSummaries(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	if err := ensureUsers(ctx, m.DB); err != nil {
		platform.Error(w, 500, "Could not list subscribers")
		return
	}
	out := map[string]*SubscriberSummary{}
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.kind,
 COALESCE(array_agg(c.kind ORDER BY c.created_at) FILTER (WHERE c.verified_at IS NOT NULL AND un.contact_method_id IS NULL),'{}'),
 count(un.contact_method_id),q.start_min,q.end_min,q.muted_until
 FROM notify_subscribers s LEFT JOIN contact_methods c ON c.user_id=s.user_id OR c.subscriber_id=s.id
 LEFT JOIN notify_unsubscribes un ON un.subscriber_id=s.id AND un.contact_method_id=c.id AND un.event_type='*'
 LEFT JOIN notify_quiet_hours q ON q.subscriber_id=s.id
 GROUP BY s.id,s.kind,q.start_min,q.end_min,q.muted_until`)
	if err != nil {
		platform.Error(w, 500, "Could not list subscribers")
		return
	}
	for rows.Next() {
		var id, kind string
		var start, end *int
		s := &SubscriberSummary{Audiences: []string{}}
		if err = rows.Scan(&id, &kind, &s.Contacts, &s.Unsubscribed, &start, &end, &s.MutedUntil); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not list subscribers")
			return
		}
		if start != nil && end != nil {
			s.QuietHours = clockOf(*start) + "–" + clockOf(*end)
		}
		if s.MutedUntil != nil && !s.MutedUntil.After(m.now()) {
			s.MutedUntil = nil
		}
		s.Reachable = kind == "user" || len(s.Contacts) > 0
		out[id] = s
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		platform.Error(w, 500, "Could not list subscribers")
		return
	}
	rows, err = m.DB.Query(ctx, `SELECT `+audienceColumns+` FROM notify_audiences a WHERE deleted_at IS NULL ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not list audiences")
		return
	}
	audiences, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Audience, error) { return scanAudience(row) })
	if err != nil {
		platform.Error(w, 500, "Could not list audiences")
		return
	}
	for _, a := range audiences {
		ids, err := m.reach(ctx, m.DB, a)
		if err != nil {
			continue
		}
		for _, id := range ids {
			if s := out[id]; s != nil {
				s.Audiences = append(s.Audiences, audienceKindNames[a.Kind]+" · "+a.Name)
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) listUnsubscribes(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT contact_method_id::text,at FROM notify_unsubscribes WHERE subscriber_id::text=$1 AND event_type='*' ORDER BY at`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not list unsubscribes")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Unsubscribe, error) {
		var u Unsubscribe
		return u, row.Scan(&u.ContactMethodID, &u.At)
	})
	if err != nil {
		platform.Error(w, 500, "Could not list unsubscribes")
		return
	}
	platform.JSON(w, 200, out)
}

// resubscribe turns a contact method an external subscriber unsubscribed
// back on. Only an administrator can, and it is audited.
func (m *Module) resubscribe(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	s, ok := m.external(w, r)
	if !ok {
		return
	}
	ctx, contact := r.Context(), r.PathValue("cid")
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM notify_unsubscribes WHERE subscriber_id=$1 AND contact_method_id::text=$2`, s.ID, contact)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return platform.AuditTx(ctx, tx, r, "notify.resubscribe", s.ID, "success", nil, map[string]string{"contactMethodId": contact})
	})
	if err == pgx.ErrNoRows {
		platform.Error(w, 404, "This contact method is not unsubscribed")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not resubscribe")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// subscriberDeliveries lists the last messages to a subscriber's contact
// methods, newest first.
func (m *Module) subscriberDeliveries(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	ctx := r.Context()
	s, err := m.subscriber(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Subscriber not found")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT d.id,COALESCE(d.event_id,0),COALESCE(NULLIF(e.title,''),d.rendered->>'title',d.rendered->'alert'->>'title',''),
 d.target_name,d.target_kind,d.state,d.attempts,d.last_error,d.created_at,d.sent_at
 FROM alert_deliveries d LEFT JOIN notify_events e ON e.id=d.event_id WHERE d.subscriber_id=$1 ORDER BY d.created_at DESC,d.id DESC LIMIT 200`, s.ID)
	if err != nil {
		platform.Error(w, 500, "Could not list deliveries")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SubscriberDelivery, error) {
		var d SubscriberDelivery
		err := row.Scan(&d.ID, &d.EventID, &d.Title, &d.Target, &d.TargetKind, &d.State, &d.Attempts, &d.LastError, &d.CreatedAt, &d.SentAt)
		return d, err
	})
	if err != nil {
		platform.Error(w, 500, "Could not list deliveries")
		return
	}
	platform.JSON(w, 200, out)
}

// follows names what a group, on-call or resource audience follows.
func (m *Module) follows(ctx context.Context, a Audience) string {
	var name string
	switch a.Kind {
	case "group":
		_ = m.DB.QueryRow(ctx, `SELECT name FROM iam_groups WHERE id::text=$1`, a.Ref.GroupID).Scan(&name)
	case "oncall":
		_ = m.DB.QueryRow(ctx, `SELECT name FROM oncall_schedules WHERE id::text=$1`, a.Ref.ScheduleID).Scan(&name)
	case "resource":
		if m.ResourceName != nil {
			name = m.ResourceName(ctx, a.Ref.ResourceKind, a.Ref.ResourceID)
		}
		if name == "" {
			name = a.Ref.ResourceID
		}
		return fmt.Sprintf("%s %s", titleOf(a.Ref.ResourceKind), name)
	default:
		return ""
	}
	if name == "" {
		return "Missing"
	}
	return name
}
