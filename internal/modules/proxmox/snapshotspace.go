package proxmox

// Snapshot space (stage 8, WMI-2627): an alert when a guest's snapshots
// take a large share of a storage. Proxmox's API does not say how much
// space a snapshot holds, so a node Server's agent reads it, read only,
// from ZFS (each snapshot's used bytes) and LVM-thin (each snapshot
// volume's allocated bytes). Other storage types keep snapshots inside the
// disk image (qcow2) or on a remote server, and are not measured. The
// agent's answer is treated as hostile: lines are capped, names checked
// and numbers parsed strictly.

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const snapshotSpaceSchema = `ALTER TABLE proxmox_guest_settings ADD COLUMN IF NOT EXISTS snapshot_share integer NOT NULL DEFAULT 0;
`

// snapshotSpaceScript lists snapshot space on a node. It changes nothing.
const snapshotSpaceScript = `set -u
if command -v zfs >/dev/null 2>&1; then zfs list -H -p -t snapshot -o name,used 2>/dev/null | head -n 20000 | sed 's/^/zfs\t/'; fi
if command -v lvs >/dev/null 2>&1; then lvs --noheadings --nosuffix --units b --separator '	' -o vg_name,lv_name,lv_size,data_percent,origin 2>/dev/null | head -n 20000 | sed 's/^ *//; s/^/lvm\t/'; fi
true
`

// snapshotUse is the space one guest's snapshots take in one pool: a ZFS
// dataset path or an LVM volume group.
type snapshotUse struct {
	Kind  string // zfs or lvm
	Pool  string
	VMID  int
	Bytes int64
}

var (
	snapDisk     = regexp.MustCompile(`(?:^|/)(?:vm|subvol|base)-([0-9]{3,9})-disk-[0-9]+$`)
	snapLV       = regexp.MustCompile(`^snap_(?:vm|base)-([0-9]{3,9})-disk-[0-9]+_[A-Za-z0-9_-]+$`)
	snapPoolName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/+-]{0,250}$`)
)

// parseSnapshotSpace sums the agent's lines per pool and guest. Lines it
// does not understand are skipped.
func parseSnapshotSpace(out string) []snapshotUse {
	sum := map[[2]string]int64{}
	add := func(kind, pool string, vmid int, n int64) {
		k := [2]string{kind + "\x00" + pool, strconv.Itoa(vmid)}
		if sum[k] > math.MaxInt64-n {
			sum[k] = math.MaxInt64
			return
		}
		sum[k] += n
	}
	lines := strings.Split(out, "\n")
	if len(lines) > 40000 {
		lines = lines[:40000]
	}
	for _, line := range lines {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		switch {
		case len(f) == 3 && f[0] == "zfs":
			dataset, _, ok := strings.Cut(f[1], "@")
			n, err := strconv.ParseInt(f[2], 10, 64)
			if !ok || err != nil || n < 0 {
				continue
			}
			m := snapDisk.FindStringSubmatch(dataset)
			i := strings.LastIndex(dataset, "/")
			if m == nil || i <= 0 || !snapPoolName.MatchString(dataset[:i]) {
				continue
			}
			vmid, _ := strconv.Atoi(m[1])
			add("zfs", dataset[:i], vmid, n)
		case len(f) >= 5 && f[0] == "lvm":
			vg, lv := strings.TrimSpace(f[1]), strings.TrimSpace(f[2])
			m := snapLV.FindStringSubmatch(lv)
			size, err := strconv.ParseInt(strings.TrimSpace(f[3]), 10, 64)
			if m == nil || err != nil || size < 0 || !snapPoolName.MatchString(vg) {
				continue
			}
			// A thin snapshot holds the share of its size it has written.
			pct, err := strconv.ParseFloat(strings.TrimSpace(f[4]), 64)
			if err != nil || pct < 0 || pct > 100 || math.IsNaN(pct) {
				continue
			}
			vmid, _ := strconv.Atoi(m[1])
			add("lvm", vg, vmid, int64(float64(size)*pct/100))
		}
	}
	out2 := make([]snapshotUse, 0, len(sum))
	for k, n := range sum {
		kind, pool, _ := strings.Cut(k[0], "\x00")
		vmid, _ := strconv.Atoi(k[1])
		out2 = append(out2, snapshotUse{Kind: kind, Pool: pool, VMID: vmid, Bytes: n})
	}
	slices.SortFunc(out2, func(a, b snapshotUse) int {
		return strings.Compare(fmt.Sprintf("%s/%s/%09d", a.Kind, a.Pool, a.VMID), fmt.Sprintf("%s/%s/%09d", b.Kind, b.Pool, b.VMID))
	})
	return out2
}

// storageFor names the storage a pool belongs to on a node: a zfspool
// storage by its pool, an lvmthin one by its volume group.
func storageFor(defs []StorageDefinition, node string, u snapshotUse) string {
	for _, d := range defs {
		if d.Disabled || len(d.Nodes) > 0 && !slices.Contains(d.Nodes, node) {
			continue
		}
		if u.Kind == "zfs" && d.Type == "zfspool" && strings.Trim(d.Pool, "/") == u.Pool || u.Kind == "lvm" && d.Type == "lvmthin" && d.VGName == u.Pool {
			return d.Storage
		}
	}
	return ""
}

// snapshotShares says which guests' snapshots take at least share percent
// of a storage on node.
func snapshotShares(uses []snapshotUse, defs []StorageDefinition, storage []Storage, guests map[int]string, node string, share int) []string {
	out := []string{}
	for _, u := range uses {
		name := storageFor(defs, node, u)
		i := slices.IndexFunc(storage, func(s Storage) bool { return s.Node == node && s.Name == name })
		if name == "" || i < 0 || storage[i].Total <= 0 {
			continue
		}
		pct := float64(u.Bytes) * 100 / float64(storage[i].Total)
		if pct >= float64(share) {
			g := guests[u.VMID]
			if g == "" {
				g = strconv.Itoa(u.VMID)
			}
			out = append(out, fmt.Sprintf("%s on %s/%s (%.0f%%)", g, node, name, pct))
		}
	}
	return out
}

// snapshotSpaceAlert raises or resolves the cluster's snapshot space
// alert. Nodes without a node Server are not measured, and say so.
func (m *Module) snapshotSpaceAlert(ctx context.Context, id, name string, share int) {
	if m.Alert == nil {
		return
	}
	key := "proxmox-snapshots:" + id + ":space"
	if share <= 0 {
		_ = m.Alert(ctx, key, id, name, "warning", "", "", false)
		return
	}
	inv, err := m.Inventory(ctx, id)
	if err != nil {
		return
	}
	c, _, err := m.Connect(ctx, id)
	if err != nil {
		return
	}
	defs, err := c.storageDefinitions(ctx)
	if err != nil {
		return
	}
	settings, _ := m.provisionSettings(ctx)
	guests := map[int]string{}
	for _, g := range inv.Guests {
		guests[g.VMID] = guestName(g)
	}
	found, measured := []string{}, 0
	for _, n := range inv.Nodes {
		server := m.nodeServer(settings, id, n.Name)
		if server == "" {
			continue
		}
		exit, out, err := m.nodeRun(ctx, server, snapshotSpaceScript, 60)
		if err != nil || exit != 0 {
			continue
		}
		measured++
		found = append(found, snapshotShares(parseSnapshotSpace(out), defs, inv.Storage, guests, n.Name, share)...)
	}
	if measured == 0 {
		// Nothing was measured: the alert stays as it was.
		return
	}
	_ = m.Alert(ctx, key, id, name, "warning", fmt.Sprintf("%d guests' snapshots on %s use %d%% or more of a storage", len(found), name, share),
		summarize(found), len(found) > 0)
}
