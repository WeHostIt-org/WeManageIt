package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"wemanageit/internal/netguard"
)

// ICMP cannot go through Env.Dial (it is not a stream or datagram socket a
// dialer can open), so ping always uses this host's own sockets; an agent
// pings from its own host.

const (
	pingMaxCount = 100
	pingMaxSize  = 65500
)

// pingInterval is the wait between echo requests, as ping(8)'s default.
var pingInterval = time.Second

func init() {
	Register("ping", checkPing)
	RegisterValidator("ping", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		if s.PingCount < 0 || s.PingCount > pingMaxCount {
			return fmt.Errorf("ping count must be between 1 and %d", pingMaxCount)
		}
		if s.PacketSize < 0 || s.PacketSize > pingMaxSize {
			return fmt.Errorf("packet size must be between 1 and %d", pingMaxSize)
		}
		if s.PingPerRequestTimeout < 0 {
			return errors.New("per-request timeout cannot be negative")
		}
		return oneOf("IP family", s.IPFamily, "4", "6")
	})
}

// checkPing sends ICMP echo requests and is up when any reply arrives.
func checkPing(ctx context.Context, s *Spec, env *Env) Result {
	count := min(max(s.PingCount, 1), pingMaxCount)
	size := s.PacketSize
	if size <= 0 {
		size = 56
	}
	size = min(size, pingMaxSize)
	per := time.Duration(s.PingPerRequestTimeout) * time.Millisecond
	if per <= 0 {
		per = 2 * time.Second
	}

	ip, err := pingResolve(ctx, s, env)
	if err != nil {
		return fail("%s", netErrText(err))
	}
	v6 := ip.To4() == nil
	pc, unprivileged, err := pingListen(v6)
	if err != nil {
		return fail("%s", err)
	}
	defer pc.Close()

	var dst net.Addr = &net.IPAddr{IP: ip}
	if unprivileged {
		dst = &net.UDPAddr{IP: ip}
	}
	var idb [2]byte
	rand.Read(idb[:])
	id := int(binary.BigEndian.Uint16(idb[:]))
	buf := make([]byte, size+128)
	var rtts []time.Duration
	for seq := 1; seq <= count; seq++ {
		if seq > 1 {
			select {
			case <-ctx.Done():
				return pingSummary(seq-1, rtts)
			case <-time.After(pingInterval):
			}
		}
		pkt, err := pingEcho(v6, id, seq, size)
		if err != nil {
			return fail("%s", err)
		}
		sent := time.Now()
		if _, err := pc.WriteTo(pkt, dst); err != nil {
			if ctx.Err() != nil {
				return pingSummary(seq-1, rtts)
			}
			return fail("sending echo request: %s", netErrText(err))
		}
		deadline := sent.Add(per)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		pc.SetReadDeadline(deadline)
		for {
			n, peer, err := pc.ReadFrom(buf)
			if err != nil {
				break // timed out: no reply for this request
			}
			if !pingSamePeer(peer, ip) {
				continue
			}
			// The kernel rewrites the identifier of unprivileged echo
			// requests and filters replies by it.
			if pingMatch(buf[:n], v6, id, seq, !unprivileged) {
				rtts = append(rtts, time.Since(sent))
				break
			}
		}
		if ctx.Err() != nil {
			return pingSummary(seq, rtts)
		}
	}
	return pingSummary(count, rtts)
}

// pingResolve finds the address to ping in the spec's IP family,
// preferring IPv4 when no family is set.
func pingResolve(ctx context.Context, s *Spec, env *Env) (net.IP, error) {
	host := strings.Trim(s.Hostname, "[]")
	network := "ip"
	switch s.IPFamily {
	case "4":
		network = "ip4"
	case "6":
		network = "ip6"
	}
	if ip := net.ParseIP(host); ip != nil {
		if (network == "ip4" && ip.To4() == nil) || (network == "ip6" && ip.To4() != nil) {
			return nil, fmt.Errorf("%s is not an IPv%s address", host, s.IPFamily)
		}
		return ip, nil
	}
	ips, err := env.resolver().LookupIP(ctx, network, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if ip.To4() != nil {
			return ip, nil
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("cannot resolve %s: no addresses", host)
	}
	return ips[0], nil
}

// pingListen opens an unprivileged ICMP datagram socket, or a raw one.
func pingListen(v6 bool) (*icmp.PacketConn, bool, error) {
	if err := netguard.Refused(); err != nil {
		return nil, false, err
	}
	dgram, raw, addr := "udp4", "ip4:icmp", "0.0.0.0"
	if v6 {
		dgram, raw, addr = "udp6", "ip6:ipv6-icmp", "::"
	}
	pc, uerr := icmp.ListenPacket(dgram, addr)
	if uerr == nil {
		return pc, true, nil
	}
	pc, rerr := icmp.ListenPacket(raw, addr)
	if rerr == nil {
		return pc, false, nil
	}
	if runtime.GOOS == "linux" {
		return nil, false, errors.New("ping needs net.ipv4.ping_group_range to include Core's group, or CAP_NET_RAW")
	}
	return nil, false, fmt.Errorf("ping needs permission to open a raw ICMP socket (run as administrator or root): %s", netErrText(rerr))
}

// pingEcho builds an echo request with size bytes of payload.
func pingEcho(v6 bool, id, seq, size int) ([]byte, error) {
	var typ icmp.Type = ipv4.ICMPTypeEcho
	if v6 {
		typ = ipv6.ICMPTypeEchoRequest
	}
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i)
	}
	m := icmp.Message{Type: typ, Body: &icmp.Echo{ID: id, Seq: seq, Data: data}}
	// The kernel fills in the ICMPv6 checksum.
	return m.Marshal(nil)
}

// pingMatch says whether b is the echo reply to request seq (and id when
// checkID is set).
func pingMatch(b []byte, v6 bool, id, seq int, checkID bool) bool {
	proto := 1
	if v6 {
		proto = 58
	}
	m, err := icmp.ParseMessage(proto, b)
	if err != nil {
		return false
	}
	if m.Type != ipv4.ICMPTypeEchoReply && m.Type != ipv6.ICMPTypeEchoReply {
		return false
	}
	e, ok := m.Body.(*icmp.Echo)
	if !ok || e.Seq != seq&0xffff {
		return false
	}
	return !checkID || e.ID == id&0xffff
}

func pingSamePeer(peer net.Addr, ip net.IP) bool {
	switch p := peer.(type) {
	case *net.IPAddr:
		return p.IP.Equal(ip)
	case *net.UDPAddr:
		return p.IP.Equal(ip)
	}
	return false
}

// pingSummary is the Result for sent requests and the replies' round trips.
func pingSummary(sent int, rtts []time.Duration) Result {
	if sent < 1 {
		sent = 1
	}
	if len(rtts) == 0 {
		return fail("0/%d replies", sent)
	}
	var sum time.Duration
	for _, d := range rtts {
		sum += d
	}
	avg := sum / time.Duration(len(rtts))
	r := ok("%d/%d replies, avg %s", len(rtts), sent, msLabel(avg))
	r.Latency = avg
	return r
}

// msLabel formats a duration in milliseconds: "0.4 ms", "12 ms".
func msLabel(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	if ms < 0 {
		ms = -ms
	}
	if ms < 10 {
		return fmt.Sprintf("%.1f ms", float64(d)/float64(time.Millisecond))
	}
	return fmt.Sprintf("%.0f ms", float64(d)/float64(time.Millisecond))
}
