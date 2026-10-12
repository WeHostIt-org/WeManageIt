package proxmox

import (
	"testing"
)

func TestParseVolume(t *testing.T) {
	for _, c := range []struct {
		key, value string
		want       Volume
		ok         bool
	}{
		{"scsi0", "local-lvm:vm-100-disk-0,iothread=1,size=32G", Volume{Key: "scsi0", Storage: "local-lvm", Volume: "vm-100-disk-0", Size: "32G"}, true},
		{"rootfs", "local-zfs:subvol-101-disk-0,size=8G", Volume{Key: "rootfs", Storage: "local-zfs", Volume: "subvol-101-disk-0", Size: "8G"}, true},
		{"mp0", "volume=nfs-backups:101/vm-101-disk-1.raw,mp=/data,size=100G", Volume{Key: "mp0", Storage: "nfs-backups", Volume: "101/vm-101-disk-1.raw", Size: "100G"}, true},
		{"efidisk0", "local-lvm:vm-100-disk-1,efitype=4m,size=4M", Volume{Key: "efidisk0", Storage: "local-lvm", Volume: "vm-100-disk-1", Size: "4M"}, true},
		{"ide2", "local:iso/debian-12.iso,media=cdrom,size=628M", Volume{}, false},
		{"ide2", "none,media=cdrom", Volume{}, false},
		{"mp1", "/mnt/host-data,mp=/data", Volume{}, false},
	} {
		got, ok := parseVolume(c.key, c.value)
		if ok != c.ok || got != c.want {
			t.Errorf("%s=%s: %+v %v, want %+v %v", c.key, c.value, got, ok, c.want, c.ok)
		}
	}
}

func TestNormalizeFingerprint(t *testing.T) {
	if got := normalizeFingerprint(" AB:CD:ef "); got != "abcdef" {
		t.Fatal(got)
	}
}
