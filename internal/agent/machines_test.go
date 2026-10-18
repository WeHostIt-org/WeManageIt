package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

const testMounts = `/dev/mapper/vg0-root / ext4 rw,relatime 0 0
/dev/vda2 /boot ext4 rw 0 0
/dev/vda1 /boot/efi vfat rw 0 0
proc /proc proc rw 0 0
tmpfs /run tmpfs rw 0 0
nfs.example:/share /mnt/share nfs4 rw 0 0
/dev/mapper/vg0-root /var/lib/docker/volumes ext4 rw 0 0
/dev/vda2 /srv/boot\040copy ext4 rw 0 0
`

const testDump = `label: gpt
label-id: 11111111-2222-3333-4444-555555555555
device: /dev/vda
unit: sectors
first-lba: 2048
last-lba: 41943006
sector-size: 512

/dev/vda1 : start=2048, size=1048576, type=C12A7328-F81F-11D2-BA4B-00A0C93EC93B, uuid=AAA
/dev/vda2 : start=1050624, size=2097152, type=0FC63DAF-8483-4772-8E79-3D69D8477DE4, uuid=BBB
/dev/vda3 : start=3147776, size=38795230, type=E6D6D379-F507-44C2-A23C-238F2A3DF928, uuid=CCC
`

const serverDisks = `{"blockdevices":[
 {"name":"vda","path":"/dev/vda","size":21474836480,"type":"disk","fstype":null,"model":"QEMU HARDDISK","serial":"S1","rm":false,"children":[
  {"name":"vda1","path":"/dev/vda1","size":536870912,"type":"part","fstype":"vfat","uuid":"ABCD-1234","label":"EFI","partn":1},
  {"name":"vda2","path":"/dev/vda2","size":1073741824,"type":"part","fstype":"ext4","uuid":"boot-uuid","partn":2},
  {"name":"vda3","path":"/dev/vda3","size":19000000000,"type":"part","fstype":"LVM2_member","uuid":"pv-fs-uuid","partn":3,"children":[
   {"name":"vg0-root","path":"/dev/mapper/vg0-root","size":18000000000,"type":"lvm","fstype":"ext4","uuid":"root-uuid"}]}]},
 {"name":"sr0","path":"/dev/sr0","size":1073741312,"type":"rom","rm":true}]}`

// recoveryDisks are what a live system booted on the replacement sees: an
// empty disk, a smaller one and its own boot medium.
const recoveryDisksJSON = `{"blockdevices":[
 {"name":"sdb","path":"/dev/sdb","size":"32212254720","type":"disk","model":"New SSD","serial":"N1","rm":"0"},
 {"name":"sda","path":"/dev/sda","size":"8589934592","type":"disk","model":"Small","serial":"N2","rm":"0"},
 {"name":"sdc","path":"/dev/sdc","size":"64000000000","type":"disk","model":"USB","serial":"N3","rm":"1","children":[
  {"name":"sdc1","path":"/dev/sdc1","size":"16000000000","type":"part","mountpoint":"/run/live/medium"}]}]}`

// fakeSys answers the disk tools and records what ran.
type fakeSys struct {
	mu    sync.Mutex
	disks string
	ran   []string
	stdin map[string]string
}

func (f *fakeSys) run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	if name == "chroot" && len(args) > 1 && args[1] != "/usr/bin/env" {
		name, args = args[1], args[2:]
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(append([]string{name}, args...), " ")
	f.ran = append(f.ran, line)
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		if f.stdin == nil {
			f.stdin = map[string]string{}
		}
		f.stdin[name] = string(b)
	}
	switch name {
	case "lsblk":
		return []byte(f.disks), nil
	case "sfdisk":
		if args[0] == "--dump" {
			return []byte(testDump), nil
		}
	case "pvs":
		return []byte(`{"report":[{"pv":[{"pv_name":"/dev/vda3","pv_uuid":"PVUUID-1","vg_name":"vg0"}]}]}`), nil
	case "uname":
		return []byte("6.1.0-test\n"), nil
	}
	return nil, nil
}

func (f *fakeSys) find(prefix string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range f.ran {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}

// machineRoot makes a server's file system under a directory, as an agent
// with -host-root sees it.
func machineRootDir(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "host")
	for name, content := range map[string]string{
		"proc/1/mounts":           testMounts,
		"etc/hostname":            "web-01\n",
		"etc/os-release":          "NAME=Debian\nPRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\n",
		"etc/fstab":               "UUID=root-uuid / ext4 defaults 0 1\nUUID=boot-uuid /boot ext4 defaults 0 2\nUUID=ABCD-1234 /boot/efi vfat umask=0077 0 1\n",
		"etc/lvm/backup/vg0":      "vg0 {\n\tid = \"abc\"\n}\n",
		"boot/grub/grub.cfg":      "menuentry 'Debian' {}\n",
		"boot/vmlinuz-6.1.0-test": "kernel",
		"boot/initrd.img-6.1.0":   "initrd",
		"boot/efi/EFI/debian/x":   "efi",
		"srv/data.txt":            "important",
		"mnt/share/remote-file":   "on another server",
		"tmp/junk":                "scratch",
		"sys/firmware/efi/.keep":  "",
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestParseMounts(t *testing.T) {
	local, other := parseMounts([]byte(testMounts))
	got := []string{}
	for _, m := range local {
		got = append(got, m.Mountpoint+"="+m.Device)
	}
	if !slices.Equal(got, []string{"/=/dev/mapper/vg0-root", "/boot=/dev/vda2", "/boot/efi=/dev/vda1"}) {
		t.Fatalf("local %v", got)
	}
	if !slices.Equal(other, []string{"/mnt/share", "/proc", "/run", "/srv/boot copy", "/var/lib/docker/volumes"}) {
		t.Fatalf("other %v", other)
	}
}

func TestMachineLayout(t *testing.T) {
	root := machineRootDir(t)
	sys := &fakeSys{disks: serverDisks}
	c := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "identity.json"), HostRoot: root, Backups: true, MachineBackups: true}, sysCommand: sys.run, goos: "linux"}
	ctx := context.Background()
	s := agentprotocol.BackupSource{Name: "machine", Kind: "machine", Mode: "filesystem"}
	units, items := c.resolveMachine(ctx, s)
	if len(units) != 1 || !slices.Equal(units[0].paths, []string{root}) || len(items) != 3 {
		t.Fatalf("units %+v items %+v", units, items)
	}
	m := c.collectLayout(ctx, agentprotocol.Backup{Host: "web-01"}, units[0].machine, "cap1", "filesystem")
	if m.Boot != "uefi" || m.Loader != "grub" || m.Hostname != "web-01" || m.Kernel != "6.1.0-test" || !strings.HasPrefix(m.OS, "Debian") || len(m.Unsupported) != 0 {
		t.Fatalf("manifest %+v", m)
	}
	if len(m.Disks) != 1 || len(m.Disks[0].Partitions) != 3 || m.Disks[0].Table != "gpt" || m.Disks[0].Partitions[0].Mountpoint != "/boot/efi" || m.Disks[0].Partitions[1].Number != 2 {
		t.Fatalf("disks %+v", m.Disks)
	}
	if len(m.LVM) != 1 || m.LVM[0].Name != "vg0" || len(m.LVM[0].LVs) != 1 || m.LVM[0].LVs[0].Mountpoint != "/" || !strings.Contains(m.LVM[0].Backup, "vg0 {") {
		t.Fatalf("lvm %+v", m.LVM)
	}
	if sys.find("chroot") != "" || !strings.HasPrefix(sys.find("lsblk"), "lsblk -J -b") {
		t.Fatalf("host commands ran outside the host root: %v", sys.ran)
	}
	// Btrfs and missing flags are reported.
	units[0].machine.mounts = append(units[0].machine.mounts, agentprotocol.MachineMount{Device: "/dev/vdb", Mountpoint: "/data", FSType: "btrfs"})
	if m = c.collectLayout(ctx, agentprotocol.Backup{}, units[0].machine, "cap2", "filesystem"); len(m.Unsupported) != 1 || !strings.Contains(m.Unsupported[0], "btrfs") {
		t.Fatalf("unsupported %v", m.Unsupported)
	}
	c.config.MachineBackups = false
	if _, items = c.resolveMachine(ctx, s); len(items) != 1 || !strings.Contains(items[0].Reason, "-machine-backups") {
		t.Fatalf("without the flag %+v", items)
	}
}

func TestMachineRestoreHelpers(t *testing.T) {
	disk := agentprotocol.MachineDisk{Path: "/dev/vda", Partitions: []agentprotocol.MachinePartition{{Path: "/dev/vda1", Number: 1}, {Path: "/dev/vda2", Number: 2}, {Path: "/dev/vda3", Number: 3}}}
	out := rewriteDump(testDump, disk, "/dev/nvme0n1")
	if !strings.Contains(out, "device: /dev/nvme0n1\n") || !strings.Contains(out, "/dev/nvme0n1p3 : start=3147776") || strings.Contains(out, "last-lba") || strings.Contains(out, "/dev/vda") {
		t.Fatalf("dump:\n%s", out)
	}
	if partitionPath("/dev/sdb", 2) != "/dev/sdb2" || partitionPath("/dev/mmcblk0", 1) != "/dev/mmcblk0p1" {
		t.Fatal("partition names")
	}
	for fs, want := range map[string]string{
		"vfat": "mkfs.vfat -i ABCD1234 -n EFI /dev/x", "ext4": "mkfs.ext4 -F -q -U ABCD-1234 -L EFI /dev/x",
		"xfs": "mkfs.xfs -f -q -m uuid=ABCD-1234 -L EFI /dev/x", "swap": "mkswap -U ABCD-1234 -L EFI /dev/x",
	} {
		args, err := mkfsCommand(fs, "/dev/x", "ABCD-1234", "EFI")
		if err != nil || strings.Join(args, " ") != want {
			t.Fatalf("%s: %v %v", fs, args, err)
		}
	}
	if _, err := mkfsCommand("btrfs", "/dev/x", "", ""); err == nil {
		t.Fatal("btrfs recreated")
	}

	// Plans: a fitting disk, a disk too small, and the boot medium in use.
	root := machineRootDir(t)
	server := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "identity.json"), HostRoot: root, MachineBackups: true}, sysCommand: (&fakeSys{disks: serverDisks}).run, goos: "linux"}
	units, _ := server.resolveMachine(context.Background(), agentprotocol.BackupSource{Name: "m", Kind: "machine"})
	manifest := server.collectLayout(context.Background(), agentprotocol.Backup{Host: "web-01"}, units[0].machine, "cap", "filesystem")
	recovery := &Client{config: Config{Recovery: true}, sysCommand: (&fakeSys{disks: recoveryDisksJSON}).run, goos: "linux"}
	plan := func(target string) *agentprotocol.MachineRestorePlan {
		mr := &machineRestorer{c: recovery, r: &agentprotocol.BackupMachineRestore{Disks: map[string]string{"/dev/vda": target}}, m: manifest, devices: map[string]string{}, disks: map[string]agentprotocol.MachineDisk{"/dev/vda": manifest.Disks[0]}}
		p, err := mr.makePlan(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan("/dev/sdb")
	if len(p.Conflicts) != 0 || len(p.Erase) != 1 || p.Erase[0].Model != "New SSD" || p.Digest == "" {
		t.Fatalf("plan %+v", p)
	}
	for _, want := range []string{"Erase /dev/sdb and write the GPT partition table of /dev/vda", "Recreate the LVM volume group vg0 with its 1 logical volumes", "Make ext4 on /dev/mapper/vg0-root with UUID root-uuid", "Make vfat on /dev/sdb1 with UUID ABCD-1234", "Install GRUB for UEFI and write its configuration"} {
		if !slices.Contains(p.Steps, want) {
			t.Fatalf("steps lack %q: %v", want, p.Steps)
		}
	}
	if p = plan("/dev/sda"); len(p.Conflicts) != 1 || !strings.Contains(p.Conflicts[0], "smaller") {
		t.Fatalf("small disk %v", p.Conflicts)
	}
	if p = plan("/dev/sdc"); len(p.Conflicts) != 1 || !strings.Contains(p.Conflicts[0], "in use here") {
		t.Fatalf("boot medium %v", p.Conflicts)
	}
	// A normal agent refuses bare-metal restores.
	var res agentprotocol.BackupMachineRestoreResult
	normal := &Client{config: Config{Backups: true}}
	runTask(t, normal, context.Background(), "machine-restore", agentprotocol.Backup{Destinations: []agentprotocol.BackupDestination{{Name: "r"}}, MachineRestore: &agentprotocol.BackupMachineRestore{Snapshot: "abcdef12", Manifest: "/x/machine.json"}}, &res)
	if res.Status != "failed" || !strings.Contains(res.Error, "recovery environment") {
		t.Fatalf("normal agent %+v", res)
	}
	// Boot checks: fstab naming a file system the layout does not have.
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "etc"), 0o755)
	os.WriteFile(filepath.Join(dir, "etc", "fstab"), []byte("UUID=other / ext4 defaults 0 1\n"), 0o644)
	if problems := bootProblems(dir, manifest); len(problems) != 4 {
		t.Fatalf("problems %v", problems)
	}
}

// TestMachineImageRoundTrip images a server with real restic, tests the
// image, and restores it bare-metal in a recovery environment whose disk
// tools are faked.
func TestMachineImageRoundTrip(t *testing.T) {
	restic := resticForTests(t)
	root := machineRootDir(t)
	dir := t.TempDir()
	sys := &fakeSys{disks: serverDisks}
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: filepath.Join(dir, "none.sock"), HostRoot: root, Backups: true, MachineBackups: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	c.sysCommand, c.goos = sys.run, "linux"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dest := agentprotocol.BackupDestination{ID: "a", Name: "primary", Repository: filepath.Join(dir, "repo"), Password: "repository-password"}
	spec := agentprotocol.Backup{Policy: "p1", Name: "machine", Host: "web-01", Destinations: []agentprotocol.BackupDestination{dest}, Sources: []agentprotocol.BackupSource{{Name: "machine", Kind: "machine"}}}
	var result agentprotocol.BackupResult
	output := runTask(t, c, ctx, "run", spec, &result)
	if result.Status != "succeeded" {
		t.Fatalf("result %+v\n%s", result, output)
	}
	env := append(os.Environ(), "RESTIC_REPOSITORY="+dest.Repository, "RESTIC_PASSWORD="+dest.Password, "RESTIC_CACHE_DIR="+filepath.Join(dir, "cache"))
	cmd := exec.Command(restic, "snapshots", "--json")
	cmd.Env = env
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var snaps []struct {
		ID   string   `json:"id"`
		Tags []string `json:"tags"`
	}
	json.Unmarshal(b, &snaps)
	if len(snaps) != 1 || !slices.Contains(snaps[0].Tags, "wmi:machine:web-01") || !slices.Contains(snaps[0].Tags, "wmi:part:files") {
		t.Fatalf("snapshots %+v", snaps)
	}
	manifest := ""
	for _, tag := range snaps[0].Tags {
		if v, ok := strings.CutPrefix(tag, agentprotocol.TagManifest); ok {
			manifest = v
		}
	}
	cmd = exec.Command(restic, "ls", snaps[0].ID)
	cmd.Env = env
	b, _ = cmd.Output()
	listing := string(b)
	for _, want := range []string{"/srv/data.txt", "/boot/grub/grub.cfg", "/boot/efi/EFI/debian/x", "/mnt/share\n", "/tmp\n"} {
		if !strings.Contains(listing, want) {
			t.Fatalf("image lacks %s:\n%s", want, listing)
		}
	}
	for _, unwanted := range []string{"remote-file", "/tmp/junk"} {
		if strings.Contains(listing, unwanted) {
			t.Fatalf("image holds %s:\n%s", unwanted, listing)
		}
	}
	// The machine test restores /boot and /etc and checks them.
	var test agentprotocol.BackupMachineRestoreResult
	output = runTask(t, c, ctx, "machine-test", agentprotocol.Backup{Destinations: []agentprotocol.BackupDestination{dest}, MachineRestore: &agentprotocol.BackupMachineRestore{Snapshot: snaps[0].ID, Manifest: manifest}}, &test)
	if test.Status != "passed" {
		t.Fatalf("machine test %+v\n%s", test, output)
	}
	// Bare metal, in a recovery environment.
	rsys := &fakeSys{disks: recoveryDisksJSON}
	rc, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "recovery", "identity.json"), Socket: filepath.Join(dir, "none.sock"), Backups: true, Recovery: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	rc.sysCommand, rc.goos, rc.recoveryDir = rsys.run, "linux", target
	restore := agentprotocol.BackupMachineRestore{Snapshot: snaps[0].ID, Manifest: manifest, Disks: map[string]string{"/dev/vda": "/dev/sdb"}, DryRun: true}
	var res agentprotocol.BackupMachineRestoreResult
	output = runTask(t, rc, ctx, "machine-restore", agentprotocol.Backup{Destinations: []agentprotocol.BackupDestination{dest}, MachineRestore: &restore}, &res)
	if res.Status != "planned" || res.Plan == nil || len(res.Plan.Conflicts) != 0 || rsys.find("wipefs") != "" {
		t.Fatalf("plan %+v\n%s", res, output)
	}
	restore.DryRun = false
	output = runTask(t, rc, ctx, "machine-restore", agentprotocol.Backup{Destinations: []agentprotocol.BackupDestination{dest}, MachineRestore: &restore}, &res)
	if res.Status != "restored" {
		t.Fatalf("restore %+v\n%s", res, output)
	}
	if b, _ := os.ReadFile(filepath.Join(target, "srv", "data.txt")); string(b) != "important" {
		t.Fatalf("restored data %q\n%s", b, output)
	}
	if info, err := os.Stat(filepath.Join(target, "tmp")); err != nil || !info.IsDir() {
		t.Fatalf("tmp: %v", err)
	}
	order := []string{"wipefs -a /dev/sdb", "sfdisk --no-reread /dev/sdb", "pvcreate -ff -y --uuid PVUUID-1", "vgcfgrestore -f", "vgchange -ay vg0", "mkfs.vfat -i ABCD1234 -n EFI /dev/sdb1", "mkfs.ext4 -F -q -U boot-uuid /dev/sdb2", "mkfs.ext4 -F -q -U root-uuid /dev/mapper/vg0-root", "mount -t ext4 /dev/mapper/vg0-root", "mount -t ext4 /dev/sdb2", "mount -t vfat /dev/sdb1", "mount --rbind /dev", "chroot " + target, "umount -R " + target}
	last := -1
	for _, want := range order {
		i := slices.IndexFunc(rsys.ran, func(l string) bool { return strings.HasPrefix(l, want) })
		if i < 0 || i < last {
			t.Fatalf("%q missing or out of order in:\n%s", want, strings.Join(rsys.ran, "\n"))
		}
		last = i
	}
	if !strings.Contains(rsys.stdin["sfdisk"], "/dev/sdb3 : start=3147776") || !strings.Contains(rsys.stdin["chroot"], "grub-install") {
		t.Fatalf("stdin %v", rsys.stdin)
	}
	if !strings.Contains(rsys.find("chroot"), "BOOT=uefi") || !strings.Contains(rsys.find("chroot"), "ESP=/boot/efi") {
		t.Fatalf("bootloader %s", rsys.find("chroot"))
	}
}
