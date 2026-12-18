package changes

import (
	"context"
	"slices"
	"time"
)

// Remote Access (docs/REMOTE-ACCESS.md, "Access policies") uses the change
// calendar in two ways: a policy may open its connections only while one
// of the windows it names is on, and may close them while a freeze covers
// their Server.

// RemoteKind is the kind of change a Remote Access session is to the
// change calendar: freezes that name its class (Other) or every class
// cover it.
const RemoteKind = "remote.session.open"

// WindowsOn reports, for each freeze window ID, whether it is enabled,
// not archived and on at t. Unknown IDs are off.
func (m *Module) WindowsOn(ctx context.Context, ids []string, t time.Time) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	list, err := m.freezes(ctx, m.DB, false)
	if err != nil {
		return nil, err
	}
	for _, f := range list {
		if slices.Contains(ids, f.ID) {
			out[f.ID] = f.Enabled && f.Schedule.On(t)
		}
	}
	return out, nil
}

// Frozen says why a freeze closes a Server to Remote Access sessions now,
// or "" when none does: a freeze in block or approval mode that covers the
// Server. A freeze that only warns lets the session open.
func (m *Module) Frozen(ctx context.Context, serverID string) (string, error) {
	d, err := m.Check(ctx, Request{Kind: RemoteKind, Resource: "server:" + serverID, Servers: []string{serverID}, Origin: "manual"})
	if err != nil {
		return "", err
	}
	if d.Outcome == Block || d.Outcome == Approval || d.Outcome == Defer {
		if d.Reason != "" {
			return d.Reason, nil
		}
		return "A change freeze covers this Server", nil
	}
	return "", nil
}

// Window is a freeze window a Remote Access policy may name, for its
// picker.
type Window struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Mode  string `json:"mode"`
	On    bool   `json:"on"`
}

// Windows lists the enabled, unarchived freeze windows.
func (m *Module) Windows(ctx context.Context) ([]Window, error) {
	list, err := m.freezes(ctx, m.DB, false)
	if err != nil {
		return nil, err
	}
	out := []Window{}
	for _, f := range list {
		if f.Enabled {
			out = append(out, Window{ID: f.ID, Title: f.Title, Mode: f.Mode, On: f.On})
		}
	}
	return out, nil
}
