package agent

import (
	"net/netip"
	"strconv"
	"strings"
)

// ctEntry is one connection of the kernel's connection tracking table, in
// the words of /proc/net/nf_conntrack and `conntrack -L -o extended`
// (conntrack(8)): the original direction's addresses, ports and counters,
// then the reply direction's.
type ctEntry struct {
	Proto            string
	Src, Dst         netip.Addr
	Sport, Dport     int
	RSrc, RDst       netip.Addr
	RSport, RDport   int
	Packets, Bytes   int64
	RPackets, RBytes int64
	Accounting       bool
}

// key names the connection by its original tuple.
func (e ctEntry) key() string {
	return e.Proto + "|" + e.Src.String() + "|" + strconv.Itoa(e.Sport) + "|" + e.Dst.String() + "|" + strconv.Itoa(e.Dport)
}

// ctProtos are the layer 4 protocol names the table uses.
var ctProtos = map[string]bool{"tcp": true, "udp": true, "icmp": true, "icmpv6": true, "sctp": true, "dccp": true, "udplite": true, "gre": true, "unknown": true}

// parseConntrackLine reads one line such as
//
//	ipv4     2 tcp      6 431999 ESTABLISHED src=10.0.0.2 dst=93.184.216.34 sport=40000 dport=443 packets=5 bytes=600 src=93.184.216.34 dst=10.0.0.2 sport=443 dport=40000 packets=4 bytes=3000 [ASSURED] mark=0 zone=0 use=2
//
// with or without the leading layer 3 fields, and with or without the
// packets= and bytes= counters (present when nf_conntrack_acct is on).
func parseConntrackLine(line string) (ctEntry, bool) {
	var e ctEntry
	f := strings.Fields(line)
	if len(f) < 4 {
		return e, false
	}
	i := 0
	for ; i < len(f) && i < 4; i++ {
		if ctProtos[f[i]] {
			break
		}
	}
	if i >= len(f) || !ctProtos[f[i]] {
		return e, false
	}
	e.Proto = f[i]
	group := -1
	for _, tok := range f[i+1:] {
		k, v, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		if k == "src" {
			group++
			if group > 1 {
				break
			}
		}
		if group < 0 || group > 1 {
			continue
		}
		switch k {
		case "src", "dst":
			a, err := netip.ParseAddr(v)
			if err != nil {
				return e, false
			}
			a = a.Unmap()
			switch {
			case k == "src" && group == 0:
				e.Src = a
			case k == "dst" && group == 0:
				e.Dst = a
			case k == "src":
				e.RSrc = a
			default:
				e.RDst = a
			}
		case "sport", "dport":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 65535 {
				return e, false
			}
			switch {
			case k == "sport" && group == 0:
				e.Sport = n
			case k == "dport" && group == 0:
				e.Dport = n
			case k == "sport":
				e.RSport = n
			default:
				e.RDport = n
			}
		case "packets", "bytes":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				return e, false
			}
			e.Accounting = true
			switch {
			case k == "packets" && group == 0:
				e.Packets = n
			case k == "bytes" && group == 0:
				e.Bytes = n
			case k == "packets":
				e.RPackets = n
			default:
				e.RBytes = n
			}
		}
	}
	if !e.Src.IsValid() || !e.Dst.IsValid() {
		return e, false
	}
	return e, true
}

// sockEntry is one socket of /proc/net/{tcp,tcp6,udp,udp6} (proc(5)).
type sockEntry struct {
	Proto         string
	Local, Remote netip.Addr
	LPort, RPort  int
	State         string
	Inode         string
}

// parseSocketTable reads a /proc/net socket table: a header line, then
// "sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt
// uid timeout inode ...", addresses in hexadecimal as the kernel holds
// them.
func parseSocketTable(text, proto string) []sockEntry {
	var out []sockEntry
	for i, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 10 {
			continue
		}
		la, lp := decodeAddress(f[1])
		ra, rp := decodeAddress(f[2])
		l, err1 := netip.ParseAddr(la)
		r, err2 := netip.ParseAddr(ra)
		if err1 != nil || err2 != nil || f[9] == "0" {
			continue
		}
		out = append(out, sockEntry{Proto: proto, Local: l.Unmap(), Remote: r.Unmap(), LPort: lp, RPort: rp, State: f[3], Inode: f[9]})
	}
	return out
}

// listening reports whether a socket waits for connections: TCP LISTEN
// (0A) or an unconnected UDP socket (07 with no remote).
func (s sockEntry) listening() bool {
	if s.Proto == "tcp" {
		return s.State == "0A"
	}
	return s.State == "07" && s.RPort == 0
}

// connKey names a connected socket by both ends; listenKey a listening one
// by its port.
func connKey(proto string, local netip.Addr, lport int, remote netip.Addr, rport int) string {
	return proto + "|" + local.String() + "|" + strconv.Itoa(lport) + "|" + remote.String() + "|" + strconv.Itoa(rport)
}

func listenKey(proto string, port int) string { return proto + "|" + strconv.Itoa(port) }

// containerOfCgroup finds a Docker container ID in /proc/<pid>/cgroup
// ("0::/system.slice/docker-<64 hex>.scope" or ".../docker/<64 hex>").
func containerOfCgroup(text string) string {
	for _, line := range strings.Split(text, "\n") {
		for _, part := range strings.FieldsFunc(line, func(r rune) bool { return r == '/' || r == ':' }) {
			part = strings.TrimSuffix(strings.TrimPrefix(part, "docker-"), ".scope")
			if len(part) == 64 && isHex(part) {
				return part
			}
		}
	}
	return ""
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
