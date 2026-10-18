package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// localFilesystems are the file systems a machine image saves; network,
// pseudo and overlay file systems are left out.
var localFilesystems = []string{"ext2", "ext3", "ext4", "xfs", "btrfs", "f2fs", "vfat", "jfs", "reiserfs"}

// machineExcludes are left out of every machine image, below its root.
var machineExcludes = []string{"/tmp/*", "/var/tmp/*", "/var/cache/apt/archives/*.deb", "/var/lib/docker/overlay2", "/var/lib/containerd/io.containerd.snapshotter.v1.overlayfs", "/swapfile", "/swap.img"}

// machineCapture is what a machine source covers: its root, the local file
// systems under it, and the other mount points, whose contents are left
// out. The image is one restic target, the root, so restic crosses into
// every local file system below it; naming nested targets with
// --one-file-system could leave a file system out.
type machineCapture struct {
	root   string
	mounts []agentprotocol.MachineMount
	other  []string
}

func (c *Client) machineRoot() string {
	if c.config.HostRoot != "" {
		return c.config.HostRoot
	}
	return "/"
}

func (c *Client) targetOS() string {
	if c.goos != "" {
		return c.goos
	}
	return runtime.GOOS
}

// sys runs a system command (lsblk, sfdisk, mkfs…) with stdin, returning
// its standard output; tests replace it with sysCommand.
func (c *Client) sys(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	if c.sysCommand != nil {
		return c.sysCommand(ctx, stdin, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	platform.IsolateCommand(cmd)
	var stdout bytes.Buffer
	var stderr tail
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = stdin, &stdout, &stderr, 10*time.Second
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.Bytes(), fmt.Errorf("%s: %s", name, lastLine(msg))
	}
	return stdout.Bytes(), nil
}

// hostSys runs a command on the host: through chroot into the host root
// when the agent sees the host there.
func (c *Client) hostSys(ctx context.Context, name string, args ...string) ([]byte, error) {
	if root := c.machineRoot(); root != "/" {
		return c.sys(ctx, nil, "chroot", append([]string{root, name}, args...)...)
	}
	return c.sys(ctx, nil, name, args...)
}

// hostMounts reads the host's mount table (init's, so a service's private
// mounts do not hide the host's).
func (c *Client) hostMounts() ([]agentprotocol.MachineMount, []string, error) {
	b, err := os.ReadFile(filepath.Join(c.machineRoot(), "proc", "1", "mounts"))
	if err != nil {
		b, err = os.ReadFile(filepath.Join(c.machineRoot(), "proc", "self", "mounts"))
	}
	if err != nil {
		return nil, nil, errors.New("Could not read the server's mount table: " + err.Error())
	}
	local, other := parseMounts(b)
	return local, other, nil
}

// parseMounts reads a mount table into the local file systems a machine
// image saves, once each, and the other mount points (pseudo, network and
// overlay file systems, and local ones mounted again elsewhere), whose
// contents it leaves out.
func parseMounts(b []byte) (local []agentprotocol.MachineMount, other []string) {
	all := []agentprotocol.MachineMount{}
	scanner := bufio.NewScanner(bytes.NewReader(b))
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		if len(f) < 3 {
			continue
		}
		m := agentprotocol.MachineMount{Device: unescapeMount(f[0]), Mountpoint: unescapeMount(f[1]), FSType: f[2]}
		pseudo := slices.ContainsFunc([]string{"/proc", "/sys", "/dev", "/run", "/var/lib/docker", "/var/lib/containerd", "/snap"}, func(p string) bool {
			return m.Mountpoint == p || strings.HasPrefix(m.Mountpoint, p+"/")
		})
		if !slices.Contains(localFilesystems, m.FSType) || pseudo {
			if m.Mountpoint != "/" {
				other = append(other, m.Mountpoint)
			}
			continue
		}
		all = append(all, m)
	}
	sort.SliceStable(all, func(i, j int) bool { return len(all[i].Mountpoint) < len(all[j].Mountpoint) })
	seen := map[string]bool{}
	local = []agentprotocol.MachineMount{}
	for _, m := range all {
		key := m.Device
		if m.FSType == "btrfs" {
			// Btrfs subvolumes share a device; keep each mount point.
			key += " " + m.Mountpoint
		}
		if seen[key] {
			other = append(other, m.Mountpoint)
			continue
		}
		seen[key] = true
		local = append(local, m)
	}
	sort.Slice(local, func(i, j int) bool { return local[i].Mountpoint < local[j].Mountpoint })
	slices.Sort(other)
	return local, slices.Compact(other)
}

// unescapeMount decodes the octal escapes of /proc/mounts (\040 is a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// resolveMachine finds what a machine source covers now: each local file
// system, or each device to image.
func (c *Client) resolveMachine(ctx context.Context, s agentprotocol.BackupSource) ([]backupUnit, []agentprotocol.BackupItem) {
	fail := func(reason string) ([]backupUnit, []agentprotocol.BackupItem) {
		return nil, []agentprotocol.BackupItem{{Source: s.Name, Kind: "machine", Target: "this server", Reason: reason}}
	}
	if !c.config.MachineBackups {
		return fail("Machine images are not enabled on this server. Restart the agent with -machine-backups (it reads every file on the server)")
	}
	if c.targetOS() != "linux" {
		return fail("Machine images need a Linux server; back up this server's files with path sources")
	}
	root := c.machineRoot()
	mounts, other, err := c.hostMounts()
	if err != nil {
		return fail(err.Error())
	}
	capture := &machineCapture{root: root, mounts: mounts, other: other}
	id := randomID()
	items := []agentprotocol.BackupItem{}
	if s.Mode == "block" {
		units := []backupUnit{{source: s, target: "disk layout", machine: capture, capture: id, part: "layout"}}
		items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: "machine", Target: "disk layout", Protected: true})
		for _, dev := range s.Devices {
			item := agentprotocol.BackupItem{Source: s.Name, Kind: "machine", Target: dev, Path: filepath.Join(root, dev)}
			info, err := os.Stat(item.Path)
			switch {
			case !strings.HasPrefix(dev, "/dev/") || path.Clean(dev) != dev:
				item.Reason = "Name a block device, such as /dev/vda"
			case err != nil:
				item.Reason = readable(item.Path)
			case info.Mode()&os.ModeDevice == 0:
				item.Reason = "Not a block device"
			default:
				if f, err := os.Open(item.Path); err != nil {
					item.Reason = "The agent may not read it; machine images need the agent to run as root"
				} else {
					f.Close()
				}
			}
			item.Protected = item.Reason == ""
			items = append(items, item)
			if item.Protected {
				units = append(units, backupUnit{source: s, target: dev, machine: capture, capture: id, part: "disk", device: dev})
			}
		}
		if len(units) == 1 {
			return nil, items
		}
		return units, items
	}
	if reason := readable(root); reason != "" {
		return fail(reason)
	}
	if !slices.ContainsFunc(mounts, func(m agentprotocol.MachineMount) bool { return m.Mountpoint == "/" }) {
		return fail("The server's root file system is not a local file system a machine image can save")
	}
	u := backupUnit{source: s, target: "every local file system", machine: capture, capture: id, part: "files", paths: []string{root}}
	for _, m := range mounts {
		seen := filepath.Join(root, m.Mountpoint)
		item := agentprotocol.BackupItem{Source: s.Name, Kind: "machine", Target: m.Mountpoint + " (" + m.FSType + ")", Path: seen, Reason: readable(seen)}
		item.Protected = item.Reason == ""
		items = append(items, item)
	}
	return []backupUnit{u}, items
}

// lsblkNode is a block device as lsblk -J -b lists it. Older lsblk prints
// numbers and booleans as strings.
type lsblkNode struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"`
	Size       flexInt     `json:"size"`
	Type       string      `json:"type"`
	FSType     string      `json:"fstype"`
	UUID       string      `json:"uuid"`
	Label      string      `json:"label"`
	Model      string      `json:"model"`
	Serial     string      `json:"serial"`
	RM         flexBool    `json:"rm"`
	PartN      flexInt     `json:"partn"`
	Mountpoint string      `json:"mountpoint"`
	Children   []lsblkNode `json:"children"`
}

type flexInt int64

func (n *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	*n = flexInt(v)
	return err
}

type flexBool bool

func (v *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	*v = flexBool(s == "true" || s == "1")
	return nil
}

func (c *Client) lsblk(ctx context.Context, run func(ctx context.Context, name string, args ...string) ([]byte, error), columns string) ([]lsblkNode, error) {
	b, err := run(ctx, "lsblk", "-J", "-b", "-o", columns+",PARTN")
	if err != nil {
		// lsblk before 2.33 has no PARTN; partition numbers then come from
		// the names.
		if b, err = run(ctx, "lsblk", "-J", "-b", "-o", columns); err != nil {
			return nil, errors.New("Could not list the disks: " + err.Error())
		}
	}
	var list struct {
		BlockDevices []lsblkNode `json:"blockdevices"`
	}
	if json.Unmarshal(b, &list) != nil {
		return nil, errors.New("Invalid disk list from lsblk")
	}
	for i := range list.BlockDevices {
		fillPaths(&list.BlockDevices[i])
	}
	return list.BlockDevices, nil
}

// fillPaths sets paths lsblk before 2.33 does not print, and partition
// numbers from names (vda2, nvme0n1p2).
func fillPaths(n *lsblkNode) {
	if n.Path == "" {
		n.Path = "/dev/" + n.Name
		if n.Type == "lvm" || n.Type == "crypt" {
			n.Path = "/dev/mapper/" + n.Name
		}
	}
	if n.Type == "part" && n.PartN == 0 {
		i := len(n.Name)
		for i > 0 && n.Name[i-1] >= '0' && n.Name[i-1] <= '9' {
			i--
		}
		v, _ := strconv.Atoi(n.Name[i:])
		n.PartN = flexInt(v)
	}
	for i := range n.Children {
		fillPaths(&n.Children[i])
	}
}

func physicalDisk(n lsblkNode) bool {
	return n.Type == "disk" && !strings.HasPrefix(n.Name, "zram") && !strings.HasPrefix(n.Name, "ram") && !strings.HasPrefix(n.Name, "loop")
}

// collectLayout records the server's disks, partition tables, LVM groups,
// boot mode and loader, and why a bare-metal restore could not rebuild
// them.
func (c *Client) collectLayout(ctx context.Context, spec agentprotocol.Backup, capture *machineCapture, id, mode string) agentprotocol.MachineManifest {
	root := capture.root
	m := agentprotocol.MachineManifest{Version: 1, Capture: id, Host: spec.Host, CapturedAt: time.Now().UTC().Format(time.RFC3339), Mode: mode,
		Root: treePath(root), Disks: []agentprotocol.MachineDisk{}, Mounts: capture.mounts, LVM: []agentprotocol.MachineVG{}, Unsupported: []string{}}
	read := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(root, p))
		return string(b)
	}
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(root, p)); return err == nil }
	m.Hostname = strings.TrimSpace(read("etc/hostname"))
	if m.Hostname == "" {
		m.Hostname = spec.Host
	}
	m.Fstab = read("etc/fstab")
	for _, line := range strings.Split(read("etc/os-release"), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			m.OS = strings.Trim(v, `"`)
		}
	}
	if b, err := c.hostSys(ctx, "uname", "-r"); err == nil {
		m.Kernel = strings.TrimSpace(string(b))
	}
	m.Boot = "bios"
	if exists("sys/firmware/efi") {
		m.Boot = "uefi"
	}
	switch {
	case exists("boot/grub/grub.cfg") || exists("boot/grub2/grub.cfg") || exists("boot/grub2/grubenv"):
		m.Loader = "grub"
	case exists("boot/efi/loader/loader.conf") || exists("boot/loader/loader.conf") || exists("efi/loader/loader.conf"):
		m.Loader = "systemd-boot"
	default:
		m.Loader = "unknown"
		m.Unsupported = append(m.Unsupported, "No GRUB or systemd-boot configuration was found, so the bootloader cannot be reinstalled")
	}
	if root == "/" {
		m.Identity = c.config.StateFile
	}
	mounted := map[string]agentprotocol.MachineMount{}
	for _, mt := range capture.mounts {
		mounted[mt.Device] = mt
		switch mt.FSType {
		case "btrfs", "zfs":
			m.Unsupported = append(m.Unsupported, fmt.Sprintf("%s is %s; bare-metal restores rebuild plain partitions and LVM only", mt.Mountpoint, mt.FSType))
		}
	}
	nodes, err := c.lsblk(ctx, c.hostSys, "NAME,PATH,SIZE,TYPE,FSTYPE,UUID,LABEL,MODEL,SERIAL,RM")
	if err != nil {
		m.Unsupported = append(m.Unsupported, err.Error())
		return m
	}
	lvs := map[string]agentprotocol.MachinePartition{}
	var walk func(n lsblkNode)
	part := func(n lsblkNode) agentprotocol.MachinePartition {
		p := agentprotocol.MachinePartition{Path: n.Path, Number: int(n.PartN), Size: int64(n.Size), FSType: n.FSType, UUID: n.UUID, Label: n.Label}
		if mt, ok := mounted[n.Path]; ok {
			p.Mountpoint = mt.Mountpoint
		}
		return p
	}
	walk = func(n lsblkNode) {
		switch {
		case strings.HasPrefix(n.Type, "raid"):
			m.Unsupported = append(m.Unsupported, n.Path+" is software RAID ("+n.Type+")")
		case n.Type == "crypt":
			m.Unsupported = append(m.Unsupported, n.Path+" is encrypted (LUKS)")
		case n.Type == "lvm":
			lvs[n.Name] = part(n)
		}
		if n.FSType == "zfs_member" {
			m.Unsupported = append(m.Unsupported, n.Path+" is part of a ZFS pool")
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	for _, n := range nodes {
		if !physicalDisk(n) {
			continue
		}
		d := agentprotocol.MachineDisk{Path: n.Path, Size: int64(n.Size), Model: strings.TrimSpace(n.Model), Serial: strings.TrimSpace(n.Serial), Partitions: []agentprotocol.MachinePartition{}}
		if b, err := c.hostSys(ctx, "sfdisk", "--dump", n.Path); err == nil {
			d.Dump = string(b)
			d.Table = "dos"
			if strings.Contains(d.Dump, "label: gpt") {
				d.Table = "gpt"
			}
		}
		for _, ch := range n.Children {
			if ch.Type == "part" {
				d.Partitions = append(d.Partitions, part(ch))
			}
			walk(ch)
		}
		if n.FSType != "" {
			// A file system or PV on the whole disk, without a table.
			p := part(n)
			p.Number = 0
			d.Partitions = append(d.Partitions, p)
		}
		m.Disks = append(m.Disks, d)
	}
	if b, err := c.hostSys(ctx, "pvs", "--reportformat", "json", "-o", "pv_name,pv_uuid,vg_name"); err == nil {
		var report struct {
			Report []struct {
				PV []struct {
					Name string `json:"pv_name"`
					UUID string `json:"pv_uuid"`
					VG   string `json:"vg_name"`
				} `json:"pv"`
			} `json:"report"`
		}
		if json.Unmarshal(b, &report) == nil && len(report.Report) > 0 {
			groups := map[string]*agentprotocol.MachineVG{}
			order := []string{}
			for _, pv := range report.Report[0].PV {
				if pv.VG == "" {
					continue
				}
				g, ok := groups[pv.VG]
				if !ok {
					g = &agentprotocol.MachineVG{Name: pv.VG, PVs: []agentprotocol.MachinePV{}, LVs: []agentprotocol.MachinePartition{}, Backup: read("etc/lvm/backup/" + pv.VG)}
					groups[pv.VG], order = g, append(order, pv.VG)
				}
				g.PVs = append(g.PVs, agentprotocol.MachinePV{Device: pv.Name, UUID: pv.UUID})
			}
			for _, name := range order {
				g := groups[name]
				prefix := strings.ReplaceAll(g.Name, "-", "--") + "-"
				for lvName, lv := range lvs {
					if strings.HasPrefix(lvName, prefix) {
						g.LVs = append(g.LVs, lv)
					}
				}
				sort.Slice(g.LVs, func(i, j int) bool { return g.LVs[i].Path < g.LVs[j].Path })
				if g.Backup == "" {
					m.Unsupported = append(m.Unsupported, "The LVM metadata backup /etc/lvm/backup/"+g.Name+" is missing; run vgcfgbackup on the server")
				}
				m.LVM = append(m.LVM, *g)
			}
		}
	}
	return m
}

// backupMachine saves a machine capture's part to every ready destination:
// its file systems with the layout manifest, the layout alone (block
// mode), or one device's image.
func (c *Client) backupMachine(ctx context.Context, restic string, spec agentprotocol.Backup, u backupUnit, ready []readyDestination, out io.Writer) []agentprotocol.BackupSnapshot {
	failed := func(msg string) []agentprotocol.BackupSnapshot {
		fmt.Fprintf(out, "  %s\n", msg)
		list := make([]agentprotocol.BackupSnapshot, len(ready))
		for i := range list {
			list[i] = agentprotocol.BackupSnapshot{Source: u.source.Name, Target: u.target, Status: "failed", Error: msg}
		}
		return list
	}
	root := u.machine.root
	if u.part == "disk" {
		return c.backupDevice(ctx, restic, spec, u, ready, out)
	}
	dir, err := c.stageDir(spec.Policy, u.source.Name)
	if err != nil {
		return failed("Could not prepare the capture: " + err.Error())
	}
	fmt.Fprintf(out, "Recording the disk layout of %s.\n", spec.Host)
	m := c.collectLayout(ctx, spec, u.machine, u.capture, map[string]string{"layout": "block", "files": "filesystem"}[u.part])
	if u.part == "layout" {
		m.Images = map[string]string{}
		for _, dev := range u.source.Devices {
			m.Images[dev] = "/" + diskFilename(dev)
		}
	}
	for _, reason := range m.Unsupported {
		fmt.Fprintf(out, "  Bare-metal restore will not be possible: %s. Files still restore one by one.\n", reason)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	manifest := filepath.Join(dir, "machine.json")
	if err = os.WriteFile(manifest, b, 0o600); err != nil {
		return failed("Could not write the machine's manifest: " + err.Error())
	}
	paths := slices.Clone(u.paths)
	covered := false
	for _, p := range paths {
		if _, ok := under(hostKey(dir), hostKey(p)); ok {
			covered = true
		}
	}
	if !covered {
		paths = append(paths, dir)
	}
	snapshots := []agentprotocol.BackupSnapshot{}
	for _, r := range ready {
		fmt.Fprintf(out, "Saving %s of %s to %s.\n", u.target, spec.Host, r.dest.Name)
		args := append(snapshotArgs(spec, u), "--tag", agentprotocol.TagManifest+treePath(manifest), "--exclude-caches")
		if u.part == "files" {
			args = append(args, "--exclude", filepath.Join(filepath.Dir(c.config.StateFile), "restic-cache"))
			// The mount points of other file systems stay, empty.
			for _, mp := range u.machine.other {
				args = append(args, "--exclude", path.Join(treePath(root), mp)+"/*")
			}
			for _, e := range machineExcludes {
				args = append(args, "--exclude", path.Join(treePath(root), e))
			}
			for _, e := range spec.Excludes {
				args = append(args, "--exclude", e)
			}
		}
		s := runRestic(ctx, restic, r.env, append(append(args, "--"), paths...), nil, out)
		s.Source, s.Target = u.source.Name, u.target
		snapshots = append(snapshots, s)
	}
	return snapshots
}

func diskFilename(dev string) string {
	return safeName(strings.TrimPrefix(strings.ReplaceAll(strings.TrimPrefix(dev, "/dev/"), "/", "-"), "-")) + ".img"
}

// backupDevice streams one device into every ready destination, through an
// LVM snapshot when the source asks, which is always removed.
func (c *Client) backupDevice(ctx context.Context, restic string, spec agentprotocol.Backup, u backupUnit, ready []readyDestination, out io.Writer) []agentprotocol.BackupSnapshot {
	root := u.machine.root
	device := filepath.Join(root, u.device)
	cleanup := func() {}
	failure := ""
	if u.source.Snapshot == "lvm" {
		b, err := c.hostSys(ctx, "lvs", "--noheadings", "-o", "vg_name,lv_name", u.device)
		f := strings.Fields(string(b))
		if err != nil || len(f) != 2 {
			failure = u.device + " is not an LVM logical volume, so it cannot be snapshotted; choose no snapshot or filesystem mode"
		} else {
			snap := "wmi-snap-" + u.capture
			fmt.Fprintf(out, "Taking an LVM snapshot of %s.\n", u.device)
			if _, err := c.hostSys(ctx, "lvcreate", "-s", "-n", snap, "-l", "10%ORIGIN", f[0]+"/"+f[1]); err != nil {
				failure = "Could not snapshot " + u.device + ": " + err.Error()
			} else {
				device = filepath.Join(root, "dev", f[0], snap)
				cleanup = func() {
					if _, err := c.hostSys(context.WithoutCancel(ctx), "lvremove", "-f", f[0]+"/"+snap); err != nil {
						fmt.Fprintf(out, "  Could not remove the LVM snapshot %s/%s: %v. Remove it with lvremove.\n", f[0], snap, err)
					} else {
						fmt.Fprintf(out, "Removed the LVM snapshot of %s.\n", u.device)
					}
				}
			}
		}
	} else {
		fmt.Fprintf(out, "Imaging %s while it is in use: the image is crash-consistent.\n", u.device)
	}
	defer cleanup()
	name := diskFilename(u.device)
	fmt.Fprintf(out, "Saving %s as %s.\n", u.device, name)
	args := append(snapshotArgs(spec, u), "--stdin", "--stdin-filename", name)
	return c.streamSnapshots(ctx, restic, ready, args, u, out, func(ctx context.Context, w io.Writer) string {
		if failure != "" {
			return failure
		}
		f, err := os.Open(device)
		if err != nil {
			return "Could not read " + u.device + ": " + err.Error()
		}
		defer f.Close()
		if _, err = io.Copy(w, f); err != nil {
			return "Reading " + u.device + " stopped: " + err.Error() + "; nothing was saved"
		}
		return ""
	})
}
