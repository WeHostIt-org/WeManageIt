package netmesh

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"sync"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netguard"
)

// errICMP says what the agent needs to send ICMP.
var errICMP = errors.New("ICMP needs CAP_NET_RAW, root, or net.ipv4.ping_group_range to include the agent's group")

// errTrace says what a path capture needs.
var errTrace = errors.New("Path capture needs CAP_NET_RAW or root")

// listenICMP opens a datagram ICMP socket (no privilege on Linux), or a
// raw one; raw asks for a raw one only, which path capture needs to see
// the routers' answers.
func listenICMP(v6, raw bool) (pc *icmp.PacketConn, unprivileged bool, err error) {
	if err := netguard.Refused(); err != nil {
		return nil, false, err
	}
	dgram, rawNet, any := "udp4", "ip4:icmp", "0.0.0.0"
	if v6 {
		dgram, rawNet, any = "udp6", "ip6:ipv6-icmp", "::"
	}
	if !raw && runtime.GOOS != "windows" {
		if pc, err = icmp.ListenPacket(dgram, any); err == nil {
			return pc, true, nil
		}
	}
	if pc, err = icmp.ListenPacket(rawNet, any); err != nil {
		if raw {
			return nil, false, errTrace
		}
		return nil, false, errICMP
	}
	return pc, false, nil
}

func echoMessage(v6 bool, id, seq, size int) []byte {
	var typ icmp.Type = ipv4.ICMPTypeEcho
	if v6 {
		typ = ipv6.ICMPTypeEchoRequest
	}
	b, _ := (&icmp.Message{Type: typ, Body: &icmp.Echo{ID: id, Seq: seq, Data: make([]byte, size)}}).Marshal(nil)
	return b
}

func random16() int {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return int(binary.BigEndian.Uint16(b[:]))
}

func destination(a netip.Addr, unprivileged bool) net.Addr {
	if unprivileged {
		return &net.UDPAddr{IP: a.AsSlice()}
	}
	return &net.IPAddr{IP: a.AsSlice()}
}

func peerAddr(p net.Addr) netip.Addr {
	var ip net.IP
	switch p := p.(type) {
	case *net.IPAddr:
		ip = p.IP
	case *net.UDPAddr:
		ip = p.IP
	}
	a, _ := netip.AddrFromSlice(ip)
	return a.Unmap()
}

// measureICMP sends a round of echo requests.
func measureICMP(ctx context.Context, s Spec) ([]time.Duration, error) {
	a := s.Address.Unmap()
	v6 := a.Is6()
	pc, unprivileged, err := listenICMP(v6, false)
	if err != nil {
		return nil, err
	}
	defer pc.Close()
	proto := 1
	if v6 {
		proto = 58
	}
	id, base, dst := random16(), random16(), destination(a, unprivileged)
	buf := make([]byte, s.Size+256)
	var out []time.Duration
	for i := 0; i < s.Count; i++ {
		if i > 0 && !pause(ctx, s.Gap) {
			return out, ctx.Err()
		}
		seq := (base + i) & 0xffff
		start := time.Now()
		if _, err := pc.WriteTo(echoMessage(v6, id, seq, s.Size), dst); err != nil {
			// No route right now counts as lost, like any lost packet.
			continue
		}
		_ = pc.SetReadDeadline(start.Add(s.Timeout))
		for {
			n, peer, err := pc.ReadFrom(buf)
			if err != nil {
				break
			}
			took := time.Since(start)
			if peerAddr(peer) != a {
				continue
			}
			m, err := icmp.ParseMessage(proto, buf[:n])
			if err != nil || (m.Type != ipv4.ICMPTypeEchoReply && m.Type != ipv6.ICMPTypeEchoReply) {
				continue
			}
			// The kernel rewrites the identifier of unprivileged requests
			// and filters answers by it.
			if e, ok := m.Body.(*icmp.Echo); ok && e.Seq == seq && (unprivileged || e.ID == id) {
				out = append(out, took)
				break
			}
		}
	}
	return out, ctx.Err()
}

// tracePasses is how many probes each hop gets.
const tracePasses = 3

// Trace takes the path to an address with ICMP echo requests of growing
// hop limits: tracePasses of each, a hop limit at a time, all hops at once
// in each pass. It needs a raw socket.
func Trace(ctx context.Context, a netip.Addr) agentprotocol.NetMeshPath {
	a = a.Unmap()
	out := agentprotocol.NetMeshPath{At: time.Now().UTC(), Address: a.String(), Hops: []agentprotocol.NetMeshHop{}}
	if why := Refused(a); why != "" {
		out.Error = a.String() + " " + why
		return out
	}
	v6 := a.Is6()
	pc, _, err := listenICMP(v6, true)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer pc.Close()
	limit := func(ttl int) error {
		if v6 {
			return pc.IPv6PacketConn().SetHopLimit(ttl)
		}
		return pc.IPv4PacketConn().SetTTL(ttl)
	}
	id := random16()
	t := newTracer()
	var mu sync.Mutex
	done := make(chan struct{})
	// Answers are read as they come, so their times are right.
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for {
			n, peer, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			at := time.Now()
			if seq, final, ok := traceAnswer(buf[:n], v6, id); ok {
				mu.Lock()
				t.answer(seq, peerAddr(peer), final, at)
				mu.Unlock()
			}
		}
	}()
	for pass := 0; pass < tracePasses && ctx.Err() == nil; pass++ {
		mu.Lock()
		top := t.last()
		mu.Unlock()
		for ttl := 1; ttl <= top; ttl++ {
			if err := limit(ttl); err != nil {
				out.Error = err.Error()
				break
			}
			seq := pass*64 + ttl
			mu.Lock()
			t.sent(seq, ttl, time.Now())
			mu.Unlock()
			_, _ = pc.WriteTo(echoMessage(v6, id, seq, 32), destination(a, false))
			if !pause(ctx, 10*time.Millisecond) {
				break
			}
		}
		for waited := time.Duration(0); waited < 1500*time.Millisecond; waited += 25 * time.Millisecond {
			mu.Lock()
			complete := t.passDone(pass)
			mu.Unlock()
			if complete || !pause(ctx, 25*time.Millisecond) {
				break
			}
		}
	}
	pc.Close()
	<-done
	out.Hops, out.Reached = t.hops()
	return out
}

// traceAnswer reads the sequence number of the probe an ICMP message
// answers: an echo reply from the target, or a router's (or the target's)
// error quoting the probe.
func traceAnswer(b []byte, v6 bool, id int) (seq int, final, ok bool) {
	proto := 1
	if v6 {
		proto = 58
	}
	m, err := icmp.ParseMessage(proto, b)
	if err != nil {
		return 0, false, false
	}
	var quoted []byte
	switch body := m.Body.(type) {
	case *icmp.Echo:
		if m.Type != ipv4.ICMPTypeEchoReply && m.Type != ipv6.ICMPTypeEchoReply {
			return 0, false, false
		}
		return body.Seq, true, body.ID == id
	case *icmp.TimeExceeded:
		quoted = body.Data
	case *icmp.DstUnreach:
		quoted = body.Data
	default:
		return 0, false, false
	}
	// The quoted packet: its IP header, then our echo request's header.
	header := 40
	if !v6 {
		if len(quoted) < 20 {
			return 0, false, false
		}
		header = int(quoted[0]&15) * 4
	}
	if len(quoted) < header+8 {
		return 0, false, false
	}
	q := quoted[header:]
	if (v6 && q[0] != 128) || (!v6 && q[0] != 8) || int(binary.BigEndian.Uint16(q[4:])) != id {
		return 0, false, false
	}
	return int(binary.BigEndian.Uint16(q[6:])), false, true
}

// tracer collects a path's answers.
type tracer struct {
	probes map[int]struct {
		ttl int
		at  time.Time
	}
	answered map[int]bool
	hop      [agentprotocol.NetMeshMaxHops + 1]struct {
		address  netip.Addr
		sent     int
		received int
		total    time.Duration
	}
	// end is the lowest hop limit the target itself answered.
	end int
}

func newTracer() *tracer {
	return &tracer{probes: map[int]struct {
		ttl int
		at  time.Time
	}{}, answered: map[int]bool{}}
}

// last is the highest hop limit worth probing.
func (t *tracer) last() int {
	if t.end > 0 {
		return t.end
	}
	return agentprotocol.NetMeshMaxHops
}

func (t *tracer) sent(seq, ttl int, at time.Time) {
	t.probes[seq] = struct {
		ttl int
		at  time.Time
	}{ttl, at}
	t.hop[ttl].sent++
}

func (t *tracer) answer(seq int, from netip.Addr, final bool, at time.Time) {
	p, ok := t.probes[seq]
	if !ok || t.answered[seq] {
		return
	}
	t.answered[seq] = true
	h := &t.hop[p.ttl]
	if !h.address.IsValid() {
		h.address = from
	}
	h.received++
	h.total += at.Sub(p.at)
	if final && (t.end == 0 || p.ttl < t.end) {
		t.end = p.ttl
	}
}

// passDone says every probe of a pass up to the target was answered.
func (t *tracer) passDone(pass int) bool {
	if t.end == 0 {
		return false
	}
	for ttl := 1; ttl <= t.end; ttl++ {
		if !t.answered[pass*64+ttl] {
			return false
		}
	}
	return true
}

// hops lists the path up to the target, or up to the last hop that
// answered.
func (t *tracer) hops() ([]agentprotocol.NetMeshHop, bool) {
	end := t.end
	if end == 0 {
		for ttl := 1; ttl <= agentprotocol.NetMeshMaxHops; ttl++ {
			if t.hop[ttl].received > 0 {
				end = ttl
			}
		}
	}
	out := []agentprotocol.NetMeshHop{}
	for ttl := 1; ttl <= end; ttl++ {
		h := t.hop[ttl]
		x := agentprotocol.NetMeshHop{TTL: ttl, Sent: h.sent, Received: h.received}
		if h.received > 0 {
			x.Address, x.AvgUs = h.address.String(), int(h.total/time.Duration(h.received)/time.Microsecond)
		}
		out = append(out, x)
	}
	return out, t.end > 0
}
