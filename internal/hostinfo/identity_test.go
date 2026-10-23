package hostinfo

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMachineIdentity(t *testing.T) {
	root := t.TempDir()
	write := func(p, v string) {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dmi := "sys/class/dmi/id/"
	write(dmi+"sys_vendor", "Dell Inc.")
	write(dmi+"product_name", "PowerEdge R640")
	write(dmi+"product_serial", "To Be Filled By O.E.M.")
	write(dmi+"product_uuid", "4C4C4544-0035-3010-8052-B4C04F4E4C32")
	write(dmi+"chassis_type", "23")
	write("etc/machine-id", "0123456789abcdef0123456789abcdef")
	write("sys/class/net/eno1/address", "BC:24:11:AA:BB:CC")
	write("sys/class/net/eno1/device/vendor", "0x8086")
	write("sys/class/net/docker0/address", "02:42:ac:11:00:01")
	write("sys/class/net/veth1/address", "02:42:ac:11:00:02")
	write("sys/class/net/lo/address", "00:00:00:00:00:00")
	id := MachineIdentity(root)
	if id.Vendor != "Dell Inc." || id.Model != "PowerEdge R640" || id.Chassis != "rack" || id.MachineID != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("%+v", id)
	}
	if id.Serial != "" {
		t.Fatalf("placeholder serial kept: %q", id.Serial)
	}
	if id.SMBIOSUUID != "4c4c4544-0035-3010-8052-b4c04f4e4c32" {
		t.Fatalf("uuid %q", id.SMBIOSUUID)
	}
	if !slices.Equal(id.MACs, []string{"bc:24:11:aa:bb:cc"}) {
		t.Fatalf("macs %v", id.MACs)
	}
	if empty := MachineIdentity(t.TempDir()); empty.Vendor != "" || len(empty.MACs) != 0 {
		t.Fatalf("empty root %+v", empty)
	}
}
