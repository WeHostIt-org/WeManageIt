package agent

import (
	"encoding/binary"
	"reflect"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestNetworkTables reads the kernel's route, ARP and neighbour tables.
func TestNetworkTables(t *testing.T) {
	routes := parseRoutes4("Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"eth0\t00000000\t010200C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"eth0\t000200C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n" +
		"eth1\t00006433\t00000000\t0000\t0\t0\t0\t00FFFFFF\t0\t0\t0\nbroken line\n")
	if want := []agentprotocol.NetworkRoute{{Destination: "0.0.0.0/0", Gateway: "192.0.2.1", Interface: "eth0", Metric: 100}, {Destination: "192.0.2.0/24", Interface: "eth0", Metric: 100}}; !reflect.DeepEqual(routes, want) {
		t.Fatalf("IPv4 routes %+v", routes)
	}
	routes = parseRoutes6("20010db8000000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000400 00000001 00000000 00000001     eth0\n" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 20010db8000000000000000000000001 00000400 00000001 00000000 00000003     eth0\n" +
		"fe800000000000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     eth0\n" +
		"20010db8000000000000000000000005 80 00000000000000000000000000000000 00 00000000000000000000000000000000 00000000 00000001 00000000 80200001     eth0\n")
	if want := []agentprotocol.NetworkRoute{{Destination: "2001:db8::/64", Interface: "eth0", Metric: 1024}, {Destination: "::/0", Gateway: "2001:db8::1", Interface: "eth0", Metric: 1024}}; !reflect.DeepEqual(routes, want) {
		t.Fatalf("IPv6 routes %+v", routes)
	}
	arp := parseARP("IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.0.2.1        0x1         0x2         00:00:5e:00:53:01     *        eth0\n" +
		"192.0.2.9        0x1         0x0         00:00:00:00:00:00     *        eth0\n")
	if want := []agentprotocol.NetworkNeighbour{{Address: "192.0.2.1", MAC: "00:00:5e:00:53:01", Interface: "eth0"}}; !reflect.DeepEqual(arp, want) {
		t.Fatalf("ARP %+v", arp)
	}

	message := func(index int32, state uint16, address, mac []byte) []byte {
		b := make([]byte, 12)
		binary.NativeEndian.PutUint32(b[4:], uint32(index))
		binary.NativeEndian.PutUint16(b[8:], state)
		for kind, v := range [][]byte{1: address, 2: mac} {
			if v == nil {
				continue
			}
			h := make([]byte, 4)
			binary.NativeEndian.PutUint16(h, uint16(4+len(v)))
			binary.NativeEndian.PutUint16(h[2:], uint16(kind))
			b = append(append(b, h...), v...)
			for len(b)%4 != 0 {
				b = append(b, 0)
			}
		}
		return b
	}
	global := []byte{0x20, 1, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 7}
	local := []byte{0xfe, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 7}
	mac := []byte{0, 0, 0x5e, 0, 0x53, 2}
	got := parseNeighbours([][]byte{message(2, 4, global, mac), message(2, 4, local, mac), message(2, 0x20, global, mac), message(9, 4, global, mac), message(2, 4, global, nil), {1, 2}, append(message(2, 4, nil, nil), 0xff, 0xff, 1, 0)}, map[int]string{2: "eth0"})
	if want := []agentprotocol.NetworkNeighbour{{Address: "2001:db8::7", MAC: "00:00:5e:00:53:02", Interface: "eth0"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("neighbours %+v", got)
	}
}
