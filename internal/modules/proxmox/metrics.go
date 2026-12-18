package proxmox

// Metrics (Phase 6): each poll writes the cluster's nodes, guests and
// storage to Observe's metrics store as wmi_proxmox_* series (source
// "proxmox", docs/PROXMOX.md#metrics), so Observe's charts, alert rules and
// dashboards read them like any other series. Byte counters become rates
// between two polls; a counter that went down (the guest restarted) is a
// gap, never a spike. Only numbers and names are written: no
// configuration, addresses or notes.

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// metricState keeps each counter's last reading, per process, for rates.
type metricState struct {
	mu   sync.Mutex
	prev map[string]counterReading
}

type counterReading struct {
	at time.Time
	v  int64
}

// rate turns a counter into bytes per second against its last reading.
func (s *metricState) rate(key string, at time.Time, v int64) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prev == nil {
		s.prev = map[string]counterReading{}
	}
	p, ok := s.prev[key]
	s.prev[key] = counterReading{at, v}
	secs := at.Sub(p.at).Seconds()
	if !ok || secs <= 0 || v < p.v {
		return 0, false
	}
	return float64(v-p.v) / secs, true
}

// prune forgets a cluster's counters that were not read at at: guests
// that are gone or stopped.
func (s *metricState) prune(cluster string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.prev {
		if strings.HasPrefix(k, cluster+"/") && !p.at.Equal(at) {
			delete(s.prev, k)
		}
	}
}

// forget drops every counter of a cluster.
func (s *metricState) forget(cluster string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.prev {
		if strings.HasPrefix(k, cluster+"/") {
			delete(s.prev, k)
		}
	}
}

// metaCreated reads a guest's creation time from its meta setting
// ("creation-qemu=9.0.2,ctime=1730000000").
func metaCreated(config map[string]any) int64 {
	s, _ := config["meta"].(string)
	for _, part := range strings.Split(s, ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "ctime="); ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

// metricsBatch is one poll's series. rate is metricState.rate (nil in
// tests that do not need rates).
func metricsBatch(cluster, clusterName string, inv Inventory, st Status, at time.Time, rate func(key string, at time.Time, v int64) (float64, bool)) ingest.Batch {
	ms := at.UnixMilli()
	var out []model.Series
	add := func(name string, v float64, labels map[string]string) {
		ls := map[string]string{model.MetricName: name, "cluster_id": cluster, "cluster": clusterName}
		for k, x := range labels {
			ls[k] = x
		}
		out = append(out, model.Series{Labels: model.FromMap(ls), Samples: []model.Sample{{T: ms, V: v}}})
	}
	bool01 := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	status := map[string]NodeStatus{}
	for _, n := range st.Nodes {
		status[n.Name] = n
	}
	for _, n := range inv.Nodes {
		l := map[string]string{"node": n.Name}
		add("wmi_proxmox_node_up", bool01(n.Status == "online"), l)
		if n.Status != "online" {
			continue
		}
		add("wmi_proxmox_node_cpu_ratio", n.CPU, l)
		add("wmi_proxmox_node_cpus", float64(n.MaxCPU), l)
		add("wmi_proxmox_node_memory_used_bytes", float64(n.Mem), l)
		add("wmi_proxmox_node_memory_total_bytes", float64(n.MaxMem), l)
		if s, ok := status[n.Name]; ok && s.RootTotal > 0 {
			add("wmi_proxmox_node_rootfs_used_bytes", float64(s.RootUsed), l)
			add("wmi_proxmox_node_rootfs_total_bytes", float64(s.RootTotal), l)
			add("wmi_proxmox_node_load1", s.Load, l)
		}
	}
	for _, g := range inv.Guests {
		if g.Template {
			continue
		}
		l := map[string]string{"node": g.Node, "vmid": strconv.Itoa(g.VMID), "guest": g.Name, "guest_type": g.Type}
		running := g.Status == "running"
		add("wmi_proxmox_guest_up", bool01(running), l)
		add("wmi_proxmox_guest_cpus", float64(g.MaxCPU), l)
		add("wmi_proxmox_guest_memory_total_bytes", float64(g.MaxMem), l)
		add("wmi_proxmox_guest_disk_total_bytes", float64(g.MaxDisk), l)
		if !running {
			continue
		}
		add("wmi_proxmox_guest_cpu_ratio", g.CPU, l)
		add("wmi_proxmox_guest_memory_used_bytes", float64(g.Mem), l)
		if g.Disk > 0 {
			add("wmi_proxmox_guest_disk_used_bytes", float64(g.Disk), l)
		}
		if rate == nil {
			continue
		}
		key := cluster + "/" + strconv.Itoa(g.VMID) + "/"
		for _, c := range []struct {
			name string
			v    int64
		}{{"net_in", g.NetIn}, {"net_out", g.NetOut}, {"disk_read", g.DiskRead}, {"disk_write", g.DiskWrite}} {
			if r, ok := rate(key+c.name, at, c.v); ok {
				add("wmi_proxmox_guest_"+c.name+"_bytes_per_second", r, l)
			}
		}
	}
	seen := map[string]bool{}
	for _, s := range inv.Storage {
		if s.Total <= 0 {
			continue
		}
		node := s.Node
		if s.Shared {
			node = ""
		}
		if seen[node+"/"+s.Name] {
			continue
		}
		seen[node+"/"+s.Name] = true
		l := map[string]string{"node": node, "storage": s.Name, "storage_type": s.Type}
		add("wmi_proxmox_storage_used_bytes", float64(s.Used), l)
		add("wmi_proxmox_storage_total_bytes", float64(s.Total), l)
	}
	return ingest.Batch{Series: out}
}

// writeMetrics writes one poll to Observe, beside the poll: a slow store
// never delays the next one.
func (m *Module) writeMetrics(id, name string, inv Inventory, st Status, at time.Time) {
	if m.History == nil {
		return
	}
	b := metricsBatch(id, name, inv, st, at, m.metrics.rate)
	m.metrics.prune(id, at)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = m.History(ctx, b)
	}()
}

// zfsBatch is the ZFS pools' health and space, written with the node
// checks (monitor.go).
func zfsBatch(cluster, clusterName string, at time.Time, pools map[string][]ZFSPool) ingest.Batch {
	ms := at.UnixMilli()
	var out []model.Series
	for node, list := range pools {
		for _, p := range list {
			l := map[string]string{"cluster_id": cluster, "cluster": clusterName, "node": node, "pool": p.Name}
			add := func(name string, v float64) {
				ls := map[string]string{model.MetricName: name}
				for k, x := range l {
					ls[k] = x
				}
				out = append(out, model.Series{Labels: model.FromMap(ls), Samples: []model.Sample{{T: ms, V: v}}})
			}
			healthy := 0.0
			if p.Health == "ONLINE" {
				healthy = 1
			}
			add("wmi_proxmox_zfs_healthy", healthy)
			add("wmi_proxmox_zfs_alloc_bytes", float64(p.Alloc))
			add("wmi_proxmox_zfs_free_bytes", float64(p.Free))
			add("wmi_proxmox_zfs_fragmentation_ratio", float64(p.Frag)/100)
		}
	}
	return ingest.Batch{Series: out}
}
