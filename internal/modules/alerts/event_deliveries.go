package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// key is the deduplication key providers receive for a notification.
func (n Notification) key() string {
	if n.Key != "" {
		return n.Key
	}
	return fmt.Sprintf("wmi-%d", n.Alert.ID)
}

// ProviderKey is key for providers outside this module, empty for a test
// send: it belongs to no alert, and a second one is no repeat.
func (n Notification) ProviderKey() string {
	if n.Key == "" && n.Alert.ID == 0 {
		return ""
	}
	return n.key()
}

// EventDelivery is a Notifications route sending an event to a Channel
// (Alerter), or to a subscriber's contact method. The notification is stored with the delivery (rendered), so
// retries send exactly what the route decided, whatever happens to the
// event afterwards.
type EventDelivery struct {
	EventID   int64
	RunID     int64
	StepID    string
	AlerterID string
	// ContactMethodID, in place of AlerterID, sends to a subscriber's
	// verified contact method through SendContact; SubscriberID and Target
	// (the subscriber and the method, such as "Sam · Email") name it in the
	// event's trace, and TargetKind is the method's kind.
	ContactMethodID string
	SubscriberID    string
	Target          string
	TargetKind      string
	// Notification is what is sent: Event is open or resolve, and Alert
	// carries the event's type, severity, text, subject and fields.
	Notification Notification
}

// ErrChannelUnavailable is a Channel that is missing, in Trash or disabled.
var ErrChannelUnavailable = errors.New("the Channel is missing, disabled or in Trash")

// QueueEvent adds a delivery of a Notifications event to a Channel, inside
// the route run's transaction. The delivery worker sends and retries it as
// it does alerts' deliveries.
func (m *Module) QueueEvent(ctx context.Context, tx pgx.Tx, d EventDelivery) error {
	if d.ContactMethodID != "" {
		return m.queueContact(ctx, tx, d)
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM alerters WHERE id::text=$1 AND enabled AND deleted_at IS NULL)`, d.AlerterID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrChannelUnavailable
	}
	if d.Notification.Event != "resolve" {
		d.Notification.Event = "open"
	}
	rendered, err := json.Marshal(d.Notification)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO alert_deliveries(event_id,run_id,step_id,alerter_id,event,rendered,rendered_until) VALUES($1,$2,$3,$4,$5,$6,now()+interval '7 days')`,
		d.EventID, d.RunID, d.StepID, d.AlerterID, d.Notification.Event, rendered)
	if err == nil {
		m.signal()
	}
	return err
}

func (m *Module) queueContact(ctx context.Context, tx pgx.Tx, d EventDelivery) error {
	if d.Notification.Event != "resolve" {
		d.Notification.Event = "open"
	}
	rendered, err := json.Marshal(d.Notification)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO alert_deliveries(event_id,run_id,step_id,contact_method_id,subscriber_id,target_name,target_kind,event,rendered,rendered_until)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,now()+interval '7 days')`,
		d.EventID, d.RunID, d.StepID, d.ContactMethodID, d.SubscriberID, d.Target, d.TargetKind, d.Notification.Event, rendered)
	if err == nil {
		m.signal()
	}
	return err
}

// ChannelDelivery is one delivery of a Notifications event, for the event's
// trace: to a Channel (ChannelID), or to a subscriber's contact method
// (ContactMethodID and SubscriberID, with Channel naming both).
type ChannelDelivery struct {
	ID              int64  `json:"id"`
	RunID           int64  `json:"runId"`
	StepID          string `json:"stepId"`
	ChannelID       string `json:"channelId"`
	ContactMethodID string `json:"contactMethodId,omitempty"`
	SubscriberID    string `json:"subscriberId,omitempty"`
	Channel         string `json:"channel"`
	Kind            string `json:"kind"`
	State           string `json:"state"`
	Attempts        int    `json:"attempts"`
	LastError       string `json:"lastError"`
	// NextAttempt is when a waiting or retrying delivery is tried next;
	// SentAt is when a sent one went out.
	NextAttempt *time.Time `json:"nextAttempt"`
	SentAt      *time.Time `json:"sentAt"`
	MaxAttempts int        `json:"maxAttempts"`
}

// EventDeliveries lists an event's deliveries.
func (m *Module) EventDeliveries(ctx context.Context, eventID int64) ([]ChannelDelivery, error) {
	rows, err := m.DB.Query(ctx, `SELECT d.id,coalesce(d.run_id,0),d.step_id,coalesce(d.alerter_id::text,''),coalesce(d.contact_method_id::text,''),coalesce(d.subscriber_id::text,''),coalesce(x.name,d.target_name),coalesce(x.kind,d.target_kind),d.state,d.attempts,d.last_error,
 CASE WHEN d.state IN ('pending','failed') THEN d.next_attempt END,d.sent_at
 FROM alert_deliveries d LEFT JOIN alerters x ON x.id=d.alerter_id WHERE d.event_id=$1 ORDER BY d.id`, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ChannelDelivery, error) {
		var c ChannelDelivery
		c.MaxAttempts = MaxAttempts
		return c, row.Scan(&c.ID, &c.RunID, &c.StepID, &c.ChannelID, &c.ContactMethodID, &c.SubscriberID, &c.Channel, &c.Kind, &c.State, &c.Attempts, &c.LastError, &c.NextAttempt, &c.SentAt)
	})
}

// ContactRef is one of a person's or subscriber's verified contact methods.
type ContactRef struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}
