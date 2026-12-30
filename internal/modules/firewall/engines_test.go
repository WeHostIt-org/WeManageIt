package firewall

import (
	"slices"
	"testing"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
)

// TestEngineCatalog holds the catalog to what the code can do: every engine
// a rule set can be written to is listed as one that can be changed and
// taken back, and nothing else is.
func TestEngineCatalog(t *testing.T) {
	written := append([]string{agentprotocol.EngineNftables}, fwrules.NativeEngines...)
	written = append(written, fwrules.DeviceEngines...)
	seen := map[string]bool{}
	for _, e := range Engines {
		if seen[e.ID] || e.Label == "" || e.Reached == "" || e.Tier < 1 || e.Tier > 3 {
			t.Errorf("%+v", e)
		}
		seen[e.ID] = true
		has := func(c string) bool { return slices.Contains(e.Capabilities, c) }
		if e.Available != (len(e.Capabilities) > 0) || e.Available != (e.Freshness != "") {
			t.Errorf("%s: available %v with %v", e.ID, e.Available, e.Capabilities)
		}
		if write := slices.Contains(written, e.ID); has(agentprotocol.CapApply) != write || has(agentprotocol.CapRollback) != write || has(agentprotocol.CapDiff) != write {
			t.Errorf("%s: can be written %v, but %v", e.ID, write, e.Capabilities)
		}
		if has(agentprotocol.CapBan) != has(agentprotocol.CapUnban) || has(agentprotocol.CapValidate) && !has(agentprotocol.CapApply) {
			t.Errorf("%s: %v", e.ID, e.Capabilities)
		}
		if device := slices.Contains(fwrules.DeviceEngines, e.ID); device != (e.Reached == EngineOnDevice) {
			t.Errorf("%s is reached by %s", e.ID, e.Reached)
		}
	}
	for _, id := range append(written, engineOrder...) {
		if !seen[id] {
			t.Errorf("%s is not in the catalog", id)
		}
	}
}
