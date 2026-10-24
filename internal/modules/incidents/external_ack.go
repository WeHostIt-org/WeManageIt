package incidents

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// AcknowledgeAlert records that an alert was acknowledged, or no longer
// is, in the service that raised it, such as a plugin's (plugin API 6
// item 4; actor is "<Plugin>:<who>"). Open incidents the alert is a signal
// of move from triggered to acknowledged, which stops paging. Taking an
// acknowledgement back is noted on the timeline only: just the ack
// timeout returns an incident to triggered.
func (m *Module) AcknowledgeAlert(ctx context.Context, key, actor, message string, acknowledged bool) error {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT i.id::text,i.state FROM incident_signals s JOIN alerts a ON a.id=s.alert_id JOIN incidents i ON i.id=s.incident_id
 WHERE a.key=$1 AND i.state<>'resolved'`, key)
	if err != nil {
		return err
	}
	type open struct{ id, state string }
	list := []open{}
	for rows.Next() {
		var o open
		if err := rows.Scan(&o.id, &o.state); err != nil {
			rows.Close()
			return err
		}
		list = append(list, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return err
	}
	a := Actor{Kind: "integration", Name: actor}
	ctx, p := withPending(ctx)
	err = m.tx(ctx, func(tx pgx.Tx) error {
		for _, o := range list {
			if acknowledged && o.state == "triggered" {
				if err := m.transition(ctx, tx, o.id, "acknowledged", a, message, ""); err != nil {
					return err
				}
				continue
			}
			body := message
			if body == "" {
				body = map[bool]string{true: "Acknowledged in " + actor, false: "No longer acknowledged in " + actor}[acknowledged]
			}
			if _, err := addEvent(ctx, tx, o.id, "note", a, body, map[string]any{"alert": key, "acknowledged": acknowledged, "external": true}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		p.reset()
		return err
	}
	m.fire(context.WithoutCancel(ctx), p)
	return nil
}
