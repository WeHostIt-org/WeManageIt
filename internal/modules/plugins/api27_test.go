package plugins

import (
	"context"
	"errors"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestServerStateHost (plugin API 27): ctx.servers.state asks for the run's
// own plugin and connection, for an administrator or background work only.
func TestServerStateHost(t *testing.T) {
	asked := ""
	m := &Module{Host: Host{ServerState: func(_ context.Context, plugin, connection string) ([]ServerState, error) {
		asked = plugin + "/" + connection
		return nil, nil
	}}}
	call := func(inv invocation) error {
		if inv.Plugin == nil {
			inv.Plugin = &pluginkit.Manifest{ID: "dev.example.events", API: 27, Host: []string{"servers.read"}}
		}
		if err := inv.allowed("servers.state"); err != nil {
			return err
		}
		_, err := m.serverState(context.Background(), inv, func(fn string) error {
			if !inv.Plugin.HostAllowed(fn) {
				return errors.New("not allowed")
			}
			return nil
		})
		return err
	}
	if err := call(invocation{Connection: "c1", Background: "schedule"}); err != nil || asked != "dev.example.events/c1" {
		t.Fatal(err, asked)
	}
	if err := call(invocation{Caller: &Caller{Role: "admin"}}); err != nil {
		t.Fatal(err)
	}
	for name, inv := range map[string]invocation{
		"operator":  {Caller: &Caller{Role: "operator"}},
		"workspace": {Owner: "ws-1", Background: "schedule"},
		"no host":   {Plugin: &pluginkit.Manifest{ID: "x", API: 27}, Background: "schedule"},
		"older":     {Plugin: &pluginkit.Manifest{ID: "x", API: 26, Host: []string{"servers.read"}}, Background: "schedule"},
		"hook":      {Hook: &pluginkit.Hook{ID: "site"}},
		"nobody":    {Nobody: true, Background: "job"},
	} {
		if call(inv) == nil {
			t.Errorf("%s: allowed", name)
		}
	}
}
