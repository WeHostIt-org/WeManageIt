package agent

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func TestParseConntrackLine(t *testing.T) {
	lines := strings.Split(strings.TrimSpace(readFixture(t, "nf_conntrack.txt")), "\n")
	e, ok := parseConntrackLine(lines[0])
	if !ok || e.Proto != "tcp" || e.Src.String() != "10.0.0.5" || e.Dst.String() != "93.184.216.34" || e.Sport != 40000 || e.Dport != 443 ||
		e.Bytes != 1200 || e.RBytes != 90000 || e.Packets != 10 || e.RPackets != 12 || !e.Accounting || e.RSrc.String() != "93.184.216.34" {
		t.Fatalf("%+v", e)
	}
	// ICMP has no ports; IPv6 addresses; an unreplied connection.
	if e, ok = parseConntrackLine(lines[4]); !ok || e.Proto != "icmp" || e.Sport != 0 || e.Bytes != 84 {
		t.Fatalf("icmp %+v", e)
	}
	if e, ok = parseConntrackLine(lines[6]); !ok || e.Dst.String() != "2606:4700::1111" {
		t.Fatalf("ipv6 %+v", e)
	}
	if e, ok = parseConntrackLine(lines[7]); !ok || e.RBytes != 0 || e.Dport != 25 {
		t.Fatalf("unreplied %+v", e)
	}
	// conntrack -L -o extended without accounting.
	ext := strings.Split(strings.TrimSpace(readFixture(t, "conntrack-extended.txt")), "\n")
	if e, ok = parseConntrackLine(ext[0]); !ok || e.Accounting || e.Dport != 443 {
		t.Fatalf("extended %+v", e)
	}
	// Without the layer 3 fields (conntrack -L).
	if e, ok = parseConntrackLine("udp      17 29 src=10.0.0.5 dst=9.9.9.9 sport=43000 dport=123 src=9.9.9.9 dst=10.0.0.5 sport=123 dport=43000 mark=0 use=1"); !ok || e.Dport != 123 {
		t.Fatalf("plain %+v", e)
	}
	for _, bad := range []string{"", "conntrack v1.4.7 (conntrack-tools): 2 flow entries have been shown.", "ipv4 2 tcp 6 1 src=x dst=1.1.1.1", "ipv4 2 tcp 6 1 src=1.1.1.1 dst=2.2.2.2 sport=99999 dport=1"} {
		if _, ok := parseConntrackLine(bad); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func FuzzConntrackLine(f *testing.F) {
	for _, l := range strings.Split(readFixture(f, "nf_conntrack.txt"), "\n") {
		f.Add(l)
	}
	f.Fuzz(func(t *testing.T, line string) {
		if e, ok := parseConntrackLine(line); ok && (!e.Src.IsValid() || !e.Dst.IsValid() || e.Sport > 65535 || e.Bytes < 0) {
			t.Fatalf("%+v", e)
		}
	})
}

func TestParseSocketTable(t *testing.T) {
	text := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2222 1 0000000000000000 100 0 0 10 0\n" +
		"   1: 0500000A:9C40 22D8B85D:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 3333 1 0000000000000000 20 4 30 10 -1\n" +
		"   2: 0500000A:9C41 22D8B85D:01BB 06 00000000:00000000 03:00000000 00000000     0        0 0 3 0000000000000000\n"
	s := parseSocketTable(text, "tcp")
	if len(s) != 2 || !s[0].listening() || s[0].LPort != 22 || s[1].listening() || s[1].Local.String() != "10.0.0.5" || s[1].Remote.String() != "93.184.216.34" || s[1].RPort != 443 || s[1].Inode != "3333" {
		t.Fatalf("%+v", s)
	}
	// IPv4-mapped addresses in tcp6 are unmapped.
	s = parseSocketTable("h\n   0: 0000000000000000FFFF00000500000A:9C40 0000000000000000FFFF000022D8B85D:01BB 01 0:0 0:0 0 0 0 4444 1\n", "tcp")
	if len(s) != 1 || s[0].Local.String() != "10.0.0.5" {
		t.Fatalf("%+v", s)
	}
	if containerOfCgroup("0::/system.slice/docker-"+strings.Repeat("ab", 32)+".scope\n") != strings.Repeat("ab", 32) ||
		containerOfCgroup("12:pids:/docker/"+strings.Repeat("0f", 32)) != strings.Repeat("0f", 32) || containerOfCgroup("0::/user.slice") != "" {
		t.Fatal("cgroup")
	}
}

// fakeTraffic is a host whose connection table the test changes.
type fakeTraffic struct {
	table string
	now   time.Time
}

func (f *fakeTraffic) sources() trafficSources {
	return trafficSources{
		conntrack: func(context.Context) (string, string, error) { return f.table, "procfs", nil },
		sockets: func(time.Time) (map[string]sockOwner, bool) {
			return map[string]sockOwner{
				connKey("tcp", netip.MustParseAddr("10.0.0.5"), 40000, netip.MustParseAddr("93.184.216.34"), 443): {Process: "curl"},
				listenKey("tcp", 22): {Process: "sshd"},
				connKey("tcp", netip.MustParseAddr("2001:db8::5"), 40100, netip.MustParseAddr("2606:4700::1111"), 443): {Process: "node", ContainerID: "c2"},
			}, true
		},
		local: func() map[netip.Addr]bool {
			return map[netip.Addr]bool{netip.MustParseAddr("10.0.0.5"): true, netip.MustParseAddr("2001:db8::5"): true}
		},
		containers: func(context.Context) (map[netip.Addr]string, map[string]string) {
			return map[netip.Addr]string{netip.MustParseAddr("172.17.0.2"): "shop/web"}, map[string]string{"c2": "api"}
		},
		now: func() time.Time { return f.now },
		cpu: func() time.Duration { return 0 },
	}
}

func flowOf(t *testing.T, res agentprotocol.TrafficSample, dir, remote string, port int) agentprotocol.TrafficFlow {
	t.Helper()
	for _, f := range res.Flows {
		if f.Direction == dir && f.Remote == remote && f.Port == port {
			return f
		}
	}
	t.Fatalf("no %s flow to %s:%d in %+v", dir, remote, port, res.Flows)
	return agentprotocol.TrafficFlow{}
}

func TestTrafficSample(t *testing.T) {
	fix := readFixture(t, "nf_conntrack.txt")
	lines := strings.Split(strings.TrimSpace(fix), "\n")
	f := &fakeTraffic{table: strings.Join(lines[:2], "\n"), now: time.Date(2026, 12, 10, 12, 0, 30, 0, time.UTC)}
	st := &trafficState{}
	// The first sample only notes the counters.
	res := st.sample(context.Background(), f.sources(), agentprotocol.TrafficRequest{})
	if res.State != agentprotocol.TrafficOK || !res.Baseline || len(res.Flows) != 0 || res.Connections != 2 || !res.Accounting || res.Conntrack != "procfs" || !res.Sockets {
		t.Fatalf("baseline %+v", res)
	}
	// Too soon: nothing is read.
	f.now = f.now.Add(2 * time.Second)
	if res = st.sample(context.Background(), f.sources(), agentprotocol.TrafficRequest{}); res.State != agentprotocol.TrafficTooSoon {
		t.Fatalf("too soon %+v", res)
	}
	// The connections grew, and new ones began.
	f.now = f.now.Add(10 * time.Second)
	f.table = strings.Replace(fix, "packets=12 bytes=90000", "packets=20 bytes=190000", 1)
	res = st.sample(context.Background(), f.sources(), agentprotocol.TrafficRequest{})
	if res.State != agentprotocol.TrafficOK || res.Baseline {
		t.Fatalf("%+v", res)
	}
	out := flowOf(t, res, agentprotocol.FlowOut, "93.184.216.34", 443)
	if out.BytesIn != 100000 || out.BytesOut != 0 || out.Connections != 0 || out.Process != "curl" || !out.Minute.Equal(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("out %+v", out)
	}
	// SSH to the server: unchanged counters, no record.
	for _, fl := range res.Flows {
		if fl.Port == 22 {
			t.Fatalf("unchanged connection counted: %+v", fl)
		}
	}
	// A published port: in, to the container behind it.
	in := flowOf(t, res, agentprotocol.FlowIn, "198.51.100.7", 8080)
	if in.Container != "shop/web" || in.BytesIn != 700 || in.BytesOut != 5000 || in.Connections != 1 {
		t.Fatalf("in %+v", in)
	}
	// A container's lookup goes out under the container's name.
	dns := flowOf(t, res, agentprotocol.FlowOut, "1.1.1.1", 53)
	if dns.Container != "shop/web" || dns.Proto != "udp" || dns.BytesOut != 70 {
		t.Fatalf("dns %+v", dns)
	}
	// ICMP has no port; loopback is left out; IPv6 is read with its
	// process's container.
	if icmp := flowOf(t, res, agentprotocol.FlowOut, "8.8.8.8", 0); icmp.Proto != "icmp" {
		t.Fatalf("icmp %+v", icmp)
	}
	if v6 := flowOf(t, res, agentprotocol.FlowOut, "2606:4700::1111", 443); v6.Process != "node" || v6.Container != "api" {
		t.Fatalf("v6 %+v", v6)
	}
	for _, fl := range res.Flows {
		if strings.HasPrefix(fl.Remote, "127.") {
			t.Fatalf("loopback kept: %+v", fl)
		}
	}
	if res.Connections != 7 {
		t.Fatalf("connections %d", res.Connections)
	}
	// The row cap keeps the largest records and counts the rest.
	f.now = f.now.Add(10 * time.Second)
	f.table = strings.ReplaceAll(fix, "bytes=", "bytes=1")
	st.prev = map[string]ctCounters{}
	res = st.sample(context.Background(), f.sources(), agentprotocol.TrafficRequest{MaxRows: 2})
	if len(res.Flows) != 2 || res.Dropped == 0 || res.DroppedBytes == 0 || res.Flows[0].BytesIn+res.Flows[0].BytesOut < res.Flows[1].BytesIn+res.Flows[1].BytesOut {
		t.Fatalf("row cap %+v", res)
	}
}

func TestTrafficSampleCaps(t *testing.T) {
	// More connections than are tracked.
	var b strings.Builder
	for i := 0; i < agentprotocol.MaxTrafficTracked+10; i++ {
		fmt.Fprintf(&b, "ipv4 2 tcp 6 1 ESTABLISHED src=10.0.0.5 dst=192.0.2.%d sport=%d dport=443 packets=1 bytes=60 src=192.0.2.%d dst=10.0.0.5 sport=443 dport=%d packets=1 bytes=60\n", i%250, 1024+i%60000, i%250, 1024+i%60000)
	}
	f := &fakeTraffic{table: b.String(), now: time.Unix(0, 0)}
	st := &trafficState{}
	res := st.sample(context.Background(), f.sources(), agentprotocol.TrafficRequest{})
	if res.Untracked == 0 || len(st.prev) > agentprotocol.MaxTrafficTracked {
		t.Fatalf("untracked %d tracked %d", res.Untracked, len(st.prev))
	}
	if res.MemoryBytes <= 0 {
		t.Fatal("memory not estimated")
	}
	// The time budget: a clock that jumps past it stops the read.
	clock := time.Unix(100, 0)
	h := f.sources()
	h.now = func() time.Time { clock = clock.Add(10 * time.Millisecond); return clock }
	res = (&trafficState{}).sample(context.Background(), h, agentprotocol.TrafficRequest{})
	if !res.Truncated || res.Connections >= agentprotocol.MaxTrafficTracked {
		t.Fatalf("budget not kept: truncated=%v connections=%d", res.Truncated, res.Connections)
	}
	// A table that cannot be read.
	h.conntrack = func(context.Context) (string, string, error) {
		return "", "", errors.New("Connection tracking cannot be read")
	}
	if res = (&trafficState{}).sample(context.Background(), h, agentprotocol.TrafficRequest{}); res.State != agentprotocol.TrafficUnavailable || res.Message == "" {
		t.Fatalf("%+v", res)
	}
}

func TestSocketOwners(t *testing.T) {
	root := t.TempDir()
	proc := func(parts ...string) string { return filepath.Join(append([]string{root, "proc"}, parts...)...) }
	_ = os.MkdirAll(proc("net"), 0o755)
	_ = os.WriteFile(proc("net", "tcp"), []byte("h\n   0: 00000000:0016 00000000:0000 0A 0:0 0:0 0 0 0 2222 1\n   1: 0500000A:9C40 22D8B85D:01BB 01 0:0 0:0 0 0 0 3333 1\n"), 0o644)
	st := &trafficState{owner: map[string]sockOwner{"2222": {Process: "sshd"}, "3333": {Process: "curl"}}, scan: time.Now()}
	got, ok := st.socketOwners(proc, time.Now().Add(time.Second), time.Now())
	if !ok || got[listenKey("tcp", 22)].Process != "sshd" || got[connKey("tcp", netip.MustParseAddr("10.0.0.5"), 40000, netip.MustParseAddr("93.184.216.34"), 443)].Process != "curl" {
		t.Fatalf("%+v", got)
	}
	// The process table, through fd links, where links can be made.
	_ = os.MkdirAll(proc("42", "fd"), 0o755)
	_ = os.WriteFile(proc("42", "comm"), []byte("nginx\n"), 0o644)
	_ = os.WriteFile(proc("42", "cgroup"), []byte("0::/system.slice/docker-"+strings.Repeat("ab", 32)+".scope\n"), 0o644)
	if err := os.Symlink("socket:[3333]", proc("42", "fd", "7")); err != nil {
		t.Skip("symbolic links cannot be made here:", err)
	}
	owners := scanOwners(proc, time.Now().Add(time.Second))
	if owners["3333"].Process != "nginx" || owners["3333"].ContainerID != strings.Repeat("ab", 32) {
		t.Fatalf("%+v", owners)
	}
}

// dnsResponse builds a DNS answer for name in an IP and UDP packet, per
// RFC 1035 (with a CNAME and a compressed name) and RFC 3596 (AAAA).
func dnsResponse(v6 bool, name string, addrs ...netip.Addr) []byte {
	var m []byte
	m = append(m, 0x12, 0x34, 0x81, 0x80, 0, 1, 0, byte(len(addrs)+1), 0, 0, 0, 0)
	for _, l := range strings.Split(name, ".") {
		m = append(m, byte(len(l)))
		m = append(m, l...)
	}
	m = append(m, 0, 0, 1, 0, 1)
	// CNAME: name -> edge.example.net, then the addresses under a pointer
	// to the CNAME target.
	cname := []byte{4, 'e', 'd', 'g', 'e', 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'n', 'e', 't', 0}
	m = append(m, 0xc0, 12, 0, 5, 0, 1, 0, 0, 0, 60, 0, byte(len(cname)))
	target := len(m)
	m = append(m, cname...)
	for _, a := range addrs {
		typ, data := byte(1), a.AsSlice()
		if a.Is6() {
			typ = 28
		}
		m = append(m, 0xc0, byte(target), 0, typ, 0, 1, 0, 0, 0, 60, 0, byte(len(data)))
		m = append(m, data...)
	}
	udp := make([]byte, 8, 8+len(m))
	binary.BigEndian.PutUint16(udp[0:2], 53)
	binary.BigEndian.PutUint16(udp[2:4], 41000)
	binary.BigEndian.PutUint16(udp[4:6], uint16(8+len(m)))
	udp = append(udp, m...)
	if v6 {
		ip := make([]byte, 40)
		ip[0], ip[6] = 0x60, 17
		return append(ip, udp...)
	}
	ip := make([]byte, 20)
	ip[0], ip[9] = 0x45, 17
	return append(ip, udp...)
}

func TestParseDNSPacket(t *testing.T) {
	a4, a6 := netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("2606:2800:220:1::248")
	got := parseDNSPacket(dnsResponse(false, "WWW.Example.com", a4, a6))
	if len(got) != 2 || got[0].Addr != a4 || got[0].Name != "www.example.com" || got[1].Addr != a6 {
		t.Fatalf("%+v", got)
	}
	if got = parseDNSPacket(dnsResponse(true, "api.example.org", a4)); len(got) != 1 || got[0].Name != "api.example.org" {
		t.Fatalf("v6 %+v", got)
	}
	// A query (not a response), a fragment, another port, and a pointer
	// loop are refused.
	q := dnsResponse(false, "a.example", a4)
	q[20+8+2] &^= 0x80
	frag := dnsResponse(false, "a.example", a4)
	frag[6] = 0x20
	port := dnsResponse(false, "a.example", a4)
	port[21] = 54
	loop := dnsResponse(false, "a.example", a4)
	loop[20+8+12], loop[20+8+13] = 0xc0, 12
	for i, p := range [][]byte{q, frag, port, loop, nil, {0x45}} {
		if got := parseDNSPacket(p); len(got) != 0 {
			t.Fatalf("%d accepted: %+v", i, got)
		}
	}
}

func FuzzDNSPacket(f *testing.F) {
	f.Add(dnsResponse(false, "www.example.com", netip.MustParseAddr("192.0.2.1")))
	f.Add(dnsResponse(true, "a.b", netip.MustParseAddr("2001:db8::1")))
	f.Fuzz(func(t *testing.T, p []byte) {
		for _, a := range parseDNSPacket(p) {
			if !a.Addr.IsValid() || cleanDNSName(a.Name) != a.Name {
				t.Fatalf("%+v", a)
			}
		}
	})
}

// fakeCapture hands over packets, then waits.
type fakeCapture struct {
	mu      sync.Mutex
	packets [][]byte
	closed  bool
}

type timeoutErr struct{}

func (timeoutErr) Error() string { return "timeout" }
func (timeoutErr) Timeout() bool { return true }

func (c *fakeCapture) Read(buf []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.packets) == 0 {
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		c.mu.Lock()
		return 0, timeoutErr{}
	}
	p := c.packets[0]
	c.packets = c.packets[1:]
	return copy(buf, p), nil
}

func (c *fakeCapture) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}

func TestDNSWatcher(t *testing.T) {
	st := &trafficState{}
	cp := &fakeCapture{}
	for i := 0; i < dnsPerSecond+50; i++ {
		cp.packets = append(cp.packets, dnsResponse(false, fmt.Sprintf("h%d.example.com", i), netip.AddrFrom4([4]byte{192, 0, 2, byte(i)})))
	}
	open := func() (dnsCapture, error) { return cp, nil }
	// The first call starts the watcher, which may read every packet before
	// that call collects, so its names and drops count too.
	state, all, dropped := st.dnsNames(15, open)
	if state != "on" {
		t.Fatal(state)
	}
	deadline := time.Now().Add(5 * time.Second)
	var names []agentprotocol.TrafficName
	for time.Now().Before(deadline) {
		var d int
		_, names, d = st.dnsNames(15, open)
		all, dropped = append(all, names...), dropped+d
		cp.mu.Lock()
		left := len(cp.packets)
		cp.mu.Unlock()
		if left == 0 && len(all)+dropped >= dnsPerSecond+50 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Each packet is one name, read or dropped over the per-second limit.
	if len(all) == 0 || len(all)+dropped != dnsPerSecond+50 || all[0].Name == "" {
		t.Fatalf("names %d dropped %d", len(all), dropped)
	}
	_ = names
	st.stopDNS()
	cp.mu.Lock()
	closed := cp.closed
	cp.mu.Unlock()
	if !closed {
		t.Fatal("capture not closed")
	}
	// A capture that cannot open says why.
	if state, _, _ := st.dnsNames(15, func() (dnsCapture, error) { return nil, errors.New("operation not permitted") }); !strings.Contains(state, "operation not permitted") {
		t.Fatal(state)
	}
}

// BenchmarkTrafficSample measures one sample of a 20,000-connection table
// against the previous one.
func BenchmarkTrafficSample(b *testing.B) {
	var t1, t2 strings.Builder
	for i := 0; i < 20000; i++ {
		line := "ipv4 2 tcp 6 431999 ESTABLISHED src=10.0.0.5 dst=192.0.%d.%d sport=%d dport=443 packets=%d bytes=%d src=192.0.%d.%d dst=10.0.0.5 sport=443 dport=%d packets=%d bytes=%d [ASSURED] mark=0 zone=0 use=2\n"
		fmt.Fprintf(&t1, line, i/250%250, i%250, 1024+i, 10, 1000, i/250%250, i%250, 1024+i, 10, 5000)
		fmt.Fprintf(&t2, line, i/250%250, i%250, 1024+i, 20, 2000, i/250%250, i%250, 1024+i, 20, 9000)
	}
	f := &fakeTraffic{now: time.Unix(0, 0)}
	h := f.sources()
	h.now = time.Now
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		st := &trafficState{}
		f.table = t1.String()
		st.sample(context.Background(), h, agentprotocol.TrafficRequest{})
		st.last = time.Time{}
		f.table = t2.String()
		res := st.sample(context.Background(), h, agentprotocol.TrafficRequest{})
		if len(res.Flows) == 0 {
			b.Fatal("no flows")
		}
	}
}
