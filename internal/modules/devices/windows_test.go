package devices

import (
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func TestSupportOf(t *testing.T) {
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		w           agentprotocol.DeviceWindows
		ends, state string
	}{
		"server 2019":       {agentprotocol.DeviceWindows{Server: true, Build: 17763, Edition: "ServerStandard"}, "2029-01-09", "supported"},
		"server 2025":       {agentprotocol.DeviceWindows{Server: true, Build: 26100}, "2034-11-14", "supported"},
		"10 pro":            {agentprotocol.DeviceWindows{Build: 19045, Edition: "Professional"}, "2025-10-14", "ended"},
		"10 pro with esu":   {agentprotocol.DeviceWindows{Build: 19045, Edition: "Professional", ExtendedUpdates: true}, "2027-10-12", "supported"},
		"10 ltsc 2021":      {agentprotocol.DeviceWindows{Build: 19044, Edition: "EnterpriseS"}, "2027-01-12", "ending"},
		"10 iot ltsc 2021":  {agentprotocol.DeviceWindows{Build: 19044, Edition: "IoTEnterpriseS"}, "2032-01-13", "supported"},
		"11 24H2 home":      {agentprotocol.DeviceWindows{Build: 26100, Edition: "Core"}, "2026-10-13", "ended"},
		"11 24H2 education": {agentprotocol.DeviceWindows{Build: 26100, Edition: "Education"}, "2027-10-12", "supported"},
		"an older client":   {agentprotocol.DeviceWindows{Build: 18363, Edition: "Professional"}, "", "ended"},
		"a newer one":       {agentprotocol.DeviceWindows{Build: 30000, Edition: "Professional"}, "", "unknown"},
	} {
		if got := supportOf(&c.w, now); got.Ends != c.ends || got.State != c.state {
			t.Errorf("%s: %+v", name, got)
		}
	}
	last := time.Date(2027, 1, 12, 20, 0, 0, 0, time.UTC)
	if got := supportOf(&agentprotocol.DeviceWindows{Build: 19044, Edition: "EnterpriseS"}, last); got.State != "ending" {
		t.Errorf("the last day still has updates: %+v", got)
	}
}

func TestWindowsSecurityPolicy(t *testing.T) {
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	good := func() *agentprotocol.DeviceWindows {
		on := agentprotocol.WindowsFWZone{Enabled: true}
		return &agentprotocol.DeviceWindows{Build: 26200, Edition: "Professional", Firewall: map[string]agentprotocol.WindowsFWZone{"domain": on, "private": on, "public": on},
			Defender: &agentprotocol.WindowsDefender{Enabled: true, RealTime: true, DefinitionsAt: "2027-01-01T00:00:00Z"}}
	}
	all := Spec{Antivirus: true, Firewall: true, Supported: true}
	for name, c := range map[string]struct {
		family string
		change func(*agentprotocol.DeviceWindows)
		want   string
		found  int
	}{
		"good":            {"windows", nil, compliant, 0},
		"old definitions": {"windows", func(w *agentprotocol.DeviceWindows) { w.Defender.DefinitionsAt = "2026-11-01T00:00:00Z" }, violation, 1},
		"another antivirus": {"windows", func(w *agentprotocol.DeviceWindows) {
			w.Defender.RealTime = false
			w.Antivirus = []agentprotocol.WindowsAntivirus{{Name: "Other", Enabled: true, Current: true}}
		}, compliant, 0},
		"firewall off":       {"windows", func(w *agentprotocol.DeviceWindows) { w.Firewall["public"] = agentprotocol.WindowsFWZone{} }, violation, 1},
		"out of support":     {"windows", func(w *agentprotocol.DeviceWindows) { w.Build = 19045 }, violation, 1},
		"did not say":        {"windows", func(w *agentprotocol.DeviceWindows) { w.Defender, w.Firewall = nil, nil }, unknown, 2},
		"not Windows at all": {"debian", nil, notApplicable, 1},
	} {
		w := good()
		if c.change != nil {
			c.change(w)
		}
		inv := &agentprotocol.DeviceInventoryReport{OSFamily: c.family, Windows: w}
		state, found := judge("security", all, facts{inventory: inv, inventoryAt: &now}, now)
		if state != c.want || len(found) != c.found {
			t.Errorf("%s: %s %+v", name, state, found)
		}
	}
}
