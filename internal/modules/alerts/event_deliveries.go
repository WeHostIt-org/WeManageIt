package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// key is the deduplication key providers receive for a notification.
func (n Notification) key() string {
	if n.Key != "" {
		return n.Key
	}
	return fmt.Sprintf("wmi-%d", n.Alert.ID)
}

// EventDelivery is a Notifications route sending an event to a Channel
// (Alerter). The notification is stored with the delivery (rendered), so
// retries send exactly what the route decided, whatever happens to the
// event afterwards.
type EventDelivery struct {
	EventID   int64
	RunID     int64
	StepID    string
	AlerterID string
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

// ChannelDelivery is one delivery of a Notifications event, for the event's
// trace.
type ChannelDelivery struct {
	ID        int64  `json:"id"`
	RunID     int64  `json:"runId"`
	StepID    string `json:"stepId"`
	ChannelID string `json:"channelId"`
	Channel   string `json:"channel"`
	State     string `json:"state"`
	Attempts  int    `json:"attempts"`
	LastError string `json:"lastError"`
}

// EventDeliveries lists an event's deliveries.
func (m *Module) EventDeliveries(ctx context.Context, eventID int64) ([]ChannelDelivery, error) {
	rows, err := m.DB.Query(ctx, `SELECT d.id,coalesce(d.run_id,0),d.step_id,coalesce(d.alerter_id::text,''),coalesce(x.name,''),d.state,d.attempts,d.last_error
 FROM alert_deliveries d LEFT JOIN alerters x ON x.id=d.alerter_id WHERE d.event_id=$1 ORDER BY d.id`, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ChannelDelivery, error) {
		var c ChannelDelivery
		return c, row.Scan(&c.ID, &c.RunID, &c.StepID, &c.ChannelID, &c.Channel, &c.State, &c.Attempts, &c.LastError)
	})
}
