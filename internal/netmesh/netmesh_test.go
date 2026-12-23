package netmesh

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"wemanageit/internal/agentprotocol"
)

func TestRefused(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "0.0.0.0", "::", "169.254.169.254", "169.254.1.1", "fe80::1", "224.0.0.1", "255.255.255.255", "ff02::1", "::ffff:127.0.0.1", "100.100.100.200", "fd00:ec2::254"} {
		if Refused(netip.MustParseAddr(s)) == "" {
			t.Errorf("%s is probed", s)
		}
	}
	for _, s := range []string{"10.0.0.1", "192.168.1.2", "100.64.0.9", "203.0.113.9", "2001:db8::1", "fd12::1"} {
		if why := Refused(netip.MustParseAddr(s)); why != "" {
			t.Errorf("%s %s", s, why)
		}
	}
	for _, method := range []string{"icmp", "tcp", "udp"} {
		if _, err := Measure(context.Background(), Spec{Method: method, Address: netip.MustParseAddr("127.0.0.1"), Port: 80, Count: 1}); err == nil {
			t.Errorf("%s measured loopback", method)
		}
	}
	if p := Trace(context.Background(), netip.MustParseAddr("169.254.169.254")); p.Error == "" || len(p.Hops) != 0 {
		t.Errorf("a metadata address was traced: %+v", p)
	}
}

func TestSummarize(t *testing.T) {
	ms := time.Millisecond
	r := Summarize("l", time.Now(), 5, []time.Duration{10 * ms, 12 * ms, 11 * ms, 40 * ms})
	if r.Sent != 5 || r.Received != 4 || r.MinUs != 10000 || r.MaxUs != 40000 || r.P50Us != 11000 || r.P95Us != 40000 || r.AvgUs != 18250 || r.JitterUs != 10666 {
		t.Fatalf("%+v", r)
	}
	if r = Summarize("l", time.Now(), 3, nil); r.Received != 0 || r.P95Us != 0 {
		t.Fatalf("%+v", r)
	}
}

// The responder answers only signed requests of its groups, never with
// more than it was sent.
func TestEcho(t *testing.T) {
	r, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Serve(ctx)
	group, key := uuid.New(), []byte("0123456789abcdef0123456789abcdef")
	r.SetKeys(map[string][]byte{group.String(): key, "short": []byte("x")})
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: r.Port()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ask := func(p []byte) []byte {
		buf := make([]byte, 2048)
		_, _ = conn.Write(p)
		_ = conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		n, err := conn.Read(buf)
		if err != nil {
			return nil
		}
		return buf[:n]
	}
	now := uint64(time.Now().UnixNano())
	good := echoPacket(echoRequest, group, now, 3, 200, key)
	got := ask(good)
	if g, round, seq, ok := echoParse(got, echoReply, func(uuid.UUID) []byte { return key }); !ok || g != group || round != now || seq != 3 || len(got) != len(good) {
		t.Fatalf("no answer: %d bytes", len(got))
	}
	bad := map[string][]byte{
		"wrong key":     echoPacket(echoRequest, group, now, 3, 200, []byte("another key, another key, wrong.")),
		"unknown group": echoPacket(echoRequest, uuid.New(), now, 3, 200, key),
		"a reply":       echoPacket(echoReply, group, now, 3, 200, key),
		"an old one":    echoPacket(echoRequest, group, now-uint64(echoFresh+5*time.Second), 3, 200, key),
		"a later one":   echoPacket(echoRequest, group, now+uint64(2*echoFresh), 3, 200, key),
		"no time":       echoPacket(echoRequest, group, 1<<63, 3, 200, key),
		"short":         good[:20],
		"noise":         []byte("hello"),
	}
	for name, p := range bad {
		if got := ask(p); got != nil {
			t.Errorf("%s was answered", name)
		}
	}
	// One address, maybe not the sender's own, gets only so many answers.
	for range 1000 {
		_, _ = conn.Write(good)
	}
	answers := 0
	for buf := make([]byte, 2048); ; answers++ {
		_ = conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		if _, err := conn.Read(buf); err != nil {
			break
		}
	}
	if answers == 0 || answers > 3*echoPerSource {
		t.Errorf("%d answers to one address", answers)
	}
	time.Sleep(time.Second)
	rtts, err := measureUDP(ctx, Spec{Address: netip.MustParseAddr("127.0.0.1"), Port: r.Port(), Count: 4, Size: 100, Timeout: 3 * time.Second, Gap: 5 * time.Millisecond, Group: group.String(), Key: key})
	if err != nil || len(rtts) != 4 {
		t.Fatalf("%v %v", rtts, err)
	}
}

func TestTCP(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	s := Spec{Address: netip.MustParseAddr("127.0.0.1"), Port: port, Count: 2, Timeout: 5 * time.Second, Gap: time.Millisecond}
	if rtts, err := measureTCP(context.Background(), s); err != nil || len(rtts) != 2 {
		t.Fatalf("open port: %v %v", rtts, err)
	}
	l.Close()
	// Refused is an answer: the host is there.
	if rtts, err := measureTCP(context.Background(), s); err != nil || len(rtts) != 2 {
		t.Fatalf("closed port: %v %v", rtts, err)
	}
}

func TestTraceAnswers(t *testing.T) {
	probe := echoMessage(false, 99, 65, 32)
	header := make([]byte, 20)
	header[0] = 0x45
	exceeded, _ := (&icmp.Message{Type: ipv4.ICMPTypeTimeExceeded, Body: &icmp.TimeExceeded{Data: append(header, probe...)}}).Marshal(nil)
	if seq, final, ok := traceAnswer(exceeded, false, 99); !ok || final || seq != 65 {
		t.Fatalf("router: %d %v %v", seq, final, ok)
	}
	if _, _, ok := traceAnswer(exceeded, false, 98); ok {
		t.Fatal("someone else's probe was counted")
	}
	reply, _ := (&icmp.Message{Type: ipv4.ICMPTypeEchoReply, Body: &icmp.Echo{ID: 99, Seq: 3}}).Marshal(nil)
	if seq, final, ok := traceAnswer(reply, false, 99); !ok || !final || seq != 3 {
		t.Fatalf("target: %d %v %v", seq, final, ok)
	}
	for _, b := range [][]byte{nil, {11}, exceeded[:12]} {
		if _, _, ok := traceAnswer(b, false, 99); ok {
			t.Fatal("a cut message was counted")
		}
	}
	// Hop 2 never answers, the target is hop 3 though probes went further.
	tr, at := newTracer(), time.Now()
	router, target := netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("10.9.0.1")
	for ttl := 1; ttl <= 5; ttl++ {
		tr.sent(ttl, ttl, at)
	}
	tr.answer(1, router, false, at.Add(time.Millisecond))
	tr.answer(5, target, true, at.Add(9*time.Millisecond))
	tr.answer(3, target, true, at.Add(3*time.Millisecond))
	tr.answer(3, target, true, at.Add(3*time.Millisecond))
	hops, reached := tr.hops()
	want := []agentprotocol.NetMeshHop{{TTL: 1, Address: "10.0.0.1", Sent: 1, Received: 1, AvgUs: 1000}, {TTL: 2, Sent: 1}, {TTL: 3, Address: "10.9.0.1", Sent: 1, Received: 1, AvgUs: 3000}}
	if !reached || len(hops) != 3 || hops[0] != want[0] || hops[1] != want[1] || hops[2] != want[2] || tr.last() != 3 {
		t.Fatalf("%v %+v", reached, hops)
	}
}
