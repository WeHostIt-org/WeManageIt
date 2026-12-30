package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
)

// Watchers tell people when Core cannot be reached (docs/STATUS.md,
// watchers). Core's own alerts cannot say so, so the agent sends through
// the Alerters in its plan directly.
var (
	// watchAfter is how long Core must be unreachable before a watcher
	// sends; watcher k (priority k+1) waits k × watchStagger more.
	watchAfter   = 3 * time.Minute
	watchStagger = 2 * time.Minute
	// watchResend repeats the message while the outage lasts.
	watchResend = 6 * time.Hour
)

type watcher struct {
	now func() time.Time
	// reach asks whether Core answers at another watcher's address; send
	// delivers through one Alerter. Tests replace both.
	reach   func(ctx context.Context, core string) error
	send    func(ctx context.Context, a agentprotocol.UptimeAlerter, n alerts.Notification) error
	started time.Time
	// notified is true while an outage message stands; sentAt is when it
	// was last sent and since when Core was last reached.
	notified bool
	sentAt   time.Time
	since    time.Time
}

func newWatcher(c *Client) *watcher {
	w := &watcher{now: time.Now, started: time.Now()}
	w.reach = func(ctx context.Context, core string) error {
		req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(core, "/")+"/healthz", nil)
		if err != nil {
			return err
		}
		res, err := c.http.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		return nil
	}
	w.send = func(ctx context.Context, a agentprotocol.UptimeAlerter, n alerts.Notification) error {
		alerter := alerts.Alerter{ID: a.ID, Name: a.Name, Kind: a.Kind, Enabled: true, TechnicalDetails: a.TechnicalDetails}
		if err := json.Unmarshal(a.Destination, &alerter.Destination); err != nil {
			return err
		}
		return alerts.Send(ctx, nil, alerter, n)
	}
	return w
}

// tick decides whether to tell people that Core is unreachable, again
// that it still is, or that it answers again. lastOK is the last time a
// request to Core succeeded; why is the last failure. It returns what it
// sent ("" for nothing).
func (w *watcher) tick(ctx context.Context, plan *agentprotocol.UptimePlan, lastOK time.Time, why string, summary string) string {
	if plan == nil || plan.Watcher == nil || len(plan.Watcher.Alerters) == 0 {
		w.notified = false
		return ""
	}
	now := w.now()
	if lastOK.IsZero() {
		lastOK = w.started
	}
	name, core := plan.Name, plan.Core
	if now.Sub(lastOK) < watchAfter {
		if !w.notified {
			return ""
		}
		w.notified = false
		msg := fmt.Sprintf("%s reaches WeManageIt (%s) again, after %s.", name, core, now.Sub(w.since).Round(time.Minute))
		w.deliver(ctx, plan, "resolve", name+" reaches WeManageIt again", msg)
		return msg
	}
	k := max(plan.Watcher.Priority-1, 0)
	if now.Sub(lastOK) < watchAfter+time.Duration(k)*watchStagger {
		return ""
	}
	if w.notified && now.Sub(w.sentAt) < watchResend {
		return ""
	}
	// When Core answers at another watcher's address, the outage is this
	// server's own path: say nothing.
	for _, peer := range plan.Watcher.Others {
		if peer.Core == "" {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := w.reach(pctx, peer.Core)
		cancel()
		if err == nil {
			return ""
		}
	}
	if why == "" {
		why = "no answer"
	}
	msg := fmt.Sprintf("%s cannot reach WeManageIt (%s) since %s UTC: %s. From %s: %s.", name, core, lastOK.UTC().Format("15:04"), why, name, summary)
	if k > 0 {
		msg += " Higher-priority watchers may already have reported this."
	}
	w.since, w.sentAt, w.notified = lastOK, now, true
	w.deliver(ctx, plan, "open", name+" cannot reach WeManageIt", msg)
	return msg
}

// deliver sends through every Alerter in the plan.
func (w *watcher) deliver(ctx context.Context, plan *agentprotocol.UptimePlan, event, title, msg string) {
	n := alerts.Notification{Event: event, Alert: alerts.Alert{Type: alerts.UptimeCore, Level: "critical", Title: title, Message: msg,
		ResourceKind: "environment", ResourceID: plan.Agent, ResourceName: plan.Name, StartedAt: w.since, Details: map[string]string{"Watcher": plan.Name, "Core": plan.Core}}}
	if event == "resolve" {
		at := w.now()
		n.Alert.ResolvedAt = &at
	}
	for _, a := range plan.Watcher.Alerters {
		sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := w.send(sctx, a, n); err != nil {
			slog.ErrorContext(ctx, "Uptime watcher: sending through an Alerter failed", "alerter", a.Name, "error", err)
		}
		cancel()
	}
}
