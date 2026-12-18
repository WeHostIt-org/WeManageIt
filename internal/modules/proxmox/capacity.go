package proxmox

// Capacity, fit and costs (Phase 6, docs/PROXMOX.md#capacity): what each
// node and storage has allocated against its capacity, overcommit, the
// trend from hourly samples with a forecast of when it runs out, a "will
// it fit" check for the create, clone and migrate dialogs, right-sizing
// suggestions for review, and node costs (entered under Costs) split over
// guests by a rule the operator chooses. No price is built in.

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/platform/perfcache"

	"wemanageit/internal/platform"
)

// capacityKeep is how long hourly samples are kept.
const capacityKeep = 35 * 24 * time.Hour

func (m *Module) registerCapacity(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/capacity", m.getCapacity)
	mux.HandleFunc("GET /api/proxmox/{id}/fit", m.getFit)
	mux.HandleFunc("GET /api/proxmox/{id}/costs", m.getCosts)
}

// sampleCapacity keeps an hourly sample of each node, storage and running
// guest, for trends, forecasts, right-sizing and used-resource costs.
func (m *Module) sampleCapacity(ctx context.Context, id string, inv Inventory, st Status, now time.Time) {
	// Each kind is sampled at most hourly on its own, so a cluster with no
	// node online does not sample storage and guests at every poll.
	due := map[string]bool{}
	for _, kind := range []string{"node", "storage", "guest"} {
		var last *time.Time
		if m.DB.QueryRow(ctx, `SELECT max(at) FROM proxmox_capacity_samples WHERE integration_id::text=$1 AND kind=$2`, id, kind).Scan(&last) != nil {
			return
		}
		due[kind] = last == nil || now.Sub(*last) >= 55*time.Minute
	}
	type row struct {
		kind, name      string
		used, total, cp float64
	}
	rows := []row{}
	for _, n := range inv.Nodes {
		if n.Status == "online" {
			rows = append(rows, row{"node", n.Name, float64(n.Mem), float64(n.MaxMem), n.CPU})
		}
	}
	seen := map[string]bool{}
	for _, s := range inv.Storage {
		key := storageKey(s)
		if s.Total <= 0 || seen[key] {
			continue
		}
		seen[key] = true
		rows = append(rows, row{"storage", key, float64(s.Used), float64(s.Total), 0})
	}
	for _, g := range inv.Guests {
		if !g.Template && g.Status == "running" {
			rows = append(rows, row{"guest", strconv.Itoa(g.VMID), float64(g.Mem), float64(g.MaxMem), g.CPU})
		}
	}
	for _, r := range rows {
		if !due[r.kind] {
			continue
		}
		_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_capacity_samples(integration_id,at,kind,name,used,total,cpu) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, now, r.kind, r.name, r.used, r.total, r.cp)
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM proxmox_capacity_samples WHERE integration_id::text=$1 AND at<$2`, id, now.Add(-capacityKeep))
}

// storageKey names a storage: "name" when shared, "node/name" otherwise.
func storageKey(s Storage) string {
	if s.Shared {
		return s.Name
	}
	return s.Node + "/" + s.Name
}

// volumeBytes reads a volume's size ("32G", "512M", "1T", "100K").
func volumeBytes(size string) int64 {
	size = strings.TrimSpace(size)
	if size == "" {
		return 0
	}
	mult := map[byte]float64{'K': 1 << 10, 'M': 1 << 20, 'G': 1 << 30, 'T': 1 << 40}
	unit := size[len(size)-1]
	f, ok := mult[unit]
	num := size
	if ok {
		num = size[:len(size)-1]
	} else {
		f = 1
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v*f > 1<<60 {
		return 0
	}
	return int64(v * f)
}

// NodeCapacity is a node's allocation against its capacity. Allocated
// counts running guests (templates aside).
type NodeCapacity struct {
	Node            string   `json:"node"`
	Online          bool     `json:"online"`
	CPUs            int      `json:"cpus"`
	VCPUs           int      `json:"vcpus"`
	CPURatio        float64  `json:"cpuRatio"`
	CPUUsed         float64  `json:"cpuUsed"`
	MemoryTotal     int64    `json:"memoryTotal"`
	MemoryAllocated int64    `json:"memoryAllocated"`
	MemoryUsed      int64    `json:"memoryUsed"`
	MemoryRatio     float64  `json:"memoryRatio"`
	Guests          int      `json:"guests"`
	ForecastDays    *float64 `json:"forecastDays"`
	Over            []string `json:"over"`
}

// StorageCapacity is a storage's thin allocation and use.
type StorageCapacity struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Node         string   `json:"node"`
	Shared       bool     `json:"shared"`
	Total        int64    `json:"total"`
	Used         int64    `json:"used"`
	Allocated    int64    `json:"allocated"`
	Ratio        float64  `json:"ratio"`
	ForecastDays *float64 `json:"forecastDays"`
	Over         bool     `json:"over"`
}

// RightSize is a guest using far less than it has, for review only.
type RightSize struct {
	VMID          int     `json:"vmid"`
	Name          string  `json:"name"`
	Node          string  `json:"node"`
	CPUs          int     `json:"cpus"`
	Memory        int64   `json:"memory"`
	CPUAverage    float64 `json:"cpuAverage"`
	MemoryAverage float64 `json:"memoryAverage"`
	SuggestCPUs   int     `json:"suggestCpus"`
	SuggestMemory int64   `json:"suggestMemory"`
	Samples       int     `json:"samples"`
}

type Capacity struct {
	Nodes       []NodeCapacity    `json:"nodes"`
	Storage     []StorageCapacity `json:"storage"`
	RightSizing []RightSize       `json:"rightSizing"`
	Settings    MonitorSettings   `json:"settings"`
}

func ratio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return math.Round(a/b*100) / 100
}

// capacityOf computes allocation and overcommit from the inventory alone.
func capacityOf(inv Inventory, s MonitorSettings) Capacity {
	out := Capacity{Nodes: []NodeCapacity{}, Storage: []StorageCapacity{}, RightSizing: []RightSize{}, Settings: s}
	for _, n := range inv.Nodes {
		nc := NodeCapacity{Node: n.Name, Online: n.Status == "online", CPUs: n.MaxCPU, MemoryTotal: n.MaxMem, MemoryUsed: n.Mem, CPUUsed: n.CPU, Over: []string{}}
		for _, g := range inv.Guests {
			if g.Node == n.Name && !g.Template && g.Status == "running" {
				nc.VCPUs += g.MaxCPU
				nc.MemoryAllocated += g.MaxMem
				nc.Guests++
			}
		}
		nc.CPURatio, nc.MemoryRatio = ratio(float64(nc.VCPUs), float64(nc.CPUs)), ratio(float64(nc.MemoryAllocated), float64(nc.MemoryTotal))
		if s.CPUOvercommit > 0 && nc.CPURatio > s.CPUOvercommit {
			nc.Over = append(nc.Over, "cpu")
		}
		if s.MemoryOvercommit > 0 && nc.MemoryRatio > s.MemoryOvercommit {
			nc.Over = append(nc.Over, "memory")
		}
		out.Nodes = append(out.Nodes, nc)
	}
	seen := map[string]bool{}
	for _, st := range inv.Storage {
		key := storageKey(st)
		if st.Total <= 0 || seen[key] {
			continue
		}
		seen[key] = true
		sc := StorageCapacity{Key: key, Name: st.Name, Node: st.Node, Shared: st.Shared, Total: st.Total, Used: st.Used}
		if st.Shared {
			sc.Node = ""
		}
		for _, g := range inv.Guests {
			if !st.Shared && g.Node != st.Node {
				continue
			}
			for _, v := range g.Volumes {
				if v.Storage == st.Name {
					sc.Allocated += volumeBytes(v.Size)
				}
			}
		}
		sc.Ratio = ratio(float64(sc.Allocated), float64(sc.Total))
		sc.Over = s.DiskOvercommit > 0 && sc.Ratio > s.DiskOvercommit
		out.Storage = append(out.Storage, sc)
	}
	return out
}

// forecast fits a line through (hours, used) and says in how many days
// used reaches total; nil when it is not growing or there are too few
// samples.
func forecast(at []time.Time, used []float64, total float64) *float64 {
	n := len(at)
	if n < 6 || total <= 0 {
		return nil
	}
	t0 := at[0]
	var sx, sy, sxx, sxy float64
	for i := range at {
		x := at[i].Sub(t0).Hours() / 24
		sx += x
		sy += used[i]
		sxx += x * x
		sxy += x * used[i]
	}
	den := float64(n)*sxx - sx*sx
	if den == 0 {
		return nil
	}
	slope := (float64(n)*sxy - sx*sy) / den
	if slope <= 0 {
		return nil
	}
	days := (total - used[n-1]) / slope
	if days < 0 {
		days = 0
	}
	days = math.Round(days*10) / 10
	return &days
}

type sample struct {
	at          time.Time
	used, total float64
	cpu         float64
}

func (m *Module) samples(ctx context.Context, id, kind string, since time.Time) (map[string][]sample, error) {
	rows, err := m.DB.Query(ctx, `SELECT name,at,used,total,cpu FROM proxmox_capacity_samples WHERE integration_id::text=$1 AND kind=$2 AND at>=$3 ORDER BY name,at`, id, kind, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]sample{}
	for rows.Next() {
		var name string
		var s sample
		if err := rows.Scan(&name, &s.at, &s.used, &s.total, &s.cpu); err != nil {
			return nil, err
		}
		out[name] = append(out[name], s)
	}
	return out, rows.Err()
}

func forecastOf(list []sample) *float64 {
	at, used := make([]time.Time, len(list)), make([]float64, len(list))
	for i, s := range list {
		at[i], used[i] = s.at, s.used
	}
	if len(list) == 0 {
		return nil
	}
	return forecast(at, used, list[len(list)-1].total)
}

// capacity adds forecasts and right-sizing from the samples.
func (m *Module) capacity(ctx context.Context, id string, inv Inventory, s MonitorSettings) (Capacity, error) {
	out := capacityOf(inv, s)
	since := m.now().Add(-14 * 24 * time.Hour)
	nodes, err := m.samples(ctx, id, "node", since)
	if err != nil {
		return out, err
	}
	for i := range out.Nodes {
		out.Nodes[i].ForecastDays = forecastOf(nodes[out.Nodes[i].Node])
	}
	stores, err := m.samples(ctx, id, "storage", since)
	if err != nil {
		return out, err
	}
	for i := range out.Storage {
		out.Storage[i].ForecastDays = forecastOf(stores[out.Storage[i].Key])
	}
	if s.RightSizing {
		guests, err := m.samples(ctx, id, "guest", m.now().Add(-7*24*time.Hour))
		if err != nil {
			return out, err
		}
		out.RightSizing = rightSizing(inv, guests, s.RightSizePercent)
	}
	return out, nil
}

// rightSizing lists running guests with at least a day of samples whose
// average memory and CPU use are both under pct percent of what they have.
func rightSizing(inv Inventory, samples map[string][]sample, pct int) []RightSize {
	out := []RightSize{}
	limit := float64(pct) / 100
	for _, g := range inv.Guests {
		list := samples[strconv.Itoa(g.VMID)]
		if g.Template || len(list) < 24 || g.MaxMem <= 0 {
			continue
		}
		var cpu, mem float64
		for _, s := range list {
			cpu += s.cpu
			mem += s.used
		}
		cpu /= float64(len(list))
		mem /= float64(len(list))
		memShare := mem / float64(g.MaxMem)
		if cpu >= limit || memShare >= limit {
			continue
		}
		// Suggest twice the average, rounded up: one vCPU and 512 MiB at least.
		cpus := int(math.Ceil(cpu * float64(g.MaxCPU) * 2))
		if cpus < 1 {
			cpus = 1
		}
		memory := int64(math.Ceil(mem*2/float64(512<<20))) * (512 << 20)
		if memory < 512<<20 {
			memory = 512 << 20
		}
		if cpus >= g.MaxCPU && memory >= g.MaxMem {
			continue
		}
		out = append(out, RightSize{VMID: g.VMID, Name: guestName(g), Node: g.Node, CPUs: g.MaxCPU, Memory: g.MaxMem, CPUAverage: math.Round(cpu*1000) / 1000,
			MemoryAverage: math.Round(memShare*1000) / 1000, SuggestCPUs: min(cpus, g.MaxCPU), SuggestMemory: min(memory, g.MaxMem), Samples: len(list)})
	}
	return out
}

func (m *Module) getCapacity(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	inv, err := m.Inventory(ctx, id)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	c, err := m.capacity(ctx, id, inv, m.monitorSettings(ctx, id))
	if err != nil {
		platform.Error(w, 500, "Could not read the capacity samples")
		return
	}
	platform.JSON(w, 200, c)
}

// capacityAlerts raises proxmox_capacity for overcommit past the limits,
// a forecast to run out within ForecastDays, and one review alert for the
// right-sizing suggestions.
func (m *Module) capacityAlerts(ctx context.Context, id, name string, s MonitorSettings, inv Inventory) {
	c, err := m.capacity(ctx, id, inv, s)
	if err != nil {
		return
	}
	conds := map[string]condition{}
	soon := func(d *float64) bool { return s.ForecastDays > 0 && d != nil && *d <= float64(s.ForecastDays) }
	for _, n := range c.Nodes {
		for _, o := range n.Over {
			r, limit := n.CPURatio, s.CPUOvercommit
			if o == "memory" {
				r, limit = n.MemoryRatio, s.MemoryOvercommit
			}
			conds["over:"+n.Node+":"+o] = condition{"warning", fmt.Sprintf("Proxmox node %s has %s overcommitted %.2f times", n.Node, o, r),
				fmt.Sprintf("%s: the limit is %.2f. Move or shrink guests, or raise the limit under Capacity settings.", name, limit)}
		}
		if soon(n.ForecastDays) {
			conds["full:"+n.Node] = condition{"warning", fmt.Sprintf("Proxmox node %s runs out of memory in about %.0f days", n.Node, *n.ForecastDays),
				name + ": forecast from the last 14 days of use."}
		}
	}
	for _, st := range c.Storage {
		if st.Over {
			conds["over:"+st.Key] = condition{"warning", fmt.Sprintf("Proxmox storage %s is overcommitted %.2f times", st.Key, st.Ratio),
				fmt.Sprintf("%s: guests' disks add up to more than the limit of %.2f times its size.", name, s.DiskOvercommit)}
		}
		if soon(st.ForecastDays) {
			conds["full:"+st.Key] = condition{"warning", fmt.Sprintf("Proxmox storage %s fills up in about %.0f days", st.Key, *st.ForecastDays),
				name + ": forecast from the last 14 days of use."}
		}
	}
	if len(c.RightSizing) > 0 {
		names := []string{}
		for i, g := range c.RightSizing {
			if i == 5 {
				names = append(names, "...")
				break
			}
			names = append(names, g.Name)
		}
		conds["rightsize"] = condition{"info", fmt.Sprintf("%d Proxmox guests use far less than they have", len(c.RightSizing)),
			name + ": review the suggestions under Capacity (" + strings.Join(names, ", ") + ")."}
	}
	m.applyAt(ctx, keyCapacity+id+":", id, name, conds, false)
}

// Fit is the answer to "will it fit": the node after the change and any
// limit it would pass.
type Fit struct {
	Fits     bool             `json:"fits"`
	Warnings []string         `json:"warnings"`
	Node     NodeCapacity     `json:"node"`
	Storage  *StorageCapacity `json:"storage"`
}

// fitCheck adds cores, memory (bytes) and disk (bytes on storage) to node
// and checks the limits. Hard limits: memory over the node's total with
// no overcommit allowed, or disk over the storage's free space.
func fitCheck(inv Inventory, s MonitorSettings, node string, cores int, memory, disk int64, storage string, moving int) (Fit, bool) {
	c := capacityOf(inv, s)
	f := Fit{Fits: true, Warnings: []string{}}
	found := false
	for _, n := range c.Nodes {
		if n.Node == node {
			f.Node, found = n, true
		}
	}
	if !found {
		return f, false
	}
	if !f.Node.Online {
		f.Fits = false
		f.Warnings = append(f.Warnings, node+" is not online.")
	}
	// A migration's guest already counts on its own node, not on this one.
	for _, g := range inv.Guests {
		if g.VMID == moving && g.Node == node {
			cores, memory = 0, 0
		}
	}
	f.Node.VCPUs += cores
	f.Node.MemoryAllocated += memory
	f.Node.CPURatio = ratio(float64(f.Node.VCPUs), float64(f.Node.CPUs))
	f.Node.MemoryRatio = ratio(float64(f.Node.MemoryAllocated), float64(f.Node.MemoryTotal))
	if cores > 0 && f.Node.CPUs > 0 && cores > f.Node.CPUs {
		f.Fits = false
		f.Warnings = append(f.Warnings, fmt.Sprintf("%d vCPUs is more than the %d cores of %s.", cores, f.Node.CPUs, node))
	}
	if s.CPUOvercommit > 0 && f.Node.CPURatio > s.CPUOvercommit {
		f.Warnings = append(f.Warnings, fmt.Sprintf("CPU on %s would be overcommitted %.2f times, over the limit of %.2f.", node, f.Node.CPURatio, s.CPUOvercommit))
	}
	if s.MemoryOvercommit > 0 && f.Node.MemoryRatio > s.MemoryOvercommit {
		f.Warnings = append(f.Warnings, fmt.Sprintf("Memory on %s would be allocated %.2f times, over the limit of %.2f.", node, f.Node.MemoryRatio, s.MemoryOvercommit))
	}
	if memory > 0 && f.Node.MemoryTotal > 0 && f.Node.MemoryUsed+memory > f.Node.MemoryTotal {
		f.Fits = false
		f.Warnings = append(f.Warnings, fmt.Sprintf("%s has %.1f GiB of memory free now.", node, float64(f.Node.MemoryTotal-f.Node.MemoryUsed)/(1<<30)))
	}
	if storage != "" && disk > 0 {
		for _, st := range c.Storage {
			if st.Name != storage || !st.Shared && st.Node != node {
				continue
			}
			x := st
			x.Allocated += disk
			x.Ratio = ratio(float64(x.Allocated), float64(x.Total))
			x.Over = s.DiskOvercommit > 0 && x.Ratio > s.DiskOvercommit
			f.Storage = &x
			if x.Used+disk > x.Total {
				f.Fits = false
				f.Warnings = append(f.Warnings, fmt.Sprintf("%s has %.1f GiB free.", st.Key, float64(x.Total-x.Used)/(1<<30)))
			}
			if x.Over {
				f.Warnings = append(f.Warnings, fmt.Sprintf("Disks on %s would add up to %.2f times its size, over the limit of %.2f.", st.Key, x.Ratio, s.DiskOvercommit))
			}
		}
	}
	return f, true
}

func (m *Module) getFit(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id, q := r.Context(), r.PathValue("id"), r.URL.Query()
	inv, err := m.Inventory(ctx, id)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	// Bounded inputs: whole numbers only, no NaN or infinity, and sizes a
	// cluster can have.
	bad := false
	n := func(k string, limit int64) int64 {
		s := q.Get(k)
		if s == "" {
			return 0
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || v < 0 || v > limit {
			bad = true
			return 0
		}
		return v
	}
	cores, memory, disk, moving := int(n("cores", 4096)), n("memory", 64<<20)<<20, n("disk", 1<<20)<<30, int(n("vmid", 999999999))
	node, storage := q.Get("node"), q.Get("storage")
	if bad || len(node) > 64 || len(storage) > 64 {
		platform.Error(w, 400, "Give whole numbers: up to 4096 cores, 64 TiB of memory in MiB and 1 PiB of disk in GiB")
		return
	}
	if moving > 0 {
		// A migration is judged on a fresh read of the cluster, not the
		// last poll: the guest and the target may have changed since. A read
		// from the last 30 seconds is fresh enough; the read goes past the
		// cache of the cluster's answers (docs/PERFORMANCE.md).
		if m.now().Sub(inv.DiscoveredAt) > 30*time.Second {
			if fresh, err := m.PollCluster(perfcache.Fresh(ctx), id, false); err == nil {
				inv = fresh
			}
		}
		found := false
		for _, g := range inv.Guests {
			if g.VMID != moving {
				continue
			}
			found = true
			cores, memory = g.MaxCPU, g.MaxMem
			// Its disks on storage that is not shared are copied over.
			shared := map[string]bool{}
			for _, s := range inv.Storage {
				if s.Shared {
					shared[s.Name] = true
				}
			}
			if disk == 0 {
				for _, v := range g.Volumes {
					if !shared[v.Storage] {
						disk += volumeBytes(v.Size)
						if storage == "" {
							storage = v.Storage
						}
					}
				}
			}
		}
		if !found {
			platform.Error(w, 404, "Guest not found")
			return
		}
	}
	f, ok := fitCheck(inv, m.monitorSettings(ctx, id), node, cores, memory, disk, storage, moving)
	if !ok {
		platform.Error(w, 400, "Choose a node of the cluster")
		return
	}
	platform.JSON(w, 200, f)
}

// GuestCost is a guest's part of its node's cost for a month.
type GuestCost struct {
	VMID      int     `json:"vmid"`
	Name      string  `json:"name"`
	Node      string  `json:"node"`
	Group     string  `json:"group"`
	Share     float64 `json:"share"`
	Cost      int64   `json:"cost"`
	Idle      bool    `json:"idle"`
	Oversized bool    `json:"oversized"`
}

type NodeCost struct {
	Node        string  `json:"node"`
	Cost        int64   `json:"cost"`
	Allocated   float64 `json:"allocated"`
	Unallocated int64   `json:"unallocated"`
}

type GroupCost struct {
	Group  string `json:"group"`
	Cost   int64  `json:"cost"`
	Guests int    `json:"guests"`
}

// Costs is a month's node costs split over guests. Amounts are in the
// display currency's micro-units, as the costs module keeps them.
type Costs struct {
	Month       string      `json:"month"`
	Currency    string      `json:"currency"`
	Rule        string      `json:"rule"`
	GroupBy     string      `json:"groupBy"`
	Nodes       []NodeCost  `json:"nodes"`
	Guests      []GuestCost `json:"guests"`
	Groups      []GroupCost `json:"groups"`
	Total       int64       `json:"total"`
	Unallocated int64       `json:"unallocated"`
	Missing     []string    `json:"missing"`
	// Note explains a split that could not use samples, such as a month
	// whose samples are no longer kept.
	Note string `json:"note"`
}

// use is a guest's average use over the month: cores and memory bytes.
type use struct{ cores, memory float64 }

// splitCosts divides each node's cost over its guests (templates aside).
// allocated and used take half from CPU and half from memory as a share
// of the node's capacity, leaving the rest unallocated; equal splits all
// of it; fixed gives each guest its percentage.
func splitCosts(inv Inventory, s MonitorSettings, nodeCost map[string]int64, used map[int]use, group func(Guest) string, oversized map[int]bool) Costs {
	out := Costs{Rule: s.CostRule, GroupBy: s.CostGroupBy, Nodes: []NodeCost{}, Guests: []GuestCost{}, Groups: []GroupCost{}, Missing: []string{}}
	groups := map[string]*GroupCost{}
	for _, n := range inv.Nodes {
		cost, ok := nodeCost[n.Name]
		if !ok {
			out.Missing = append(out.Missing, n.Name)
			continue
		}
		guests := []Guest{}
		for _, g := range inv.Guests {
			if g.Node == n.Name && !g.Template {
				guests = append(guests, g)
			}
		}
		shares := map[int]float64{}
		var sum float64
		for _, g := range guests {
			var sh float64
			switch s.CostRule {
			case "equal":
				sh = 1 / float64(len(guests))
			case "fixed":
				sh = s.FixedShares[strconv.Itoa(g.VMID)] / 100
			case "used":
				u := used[g.VMID]
				sh = 0.5*ratioF(u.cores, float64(n.MaxCPU)) + 0.5*ratioF(u.memory, float64(n.MaxMem))
			default:
				sh = 0.5*ratioF(float64(g.MaxCPU), float64(n.MaxCPU)) + 0.5*ratioF(float64(g.MaxMem), float64(n.MaxMem))
			}
			shares[g.VMID] = sh
			sum += sh
		}
		// Overcommitted nodes give out at most the whole cost.
		if sum > 1 {
			for k := range shares {
				shares[k] /= sum
			}
			sum = 1
		}
		nc := NodeCost{Node: n.Name, Cost: cost, Allocated: math.Round(sum*1000) / 1000}
		var given int64
		for _, g := range guests {
			gc := GuestCost{VMID: g.VMID, Name: guestName(g), Node: g.Node, Group: group(g), Share: math.Round(shares[g.VMID]*10000) / 10000,
				Cost: int64(math.Round(float64(cost) * shares[g.VMID])), Idle: g.Status != "running" || used[g.VMID].cores < 0.02*float64(max(g.MaxCPU, 1)), Oversized: oversized[g.VMID]}
			given += gc.Cost
			out.Guests = append(out.Guests, gc)
			gr := groups[gc.Group]
			if gr == nil {
				gr = &GroupCost{Group: gc.Group}
				groups[gc.Group] = gr
			}
			gr.Cost += gc.Cost
			gr.Guests++
		}
		nc.Unallocated = cost - given
		out.Total += cost
		out.Unallocated += nc.Unallocated
		out.Nodes = append(out.Nodes, nc)
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, *g)
	}
	sort.Slice(out.Groups, func(i, j int) bool { return out.Groups[i].Cost > out.Groups[j].Cost })
	sort.Slice(out.Guests, func(i, j int) bool { return out.Guests[i].Cost > out.Guests[j].Cost })
	return out
}

func ratioF(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b
}

func (m *Module) getCosts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	month := time.Date(m.now().Year(), m.now().Month(), 1, 0, 0, 0, 0, time.UTC)
	if v := r.URL.Query().Get("month"); v != "" {
		t, err := time.Parse("2006-01", v)
		if err != nil || t.Year() < 2000 || t.After(month) {
			platform.Error(w, 400, "Give a month from 2000-01 to this month, as 2026-12")
			return
		}
		month = t
	}
	end := month.AddDate(0, 1, 0)
	inv, err := m.Inventory(ctx, id)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	if m.NodeCosts == nil {
		platform.Error(w, 409, "Costs are not part of this edition")
		return
	}
	costs, currency, err := m.NodeCosts(ctx, id, month)
	if err != nil {
		platform.Error(w, 500, "Could not read the node costs")
		return
	}
	s := m.monitorSettings(ctx, id)
	used := map[int]use{}
	if list, err := m.samples(ctx, id, "guest", month); err == nil {
		maxCPU := map[int]int{}
		for _, g := range inv.Guests {
			maxCPU[g.VMID] = g.MaxCPU
		}
		for k, xs := range list {
			v, _ := strconv.Atoi(k)
			var u use
			count := 0
			// The month is bounded at both ends, in the sum and the count.
			for _, x := range xs {
				if !x.at.Before(month) && x.at.Before(end) {
					u.cores += x.cpu * float64(maxCPU[v])
					u.memory += x.used
					count++
				}
			}
			if count == 0 {
				continue
			}
			u.cores /= float64(count)
			u.memory /= float64(count)
			used[v] = u
		}
	}
	// Samples are kept for capacityKeep: an older month has none or only
	// part of them left.
	note := ""
	if month.Before(m.now().Add(-capacityKeep)) {
		note = fmt.Sprintf("Samples are kept for %d days, so %s has none or only part of them left: used-resource shares and idle guests cannot be worked out in full for it.",
			int(capacityKeep.Hours()/24), month.Format("January 2006"))
	} else if len(used) == 0 && s.CostRule == "used" {
		note = "No samples for this month yet: used-resource shares start after the first hourly sample."
	}
	oversized := map[int]bool{}
	if c, err := m.capacity(ctx, id, inv, s); err == nil {
		for _, g := range c.RightSizing {
			oversized[g.VMID] = true
		}
	}
	pools := map[int]string{}
	if s.CostGroupBy == "pool" {
		if cl, _, err := m.Connect(ctx, id); err == nil {
			pools = poolMembers(ctx, cl)
		}
	}
	group := func(g Guest) string {
		switch s.CostGroupBy {
		case "node":
			return g.Node
		case "pool":
			return firstNonEmpty(pools[g.VMID], "No pool")
		}
		if len(g.Tags) > 0 {
			return g.Tags[0]
		}
		return "Untagged"
	}
	out := splitCosts(inv, s, costs, used, group, oversized)
	out.Month, out.Currency, out.Note = month.Format("2006-01"), currency, note
	if r.URL.Query().Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="proxmox-costs-`+out.Month+`.csv"`)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"vmid", "guest", "node", "group", "share", "cost", "currency", "idle", "oversized"})
		for _, g := range out.Guests {
			_ = cw.Write([]string{strconv.Itoa(g.VMID), csvSafe(g.Name), g.Node, csvSafe(g.Group), strconv.FormatFloat(g.Share, 'f', 4, 64),
				strconv.FormatFloat(float64(g.Cost)/1e6, 'f', 2, 64), out.Currency, strconv.FormatBool(g.Idle), strconv.FormatBool(g.Oversized)})
		}
		cw.Flush()
		m.networkAudit(r, "proxmox.costs.export", id, nil, map[string]any{"month": out.Month, "rows": len(out.Guests)})
		return
	}
	platform.JSON(w, 200, out)
}

// csvSafe keeps a cell from being read as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// poolMembers reads which pool each guest is in.
func poolMembers(ctx context.Context, c *Client) map[int]string {
	out := map[int]string{}
	var pools []struct {
		ID string `json:"poolid"`
	}
	if c.Get(ctx, "/pools", &pools) != nil {
		return out
	}
	for i, p := range pools {
		if i >= 100 {
			break
		}
		var detail struct {
			Members []struct {
				VMID number `json:"vmid"`
			} `json:"members"`
		}
		if c.Get(ctx, "/pools/"+url.PathEscape(p.ID), &detail) == nil {
			for _, mb := range detail.Members {
				if v := int(mb.VMID); v > 0 {
					out[v] = clean(p.ID, 64)
				}
			}
		}
	}
	return out
}
