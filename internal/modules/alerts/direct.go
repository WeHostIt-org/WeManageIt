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
	// Only a Channel's own setting leaves technical details out: people's
	// contact methods and paging providers get everything.
	if a.TechnicalDetails == nil {
		on := true
		a.TechnicalDetails = &on
	}
	return (&Module{Client: client}).send(ctx, a, n)
}

// ValidateDestination checks a destination of a kind as an Alerter's
// would be, for destinations other modules keep (incident contact methods
// and paging providers).
func ValidateDestination(kind string, d Destination) error {
	if d.Fields == nil && kindOf(kind) != nil {
		d.Fields = map[string]string{}
	}
	return validate(Alerter{Name: "destination", Kind: kind, MinLevel: "info", Destination: d})
}

// KindGroup is a destination kind's group (chat, push, sms, email …), or
// "" for an unknown kind.
func KindGroup(kind string) string {
	if kind == WebPush {
		return "push"
	}
	if g, ok := builtinGroups[kind]; ok && slices.Contains(builtinKinds, kind) {
		return g
	}
	if k := kindOf(kind); k != nil {
		return k.Group
	}
	return ""
}

// WebPush is the contact method kind of a browser with push notifications
// on (packages push and incidents). It is not a destination kind: only a
// person's own device has it, never an Alerter or a Channel.
const WebPush = "webpush"

// AlerterByID returns an enabled Alerter with its destination, for posts
// other modules send through it (incident channel posts).
func (m *Module) AlerterByID(ctx context.Context, id string) (Alerter, bool) {
	list, err := m.alerters(ctx, m.DB, false)
	if err != nil {
		return Alerter{}, false
	}
	for _, a := range list {
		if a.ID == id {
			return a, true
		}
	}
	return Alerter{}, false
}

// SendThrough delivers one notification through an Alerter with this
// module's client.
func (m *Module) SendThrough(ctx context.Context, a Alerter, n Notification) error {
	return m.send(ctx, a, n)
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

// EnabledAlerters lists the enabled Alerters with their settings (not
// their destinations' secrets in any answer of their own), for modules
// that let people choose among them (AI ops digests).
func (m *Module) EnabledAlerters(ctx context.Context) ([]Alerter, error) {
	return m.alerters(ctx, m.DB, false)
}
