package hostinfo

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Identity is what identifies the machine to the inventory: its
// SMBIOS/DMI system identity, machine-id and the addresses of its
// physical network interfaces. Core uses it to recognize the same machine
// seen through Proxmox, a cloud provider or a plugin. Placeholder values
// firmware leaves unfilled are dropped.
type Identity struct {
	Vendor      string   `json:"vendor,omitempty"`
	Model       string   `json:"model,omitempty"`
	Serial      string   `json:"serial,omitempty"`
	SMBIOSUUID  string   `json:"smbiosUuid,omitempty"`
	BoardVendor string   `json:"boardVendor,omitempty"`
	BoardName   string   `json:"boardName,omitempty"`
	BIOSVersion string   `json:"biosVersion,omitempty"`
	Chassis     string   `json:"chassis,omitempty"`
	MachineID   string   `json:"machineId,omitempty"`
	MACs        []string `json:"macs"`
}

// placeholder values firmware leaves in DMI fields.
var placeholder = map[string]bool{"": true, "0": true, "none": true, "n/a": true, "na": true, "default string": true, "to be filled by o.e.m.": true,
	"system serial number": true, "system product name": true, "system manufacturer": true, "not specified": true, "not applicable": true, "123456789": true,
	"03000200-0400-0500-0006-000700080009": true, "00000000-0000-0000-0000-000000000000": true}

func clean(s string) string {
	if placeholder[strings.ToLower(strings.TrimSpace(s))] {
		return ""
	}
	return strings.TrimSpace(s)
}

// chassisTypes names the SMBIOS chassis type numbers the inventory shows.
var chassisTypes = map[string]string{"3": "desktop", "4": "desktop", "6": "tower", "7": "tower", "9": "laptop", "10": "laptop", "13": "all-in-one",
	"17": "rack", "23": "rack", "24": "sealed", "25": "blade", "28": "blade", "29": "blade", "1": "other", "2": "unknown"}

// virtual interface prefixes left out of the MAC list: bridges, veths and
// overlay devices are not the machine's own addresses.
var virtualNIC = []string{"lo", "docker", "veth", "br-", "virbr", "cni", "flannel", "cali", "vxlan", "tun", "tap", "wg", "kube", "weave", "lxc", "vmbr", "fwbr", "fwpr", "fwln", "bond"}

// Tidy drops the placeholders from an identity read another way than from
// Linux's files; chassis is the SMBIOS number.
func (id Identity) Tidy(chassis string) Identity {
	for _, f := range []*string{&id.Vendor, &id.Model, &id.Serial, &id.SMBIOSUUID, &id.BoardVendor, &id.BoardName, &id.BIOSVersion, &id.MachineID} {
		*f = clean(*f)
	}
	id.Chassis = chassisTypes[chassis]
	id.MACs = append([]string{}, id.MACs...)
	return id
}

// MachineIdentity reads the machine's identity under root. Every field is
// optional: a file the agent cannot read (product_serial and product_uuid
// need root) is left empty.
func MachineIdentity(root string) Identity {
	dmi := filepath.Join(root, "sys", "class", "dmi", "id")
	id := Identity{
		Vendor:      clean(read(filepath.Join(dmi, "sys_vendor"))),
		Model:       clean(read(filepath.Join(dmi, "product_name"))),
		Serial:      clean(read(filepath.Join(dmi, "product_serial"))),
		SMBIOSUUID:  strings.ToLower(clean(read(filepath.Join(dmi, "product_uuid")))),
		BoardVendor: clean(read(filepath.Join(dmi, "board_vendor"))),
		BoardName:   clean(read(filepath.Join(dmi, "board_name"))),
		BIOSVersion: clean(read(filepath.Join(dmi, "bios_version"))),
		Chassis:     chassisTypes[read(filepath.Join(dmi, "chassis_type"))],
		MachineID:   clean(read(filepath.Join(root, "etc", "machine-id"))),
		MACs:        []string{},
	}
	nets := filepath.Join(root, "sys", "class", "net")
	entries, err := os.ReadDir(nets)
	if err != nil {
		return id
	}
	for _, e := range entries {
		name := e.Name()
		skip := false
		for _, p := range virtualNIC {
			if strings.HasPrefix(name, p) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		// Physical interfaces have a device link; virtual ones do not.
		if _, err := os.Stat(filepath.Join(nets, name, "device")); err != nil {
			continue
		}
		mac := strings.ToLower(read(filepath.Join(nets, name, "address")))
		if len(mac) == 17 && mac != "00:00:00:00:00:00" {
			id.MACs = append(id.MACs, mac)
		}
	}
	sort.Strings(id.MACs)
	return id
}
