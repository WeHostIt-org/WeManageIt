package proxmox

import "testing"

// TestNetworkChecks checks interface changes, the management-path guard,
// Simple SDN zones and the NAT check's parser.
func TestNetworkChecks(t *testing.T) {
	yes := true
	if f, err := interfaceForm(InterfaceInput{Iface: "vmbr1", Type: "bridge", Ports: []string{"eno2"}, VLANAware: &yes, CIDR: "10.0.1.2/24"}, true); err != nil ||
		f.Get("bridge_ports") != "eno2" || f.Get("bridge_vlan_aware") != "1" {
		t.Fatalf("%v %v", f, err)
	}
	for _, in := range []InterfaceInput{
		{Iface: "eth0", Type: "eth"},
		{Iface: "vmbr1;reboot", Type: "bridge"},
		{Iface: "vmbr1", Type: "bridge", CIDR: "10.0.0.300/24"},
		{Iface: "bond0", Type: "bond", BondMode: "fastest"},
		{Iface: "v1", Type: "vlan", VLANID: 5000},
		{Iface: "vmbr1", Type: "bridge", Ports: []string{"eno1 eno2"}},
	} {
		if _, err := interfaceForm(in, true); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	n := NodeNetwork{ManagementIP: "10.0.0.2", Interfaces: []Interface{{Iface: "vmbr0", Type: "bridge", CIDR: "10.0.0.2/24", Management: true, Ports: []string{"eno1"}}, {Iface: "eno1", Management: true}, {Iface: "vmbr1"}},
		management: map[string]bool{"vmbr0": true, "eno1": true}}
	if pathRisk(n, "eno1", "pve1", "") == nil || pathRisk(n, "vmbr0", "pve1", "pve1") != nil || pathRisk(n, "vmbr1", "pve1", "") != nil {
		t.Fatal("management path guard")
	}
	z, _, s, err := simpleForms(SimpleNetwork{Zone: "inside", VNet: "inner", CIDR: "10.0.50.0/24", Gateway: "10.0.50.1", DHCPStart: "10.0.50.100", DHCPEnd: "10.0.50.199", SNAT: true})
	if err != nil || z.Get("type") != "simple" || z.Get("dhcp") != "dnsmasq" || s.Get("snat") != "1" || s.Get("dhcp-range") != "start-address=10.0.50.100,end-address=10.0.50.199" {
		t.Fatalf("%v %v %v", z, s, err)
	}
	for _, in := range []SimpleNetwork{
		{Zone: "Inside", VNet: "inner", CIDR: "10.0.50.0/24", Gateway: "10.0.50.1"},
		{Zone: "inside", VNet: "inner", CIDR: "10.0.50.1/24", Gateway: "10.0.50.1"},
		{Zone: "inside", VNet: "inner", CIDR: "10.0.50.0/24", Gateway: "10.0.51.1"},
		{Zone: "inside", VNet: "inner", CIDR: "10.0.50.0/24", Gateway: "10.0.50.1", DHCPStart: "10.0.50.1", DHCPEnd: "10.0.50.10"},
	} {
		if _, _, _, err := simpleForms(in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	if s := parseNAT("forward=1\nmasquerade=nft\n"); !s.Forwarding || !s.Masquerade || s.Source != "nft" {
		t.Fatalf("%+v", s)
	}
	if s := parseNAT("forward=0\n"); s.Forwarding || s.Masquerade {
		t.Fatalf("%+v", s)
	}
}
