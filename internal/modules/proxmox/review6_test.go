package proxmox

import (
	"testing"
	"time"
)

// TestBridgeEgress (PX6 review): OVS bridges and bonds, Linux bonds and
// VLANs on them, masquerading bridges and SDN VNets are recognised; a
// bridge the node does not show leaves the guest unknown, not internal.
func TestBridgeEgress(t *testing.T) {
	up := bridgeEgress([]netIface{
		{Iface: "eno1", Type: "eth"}, {Iface: "eno2", Type: "eth"}, {Iface: "eno3", Type: "eth"},
		{Iface: "bond0", Type: "bond", Slaves: "eno1 eno2"},
		{Iface: "bond0.20", Type: "vlan", Raw: "bond0"},
		{Iface: "vmbr0", Type: "bridge", Ports: "bond0.20"},
		{Iface: "ovsbond", Type: "OVSBond", OVSBonds: "eno3"},
		{Iface: "vmbr1", Type: "OVSBridge", OVSPorts: "ovsbond"},
		{Iface: "vmbr2", Type: "bridge", Address: "10.0.0.1", CIDR: "10.0.0.1/24", Comments: "post-up iptables -t nat -A POSTROUTING -j MASQUERADE"},
		{Iface: "vmbr3", Type: "bridge", CIDR: "10.0.1.1/24"},
		{Iface: "vmbr4", Type: "bridge"},
	})
	for b, want := range map[string]string{"vmbr0": "uplink", "vmbr1": "uplink", "vmbr2": "uplink", "vmbr3": "unknown", "vmbr4": "internal"} {
		if up[b] != want {
			t.Errorf("%s: %s, want %s", b, up[b], want)
		}
	}
	up["vnet1"], up["vnet2"], up["vnet3"] = "bridge:vmbr0", "internal", "bridge:vmbr4"
	for _, c := range []struct {
		bridges []string
		want    string
	}{{[]string{"vmbr4"}, "internal"}, {[]string{"vnet1"}, "uplink"}, {[]string{"vnet2", "vnet3"}, "internal"},
		{[]string{"vmbr4", "missing"}, "unknown"}, {[]string{"vmbr3"}, "unknown"}, {[]string{"vmbr4", "vmbr1"}, "uplink"}} {
		if got := guestEgress(up, c.bridges); got != c.want {
			t.Errorf("%v: %s, want %s", c.bridges, got, c.want)
		}
	}
}

// TestAlertsTurnedOff (PX6 review): turning any alert off needs a recent
// sign-in; turning one on or changing a number does not.
func TestAlertsTurnedOff(t *testing.T) {
	old := defaultMonitorSettings()
	for name, change := range map[string]func(*MonitorSettings){
		"stopped": func(s *MonitorSettings) { s.StoppedAlert = false }, "backup": func(s *MonitorSettings) { s.BackupDays = 0 },
		"disk": func(s *MonitorSettings) { s.DiskAlert = false }, "cpu": func(s *MonitorSettings) { s.CPUOvercommit = 0 },
		"skip tag": func(s *MonitorSettings) { s.BackupSkipTag = "lab" },
	} {
		in := old
		change(&in)
		if !alertsTurnedOff(old, in) {
			t.Errorf("%s turned off unnoticed", name)
		}
	}
	in := old
	in.BackupDays, in.CostRule = 7, "equal"
	if alertsTurnedOff(old, in) || alertsTurnedOff(in, old) {
		t.Error("a change that turns nothing off")
	}
}

// TestVolumeBytesRefusesNaN (PX6 review): sizes are finite and bounded.
func TestVolumeBytesRefusesNaN(t *testing.T) {
	for _, s := range []string{"NaN", "NaNG", "InfT", "+InfG", "-1G", "9999999999T"} {
		if v := volumeBytes(s); v != 0 {
			t.Errorf("%s: %d", s, v)
		}
	}
	if volumeBytes("32G") != 32<<30 {
		t.Error("32G")
	}
}

// TestMetricStateForgets (PX6 review): counters of guests no longer read,
// and of a removed cluster, are dropped.
func TestMetricStateForgets(t *testing.T) {
	var s metricState
	t0 := time.Unix(1766000000, 0)
	s.rate("c1/100/net_in", t0, 1)
	s.rate("c1/101/net_in", t0, 1)
	s.rate("c2/100/net_in", t0, 1)
	s.rate("c1/100/net_in", t0.Add(time.Minute), 2)
	s.prune("c1", t0.Add(time.Minute))
	if _, ok := s.prev["c1/101/net_in"]; ok || len(s.prev) != 2 {
		t.Fatalf("prune %v", s.prev)
	}
	s.forget("c2")
	if len(s.prev) != 1 {
		t.Fatalf("forget %v", s.prev)
	}
}

// TestKeptKeys: a failed part keeps the node's keys and those below it.
func TestKeptKeys(t *testing.T) {
	keep := []string{"pve1", "pve2:zfs"}
	if !kept("pve1", keep) || !kept("pve1:disk:/dev/sda", keep) || !kept("pve2:zfs:tank", keep) || kept("pve2:disk:/dev/sda", keep) || kept("pve10", keep) {
		t.Error("kept")
	}
}
