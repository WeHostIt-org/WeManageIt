package agent

import (
	"encoding/binary"
	"net/netip"
	"strings"
)

// dnsAnswer is an address a DNS answer gave for the name that was asked.
type dnsAnswer struct {
	Addr netip.Addr
	Name string
}

// parseDNSPacket reads a DNS answer from a packet that starts at its IP
// header (what an AF_PACKET datagram socket receives): IPv4 (RFC 791) or
// IPv6 (RFC 8200, no extension headers), UDP from port 53 (RFC 768), and a
// DNS response (RFC 1035 section 4.1) whose A (RFC 1035) and AAAA (RFC
// 3596) records are returned under the first question's name, so the
// targets of a CNAME chain carry the name that was looked up. Nothing else
// of the packet is kept.
func parseDNSPacket(p []byte) []dnsAnswer {
	if len(p) < 1 {
		return nil
	}
	var udp []byte
	switch p[0] >> 4 {
	case 4:
		ihl := int(p[0]&0x0f) * 4
		if ihl < 20 || len(p) < ihl+8 || p[9] != 17 || binary.BigEndian.Uint16(p[6:8])&0x1fff != 0 || p[6]&0x20 != 0 {
			return nil
		}
		udp = p[ihl:]
	case 6:
		if len(p) < 48 || p[6] != 17 {
			return nil
		}
		udp = p[40:]
	default:
		return nil
	}
	if binary.BigEndian.Uint16(udp[0:2]) != 53 {
		return nil
	}
	n := int(binary.BigEndian.Uint16(udp[4:6]))
	if n < 8 || n > len(udp) {
		return nil
	}
	return parseDNSMessage(udp[8:n])
}

// parseDNSMessage reads a DNS response message (RFC 1035 section 4.1).
func parseDNSMessage(m []byte) []dnsAnswer {
	if len(m) < 12 {
		return nil
	}
	flags := binary.BigEndian.Uint16(m[2:4])
	// A response (QR), a standard query, no error.
	if flags&0x8000 == 0 || (flags>>11)&0x0f != 0 || flags&0x000f != 0 {
		return nil
	}
	qd, an := int(binary.BigEndian.Uint16(m[4:6])), int(binary.BigEndian.Uint16(m[6:8]))
	if qd != 1 || an == 0 || an > 64 {
		return nil
	}
	name, off, ok := dnsName(m, 12)
	if !ok || off+4 > len(m) {
		return nil
	}
	asked := cleanDNSName(name)
	if asked == "" {
		return nil
	}
	off += 4
	var out []dnsAnswer
	for i := 0; i < an; i++ {
		_, next, ok := dnsName(m, off)
		if !ok || next+10 > len(m) {
			return out
		}
		typ := binary.BigEndian.Uint16(m[next : next+2])
		class := binary.BigEndian.Uint16(m[next+2 : next+4])
		rdlen := int(binary.BigEndian.Uint16(m[next+8 : next+10]))
		data := next + 10
		if data+rdlen > len(m) {
			return out
		}
		if class == 1 {
			switch {
			case typ == 1 && rdlen == 4:
				out = append(out, dnsAnswer{Addr: netip.AddrFrom4([4]byte(m[data : data+4])), Name: asked})
			case typ == 28 && rdlen == 16:
				out = append(out, dnsAnswer{Addr: netip.AddrFrom16([16]byte(m[data : data+16])).Unmap(), Name: asked})
			}
		}
		off = data + rdlen
	}
	return out
}

// dnsName reads a possibly compressed name at off and returns it with the
// offset after it (after the first pointer, when there is one).
func dnsName(m []byte, off int) (string, int, bool) {
	var labels []string
	end, jumps, total := -1, 0, 0
	for {
		if off >= len(m) {
			return "", 0, false
		}
		l := int(m[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.Join(labels, "."), end, true
		case l&0xc0 == 0xc0:
			if off+1 >= len(m) {
				return "", 0, false
			}
			if end < 0 {
				end = off + 2
			}
			jumps++
			if jumps > 16 {
				return "", 0, false
			}
			off = int(binary.BigEndian.Uint16(m[off:off+2]) & 0x3fff)
		case l&0xc0 != 0:
			return "", 0, false
		default:
			if off+1+l > len(m) {
				return "", 0, false
			}
			total += l + 1
			if total > 255 {
				return "", 0, false
			}
			labels = append(labels, string(m[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// cleanDNSName lowercases a host name and keeps it only when it is made of
// letters, digits, hyphens, underscores and dots.
func cleanDNSName(s string) string {
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if s == "" || len(s) > 253 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return s
}
