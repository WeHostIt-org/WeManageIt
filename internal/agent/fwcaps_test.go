package agent

import (
	"context"
	"slices"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/firewall"
)

// TestEngineCapabilities: an agent claims for an engine only what the
// catalog says about it, nothing it cannot write now, and a dry run only
// where its writer has one.
func TestEngineCapabilities(t *testing.T) {
	for _, writable := range []bool{true, false} {
		res := agentprotocol.FirewallState{Engines: []agentprotocol.FirewallEngine{{ID: agentprotocol.EngineNftables, Capabilities: []string{agentprotocol.CapDetect}}, {ID: agentprotocol.EngineDocker, Capabilities: []string{agentprotocol.CapDetect}}},
			Managed: &agentprotocol.ManagedState{Writable: writable, Engines: append([]string{""}, fwrules.NativeEngines...)}}
		addEngineWrites(&res)
		if !writable {
			if len(res.Engines) != 2 || len(res.Engines[0].Capabilities) != 1 {
				t.Fatalf("an agent that may not write: %+v", res.Engines)
			}
			continue
		}
		if len(res.Engines) != 2+len(fwrules.NativeEngines) {
			t.Fatalf("%+v", res.Engines)
		}
		for _, e := range res.Engines {
			at := slices.IndexFunc(firewall.Engines, func(x firewall.Engine) bool { return x.ID == e.ID })
			if at < 0 {
				t.Fatalf("%s is not in the catalog", e.ID)
			}
			for _, c := range e.Capabilities {
				if !slices.Contains(firewall.Engines[at].Capabilities, c) {
					t.Errorf("%s claims %s", e.ID, c)
				}
			}
			if e.ID == agentprotocol.EngineNftables || e.ID == agentprotocol.EngineDocker {
				continue
			}
			_, dry := (&Client{}).firewallNative(e.ID).(interface {
				Check(context.Context, *fwrules.Ruleset) error
			})
			if slices.Contains(e.Capabilities, agentprotocol.CapValidate) != dry {
				t.Errorf("%s: a dry run %v, but %v", e.ID, dry, e.Capabilities)
			}
		}
	}
}
