package agent

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func TestListeningSockets(t *testing.T) {
	var socks []sockEntry
	socks = append(socks, parseSocketTable(fixture(t, "proc-net-tcp.txt"), "tcp")...)
	socks = append(socks, parseSocketTable(fixture(t, "proc-net-tcp6.txt"), "tcp")...)
	socks = append(socks, parseSocketTable(fixture(t, "proc-net-udp.txt"), "udp")...)
	cid := strings.Repeat("ab", 32)
	owners := map[string]sockOwner{"1001": {Process: "sshd"}, "1002": {Process: "postgres"}, "1004": {Process: "traefik", ContainerID: cid}, "1005": {Process: "systemd-resolve"}, "1006": {Process: "docker-proxy"}}
	got, truncated := listeningSockets(socks, owners, map[string]string{cid: "edge/traefik"}, 0)
	if truncated {
		t.Fatal("truncated")
	}
	want := []agentprotocol.ListeningSocket{
		{Proto: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd"},
		{Proto: "udp", Address: "127.0.0.53", Port: 53, Process: "systemd-resolve"},
		{Proto: "tcp", Address: "::", Port: 443, Process: "traefik", Container: "edge/traefik"},
		{Proto: "tcp", Address: "127.0.0.1", Port: 5432, Process: "postgres"},
		{Proto: "tcp", Address: "0.0.0.0", Port: 8080, Process: "docker-proxy"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("socket %d: got %+v want %+v", i, got[i], want[i])
		}
	}
	// The connected sockets (an SSH session and a DNS query) are not
	// listening, and the duplicate line for port 22 counts once.
	if got, truncated := listeningSockets(socks, owners, nil, 2); len(got) != 2 || !truncated {
		t.Fatalf("cap: %d %v", len(got), truncated)
	}
}

func TestInterfaceAddresses(t *testing.T) {
	ifaces := []net.Interface{{Index: 1, Name: "lo", Flags: net.FlagUp | net.FlagLoopback}, {Index: 2, Name: "eth0", Flags: net.FlagUp}, {Index: 3, Name: "eth1"}}
	addrs := map[string][]net.Addr{
		"lo":   {&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)}},
		"eth0": {&net.IPNet{IP: net.ParseIP("100.24.0.10"), Mask: net.CIDRMask(24, 32)}, &net.IPNet{IP: net.ParseIP("2600:1f18::10"), Mask: net.CIDRMask(64, 128)}},
		"eth1": {&net.IPNet{IP: net.ParseIP("100.24.9.9"), Mask: net.CIDRMask(24, 32)}},
	}
	got, cut := interfaceAddresses(func() ([]net.Interface, error) { return ifaces, nil }, func(i net.Interface) ([]net.Addr, error) { return addrs[i.Name], nil })
	if cut || len(got) != 2 || got[0] != (agentprotocol.InterfaceAddress{Interface: "eth0", Address: "100.24.0.10"}) || got[1].Address != "2600:1f18::10" {
		t.Fatalf("got %+v %v (loopback and down interfaces are left out)", got, cut)
	}
}

// fakeNet answers scan connections without touching the network, and
// records every address dialled.
type fakeNet struct {
	mu     sync.Mutex
	dialed []string
	answer func(ctx context.Context, address string) (net.Conn, error)
}

func (f *fakeNet) dial(ctx context.Context, network, address string) (net.Conn, error) {
	f.mu.Lock()
	f.dialed = append(f.dialed, network+" "+address)
	f.mu.Unlock()
	if f.answer == nil {
		return nil, syscall.ECONNREFUSED
	}
	return f.answer(ctx, address)
}

func testScanner(f *fakeNet) scanner {
	return scanner{dial: f.dial, refuse: agentprotocol.ScanRefusal, now: time.Now}
}

// TestScanRefusesTargets: private, loopback, link-local, metadata, shared,
// documentation and scoped addresses and names are refused before any
// connection, and only public IP literals are dialled.
func TestScanRefusesTargets(t *testing.T) {
	f := &fakeNet{}
	s := testScanner(f)
	in := agentprotocol.ExposureScanRequest{RatePerSecond: 20, Targets: []agentprotocol.ScanTarget{
		{Address: "10.0.0.5", Ports: []int{22}},
		{Address: "127.0.0.1", Ports: []int{22}},
		{Address: "169.254.169.254", Ports: []int{80}},
		{Address: "fd00:ec2::254", Ports: []int{80}},
		{Address: "100.64.1.1", Ports: []int{22}},
		{Address: "192.168.1.1", Ports: []int{22}},
		{Address: "203.0.113.9", Ports: []int{22}},
		{Address: "::ffff:10.1.2.3", Ports: []int{22}},
		{Address: "fe80::1%eth0", Ports: []int{22}},
		{Address: "example.com", Ports: []int{443}},
		{Address: "100.24.0.10", Ports: []int{22, 23}, Names: []string{"shop.example.com"}},
	}}
	res := s.run(context.Background(), in)
	if len(res.Refused) != 10 {
		t.Fatalf("refused %+v", res.Refused)
	}
	reasons := map[string]string{}
	for _, r := range res.Refused {
		reasons[r.Address] = r.Reason
	}
	for addr, want := range map[string]string{"10.0.0.5": "Private network", "127.0.0.1": "Loopback", "169.254.169.254": "Cloud metadata service", "fd00:ec2::254": "Cloud metadata service",
		"100.64.1.1": "Shared address space (carrier-grade NAT)", "203.0.113.9": "Documentation", "::ffff:10.1.2.3": "Private network", "example.com": "Not an IP address"} {
		if reasons[addr] != want {
			t.Errorf("%s refused as %q, want %q", addr, reasons[addr], want)
		}
	}
	if strings.Join(f.dialed, ",") != "tcp 100.24.0.10:22,tcp 100.24.0.10:23" && strings.Join(f.dialed, ",") != "tcp 100.24.0.10:23,tcp 100.24.0.10:22" {
		t.Fatalf("dialled %v: only the public literal may be dialled", f.dialed)
	}
	if res.Attempted != 2 || res.Ports[0].State != agentprotocol.PortClosed {
		t.Fatalf("result %+v", res)
	}
}

// TestScanRefusesOtherSpellings: decimal, octal, hex and short IPv4
// spellings, IPv4 in IPv6 forms other than the mapped one, ports out of
// range and a name with a trailing dot never reach the dialler.
func TestScanRefusesOtherSpellings(t *testing.T) {
	f := &fakeNet{}
	s := testScanner(f)
	var targets []agentprotocol.ScanTarget
	for _, a := range []string{"2130706433", "0x7f.0.0.1", "0177.0.0.1", "127.1", "100.24.0.010", "::127.0.0.1", "::ffff:0:127.0.0.1", "64:ff9b::a9fe:a9fe", "[100.24.0.10]", "100.24.0.10:22", "localhost.", " 10.0.0.1 "} {
		targets = append(targets, agentprotocol.ScanTarget{Address: a, Ports: []int{22}})
	}
	targets = append(targets, agentprotocol.ScanTarget{Address: "100.24.0.11", Ports: []int{0, -1, 65536, 70000}})
	res := s.run(context.Background(), agentprotocol.ExposureScanRequest{RatePerSecond: 20, Targets: targets})
	if len(f.dialed) != 0 || res.Attempted != 0 || len(res.Refused) != len(targets) {
		t.Fatalf("dialled %v, refused %+v", f.dialed, res.Refused)
	}
}

func TestScanCaps(t *testing.T) {
	s := testScanner(&fakeNet{})
	many := make([]agentprotocol.ScanTarget, agentprotocol.MaxScanTargets+1)
	for i := range many {
		many[i] = agentprotocol.ScanTarget{Address: "100.24.0.10", Ports: []int{22}}
	}
	if res := s.run(context.Background(), agentprotocol.ExposureScanRequest{Targets: many}); res.State != agentprotocol.ExposureError {
		t.Fatalf("too many targets: %+v", res)
	}
	ports := make([]int, agentprotocol.MaxScanPorts+1)
	for i := range ports {
		ports[i] = i + 1
	}
	res := s.run(context.Background(), agentprotocol.ExposureScanRequest{Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.10", Ports: ports}}})
	if len(res.Refused) != 1 || res.Attempted != 0 {
		t.Fatalf("too many ports: %+v", res.Refused)
	}
	rate, conc, timeout, total := clampScan(agentprotocol.ExposureScanRequest{RatePerSecond: 1000, Concurrency: 100, TimeoutMillis: 60000, Seconds: 3600})
	if rate != agentprotocol.MaxScanRate || conc != agentprotocol.MaxScanConcurrency || timeout != 3*time.Second || total != agentprotocol.MaxScanSeconds*time.Second {
		t.Fatalf("caps %d %d %v %v", rate, conc, timeout, total)
	}
	// The pace holds whatever Core asks: 10 ports at 20 a second take about
	// half a second.
	f := &fakeNet{}
	s = testScanner(f)
	start := time.Now()
	res = s.run(context.Background(), agentprotocol.ExposureScanRequest{RatePerSecond: 1000, Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.10", Ports: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}}}})
	if took := time.Since(start); took < 400*time.Millisecond || res.Attempted != 10 {
		t.Fatalf("10 ports took %v (%d attempted)", took, res.Attempted)
	}
}

// TestScanStopsWhenCancelled: Core's kill switch or Stop cancels the task;
// what is left is reported as skipped.
func TestScanStopsWhenCancelled(t *testing.T) {
	f := &fakeNet{answer: func(ctx context.Context, address string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	s := testScanner(f)
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	ports := make([]int, 100)
	for i := range ports {
		ports[i] = 1000 + i
	}
	res := s.run(ctx, agentprotocol.ExposureScanRequest{RatePerSecond: 20, TimeoutMillis: 200, Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.10", Ports: ports}}})
	if res.Skipped == 0 || res.Attempted+res.Skipped != 100 || res.Message == "" {
		t.Fatalf("attempted %d skipped %d", res.Attempted, res.Skipped)
	}
	for _, p := range res.Ports {
		if p.State != agentprotocol.PortFiltered {
			t.Fatalf("timeout read as %s", p.State)
		}
	}
}

func TestScanBannerAndCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	tlsAddr := srv.Listener.Addr().String()
	f := &fakeNet{answer: func(ctx context.Context, address string) (net.Conn, error) {
		switch address {
		case "100.24.0.10:22":
			client, server := net.Pipe()
			go func() {
				_, _ = server.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n\x00\x01"))
				time.Sleep(50 * time.Millisecond)
				server.Close()
			}()
			return client, nil
		case "100.24.0.10:443":
			// The local test server stands in for the address.
			return (&net.Dialer{}).DialContext(ctx, "tcp", tlsAddr)
		}
		return nil, errors.New("connect: connection refused")
	}}
	s := testScanner(f)
	in := agentprotocol.ExposureScanRequest{Banners: true, TLS: true, RatePerSecond: 20, Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.10", Ports: []int{22, 443, 3306}, Names: []string{"example.com", "*.bad", "10.0.0.1"}}}}
	res := s.run(context.Background(), in)
	byPort := map[int]agentprotocol.ScanPort{}
	for _, p := range res.Ports {
		byPort[p.Port] = p
	}
	if p := byPort[22]; p.State != agentprotocol.PortOpen || p.Banner != "SSH-2.0-OpenSSH_9.6 .." {
		t.Fatalf("ssh %+v", p)
	}
	if byPort[3306].State != agentprotocol.PortClosed {
		t.Fatalf("mysql %+v", byPort[3306])
	}
	c := byPort[443].TLS
	if c == nil || c.Error != "" || c.Name != "example.com" || c.Trusted || c.Problem == "" || c.NotAfter.IsZero() {
		t.Fatalf("certificate (self-signed, untrusted) %+v", c)
	}
	// The certificate is read on the port's own connection: one connection
	// a port, so the rate cap holds for TLS ports too.
	tlsDials := 0
	for _, d := range f.dialed {
		if d == "tcp 100.24.0.10:443" {
			tlsDials++
		}
	}
	if tlsDials != 1 {
		t.Fatalf("port 443 dialled %d times", tlsDials)
	}
	// With the test server's authority as the roots, the name verifies.
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	s.roots = roots
	res = s.run(context.Background(), agentprotocol.ExposureScanRequest{TLS: true, Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.10", Ports: []int{443}, Names: []string{"example.com"}}}})
	if c := res.Ports[0].TLS; c == nil || !c.Trusted {
		t.Fatalf("trusted %+v", c)
	}
	for _, d := range f.dialed {
		if _, err := netip.ParseAddrPort(strings.TrimPrefix(d, "tcp ")); err != nil {
			t.Fatalf("dialled a name: %s", d)
		}
	}
}

func TestScanNeedsTheFlag(t *testing.T) {
	c := &Client{}
	body, _ := json.Marshal(agentprotocol.ExposureScanRequest{Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.10", Ports: []int{22}}}})
	res := c.exposureScan(context.Background(), agentprotocol.Task{Kind: agentprotocol.ExposureScanTask, Body: body})
	if res.State != agentprotocol.ExposureUnavailable || !strings.Contains(res.Message, "-exposure-scanner") {
		t.Fatalf("%+v", res)
	}
	if got := (Config{ExposureScanner: true}).Options(); !strings.Contains(strings.Join(got, ","), "exposure-scanner") {
		t.Fatalf("options %v", got)
	}
	if l := c.exposureListen(context.Background(), agentprotocol.Task{Kind: agentprotocol.ExposureListenTask}); l.State != agentprotocol.ExposureUnavailable || l.Sockets == nil || l.Addresses == nil {
		t.Fatalf("listen without -host-root %+v", l)
	}
}

func TestCleanBanner(t *testing.T) {
	for in, want := range map[string]string{
		"220 mail.example.com ESMTP Postfix\r\n": "220 mail.example.com ESMTP Postfix",
		"\x00\xffHi\tthere\n\n":                  "..Hi there",
		"":                                       "",
	} {
		if got := cleanBanner([]byte(in)); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func FuzzCleanBanner(f *testing.F) {
	f.Add([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
	f.Add([]byte{0, 1, 2, 0xff, ' ', '\n'})
	f.Fuzz(func(t *testing.T, b []byte) {
		s := cleanBanner(b)
		if len(s) > 2*agentprotocol.MaxBannerBytes {
			t.Fatalf("banner of %d bytes", len(s))
		}
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 || s[i] > 0x7e {
				t.Fatalf("unprintable %q", s)
			}
		}
	})
}

func FuzzValidTLSName(f *testing.F) {
	f.Add("shop.example.com")
	f.Add("*.example.com")
	f.Add("10.0.0.1")
	f.Fuzz(func(t *testing.T, n string) {
		if validTLSName(n) {
			if _, err := netip.ParseAddr(n); err == nil || len(n) > 253 || strings.ContainsAny(n, " /:*") {
				t.Fatalf("accepted %q", n)
			}
		}
	})
}
