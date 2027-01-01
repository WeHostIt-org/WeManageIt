package chatops

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Alerts reach chat through Channels (the alerts module's Alerters) of the
// kind chatops, so the rules, levels, retries and delivery history are the
// same as every other Channel's. The message keeps its buttons while the
// alert is open; changes are added to its thread, and resolving edits it.

func (m *Module) post(ctx context.Context, c Connection, channel, thread string, msg Message) (string, error) {
	return providers[c.Provider].Post(ctx, m, c, channel, thread, c.clean(msg))
}

// PostAlert sends an alert's notification to a listed channel. It is the
// alerts module's ChatPost.
func (m *Module) PostAlert(ctx context.Context, channelID string, n alerts.Notification) error {
	ctx = tenant.With(ctx, tenant.Platform)
	var connection string
	if err := m.DB.QueryRow(ctx, `SELECT connection_id::text FROM chatops_channels WHERE tenant_id=1 AND id::text=$1`, channelID).Scan(&connection); err != nil {
		return errors.New("the ChatOps channel was removed")
	}
	c, err := m.connection(ctx, connection)
	if err != nil {
		return errors.New("the ChatOps connection could not be read")
	}
	if !c.Enabled {
		return errors.New("the ChatOps connection is turned off")
	}
	i := slices.IndexFunc(c.Channels, func(x Channel) bool { return x.ID == channelID })
	if i < 0 {
		return errors.New("the ChatOps channel was removed")
	}
	ch := c.Channels[i]
	cfg, err := m.config(ctx)
	if err != nil {
		cfg = emptyConfig()
	}
	standard := alertMessage(n)
	msg := standard
	if n.Alert.ID != 0 {
		if kind := map[string]string{"open": "alert", "resolve": "resolved"}[n.Event]; kind != "" {
			msg = cfg.dressAlert(kind, standard, n)
			if slices.Contains(cfg.Messages[kind].Show, "chart") {
				msg.Picture = m.alertChart(ctx, cfg, n.Alert)
			}
		}
	}
	if n.Alert.ID == 0 || (n.Event != "open" && n.Event != "resolve") {
		_, err = m.post(ctx, c, ch.Channel, "", msg)
		return err
	}
	if n.Event == "open" {
		msg.Buttons = m.alertButtons(ctx, cfg, ch, n.Alert)
		standard.Buttons = msg.Buttons
	}
	// A design the platform refuses must not cost the alert.
	designed := msg.Color != 0 || msg.Picture != nil || len(msg.Fields) > 0 || msg.Title != standard.Title || !slices.Equal(msg.Lines, standard.Lines)
	var message, level string
	known := m.DB.QueryRow(ctx, `SELECT message,level FROM chatops_posts WHERE tenant_id=1 AND channel_id::text=$1 AND alert_id=$2`, ch.ID, n.Alert.ID).Scan(&message, &level) == nil
	if !known {
		sent, err := m.post(ctx, c, ch.Channel, "", msg)
		if err != nil && designed {
			slog.WarnContext(ctx, "ChatOps: an alert's design was refused, sending the standard message", "connection", c.ID, "error", err)
			sent, err = m.post(ctx, c, ch.Channel, "", standard)
		}
		if err != nil || sent == "" || n.Event == "resolve" {
			return err
		}
		_, err = m.DB.Exec(ctx, `INSERT INTO chatops_posts(tenant_id,id,channel_id,alert_id,message,level,created_at) VALUES(1,$1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, platform.ID(), ch.ID, n.Alert.ID, sent, n.Alert.Level, m.now())
		return err
	}
	if err := providers[c.Provider].Edit(ctx, m, c, ch.Channel, message, c.clean(msg)); err != nil {
		if !designed || providers[c.Provider].Edit(ctx, m, c, ch.Channel, message, c.clean(standard)) != nil {
			return err
		}
	}
	// The message is up to date; a thread line that fails is not worth
	// sending everything again.
	line := ""
	switch {
	case n.Event == "resolve":
		line = "Resolved."
	case level != n.Alert.Level:
		line = "Now " + n.Alert.Level + "."
	}
	if line != "" {
		if _, err := m.post(ctx, c, ch.Channel, message, Message{Lines: []string{line}}); err != nil {
			slog.WarnContext(ctx, "ChatOps: a thread update could not be sent", "connection", c.ID, "error", err)
		}
	}
	_, err = m.DB.Exec(ctx, `UPDATE chatops_posts SET level=$3 WHERE tenant_id=1 AND channel_id::text=$1 AND alert_id=$2`, ch.ID, n.Alert.ID, n.Alert.Level)
	return err
}

// alertMessage writes an alert for chat. Its details are left out: they
// may name more than the channel should see, and the app shows them.
func alertMessage(n alerts.Notification) Message {
	a := n.Alert
	title := n.Title
	if title == "" {
		title = a.Title
		switch n.Event {
		case "resolve":
			title = "Resolved: " + title
		case "open":
			title = strings.ToUpper(a.Level[:min(1, len(a.Level))]) + a.Level[min(1, len(a.Level)):] + ": " + title
		}
	}
	msg := Message{Title: title}
	switch {
	case n.Body != "":
		msg.Lines = strings.Split(clip(n.Body, 1200), "\n")
	default:
		if a.Message != "" && a.Message != a.Title {
			msg.Lines = append(msg.Lines, clip(a.Message, 1000))
		}
		if a.Environment != "" {
			msg.Lines = append(msg.Lines, "Server: "+a.Environment)
		}
		if a.ID != 0 {
			msg.Lines = append(msg.Lines, fmt.Sprintf("Alert #%d, %s", a.ID, n.Dates.Format(a.StartedAt)))
		}
	}
	for _, l := range n.Links {
		if l.Kind != "acknowledge" && (strings.HasPrefix(l.URL, "https://") || strings.HasPrefix(l.URL, "http://")) {
			msg.Links = append(msg.Links, Link{l.Label, l.URL})
		}
	}
	return msg
}

// noteAlert adds a line to the thread of every message about an alert.
func (m *Module) noteAlert(ctx context.Context, alert int64, line string) {
	ctx = tenant.With(tenant.AsPlatform(ctx), tenant.Platform)
	rows, err := m.DB.Query(ctx, `SELECT h.connection_id::text,h.channel,p.message FROM chatops_posts p JOIN chatops_channels h ON h.id=p.channel_id WHERE p.tenant_id=1 AND p.alert_id=$1`, alert)
	if err != nil {
		return
	}
	type at struct{ connection, channel, message string }
	var list []at
	for rows.Next() {
		var x at
		if rows.Scan(&x.connection, &x.channel, &x.message) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		c, err := m.connection(ctx, x.connection)
		if err != nil || !c.Enabled {
			continue
		}
		if _, err := m.post(ctx, c, x.channel, x.message, Message{Lines: []string{line}}); err != nil {
			slog.WarnContext(ctx, "ChatOps: a thread update could not be sent", "connection", c.ID, "error", err)
		}
	}
}

// IncidentChanged tells the threads of an incident's alerts that it was
// acknowledged or its work moved on, wherever that was done.
func (m *Module) IncidentChanged(ctx context.Context, incidentID, event string, number int64, by string) {
	m.wakeRooms(tenant.With(tenant.AsPlatform(context.WithoutCancel(ctx)), tenant.Platform))
	word := map[string]string{"incident.acknowledged": "acknowledged", "incident.investigating": "being investigated", "incident.mitigated": "mitigated", "incident.resolved": "resolved", "incident.reopened": "reopened"}[event]
	if word == "" || m.AlertsOf == nil {
		return
	}
	line := fmt.Sprintf("Incident INC-%d is %s", number, word)
	if by != "" && event == "incident.acknowledged" {
		line += " by " + by
	}
	m.begin(func(ctx context.Context) {
		for _, id := range m.AlertsOf(ctx, incidentID) {
			m.noteAlert(ctx, id, line+".")
		}
	}, tenant.With(tenant.AsPlatform(context.WithoutCancel(ctx)), tenant.Platform))
}
