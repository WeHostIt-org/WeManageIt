package agent

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// networkInterfaces lists this server's interfaces; tests replace it.
var networkInterfaces = net.Interfaces

// networkFacts answers a NetworkFactsTask: interfaces, routes and
// neighbours, read from the kernel. It changes and sends nothing.
func (c *Client) networkFacts() agentprotocol.NetworkFacts {
	out := agentprotocol.NetworkFacts{State: agentprotocol.ExposureOK, CheckedAt: time.Now().UTC(),
		Interfaces: []agentprotocol.NetworkInterface{}, Routes: []agentprotocol.NetworkRoute{}, Neighbours: []agentprotocol.NetworkNeighbour{}}
	unavailable := func(msg string) agentprotocol.NetworkFacts {
		out.State, out.Message = agentprotocol.ExposureUnavailable, msg
		return out
	}
	if c.config.HostRoot == "" {
		return unavailable("Start the agent with -host-root to read how the host is connected")
	}
	if same, known := c.sameNetns(); known && !same {
		return unavailable("The agent does not share the host's network namespace; run it with network_mode: host and pid: host, or as the native agent")
	}
	ifs, err := networkInterfaces()
	if err != nil {
		return unavailable("The network interfaces cannot be read")
	}
	names := map[int]string{}
	for _, i := range ifs {
		names[i.Index] = i.Name
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(out.Interfaces) >= agentprotocol.MaxNetworkInterfaces {
			out.Truncated = true
			break
		}
		n := agentprotocol.NetworkInterface{Name: i.Name, MAC: i.HardwareAddr.String(), Up: i.Flags&net.FlagUp != 0, MTU: i.MTU, Addresses: []string{}}
		sys := filepath.Join(c.procRoot, "sys", "class", "net", i.Name)
		if _, err := os.Stat(filepath.Join(sys, "device")); err != nil {
			n.Virtual = true
		}
		if b, err := os.ReadFile(filepath.Join(sys, "speed")); err == nil {
			// The kernel says -1 when it does not know.
			if v, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && v > 0 {
				n.SpeedMbps = v
			}
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || p.Addr().IsLinkLocalUnicast() {
				continue
			}
			if len(n.Addresses) >= agentprotocol.MaxNetworkAddresses {
				out.Truncated = true
				break
			}
			n.Addresses = append(n.Addresses, p.String())
		}
		out.Interfaces = append(out.Interfaces, n)
	}
	if b, err := os.ReadFile(c.proc("net", "route")); err == nil {
		out.Routes = append(out.Routes, parseRoutes4(string(b))...)
	}
	if b, err := os.ReadFile(c.proc("net", "ipv6_route")); err == nil {
		out.Routes = append(out.Routes, parseRoutes6(string(b))...)
	}
	if len(out.Routes) > agentprotocol.MaxNetworkRoutes {
		out.Routes, out.Truncated = out.Routes[:agentprotocol.MaxNetworkRoutes], true
	}
	if b, err := os.ReadFile(c.proc("net", "arp")); err == nil {
		out.Neighbours = parseARP(string(b))
	}
	out.Neighbours = append(out.Neighbours, neighbours6(names)...)
	if len(out.Neighbours) > agentprotocol.MaxNetworkNeighbours {
		out.Neighbours, out.Truncated = out.Neighbours[:agentprotocol.MaxNetworkNeighbours], true
	}
	return out
}

// parseRoutes4 reads /proc/net/route: interface, destination, gateway,
// flags, …, metric, mask, with addresses as little-endian hexadecimal.
func parseRoutes4(s string) []agentprotocol.NetworkRoute {
	out := []agentprotocol.NetworkRoute{}
	word := func(h string) (netip.Addr, bool) {
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 4 {
			return netip.Addr{}, false
		}
		return netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}), true
	}
	for n, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if n == 0 || len(f) < 8 {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		dst, ok1 := word(f[1])
		gw, ok2 := word(f[2])
		mask, ok3 := word(f[7])
		if err != nil || flags&1 == 0 || flags&0x200 != 0 || !ok1 || !ok2 || !ok3 {
			continue // Down, or a reject route.
		}
		m := mask.As4()
		ones, bits := net.IPMask(m[:]).Size()
		if bits != 32 || f[0] == "lo" {
			continue
		}
		r := agentprotocol.NetworkRoute{Destination: netip.PrefixFrom(dst, ones).Masked().String(), Interface: f[0]}
		if !gw.IsUnspecified() {
			r.Gateway = gw.String()
		}
		r.Metric, _ = strconv.Atoi(f[6])
		out = append(out, r)
	}
	return out
}

// parseRoutes6 reads /proc/net/ipv6_route: destination, its length, source,
// its length, gateway, metric, …, flags, interface.
func parseRoutes6(s string) []agentprotocol.NetworkRoute {
	out := []agentprotocol.NetworkRoute{}
	addr := func(h string) (netip.Addr, bool) {
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 16 {
			return netip.Addr{}, false
		}
		return netip.AddrFrom16([16]byte(b)), true
	}
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[9] == "lo" {
			continue
		}
		dst, ok1 := addr(f[0])
		gw, ok2 := addr(f[4])
		bits, err := strconv.ParseUint(f[1], 16, 8)
		flags, err2 := strconv.ParseUint(f[8], 16, 32)
		if !ok1 || !ok2 || err != nil || err2 != nil || bits > 128 || flags&1 == 0 || flags&0x200 != 0 {
			continue
		}
		p := netip.PrefixFrom(dst, int(bits))
		// Link-local and multicast routes and the host's own addresses say
		// nothing about the network.
		if dst.IsLinkLocalUnicast() || dst.IsMulticast() || flags&0x80000000 != 0 {
			continue
		}
		r := agentprotocol.NetworkRoute{Destination: p.Masked().String(), Interface: f[9]}
		if !gw.IsUnspecified() {
			r.Gateway = gw.String()
		}
		if m, err := strconv.ParseUint(f[5], 16, 32); err == nil && m < 1<<31 {
			r.Metric = int(m)
		}
		out = append(out, r)
	}
	return out
}

// parseARP reads /proc/net/arp: address, type, flags, hardware address,
// mask, device. Entries that never got an answer are left out.
func parseARP(s string) []agentprotocol.NetworkNeighbour {
	out := []agentprotocol.NetworkNeighbour{}
	for n, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if n == 0 || len(f) < 6 || f[3] == "00:00:00:00:00:00" {
			continue
		}
		flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		a, err2 := netip.ParseAddr(f[0])
		mac, err3 := net.ParseMAC(f[3])
		if err != nil || err2 != nil || err3 != nil || flags&2 == 0 {
			continue
		}
		out = append(out, agentprotocol.NetworkNeighbour{Address: a.String(), MAC: mac.String(), Interface: f[5]})
	}
	return out
}

// parseNeighbours reads the payloads of RTM_NEWNEIGH messages: a struct
// ndmsg of 12 bytes, then attributes. names maps interface indexes.
func parseNeighbours(payloads [][]byte, names map[int]string) []agentprotocol.NetworkNeighbour {
	const (
		attrAddress  = 1                         // NDA_DST
		attrHardware = 2                         // NDA_LLADDR
		usable       = 0x02 | 0x04 | 0x08 | 0x10 // REACHABLE, STALE, DELAY, PROBE
	)
	out := []agentprotocol.NetworkNeighbour{}
	for _, b := range payloads {
		if len(b) < 12 {
			continue
		}
		index := int(int32(binary.NativeEndian.Uint32(b[4:8])))
		state := binary.NativeEndian.Uint16(b[8:10])
		name := names[index]
		if state&usable == 0 || name == "" {
			continue
		}
		var a netip.Addr
		var mac net.HardwareAddr
		for rest := b[12:]; len(rest) >= 4; {
			size := int(binary.NativeEndian.Uint16(rest[0:2]))
			kind := binary.NativeEndian.Uint16(rest[2:4])
			if size < 4 || size > len(rest) {
				break
			}
			switch v := rest[4:size]; kind {
			case attrAddress:
				a, _ = netip.AddrFromSlice(v)
			case attrHardware:
				mac = append(net.HardwareAddr{}, v...)
			}
			rest = rest[min((size+3)&^3, len(rest)):]
		}
		if !a.IsValid() || a.IsLinkLocalUnicast() || a.IsMulticast() || len(mac) != 6 || mac.String() == "00:00:00:00:00:00" {
			continue
		}
		out = append(out, agentprotocol.NetworkNeighbour{Address: a.Unmap().String(), MAC: mac.String(), Interface: name})
	}
	return out
}
