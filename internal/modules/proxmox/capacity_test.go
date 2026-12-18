package proxmox

import (
	"strconv"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

func phase6Inventory() Inventory {
	return Inventory{
		Nodes: []Node{
			{Name: "pve1", Status: "online", CPU: 0.25, MaxCPU: 8, Mem: 20 << 30, MaxMem: 32 << 30},
			{Name: "pve2", Status: "offline", MaxCPU: 4, MaxMem: 16 << 30},
		},
		Guests: []Guest{
			{VMID: 101, Name: "web", Type: "qemu", Node: "pve1", Status: "running", MaxCPU: 16, MaxMem: 16 << 30, CPU: 0.5, Mem: 8 << 30, NetIn: 1000, NetOut: 2000,
				Volumes: []Volume{{Key: "scsi0", Storage: "local-lvm", Size: "100G"}}, Tags: []string{"shop"}},
			{VMID: 102, Name: "db", Type: "lxc", Node: "pve1", Status: "running", MaxCPU: 16, MaxMem: 24 << 30, CPU: 0.1, Mem: 4 << 30,
				Volumes: []Volume{{Key: "rootfs", Storage: "local-lvm", Size: "150G"}}},
			{VMID: 103, Name: "old", Type: "qemu", Node: "pve1", Status: "stopped", MaxCPU: 2, MaxMem: 2 << 30},
			{VMID: 9000, Name: "tpl", Type: "qemu", Node: "pve1", Status: "stopped", Template: true, MaxCPU: 2, MaxMem: 2 << 30, Created: 1},
		},
		Storage: []Storage{{Name: "local-lvm", Node: "pve1", Type: "lvmthin", Content: "images,rootdir", Status: "available", Used: 100 << 30, Total: 200 << 30}},
	}
}

func TestMetricsBatch(t *testing.T) {
	inv := phase6Inventory()
	st := Status{Nodes: []NodeStatus{{Name: "pve1", Online: true, RootUsed: 5, RootTotal: 10, Load: 1.5}}}
	var s metricState
	at := time.Unix(1000, 0)
	b := metricsBatch("c1", "lab", inv, st, at, s.rate)
	names := map[string]int{}
	for _, x := range b.Series {
		ls := map[string]string{}
		for _, l := range x.Labels {
			ls[l.Name] = l.Value
		}
		names[ls[model.MetricName]]++
		if ls["cluster_id"] != "c1" || ls["cluster"] != "lab" {
			t.Fatalf("labels %v", ls)
		}
		if ls["vmid"] == "9000" {
			t.Fatal("templates are not written")
		}
	}
	if names["wmi_proxmox_node_up"] != 2 || names["wmi_proxmox_node_cpu_ratio"] != 1 || names["wmi_proxmox_node_load1"] != 1 {
		t.Fatalf("node series %v", names)
	}
	if names["wmi_proxmox_guest_up"] != 3 || names["wmi_proxmox_guest_cpu_ratio"] != 2 || names["wmi_proxmox_storage_used_bytes"] != 1 {
		t.Fatalf("guest series %v", names)
	}
	if names["wmi_proxmox_guest_net_in_bytes_per_second"] != 0 {
		t.Fatal("the first poll has no rate")
	}
	// The next poll gives a rate; a counter that went down is a gap.
	inv.Guests[0].NetIn, inv.Guests[0].NetOut = 11000, 100
	b = metricsBatch("c1", "lab", inv, st, at.Add(10*time.Second), s.rate)
	var in float64
	out := false
	for _, x := range b.Series {
		web := false
		for _, l := range x.Labels {
			web = web || l.Name == "vmid" && l.Value == "101"
		}
		if !web {
			continue
		}
		for _, l := range x.Labels {
			if l.Name == model.MetricName && l.Value == "wmi_proxmox_guest_net_in_bytes_per_second" {
				in = x.Samples[0].V
			}
			if l.Name == model.MetricName && l.Value == "wmi_proxmox_guest_net_out_bytes_per_second" {
				out = true
			}
		}
	}
	if in != 1000 || out {
		t.Fatalf("rates: in %v, out written %v", in, out)
	}
	if metaCreated(map[string]any{"meta": "creation-qemu=9.0.2,ctime=1730000000"}) != 1730000000 || metaCreated(map[string]any{"meta": "ctime=x"}) != 0 {
		t.Fatal("meta ctime")
	}
}

func TestCapacityAndFit(t *testing.T) {
	inv := phase6Inventory()
	s := defaultMonitorSettings()
	c := capacityOf(inv, s)
	n := c.Nodes[0]
	// Running guests only: 32 vCPUs on 8 cores, 40 GiB on 32 GiB.
	if n.VCPUs != 32 || n.CPURatio != 4 || n.MemoryAllocated != 40<<30 || n.MemoryRatio != 1.25 || len(n.Over) != 1 || n.Over[0] != "memory" {
		t.Fatalf("node capacity %+v", n)
	}
	if st := c.Storage[0]; st.Allocated != 250<<30 || st.Ratio != 1.25 || st.Over {
		t.Fatalf("storage capacity %+v", st)
	}
	f, ok := fitCheck(inv, s, "pve1", 4, 8<<30, 50<<30, "local-lvm", 0)
	if !ok || !f.Fits || len(f.Warnings) != 2 || f.Node.CPURatio != 4.5 {
		t.Fatalf("fit %+v", f)
	}
	f, _ = fitCheck(inv, s, "pve1", 2, 16<<30, 150<<30, "local-lvm", 0)
	if f.Fits {
		t.Fatalf("more memory than free and more disk than free must not fit: %+v", f)
	}
	if f, _ = fitCheck(inv, s, "pve2", 1, 1<<30, 0, "", 0); f.Fits {
		t.Fatal("an offline node does not fit")
	}
	if _, ok := fitCheck(inv, s, "nope", 1, 1, 0, "", 0); ok {
		t.Fatal("an unknown node")
	}
	// A guest already on the node adds nothing when it "moves" there.
	if f, _ = fitCheck(inv, s, "pve1", 16, 16<<30, 0, "", 101); f.Node.VCPUs != 32 {
		t.Fatalf("moving onto its own node %+v", f.Node)
	}
	if volumeBytes("32G") != 32<<30 || volumeBytes("512M") != 512<<20 || volumeBytes("1.5T") != 3<<39 || volumeBytes("x") != 0 {
		t.Fatal("volume sizes")
	}
}

func TestForecastAndRightSizing(t *testing.T) {
	t0 := time.Unix(0, 0)
	at, used := []time.Time{}, []float64{}
	for i := 0; i < 10; i++ {
		at = append(at, t0.Add(time.Duration(i)*24*time.Hour))
		used = append(used, float64(10+i))
	}
	if d := forecast(at, used, 100); d == nil || *d != 81 {
		t.Fatalf("forecast %v", d)
	}
	flat := make([]float64, 10)
	if forecast(at, flat, 100) != nil || forecast(at[:3], used[:3], 100) != nil {
		t.Fatal("no forecast when flat or too few samples")
	}
	inv := phase6Inventory()
	samples := map[string][]sample{}
	for i := 0; i < 30; i++ {
		samples["101"] = append(samples["101"], sample{used: float64(1 << 30), cpu: 0.01})
		samples["102"] = append(samples["102"], sample{used: float64(20 << 30), cpu: 0.5})
	}
	list := rightSizing(inv, samples, 20)
	if len(list) != 1 || list[0].VMID != 101 || list[0].SuggestCPUs != 1 || list[0].SuggestMemory != 2<<30 {
		t.Fatalf("right-sizing %+v", list)
	}
}

func TestSplitCosts(t *testing.T) {
	inv := phase6Inventory()
	s := defaultMonitorSettings()
	group := func(g Guest) string {
		if len(g.Tags) > 0 {
			return g.Tags[0]
		}
		return "Untagged"
	}
	cost := map[string]int64{"pve1": 100_000_000}
	// Allocated: overcommitted, so the shares are scaled to the whole cost.
	c := splitCosts(inv, s, cost, nil, group, map[int]bool{101: true})
	var sum int64
	for _, g := range c.Guests {
		sum += g.Cost
		if g.VMID == 9000 {
			t.Fatal("templates get no cost")
		}
	}
	if c.Total != 100_000_000 || sum+c.Unallocated != c.Total || len(c.Missing) != 1 || c.Missing[0] != "pve2" {
		t.Fatalf("allocated %+v", c)
	}
	s.CostRule = "fixed"
	s.FixedShares = map[string]float64{"101": 50, "102": 10}
	c = splitCosts(inv, s, cost, nil, group, nil)
	if c.Unallocated != 40_000_000 || c.Nodes[0].Allocated != 0.6 {
		t.Fatalf("fixed %+v", c)
	}
	shop := false
	for _, g := range c.Groups {
		if g.Group == "shop" && g.Cost == 50_000_000 {
			shop = true
		}
	}
	if !shop {
		t.Fatalf("groups %+v", c.Groups)
	}
	s.CostRule = "equal"
	if c = splitCosts(inv, s, cost, nil, group, nil); c.Unallocated > 1 || c.Unallocated < -1 {
		t.Fatalf("equal leaves nothing unallocated %+v", c)
	}
	s.CostRule = "used"
	used := map[int]use{101: {cores: 4, memory: float64(8 << 30)}}
	c = splitCosts(inv, s, cost, used, group, nil)
	for _, g := range c.Guests {
		if g.VMID == 101 && g.Cost != 37_500_000 || g.VMID == 102 && g.Cost != 0 {
			t.Fatalf("used %+v", g)
		}
		if g.VMID == 102 && !g.Idle {
			t.Fatal("a guest without use is idle")
		}
	}
	if csvSafe("=cmd") != "'=cmd" || csvSafe("web") != "web" {
		t.Fatal("csv cells")
	}
}

func TestMonitorSettingsAndAlertTypes(t *testing.T) {
	s := defaultMonitorSettings()
	if err := checkMonitorSettings(&s); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*MonitorSettings){
		func(s *MonitorSettings) { s.MonitorMinutes = 1 },
		func(s *MonitorSettings) { s.CostRule = "random" },
		func(s *MonitorSettings) { s.FixedShares = map[string]float64{"abc": 10} },
		func(s *MonitorSettings) { s.FixedShares = map[string]float64{"100": 120} },
		func(s *MonitorSettings) { s.BackupSkipTag = "Bad Tag" },
		func(s *MonitorSettings) { s.CPUOvercommit = 100 },
	} {
		x := defaultMonitorSettings()
		bad(&x)
		if checkMonitorSettings(&x) == nil {
			t.Fatalf("accepted %+v", x)
		}
	}
	for key, want := range map[string]string{
		"proxmox-stopped:c:101": "proxmox_guest_stopped", "proxmox-backup:c:1": "proxmox_backup_missing", "proxmox-updates:c:n": "proxmox_node_updates",
		"proxmox-disk:c:n:/dev/sda": "proxmox_disk_health", "proxmox-cert:c:n:f": "proxmox_certificate", "proxmox-template:c:1": "proxmox_template_age",
		"proxmox-capacity:c:over": "proxmox_capacity", "proxmox-snapshots:c:old": "proxmox_snapshots", "proxmox-drift:c:1": "proxmox_drift", "proxmox:c:quorum": "proxmox_health",
	} {
		if got := AlertType(key); got != want {
			t.Fatalf("%s: %s, want %s", key, got, want)
		}
	}
	for h, ok := range map[string]bool{"PASSED": true, "OK": true, "": true, "FAILED": false, "UNKNOWN": true} {
		if healthyDisk(h) != ok {
			t.Fatal("disk health " + h + " " + strconv.FormatBool(ok))
		}
	}
}

// TestGuestBridges: each card's bridge once, and the firewall counts only
// when every card has it on.
func TestGuestBridges(t *testing.T) {
	b, fw := guestBridges(map[string]any{"net0": "virtio=AA:BB:CC:DD:EE:01,bridge=vmbr0,firewall=1", "net1": "virtio=AA:BB:CC:DD:EE:02,bridge=vmbr1", "net2": "bridge=vmbr0,firewall=1", "netx": "bridge=evil", "name": "web"})
	if len(b) != 2 || b[0] != "vmbr0" || b[1] != "vmbr1" || fw {
		t.Errorf("bridges %v %v", b, fw)
	}
	if _, fw := guestBridges(map[string]any{"net0": "bridge=vmbr0,firewall=1"}); !fw {
		t.Error("firewall on every card")
	}
	if b, fw := guestBridges(map[string]any{}); len(b) != 0 || fw {
		t.Error("no cards")
	}
}
