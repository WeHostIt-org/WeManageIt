package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// defaultRecoveryTarget is where a bare-metal restore mounts the rebuilt
// disks.
const defaultRecoveryTarget = "/mnt/wmi-target"

// recoveryTarget is where this restore mounts the disks; tests move it.
func (c *Client) recoveryTarget() string {
	if c.recoveryDir != "" {
		return c.recoveryDir
	}
	return defaultRecoveryTarget
}

// partitionPath names partition n of disk: vda1, but nvme0n1p1.
func partitionPath(disk string, n int) string {
	if last := disk[len(disk)-1]; last >= '0' && last <= '9' {
		return fmt.Sprintf("%sp%d", disk, n)
	}
	return fmt.Sprintf("%s%d", disk, n)
}

// rewriteDump moves an sfdisk dump from its disk to target: the device
// line and partition names change, and the last usable sector is left for
// sfdisk to work out on the new disk.
func rewriteDump(dump string, d agentprotocol.MachineDisk, target string) string {
	lines := []string{}
	for _, line := range strings.Split(dump, "\n") {
		switch {
		case strings.HasPrefix(line, "device:"):
			line = "device: " + target
		case strings.HasPrefix(line, "last-lba:"):
			continue
		default:
			for _, p := range d.Partitions {
				if p.Number > 0 && strings.HasPrefix(line, p.Path+" ") {
					line = partitionPath(target, p.Number) + line[len(p.Path):]
				}
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// mkfsCommand recreates a file system with its UUID and label, so fstab
// and the bootloader find it.
func mkfsCommand(fstype, dev, uuid, label string) ([]string, error) {
	with := func(args []string, flag, v string) []string {
		if v != "" {
			return append(args, flag, v)
		}
		return args
	}
	var args []string
	switch fstype {
	case "ext2", "ext3", "ext4":
		args = with([]string{"mkfs." + fstype, "-F", "-q"}, "-U", uuid)
		args = with(args, "-L", label)
	case "xfs":
		args = []string{"mkfs.xfs", "-f", "-q"}
		if uuid != "" {
			args = append(args, "-m", "uuid="+uuid)
		}
		args = with(args, "-L", label)
	case "vfat":
		args = with([]string{"mkfs.vfat"}, "-i", strings.ReplaceAll(uuid, "-", ""))
		args = with(args, "-n", label)
	case "swap":
		args = with([]string{"mkswap"}, "-U", uuid)
		args = with(args, "-L", label)
	default:
		return nil, fmt.Errorf("%s on %s cannot be recreated", fstype, dev)
	}
	return append(args, dev), nil
}

// skipFormat says whether a partition needs no file system made: none,
// or an LVM physical volume (recreated with its group).
func skipFormat(fstype string) bool { return fstype == "" || fstype == "LVM2_member" }

// recoveryDisks lists the disks this server sees, with what is mounted
// from them.
func (c *Client) recoveryDisks(ctx context.Context) ([]agentprotocol.RecoveryDisk, error) {
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return c.sys(ctx, nil, name, args...)
	}
	nodes, err := c.lsblk(ctx, run, "NAME,PATH,SIZE,TYPE,MODEL,SERIAL,RM,MOUNTPOINT")
	if err != nil {
		return nil, err
	}
	disks := []agentprotocol.RecoveryDisk{}
	var mounted func(n lsblkNode, d *agentprotocol.RecoveryDisk)
	mounted = func(n lsblkNode, d *agentprotocol.RecoveryDisk) {
		if n.Mountpoint != "" {
			d.Mounted = append(d.Mounted, n.Path+" on "+n.Mountpoint)
		}
		for _, ch := range n.Children {
			if ch.Type == "part" {
				d.Partitions = append(d.Partitions, ch.Path)
			}
			mounted(ch, d)
		}
	}
	for _, n := range nodes {
		if !physicalDisk(n) {
			continue
		}
		d := agentprotocol.RecoveryDisk{Path: n.Path, Size: int64(n.Size), Model: strings.TrimSpace(n.Model), Serial: strings.TrimSpace(n.Serial), Removable: bool(n.RM), Partitions: []string{}, Mounted: []string{}}
		mounted(n, &d)
		disks = append(disks, d)
	}
	return disks, nil
}

// machineRestorer carries one bare-metal restore.
type machineRestorer struct {
	c      *Client
	r      *agentprotocol.BackupMachineRestore
	m      agentprotocol.MachineManifest
	restic string
	env    []string
	out    *redactor
	res    *agentprotocol.BackupMachineRestoreResult
	// devices maps original partition and LV paths to the rebuilt ones.
	devices map[string]string
	disks   map[string]agentprotocol.MachineDisk
}

func (c *Client) machineRestore(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 || spec.MachineRestore == nil {
		return errors.New("Invalid machine restore")
	}
	r, d := spec.MachineRestore, spec.Destinations[0]
	out := newRedactor(raw, destinationSecrets(d))
	res := &agentprotocol.BackupMachineRestoreResult{Status: "failed", Steps: []string{}}
	start := time.Now()
	mr := &machineRestorer{c: c, r: r, out: out, res: res, devices: map[string]string{}, disks: map[string]agentprotocol.MachineDisk{}}
	finish := func(msg string) error {
		if msg != "" {
			res.Status, res.Error = "failed", msg
			fmt.Fprintf(out, "Not restored: %s\n", msg)
		}
		res.Seconds = time.Since(start).Seconds()
		out.Flush()
		res.Error = out.redact(res.Error)
		return resultLine(raw, res)
	}
	if !c.config.Recovery {
		return finish("Bare-metal restores run only in a recovery environment: boot the machine from recovery media, which starts the agent with -recovery")
	}
	if c.targetOS() != "linux" {
		return finish("Bare-metal restores need a Linux recovery environment")
	}
	if !snapshotPattern.MatchString(r.Snapshot) || r.Snapshot == "latest" || !strings.HasPrefix(r.Manifest, "/") || path.Clean(r.Manifest) != r.Manifest {
		return finish("Choose the machine's snapshot by its ID, with its manifest")
	}
	var err error
	if mr.restic, err = c.resticBinary(); err != nil {
		return finish(err.Error())
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		return finish(err.Error())
	}
	mr.env = env
	if err = readManifest(ctx, mr.restic, env, r.Snapshot, r.Manifest, &mr.m); err != nil {
		return finish(err.Error())
	}
	for _, disk := range mr.m.Disks {
		mr.disks[disk.Path] = disk
	}
	plan, err := mr.makePlan(ctx)
	if err != nil {
		return finish(err.Error())
	}
	res.Plan = plan
	for _, w := range plan.Warnings {
		fmt.Fprintf(out, "  Note: %s\n", w)
	}
	for _, x := range plan.Conflicts {
		fmt.Fprintf(out, "  Cannot restore: %s\n", x)
	}
	if r.DryRun {
		res.Status = "planned"
		fmt.Fprintf(out, "Planned the restore of %s (%s) onto %d disks: %d steps.\n", mr.m.Hostname, mr.m.Mode, len(plan.Mapping), len(plan.Steps))
		return finish("")
	}
	if len(plan.Conflicts) > 0 {
		return finish(fmt.Sprintf("%d problems: %s", len(plan.Conflicts), plan.Conflicts[0]))
	}
	if mr.m.Mode == "block" {
		err = mr.writeImages(ctx)
	} else {
		err = mr.rebuild(ctx)
	}
	if err != nil {
		return finish(err.Error())
	}
	res.Status = "restored"
	fmt.Fprintf(out, "Restored %s. Remove the recovery media and restart the machine from its disk.\n", mr.m.Hostname)
	return finish("")
}

// makePlan checks the mapping against the disks here and lists every step,
// changing nothing.
func (mr *machineRestorer) makePlan(ctx context.Context) (*agentprotocol.MachineRestorePlan, error) {
	m, r := mr.m, mr.r
	p := &agentprotocol.MachineRestorePlan{Hostname: m.Hostname, Mode: m.Mode, Boot: m.Boot, Erase: []agentprotocol.RecoveryDisk{}, Mapping: []agentprotocol.MachineMapped{}, Steps: []string{}, Conflicts: append([]string{}, m.Unsupported...), Warnings: []string{}}
	if m.Mode == "block" {
		p.Conflicts = []string{}
	}
	here, err := mr.c.recoveryDisks(ctx)
	if err != nil {
		return nil, err
	}
	found := map[string]agentprotocol.RecoveryDisk{}
	for _, d := range here {
		found[d.Path] = d
	}
	used := map[string]string{}
	originals := slices.Sorted(func(yield func(string) bool) {
		for k := range r.Disks {
			if !yield(k) {
				return
			}
		}
	})
	if len(originals) == 0 {
		p.Conflicts = append(p.Conflicts, "Map at least one of the machine's disks to a disk here")
	}
	for _, orig := range originals {
		target := r.Disks[orig]
		disk, known := mr.disks[orig]
		t, ok := found[target]
		switch {
		case !known:
			p.Conflicts = append(p.Conflicts, orig+" is not one of the machine's disks")
		case !ok:
			p.Conflicts = append(p.Conflicts, target+" is not a disk on this server")
		case used[target] != "":
			p.Conflicts = append(p.Conflicts, fmt.Sprintf("%s and %s are both mapped to %s", used[target], orig, target))
		case t.Size < disk.Size:
			p.Conflicts = append(p.Conflicts, fmt.Sprintf("%s (%s) is smaller than %s was (%s)", target, size(t.Size), orig, size(disk.Size)))
		case len(t.Mounted) > 0:
			p.Conflicts = append(p.Conflicts, fmt.Sprintf("%s is in use here (%s); the recovery environment cannot erase a disk it uses", target, strings.Join(t.Mounted, ", ")))
		}
		used[target] = orig
		if ok && known {
			p.Erase = append(p.Erase, t)
			p.Mapping = append(p.Mapping, agentprotocol.MachineMapped{Original: orig, Size: disk.Size, Target: target})
			for _, part := range disk.Partitions {
				if part.Number > 0 {
					mr.devices[part.Path] = partitionPath(target, part.Number)
				} else {
					mr.devices[part.Path] = target
				}
			}
		}
	}
	if m.Mode == "block" {
		for _, mp := range p.Mapping {
			if r.Images[mp.Original] == "" {
				p.Conflicts = append(p.Conflicts, "There is no image of "+mp.Original+" in this capture")
			}
			p.Steps = append(p.Steps, fmt.Sprintf("Erase %s and write the image of %s onto it", mp.Target, mp.Original))
		}
		mr.digest(p)
		return p, nil
	}
	for _, mp := range p.Mapping {
		disk := mr.disks[mp.Original]
		if disk.Dump == "" {
			p.Steps = append(p.Steps, fmt.Sprintf("Erase %s (%s had no partition table)", mp.Target, mp.Original))
		} else {
			p.Steps = append(p.Steps, fmt.Sprintf("Erase %s and write the %s partition table of %s", mp.Target, strings.ToUpper(disk.Table), mp.Original))
		}
	}
	for _, vg := range m.LVM {
		mapped := 0
		for _, pv := range vg.PVs {
			if mr.devices[pv.Device] != "" {
				mapped++
			}
		}
		switch {
		case mapped == 0:
			continue
		case mapped < len(vg.PVs):
			p.Conflicts = append(p.Conflicts, "The volume group "+vg.Name+" spans disks that are not all mapped")
			continue
		}
		p.Steps = append(p.Steps, fmt.Sprintf("Recreate the LVM volume group %s with its %d logical volumes", vg.Name, len(vg.LVs)))
		for _, lv := range vg.LVs {
			mr.devices[lv.Path] = lv.Path
		}
	}
	formats := mr.formats()
	for _, f := range formats {
		if _, err := mkfsCommand(f.FSType, f.Path, f.UUID, f.Label); err != nil {
			p.Conflicts = append(p.Conflicts, err.Error())
			continue
		}
		p.Steps = append(p.Steps, fmt.Sprintf("Make %s on %s with UUID %s", f.FSType, mr.devices[f.Path], f.UUID))
	}
	root := false
	for _, mt := range m.Mounts {
		if mr.devices[mt.Device] == "" {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s (%s) is on a disk that is not mapped; it is not restored", mt.Mountpoint, mt.Device))
			continue
		}
		root = root || mt.Mountpoint == "/"
	}
	if !root {
		p.Conflicts = append(p.Conflicts, "The root file system is not on the mapped disks")
	}
	p.Steps = append(p.Steps, "Mount the new file systems under "+mr.c.recoveryTarget(), "Restore every file system from the snapshot", "Recreate /proc, /sys, /dev, /run and /tmp")
	if r.NewIdentity && m.Identity != "" {
		p.Steps = append(p.Steps, "Remove the agent identity, so the machine enrols as a new server")
	} else if m.Identity != "" {
		p.Warnings = append(p.Warnings, "The agent identity is restored: the machine reconnects as the same server. Choose a new identity when the original machine still runs")
	}
	switch m.Loader {
	case "grub":
		p.Steps = append(p.Steps, fmt.Sprintf("Install GRUB for %s and write its configuration", strings.ToUpper(m.Boot)))
	case "systemd-boot":
		p.Steps = append(p.Steps, "Install systemd-boot")
	}
	p.Steps = append(p.Steps, "Regenerate the initramfs", "Unmount the file systems")
	mr.digest(p)
	return p, nil
}

func (mr *machineRestorer) digest(p *agentprotocol.MachineRestorePlan) {
	b, _ := json.Marshal(p)
	spec, _ := json.Marshal(mr.r)
	sum := sha256.Sum256(append(append(b, '\n'), spec...))
	p.Digest = hex.EncodeToString(sum[:])
}

// formats are the partitions and logical volumes that get a file system.
func (mr *machineRestorer) formats() []agentprotocol.MachinePartition {
	list := []agentprotocol.MachinePartition{}
	for _, d := range mr.m.Disks {
		for _, p := range d.Partitions {
			if mr.devices[p.Path] != "" && !skipFormat(p.FSType) {
				list = append(list, p)
			}
		}
	}
	for _, vg := range mr.m.LVM {
		for _, lv := range vg.LVs {
			if mr.devices[lv.Path] != "" && !skipFormat(lv.FSType) {
				list = append(list, lv)
			}
		}
	}
	return list
}

func (mr *machineRestorer) run(ctx context.Context, what string, stdin io.Reader, name string, args ...string) error {
	mr.res.Steps = append(mr.res.Steps, what)
	fmt.Fprintf(mr.out, "%s\n", what)
	if _, err := mr.c.sys(ctx, stdin, name, args...); err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	return nil
}

// rebuild partitions, formats and mounts the disks, restores the files and
// reinstalls the bootloader. File systems are always unmounted afterwards.
func (mr *machineRestorer) rebuild(ctx context.Context) (err error) {
	m, r := mr.m, mr.r
	for _, mp := range mr.res.Plan.Mapping {
		disk := mr.disks[mp.Original]
		if err := mr.run(ctx, "Erasing "+mp.Target, nil, "wipefs", "-a", mp.Target); err != nil {
			return err
		}
		if disk.Dump != "" {
			if err := mr.run(ctx, "Writing the partition table of "+mp.Original+" to "+mp.Target, strings.NewReader(rewriteDump(disk.Dump, disk, mp.Target)), "sfdisk", "--no-reread", mp.Target); err != nil {
				return err
			}
		}
		_, _ = mr.c.sys(ctx, nil, "partprobe", mp.Target)
	}
	_, _ = mr.c.sys(ctx, nil, "udevadm", "settle")
	work, err := os.MkdirTemp("", "wmi-recovery-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	for _, vg := range m.LVM {
		if len(vg.PVs) == 0 || mr.devices[vg.PVs[0].Device] == "" {
			continue
		}
		file := filepath.Join(work, vg.Name+".vg")
		if err := os.WriteFile(file, []byte(vg.Backup), 0o600); err != nil {
			return err
		}
		for _, pv := range vg.PVs {
			if err := mr.run(ctx, "Recreating the LVM physical volume "+pv.UUID+" on "+mr.devices[pv.Device], nil, "pvcreate", "-ff", "-y", "--uuid", pv.UUID, "--restorefile", file, mr.devices[pv.Device]); err != nil {
				return err
			}
		}
		if err := mr.run(ctx, "Restoring the volume group "+vg.Name, nil, "vgcfgrestore", "-f", file, vg.Name); err != nil {
			return err
		}
		if err := mr.run(ctx, "Activating "+vg.Name, nil, "vgchange", "-ay", vg.Name); err != nil {
			return err
		}
	}
	for _, f := range mr.formats() {
		args, _ := mkfsCommand(f.FSType, mr.devices[f.Path], f.UUID, f.Label)
		if err := mr.run(ctx, fmt.Sprintf("Making %s on %s", f.FSType, mr.devices[f.Path]), nil, args[0], args[1:]...); err != nil {
			return err
		}
	}
	// Mount in mount-point order; unmount everything at the end.
	mounts := []agentprotocol.MachineMount{}
	for _, mt := range m.Mounts {
		if mr.devices[mt.Device] != "" {
			mounts = append(mounts, mt)
		}
	}
	sort.Slice(mounts, func(i, j int) bool {
		return strings.Count(strings.TrimSuffix(mounts[i].Mountpoint, "/"), "/") < strings.Count(strings.TrimSuffix(mounts[j].Mountpoint, "/"), "/")
	})
	if err := os.MkdirAll(mr.c.recoveryTarget(), 0o755); err != nil {
		return err
	}
	defer func() {
		if _, e := mr.c.sys(context.WithoutCancel(ctx), nil, "umount", "-R", mr.c.recoveryTarget()); e != nil {
			fmt.Fprintf(mr.out, "Could not unmount %s: %v\n", mr.c.recoveryTarget(), e)
		} else {
			mr.res.Steps = append(mr.res.Steps, "Unmounted the file systems")
			fmt.Fprintf(mr.out, "Unmounted the file systems.\n")
		}
	}()
	for _, mt := range mounts {
		dir := filepath.Join(mr.c.recoveryTarget(), mt.Mountpoint)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := mr.run(ctx, "Mounting "+mt.Mountpoint, nil, "mount", "-t", mt.FSType, mr.devices[mt.Device], dir); err != nil {
			return err
		}
	}
	from := r.Snapshot
	if m.Root != "/" {
		from += ":" + m.Root
	}
	mr.res.Steps = append(mr.res.Steps, "Restoring the file systems")
	fmt.Fprintf(mr.out, "Restoring the file systems from %s.\n", shortID(r.Snapshot))
	plan := &agentprotocol.BackupRestorePlan{Items: []agentprotocol.BackupPlanItem{}}
	files, bytes, _, problems, err := runRestore(ctx, mr.restic, mr.env, []string{"restore", from, "--json", "-vv", "--target", mr.c.recoveryTarget()}, mr.c.recoveryTarget(), mr.c.recoveryTarget(), plan, sha256.New(), io.Discard)
	if err != nil {
		return fmt.Errorf("Could not restore the file systems: %v", err)
	}
	fmt.Fprintf(mr.out, "  %d files, %s.\n", files, size(bytes))
	if len(problems) > 0 {
		return fmt.Errorf("%d items were not restored completely, such as %s", len(problems), problems[0])
	}
	for _, dir := range []struct {
		name string
		mode fs.FileMode
	}{{"proc", 0o555}, {"sys", 0o555}, {"dev", 0o755}, {"run", 0o755}, {"tmp", os.ModeSticky | 0o777}, {"var/tmp", os.ModeSticky | 0o777}} {
		// The restored system may hold a link here (var/tmp to /tmp, or to
		// anywhere): a link is left as it is, never followed to change
		// what it points at.
		p := filepath.Join(mr.c.recoveryTarget(), dir.name)
		if !insideWithoutLinks(mr.c.recoveryTarget(), filepath.Dir(p)) {
			continue
		}
		if info, err := os.Lstat(p); err == nil && !info.IsDir() {
			continue
		}
		if err := os.MkdirAll(p, dir.mode); err == nil {
			_ = makeDirWritableMode(p, dir.mode)
		}
	}
	if r.NewIdentity && m.Identity != "" {
		if err := os.Remove(filepath.Join(mr.c.recoveryTarget(), m.Identity)); err == nil || errors.Is(err, fs.ErrNotExist) {
			mr.res.Steps = append(mr.res.Steps, "Removed the agent identity")
			fmt.Fprintf(mr.out, "Removed the agent identity; the machine enrols as a new server.\n")
		}
	}
	for _, d := range []string{"dev", "proc", "sys", "run"} {
		if err := mr.run(ctx, "Binding /"+d+" into the restored system", nil, "mount", "--rbind", "/"+d, filepath.Join(mr.c.recoveryTarget(), d)); err != nil {
			return err
		}
	}
	esp := ""
	for _, mt := range mounts {
		if mt.FSType == "vfat" {
			esp = mt.Mountpoint
		}
	}
	disk := ""
	for _, mt := range mounts {
		if mt.Mountpoint == "/boot" || (mt.Mountpoint == "/" && disk == "") {
			for _, mp := range mr.res.Plan.Mapping {
				if strings.HasPrefix(mr.devices[mt.Device], mp.Target) {
					disk = mp.Target
				}
			}
		}
	}
	if disk == "" && len(mr.res.Plan.Mapping) > 0 {
		disk = mr.res.Plan.Mapping[0].Target
	}
	efi := "x86_64-efi"
	if runtime.GOARCH == "arm64" {
		efi = "arm64-efi"
	}
	vars := []string{"BOOT=" + m.Boot, "LOADER=" + m.Loader, "ESP=" + esp, "DISK=" + disk, "EFI_TARGET=" + efi}
	return mr.run(ctx, "Installing the bootloader and regenerating the initramfs", strings.NewReader(bootScript), "chroot", append(append([]string{mr.c.recoveryTarget(), "/usr/bin/env"}, vars...), "/bin/sh", "-s")...)
}

// bootScript reinstalls the bootloader and initramfs inside the restored
// system.
const bootScript = `set -e
if [ "$BOOT" = uefi ] && [ -d /sys/firmware/efi ] && ! grep -q efivarfs /proc/mounts; then
	mount -t efivarfs efivarfs /sys/firmware/efi/efivars 2>/dev/null || true
fi
case "$LOADER" in
grub)
	install=grub-install
	command -v grub-install >/dev/null 2>&1 || install=grub2-install
	if [ "$BOOT" = uefi ]; then
		"$install" --target="$EFI_TARGET" --efi-directory="$ESP" --recheck
	else
		"$install" --recheck "$DISK"
	fi
	if command -v update-grub >/dev/null 2>&1; then update-grub
	elif [ -d /boot/grub2 ]; then grub2-mkconfig -o /boot/grub2/grub.cfg
	else grub-mkconfig -o /boot/grub/grub.cfg; fi
	;;
systemd-boot)
	bootctl install
	;;
esac
if command -v update-initramfs >/dev/null 2>&1; then update-initramfs -u -k all
elif command -v dracut >/dev/null 2>&1; then dracut --regenerate-all -f
elif command -v mkinitcpio >/dev/null 2>&1; then mkinitcpio -P
fi
`

// writeImages writes block mode's images back onto their disks.
func (mr *machineRestorer) writeImages(ctx context.Context) error {
	for _, mp := range mr.res.Plan.Mapping {
		snap := mr.r.Images[mp.Original]
		what := fmt.Sprintf("Writing the image of %s onto %s", mp.Original, mp.Target)
		mr.res.Steps = append(mr.res.Steps, what)
		fmt.Fprintf(mr.out, "%s.\n", what)
		f, err := os.OpenFile(mp.Target, os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("Could not open %s: %v", mp.Target, err)
		}
		err = resticDump(ctx, mr.restic, mr.env, snap, "/"+diskFilename(mp.Original), f)
		if err == nil {
			err = f.Sync()
		}
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %v", what, err)
		}
		_, _ = mr.c.sys(ctx, nil, "partprobe", mp.Target)
	}
	return nil
}

// machineTest restores a machine image's /boot and /etc into a private
// directory and checks it could boot: a kernel and initramfs, the
// bootloader's configuration, fstab's UUIDs among the recorded file
// systems, and a layout a bare-metal restore can rebuild. The directory is
// removed afterwards.
func (c *Client) machineTest(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 || spec.MachineRestore == nil {
		return errors.New("Invalid machine test")
	}
	r, d := spec.MachineRestore, spec.Destinations[0]
	out := newRedactor(raw, destinationSecrets(d))
	res := &agentprotocol.BackupMachineRestoreResult{Status: "failed", Steps: []string{}, Problems: []string{}}
	start := time.Now()
	dir := ""
	finish := func(msg string) error {
		if dir != "" {
			if err := removeRestored(dir); err != nil {
				fmt.Fprintf(out, "Could not remove %s: %v\n", dir, err)
			}
		}
		if msg != "" {
			res.Status, res.Error = "failed", msg
			fmt.Fprintf(out, "Machine test failed: %s\n", msg)
		}
		res.Seconds = time.Since(start).Seconds()
		out.Flush()
		res.Error = out.redact(res.Error)
		return resultLine(raw, res)
	}
	if !snapshotPattern.MatchString(r.Snapshot) || r.Snapshot == "latest" {
		return finish("Choose the machine's snapshot by its ID")
	}
	restic, err := c.resticBinary()
	if err != nil {
		return finish(err.Error())
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		return finish(err.Error())
	}
	var m agentprotocol.MachineManifest
	if err = readManifest(ctx, restic, env, r.Snapshot, r.Manifest, &m); err != nil {
		return finish(err.Error())
	}
	if m.Mode == "block" {
		return finish("A block image is tested by restoring it onto a disk; use a virtual machine, or the hypervisor's verification")
	}
	if dir, err = os.MkdirTemp(filepath.Dir(c.config.StateFile), "machine-test-"); err != nil {
		dir = ""
		return finish("Could not make a temporary directory: " + err.Error())
	}
	from := r.Snapshot
	if m.Root != "/" {
		from += ":" + m.Root
	}
	fmt.Fprintf(out, "Restoring /boot and /etc of %s from %s.\n", m.Hostname, shortID(r.Snapshot))
	res.Steps = append(res.Steps, "Restored /boot and /etc into a private directory")
	plan := &agentprotocol.BackupRestorePlan{Items: []agentprotocol.BackupPlanItem{}}
	if _, _, _, _, err = runRestore(ctx, restic, env, []string{"restore", from, "--json", "-vv", "--target", dir, "--include", "/boot", "--include", "/etc"}, dir, dir, plan, sha256.New(), io.Discard); err != nil {
		return finish("Could not restore /boot and /etc: " + err.Error())
	}
	res.Problems = bootProblems(dir, m)
	for _, p := range res.Problems {
		fmt.Fprintf(out, "  Problem: %s\n", p)
	}
	if len(res.Problems) > 0 {
		return finish(fmt.Sprintf("%d problems, such as: %s", len(res.Problems), res.Problems[0]))
	}
	res.Status = "passed"
	fmt.Fprintf(out, "Machine test passed: the image has a kernel, an initramfs, its bootloader configuration and file systems matching fstab.\n")
	return finish("")
}

// bootProblems checks a restored /boot and /etc against the manifest.
func bootProblems(dir string, m agentprotocol.MachineManifest) []string {
	problems := slices.Clone(m.Unsupported)
	glob := func(patterns ...string) bool {
		for _, p := range patterns {
			if found, _ := filepath.Glob(filepath.Join(dir, p)); len(found) > 0 {
				return true
			}
		}
		return false
	}
	if !glob("boot/vmlinuz*", "boot/Image*", "boot/kernel*", "boot/*/vmlinuz*", "boot/efi/*/*/linux") {
		problems = append(problems, "No kernel under /boot")
	}
	if !glob("boot/initrd*", "boot/initramfs*", "boot/*/initrd*", "boot/efi/*/*/initrd") {
		problems = append(problems, "No initramfs under /boot")
	}
	switch m.Loader {
	case "grub":
		if !glob("boot/grub/grub.cfg", "boot/grub2/grub.cfg", "boot/grub2/grubenv", "boot/efi/EFI/*/grub.cfg") {
			problems = append(problems, "No GRUB configuration under /boot")
		}
	case "systemd-boot":
		if !glob("boot/loader/loader.conf", "boot/efi/loader/loader.conf", "efi/loader/loader.conf") {
			problems = append(problems, "No systemd-boot configuration")
		}
	}
	fstab, err := os.ReadFile(filepath.Join(dir, "etc", "fstab"))
	if err != nil {
		return append(problems, "No /etc/fstab")
	}
	uuids := map[string]bool{}
	for _, d := range m.Disks {
		for _, p := range d.Partitions {
			uuids[strings.ToLower(p.UUID)] = true
		}
	}
	for _, vg := range m.LVM {
		for _, lv := range vg.LVs {
			uuids[strings.ToLower(lv.UUID)] = true
		}
	}
	for _, line := range strings.Split(string(fstab), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if u, ok := strings.CutPrefix(f[0], "UUID="); ok && !uuids[strings.ToLower(strings.Trim(u, `"`))] {
			problems = append(problems, fmt.Sprintf("fstab mounts %s from UUID %s, which is not one of the recorded file systems", f[1], u))
		}
	}
	return problems
}
