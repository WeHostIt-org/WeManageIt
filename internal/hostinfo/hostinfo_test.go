package hostinfo

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, root, name, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
func status(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func TestPCIDevicesResolveNamesAndClasses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PCI addresses contain colons, which Windows file names reject")
	}
	root := t.TempDir()
	write(t, root, "sys/bus/pci/devices/0000:01:00.0/vendor", "0x10de\n")
	write(t, root, "sys/bus/pci/devices/0000:01:00.0/device", "0x2684\n")
	write(t, root, "sys/bus/pci/devices/0000:01:00.0/class", "0x030000\n")
	write(t, root, "sys/bus/pci/devices/0000:00:1f.6/vendor", "0x8086\n")
	write(t, root, "sys/bus/pci/devices/0000:00:1f.6/device", "0x15fa\n")
	write(t, root, "sys/bus/pci/devices/0000:00:1f.6/class", "0x020000\n")
	write(t, root, "usr/share/misc/pci.ids", "# comment\n10de  NVIDIA Corporation\n\t2684  AD102 [GeForce RTX 4090]\n\t\t1043 889f  subsystem\n8086  Intel Corporation\n\t15fa  Ethernet Connection (14) I219-V\nC 03  Display controller\n\t00  VGA compatible controller\n")
	got, err := PCIDevices(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Address != "0000:00:1f.6" || got[1].Address != "0000:01:00.0" {
		t.Fatalf("unexpected devices: %+v", got)
	}
	gpu := got[1]
	if gpu.VendorID != "10de" || gpu.DeviceID != "2684" || gpu.VendorName != "NVIDIA Corporation" || gpu.DeviceName != "AD102 [GeForce RTX 4090]" || gpu.ClassName != "Display controller" || gpu.Class != "030000" {
		t.Fatalf("unexpected GPU: %+v", gpu)
	}
	if got[0].ClassName != "Network controller" || got[0].DeviceName != "Ethernet Connection (14) I219-V" {
		t.Fatalf("unexpected NIC: %+v", got[0])
	}
	empty, err := PCIDevices(t.TempDir())
	if err != nil || len(empty) != 0 {
		t.Fatal("missing sysfs must return an empty list", err)
	}
}

func TestDisksExcludeVirtualDevicesAndListPartitions(t *testing.T) {
	root := t.TempDir()
	write(t, root, "sys/block/sda/device/model", "Samsung SSD 870\n")
	write(t, root, "sys/block/sda/device/vendor", "ATA\n")
	write(t, root, "sys/block/sda/device/wwid", "naa.5002538f\n")
	write(t, root, "sys/block/sda/size", "1953525168\n")
	write(t, root, "sys/block/sda/queue/rotational", "0\n")
	write(t, root, "sys/block/sda/removable", "0\n")
	write(t, root, "sys/block/sda/sda1/partition", "1\n")
	write(t, root, "sys/block/sda/sda1/size", "2048\n")
	write(t, root, "sys/block/nvme0n1/device/model", "WD Black SN850\n")
	write(t, root, "sys/block/nvme0n1/device/serial", "S123\n")
	write(t, root, "sys/block/nvme0n1/size", "100\n")
	write(t, root, "sys/block/loop0/size", "100\n")
	write(t, root, "sys/block/dm-0/size", "100\n")
	got, err := Disks(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "nvme0n1" || got[1].Name != "sda" {
		t.Fatalf("unexpected disks: %+v", got)
	}
	if got[0].Transport != "nvme" || got[0].Serial != "S123" || got[0].Path != "/dev/nvme0n1" {
		t.Fatalf("unexpected NVMe disk: %+v", got[0])
	}
	sda := got[1]
	if sda.SizeBytes != 1953525168*512 || sda.Model != "Samsung SSD 870" || sda.Serial != "naa.5002538f" || sda.Rotational || len(sda.Partitions) != 1 || sda.Partitions[0].SizeBytes != 2048*512 {
		t.Fatalf("unexpected SATA disk: %+v", sda)
	}
}

func TestFilesystemBrowsingStaysInsideRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "host")
	write(t, root, "etc/hostname", "server-01\n")
	write(t, root, "etc/app/config.yml", "a: 1\n")
	write(t, parent, "outside.txt", "secret")
	write(t, root, "etc/.wmi-part-0123456789ab", "upload in progress")
	listing, err := List(root, "/etc")
	if err != nil {
		t.Fatal(err)
	}
	if listing.Path != "/etc" || len(listing.Entries) != 2 || listing.Entries[0].Name != "app" || listing.Entries[0].Type != "directory" || listing.Entries[1].Type != "file" || listing.Entries[1].Size != 10 {
		t.Fatalf("unexpected listing: %+v", listing)
	}
	if _, err = List(root, ""); err != nil {
		t.Fatal("empty path must list the root", err)
	}
	file, err := Read(root, "/etc/../etc/hostname")
	if err != nil || string(file.Content) != "server-01\n" || file.Name != "hostname" || file.Path != "/etc/hostname" {
		t.Fatalf("unexpected file: %+v %v", file, err)
	}
	// Cleaning keeps traversal at the root instead of reaching its parent.
	if _, err = Read(root, "/../outside.txt"); status(err) != 404 {
		t.Fatalf("parent traversal must not escape: %v", err)
	}
	for _, bad := range []string{"etc", "/etc\x00", `\etc`, "/" + strings.Repeat("a", 4097)} {
		if _, err = List(root, bad); status(err) != 400 {
			t.Fatalf("%q must be rejected: %v", bad, err)
		}
	}
	if _, err = List(root, "/etc/hostname"); status(err) != 400 {
		t.Fatal("files cannot be listed")
	}
	if _, err = Read(root, "/etc"); status(err) != 400 {
		t.Fatal("directories cannot be downloaded")
	}
	if _, err = List(root, "/missing"); status(err) != 404 {
		t.Fatal("missing paths must return 404")
	}
	if err = os.Symlink(filepath.Join(parent, "outside.txt"), filepath.Join(root, "escape")); err == nil {
		if _, err = Read(root, "/escape"); status(err) != 400 {
			t.Fatalf("symlinks must not escape the root: %v", err)
		}
		listing, _ = List(root, "/")
		for _, e := range listing.Entries {
			if e.Name == "escape" && e.Type != "symlink" {
				t.Fatalf("symlink type not reported: %+v", e)
			}
		}
	}
	write(t, root, "big.bin", strings.Repeat("x", MaxFileBytes+1))
	if _, err = Read(root, "/big.bin"); status(err) != 400 {
		t.Fatal("oversized files must be rejected")
	}
	if _, err = Handle(root, "write", "/"); status(err) != 400 {
		t.Fatal("unknown operations must be rejected")
	}
}

func TestHostStatus(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0644)
	}
	now := time.Date(2026, 10, 11, 12, 0, 0, 0, time.UTC)
	write("proc/uptime", "3600.25 7000.00\n")
	write("proc/sys/kernel/osrelease", "6.8.0-45-generic\n")
	os.MkdirAll(filepath.Join(root, "lib/modules/6.8.0-45-generic"), 0755)
	s, err := HostStatus(root, now)
	if err != nil || s.UptimeSeconds != 3600.25 || !s.BootTime.Equal(now.Add(-time.Hour)) || s.RunningKernel != "6.8.0-45-generic" || s.RebootRequired {
		t.Fatalf("fresh %+v %v", s, err)
	}
	// Debian and Ubuntu flag it, with the packages that asked.
	write("run/reboot-required", "*** System restart required ***\n")
	write("run/reboot-required.pkgs", "linux-image-6.8.0-47-generic\nlibc6\nlibc6\n")
	s, _ = HostStatus(root, now)
	if !s.RebootRequired || len(s.RebootReasons) != 1 || strings.Join(s.RebootPackages, ",") != "linux-image-6.8.0-47-generic,libc6" {
		t.Fatalf("flagged %+v", s)
	}
	os.Remove(filepath.Join(root, "run/reboot-required"))
	// A newer kernel installed after the running one.
	newer := filepath.Join(root, "lib/modules/6.8.0-47-generic")
	os.MkdirAll(newer, 0755)
	os.Chtimes(filepath.Join(root, "lib/modules/6.8.0-45-generic"), now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	os.Chtimes(newer, now, now)
	s, _ = HostStatus(root, now)
	if !s.RebootRequired || !strings.Contains(s.RebootReasons[0], "Kernel 6.8.0-47-generic was installed after the running 6.8.0-45-generic") {
		t.Fatalf("newer kernel %+v", s)
	}
	// The running kernel removed.
	os.RemoveAll(filepath.Join(root, "lib/modules/6.8.0-45-generic"))
	s, _ = HostStatus(root, now)
	if !s.RebootRequired || !strings.Contains(s.RebootReasons[0], "no longer installed") {
		t.Fatalf("removed kernel %+v", s)
	}
}
