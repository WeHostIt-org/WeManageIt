package alerts

import (
	"context"
	"net/http"
	"slices"
)

// WatcherKinds are the Alerter kinds an uptime agent may send through
// directly when it cannot reach Core: each is one plain HTTPS request (no
// SMTP, no local relay such as Apprise).
var WatcherKinds = []string{"webhook", "template", "ntfy", "gotify", "slack", "discord", "telegram", "teams", "googlechat", "matrix", "pushover", "pagerduty", "opsgenie"}

// WatcherKind says whether agents may send through an Alerter of kind.
func WatcherKind(kind string) bool { return slices.Contains(WatcherKinds, kind) }

// Send delivers one notification through an Alerter outside Core's
// delivery queue: no store, no retries. Uptime agents use it to say Core is
// unreachable. client nil uses the default sender's client.
func Send(ctx context.Context, client *http.Client, a Alerter, n Notification) error {
	return (&Module{Client: client}).send(ctx, a, n)
}

// WatcherAlerters returns the enabled Alerters among ids whose kind agents
// may send through, with their destinations, for watchers' plans.
func (m *Module) WatcherAlerters(ctx context.Context, ids []string) ([]Alerter, error) {
	list, err := m.alerters(ctx, m.DB, false)
	if err != nil {
		return nil, err
	}
	out := []Alerter{}
	for _, a := range list {
		if slices.Contains(ids, a.ID) && WatcherKind(a.Kind) {
			out = append(out, a)
		}
	}
	return out, nil
}
