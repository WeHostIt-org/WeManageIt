package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Exposure (Firewall Management FW4): what a server listens on, read from
// the kernel's socket tables, and the external scan an agent started with
// -exposure-scanner runs for Core. Neither runs a command.

// exposureOwnerBudget bounds the walk of the process table that names the
// owners of listening sockets.
const exposureOwnerBudget = 250 * time.Millisecond

// exposureListen answers an ExposureListenTask, read-only.
func (c *Client) exposureListen(ctx context.Context, task agentprotocol.Task) agentprotocol.ExposureListen {
	start := time.Now()
	var in agentprotocol.ExposureListenRequest
	if len(task.Body) > 0 && (len(task.Body) > 4096 || json.Unmarshal(task.Body, &in) != nil) {
		return emptyListen(agentprotocol.ExposureError, "Invalid request")
	}
	if c.config.HostRoot == "" {
		return emptyListen(agentprotocol.ExposureUnavailable, "Start the agent with -host-root to read what the host listens on")
	}
	if c.windows() {
		return c.windowsExposure(ctx, in.MaxSockets)
	}
	if same, known := c.sameNetns(); known && !same {
		return emptyListen(agentprotocol.ExposureUnavailable, "The agent does not share the host's network namespace; run it with network_mode: host and pid: host, or as the native agent, to read the host's listening ports")
	}
	var socks []sockEntry
	read := false
	for _, file := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, err := os.ReadFile(c.proc("net", file))
		if err != nil {
			continue
		}
		read = true
		socks = append(socks, parseSocketTable(string(b), strings.TrimSuffix(file, "6"))...)
	}
	if !read {
		return emptyListen(agentprotocol.ExposureUnavailable, "The socket tables in /proc/net cannot be read")
	}
	deadline := start.Add(exposureOwnerBudget)
	owners := scanOwners(c.proc, deadline)
	names := map[string]string{}
	if c.docker != nil {
		_, names = c.containerAddrs(ctx)
	}
	res := agentprotocol.ExposureListen{State: agentprotocol.ExposureOK, CheckedAt: time.Now().UTC()}
	res.Sockets, res.Truncated = listeningSockets(socks, owners, names, in.MaxSockets)
	var cut bool
	res.Addresses, cut = interfaceAddresses(net.Interfaces, func(i net.Interface) ([]net.Addr, error) { return i.Addrs() })
	res.Truncated = res.Truncated || cut || time.Now().After(deadline)
	res.TookMillis = time.Since(start).Milliseconds()
	return res
}

func emptyListen(state, msg string) agentprotocol.ExposureListen {
	return agentprotocol.ExposureListen{State: state, Message: msg, Sockets: []agentprotocol.ListeningSocket{}, Addresses: []agentprotocol.InterfaceAddress{}, CheckedAt: time.Now().UTC()}
}

// listeningSockets keeps the listening sockets of the socket tables, one
// per protocol, bound address and port, with the process and container
// holding them, sorted by port. truncated is set past max.
func listeningSockets(socks []sockEntry, owners map[string]sockOwner, names map[string]string, max int) ([]agentprotocol.ListeningSocket, bool) {
	if max <= 0 || max > agentprotocol.MaxListenSockets {
		max = agentprotocol.MaxListenSockets
	}
	seen := map[string]bool{}
	out := []agentprotocol.ListeningSocket{}
	truncated := false
	for _, s := range socks {
		if !s.listening() || s.LPort <= 0 || s.LPort > 65535 {
			continue
		}
		key := s.Proto + "|" + s.Local.String() + "|" + strconv.Itoa(s.LPort)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(out) >= max {
			truncated = true
			continue
		}
		l := agentprotocol.ListeningSocket{Proto: s.Proto, Address: s.Local.String(), Port: s.LPort}
		if o, ok := owners[s.Inode]; ok {
			l.Process = o.Process
			if o.ContainerID != "" {
				l.Container = names[o.ContainerID]
				if l.Container == "" {
					l.Container = o.ContainerID[:12]
				}
			}
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		if out[i].Proto != out[j].Proto {
			return out[i].Proto < out[j].Proto
		}
		return out[i].Address < out[j].Address
	})
	return out, truncated
}

// interfaceAddresses lists the addresses of interfaces that are up and not
// loopback.
func interfaceAddresses(list func() ([]net.Interface, error), addrs func(net.Interface) ([]net.Addr, error)) ([]agentprotocol.InterfaceAddress, bool) {
	out := []agentprotocol.InterfaceAddress{}
	ifaces, err := list()
	if err != nil {
		return out, false
	}
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, err := addrs(i)
		if err != nil {
			continue
		}
		for _, a := range as {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			if len(out) >= agentprotocol.MaxInterfaceAddresses {
				return out, true
			}
			out = append(out, agentprotocol.InterfaceAddress{Interface: i.Name, Address: p.Addr().Unmap().WithZone("").String()})
		}
	}
	return out, false
}

// scanner runs an external scan; tests replace dial and roots.
type scanner struct {
	// dial opens a TCP connection to an address:port literal.
	dial func(ctx context.Context, network, address string) (net.Conn, error)
	// refuse is agentprotocol.ScanRefusal; never replaced outside tests of
	// the dialling itself.
	refuse func(netip.Addr) string
	roots  *x509.CertPool
	now    func() time.Time
}

// exposureScan answers an ExposureScanTask, from an agent started with
// -exposure-scanner only.
func (c *Client) exposureScan(ctx context.Context, task agentprotocol.Task) agentprotocol.ExposureScanResult {
	if !c.config.ExposureScanner {
		return emptyScan(agentprotocol.ExposureUnavailable, "Restart the agent with -exposure-scanner to scan from this Server")
	}
	var in agentprotocol.ExposureScanRequest
	if len(task.Body) == 0 || len(task.Body) > 256<<10 || json.Unmarshal(task.Body, &in) != nil {
		return emptyScan(agentprotocol.ExposureError, "Invalid request")
	}
	s := scanner{dial: (&net.Dialer{}).DialContext, refuse: agentprotocol.ScanRefusal, now: time.Now}
	return s.run(ctx, in)
}

func emptyScan(state, msg string) agentprotocol.ExposureScanResult {
	return agentprotocol.ExposureScanResult{State: state, Message: msg, Ports: []agentprotocol.ScanPort{}, Refused: []agentprotocol.ScanRefused{}, CheckedAt: time.Now().UTC()}
}

// clampScan applies the agent's caps to a request's pace.
func clampScan(in agentprotocol.ExposureScanRequest) (rate, concurrency int, timeout, total time.Duration) {
	bound := func(v, def, max int) int {
		if v <= 0 {
			return def
		}
		return min(v, max)
	}
	rate = bound(in.RatePerSecond, 10, agentprotocol.MaxScanRate)
	concurrency = bound(in.Concurrency, 4, agentprotocol.MaxScanConcurrency)
	timeout = time.Duration(bound(in.TimeoutMillis, 1500, agentprotocol.MaxScanTimeoutMillis)) * time.Millisecond
	total = time.Duration(bound(in.Seconds, 120, agentprotocol.MaxScanSeconds)) * time.Second
	return
}

// tlsPorts are ports usually spoken to with TLS from the first byte.
var tlsPorts = map[int]bool{443: true, 465: true, 636: true, 853: true, 989: true, 990: true, 993: true, 995: true, 2376: true, 5986: true, 6443: true, 8006: true, 8443: true, 9443: true, 10250: true}

type scanJob struct {
	addr  netip.Addr
	port  int
	names []string
}

// run checks the targets against the refusal rules and the caps, then
// tries each port at most rate times a second with at most concurrency
// connections open, until done, the task's time runs out or Core stops it.
func (s scanner) run(ctx context.Context, in agentprotocol.ExposureScanRequest) agentprotocol.ExposureScanResult {
	start := s.now()
	res := emptyScan(agentprotocol.ExposureOK, "")
	if len(in.Targets) > agentprotocol.MaxScanTargets {
		return emptyScan(agentprotocol.ExposureError, "At most "+strconv.Itoa(agentprotocol.MaxScanTargets)+" addresses a task")
	}
	rate, concurrency, timeout, total := clampScan(in)
	var jobs []scanJob
	seen := map[netip.Addr]bool{}
	for _, t := range in.Targets {
		// Only an IP literal is dialled: a name would be resolved here, where
		// Core's ownership check cannot follow it.
		a, err := netip.ParseAddr(strings.TrimSpace(t.Address))
		if err != nil {
			res.Refused = append(res.Refused, agentprotocol.ScanRefused{Address: clipText(t.Address, 100), Reason: "Not an IP address"})
			continue
		}
		if why := s.refuse(a); why != "" {
			res.Refused = append(res.Refused, agentprotocol.ScanRefused{Address: a.String(), Reason: why})
			continue
		}
		a = a.Unmap()
		if seen[a] {
			continue
		}
		seen[a] = true
		ports := map[int]bool{}
		for _, p := range t.Ports {
			if p >= 1 && p <= 65535 {
				ports[p] = true
			}
		}
		if len(ports) == 0 || len(ports) > agentprotocol.MaxScanPorts {
			res.Refused = append(res.Refused, agentprotocol.ScanRefused{Address: a.String(), Reason: "Between 1 and " + strconv.Itoa(agentprotocol.MaxScanPorts) + " ports an address"})
			continue
		}
		names := []string{}
		for _, n := range t.Names {
			if n = strings.ToLower(strings.TrimSpace(n)); validTLSName(n) && len(names) < agentprotocol.MaxScanNames {
				names = append(names, n)
			}
		}
		list := make([]int, 0, len(ports))
		for p := range ports {
			list = append(list, p)
		}
		sort.Ints(list)
		for _, p := range list {
			jobs = append(jobs, scanJob{addr: a, port: p, names: names})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()
	var mu sync.Mutex
	work := make(chan scanJob)
	var wg sync.WaitGroup
	for range concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range work {
				p, src := s.probe(ctx, j, timeout, in.Banners, in.TLS)
				mu.Lock()
				res.Ports = append(res.Ports, p)
				res.Attempted++
				if res.Source == "" && src != "" {
					res.Source = src
				}
				mu.Unlock()
			}
		}()
	}
	tick := time.NewTicker(time.Second / time.Duration(rate))
	sent := 0
feed:
	for _, j := range jobs {
		select {
		case <-ctx.Done():
			break feed
		case <-tick.C:
		}
		select {
		case <-ctx.Done():
			break feed
		case work <- j:
			sent++
		}
	}
	tick.Stop()
	close(work)
	wg.Wait()
	res.Skipped = len(jobs) - sent
	if res.Skipped > 0 {
		res.Message = "Stopped before every port was tried"
	}
	sort.Slice(res.Ports, func(i, j int) bool {
		if res.Ports[i].Address != res.Ports[j].Address {
			return res.Ports[i].Address < res.Ports[j].Address
		}
		return res.Ports[i].Port < res.Ports[j].Port
	})
	res.CheckedAt = s.now().UTC()
	res.TookMillis = s.now().Sub(start).Milliseconds()
	return res
}

// probe tries one port: a TCP connection, then what the service says first
// (Banners) or, on a TLS port, its certificate (TLS). Nothing else is sent.
func (s scanner) probe(ctx context.Context, j scanJob, timeout time.Duration, banners, withTLS bool) (agentprotocol.ScanPort, string) {
	target := netip.AddrPortFrom(j.addr, uint16(j.port)).String()
	out := agentprotocol.ScanPort{Address: j.addr.String(), Port: j.port}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	conn, err := s.dial(dctx, "tcp", target)
	cancel()
	if err != nil {
		out.State = portState(err)
		return out, ""
	}
	out.State = agentprotocol.PortOpen
	src := ""
	if a, ok := conn.LocalAddr().(*net.TCPAddr); ok {
		if ap, ok := netip.AddrFromSlice(a.IP); ok {
			src = ap.Unmap().String()
		}
	}
	isTLS := tlsPorts[j.port]
	if banners && !isTLS {
		out.Banner = readBanner(conn, min(timeout, 2*time.Second))
	}
	if withTLS && isTLS {
		// The handshake reuses this connection: one connection per port
		// keeps the rate cap a cap on connections.
		out.TLS = s.certificate(ctx, conn, j.names, timeout)
	}
	conn.Close()
	return out, src
}

// portState reads a failed connection: refused is closed; a timeout or an
// unreachable network is filtered.
func portState(err error) string {
	if errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(strings.ToLower(err.Error()), "refused") {
		return agentprotocol.PortClosed
	}
	return agentprotocol.PortFiltered
}

// readBanner reads what a service sends on its own within wait.
func readBanner(conn net.Conn, wait time.Duration) string {
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, agentprotocol.MaxBannerBytes)
	n, _ := conn.Read(buf)
	return cleanBanner(buf[:n])
}

// cleanBanner keeps a banner's printable ASCII, one line per line break,
// whitespace collapsed, at most MaxBannerBytes.
func cleanBanner(b []byte) string {
	if len(b) > agentprotocol.MaxBannerBytes {
		b = b[:agentprotocol.MaxBannerBytes]
	}
	var sb strings.Builder
	space := false
	for _, c := range b {
		switch {
		case c == '\r' || c == '\n' || c == '\t' || c == ' ':
			space = sb.Len() > 0
		case c >= 0x21 && c <= 0x7e:
			if space {
				sb.WriteByte(' ')
				space = false
			}
			sb.WriteByte(c)
		default:
			if space {
				sb.WriteByte(' ')
				space = false
			}
			sb.WriteByte('.')
		}
	}
	return sb.String()
}

// certificate reads a TLS port's certificate with a handshake on the
// port's connection, sending the first name, if any, as the server name;
// the chain is then checked against the system's roots.
func (s scanner) certificate(ctx context.Context, raw net.Conn, names []string, timeout time.Duration) *agentprotocol.ScanTLS {
	out := &agentprotocol.ScanTLS{}
	if len(names) > 0 {
		out.Name = names[0]
	}
	dctx, cancel := context.WithTimeout(ctx, timeout+2*time.Second)
	defer cancel()
	if d, ok := dctx.Deadline(); ok {
		_ = raw.SetDeadline(d)
	}
	// The certificate is judged below, after the handshake, so a port with
	// a self-signed or wrong certificate is still described.
	conn := tls.Client(raw, &tls.Config{ServerName: out.Name, InsecureSkipVerify: true, MinVersion: tls.VersionTLS10}) //nolint:gosec // read to describe, then verified below
	if err := conn.HandshakeContext(dctx); err != nil {
		out.Error = "No TLS handshake: " + clipText(firstLine(err.Error()), 120)
		return out
	}
	st := conn.ConnectionState()
	out.Version = tls.VersionName(st.Version)
	if len(st.PeerCertificates) == 0 {
		out.Error = "No certificate"
		return out
	}
	leaf := st.PeerCertificates[0]
	out.Subject, out.Issuer = clipText(leaf.Subject.CommonName, 200), clipText(leaf.Issuer.CommonName, 200)
	out.NotBefore, out.NotAfter = leaf.NotBefore.UTC(), leaf.NotAfter.UTC()
	for i, n := range leaf.DNSNames {
		if i >= 20 {
			break
		}
		out.DNSNames = append(out.DNSNames, clipText(n, 253))
	}
	out.SelfSigned = leaf.Subject.String() == leaf.Issuer.String() && leaf.CheckSignatureFrom(leaf) == nil
	inter := x509.NewCertPool()
	for _, c := range st.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	_, err := leaf.Verify(x509.VerifyOptions{Roots: s.roots, Intermediates: inter, DNSName: out.Name, CurrentTime: s.now()})
	out.Trusted = err == nil
	if err != nil {
		out.Problem = clipText(firstLine(err.Error()), 200)
	}
	return out
}

// validTLSName accepts a host name for SNI: letters, digits, hyphens and
// dots, up to 253 characters, with a leading wildcard label refused.
func validTLSName(n string) bool {
	if n == "" || len(n) > 253 || strings.HasPrefix(n, "*") {
		return false
	}
	if _, err := netip.ParseAddr(n); err == nil {
		return false
	}
	for _, label := range strings.Split(n, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}
