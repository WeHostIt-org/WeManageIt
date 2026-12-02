package notify

import (
	"context"
	"log/slog"
	"strconv"
	"time"
)

// ChannelRef names a Channel a route sends to, so people who cannot list
// Channels still see where it goes.
type ChannelRef struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// AudienceName names an audience a route sends to; Trashed says it is in
// Trash, so its Send steps skip it.
type AudienceName struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Trashed bool   `json:"trashed"`
}

// EventCount is how many routes took an event and how many of its
// deliveries went out.
type EventCount struct {
	Routes int `json:"routes"`
	Sent   int `json:"sent"`
	// State is digest (in a digest until Until), waiting-ack (an incident
	// a route opened waits for someone) or acknowledged, or empty.
	State string     `json:"state,omitempty"`
	Until *time.Time `json:"until,omitempty"`
}

// annotateRoutes fills in each route's sends in the last 7 days and the
// names of the Channels its steps send to.
func (m *Module) annotateRoutes(ctx context.Context, list []Route) error {
	if len(list) == 0 {
		return nil
	}
	ids, channels, audiences := []string{}, []string{}, []string{}
	for _, rt := range list {
		ids = append(ids, rt.ID)
		for _, s := range rt.Steps {
			channels = append(channels, s.Channels...)
			audiences = append(audiences, s.Audiences...)
		}
	}
	sent := map[string]int64{}
	rows, err := m.DB.Query(ctx, `SELECT r.route_id::text,count(*) FROM alert_deliveries d JOIN notify_runs r ON r.id=d.run_id
 WHERE r.route_id::text=ANY($1) AND d.state='sent' AND d.sent_at >= $2 GROUP BY r.route_id`, ids, m.now().Add(-7*24*time.Hour))
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		sent[id] = n
	}
	rows.Close()
	names := map[string]ChannelRef{}
	rows, err = m.DB.Query(ctx, `SELECT id::text,name,kind FROM alerters WHERE id::text=ANY($1)`, channels)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var c ChannelRef
		if err := rows.Scan(&id, &c.Name, &c.Kind); err != nil {
			rows.Close()
			return err
		}
		names[id] = c
	}
	rows.Close()
	groups := map[string]AudienceName{}
	rows, err = m.DB.Query(ctx, `SELECT id::text,name,kind,deleted_at IS NOT NULL FROM notify_audiences WHERE id::text=ANY($1)`, audiences)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var a AudienceName
		if err := rows.Scan(&id, &a.Name, &a.Kind, &a.Trashed); err != nil {
			rows.Close()
			return err
		}
		groups[id] = a
	}
	rows.Close()
	for i := range list {
		list[i].Sent7d = sent[list[i].ID]
		list[i].Channels = map[string]ChannelRef{}
		list[i].Audiences = map[string]AudienceName{}
		for _, s := range list[i].Steps {
			for _, c := range s.Channels {
				if ref, ok := names[c]; ok {
					list[i].Channels[c] = ref
				}
			}
			for _, a := range s.Audiences {
				if ref, ok := groups[a]; ok {
					list[i].Audiences[a] = ref
				}
			}
		}
	}
	return nil
}

// eventCounts says, for each event, how many routes took it and how many
// of its deliveries were sent.
func (m *Module) eventCounts(ctx context.Context, events []Event) (map[string]EventCount, error) {
	out := map[string]EventCount{}
	if len(events) == 0 {
		return out, nil
	}
	ids := make([]int64, len(events))
	for i, e := range events {
		ids[i] = e.ID
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id,(SELECT count(*) FROM notify_runs r WHERE r.event_id=e.id),
 (SELECT count(*) FROM alert_deliveries d WHERE d.event_id=e.id AND d.state='sent'),
 (SELECT min(g.flush_at) FROM notify_runs r JOIN notify_digests g ON g.id=r.digest_id WHERE r.event_id=e.id AND g.flushed_at IS NULL),
 EXISTS(SELECT 1 FROM notify_runs r WHERE r.event_id=e.id AND r.incident_id IS NOT NULL AND r.incident_open AND r.acknowledged_at IS NULL),
 EXISTS(SELECT 1 FROM notify_runs r WHERE r.event_id=e.id AND r.acknowledged_at IS NOT NULL)
 FROM unnest($1::bigint[]) AS e(id)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var c EventCount
		var waiting, acknowledged bool
		if err := rows.Scan(&id, &c.Routes, &c.Sent, &c.Until, &waiting, &acknowledged); err != nil {
			return nil, err
		}
		switch {
		case waiting:
			c.State = "waiting-ack"
		case c.Until != nil:
			c.State = "digest"
		case acknowledged:
			c.State = "acknowledged"
		}
		out[strconv.FormatInt(id, 10)] = c
	}
	return out, rows.Err()
}

// annotated reads a route after a change, with its Channels and sends as
// the list shows them.
func (m *Module) annotated(ctx context.Context, id string) Route {
	rt, _ := m.route(ctx, id)
	list := []Route{rt}
	if err := m.annotateRoutes(ctx, list); err != nil {
		slog.ErrorContext(ctx, "Notifications: route counts failed", "error", err)
	}
	return list[0]
}
