package agentprotocol

import (
	"net/netip"
	"time"
)

// ExposureListenTask reads what a server listens on, read-only: the
// listening TCP and UDP sockets of the kernel's socket tables
// (/proc/net/tcp, tcp6, udp, udp6) with the process and container that hold
// them, and the addresses of the host's network interfaces that are up and
// not loopback (body ExposureListenRequest, answer ExposureListen). It runs
// no command; nothing in the request reaches a path or a command. Agents
// that predate it answer "Unknown agent operation" and Core says to upgrade.
const ExposureListenTask = "exposure-listen"

// ExposureScanTask makes TCP connections from this server to addresses
// Core names, to see which ports answer from outside (body
// ExposureScanRequest, answer ExposureScanResult). It is the only task that
// sends traffic to other hosts on Core's word, so the agent refuses it
// unless it was started with -exposure-scanner, dials IP literals only
// (never a name), refuses every address ScanRefusal names, sends nothing on
// a connection but a TLS handshake, and holds its own caps below whatever
// Core asks. Agents that predate it answer "Unknown agent operation".
const ExposureScanTask = "exposure-scan"

// Limits of exposure tasks, enforced on the agent whatever Core asks.
const (
	// MaxListenSockets is the most listening sockets one answer carries.
	MaxListenSockets = 2000
	// MaxInterfaceAddresses is the most interface addresses one answer
	// carries.
	MaxInterfaceAddresses = 256
	// MaxScanTargets is the most addresses one scan task names.
	MaxScanTargets = 16
	// MaxScanPorts is the most ports one address is scanned on.
	MaxScanPorts = 1024
	// MaxScanRate is the most connection attempts a second (default 10).
	MaxScanRate = 20
	// MaxScanConcurrency is the most connections open at once (default 4).
	MaxScanConcurrency = 8
	// MaxScanTimeoutMillis bounds one connection attempt (default 1500).
	MaxScanTimeoutMillis = 3000
	// MaxScanSeconds bounds one task (default 120); what is left is
	// reported as not scanned.
	MaxScanSeconds = 180
	// MaxBannerBytes is the most of a service's greeting kept.
	MaxBannerBytes = 256
	// MaxScanNames is the most TLS names one address carries.
	MaxScanNames = 8
)

// Exposure task states.
const (
	ExposureOK          = "ok"
	ExposureUnavailable = "unavailable"
	ExposureError       = "error"
)

// Port states of a scan.
const (
	PortOpen     = "open"     // the connection was accepted
	PortClosed   = "closed"   // refused (a reset): reachable, nothing listens
	PortFiltered = "filtered" // no answer in time, or unreachable
)

// ExposureListenRequest is the body of an ExposureListenTask.
type ExposureListenRequest struct {
	// MaxSockets caps the sockets of the answer (at most MaxListenSockets).
	MaxSockets int `json:"maxSockets,omitempty"`
}

// ExposureListen answers an ExposureListenTask.
type ExposureListen struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Sockets are listening sockets, one per protocol, bound address and
	// port.
	Sockets []ListeningSocket `json:"sockets"`
	// Addresses are the addresses of interfaces that are up and not
	// loopback, as the host's network namespace holds them.
	Addresses []InterfaceAddress `json:"addresses"`
	// Truncated says sockets or addresses beyond the caps were left out,
	// or the process table walk stopped at its time budget.
	Truncated  bool      `json:"truncated,omitempty"`
	CheckedAt  time.Time `json:"checkedAt"`
	TookMillis int64     `json:"tookMillis"`
}

// ListeningSocket is a socket waiting for connections. Address is the bound
// address: 0.0.0.0 or :: means every address of the host.
type ListeningSocket struct {
	Proto     string `json:"proto"`
	Address   string `json:"address"`
	Port      int    `json:"port"`
	Process   string `json:"process,omitempty"`
	Container string `json:"container,omitempty"`
}

// InterfaceAddress is an address of one of the host's interfaces.
type InterfaceAddress struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
}

// ExposureScanRequest is the body of an ExposureScanTask.
type ExposureScanRequest struct {
	// ScanID names the scan in the agent's log.
	ScanID  string       `json:"scanId"`
	Targets []ScanTarget `json:"targets"`
	// RatePerSecond, Concurrency, TimeoutMillis and Seconds are capped by
	// the Max* limits; zero takes the default.
	RatePerSecond int `json:"ratePerSecond,omitempty"`
	Concurrency   int `json:"concurrency,omitempty"`
	TimeoutMillis int `json:"timeoutMillis,omitempty"`
	Seconds       int `json:"seconds,omitempty"`
	// Banners keeps what a service says first on its own (SSH, SMTP, FTP),
	// within MaxBannerBytes; the agent sends nothing to ask.
	Banners bool `json:"banners,omitempty"`
	// TLS reads the certificate of TLS ports with a handshake.
	TLS bool `json:"tls,omitempty"`
}

// ScanTarget is one address and the ports to try. Names are TLS server
// names sent in the handshake to this address; they are never resolved or
// dialled.
type ScanTarget struct {
	Address string   `json:"address"`
	Ports   []int    `json:"ports"`
	Names   []string `json:"names,omitempty"`
}

// ExposureScanResult answers an ExposureScanTask.
type ExposureScanResult struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Source is the local address the agent's connections left from, so
	// Core can tell how far outside the targets' network the scan ran.
	Source string `json:"source,omitempty"`
	// Ports are the ports tried, open, closed or filtered.
	Ports []ScanPort `json:"ports"`
	// Refused are targets the agent would not scan, and why.
	Refused []ScanRefused `json:"refused"`
	// Attempted is how many connections were attempted; Skipped how many
	// were not, because the task's time ran out or it was stopped.
	Attempted  int       `json:"attempted"`
	Skipped    int       `json:"skipped,omitempty"`
	CheckedAt  time.Time `json:"checkedAt"`
	TookMillis int64     `json:"tookMillis"`
}

// ScanPort is one address and port as the scan found it.
type ScanPort struct {
	Address string   `json:"address"`
	Port    int      `json:"port"`
	State   string   `json:"state"`
	Banner  string   `json:"banner,omitempty"`
	TLS     *ScanTLS `json:"tls,omitempty"`
}

// ScanTLS is the certificate a TLS port presented.
type ScanTLS struct {
	// Name is the server name sent, or empty.
	Name      string    `json:"name,omitempty"`
	Version   string    `json:"version,omitempty"`
	Subject   string    `json:"subject,omitempty"`
	Issuer    string    `json:"issuer,omitempty"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	DNSNames  []string  `json:"dnsNames,omitempty"`
	// SelfSigned says the certificate signs itself.
	SelfSigned bool `json:"selfSigned,omitempty"`
	// Trusted says the chain verifies against the agent's system roots for
	// Name (or without a name when none was sent); Problem says why not.
	Trusted bool   `json:"trusted"`
	Problem string `json:"problem,omitempty"`
	// Error is a handshake that failed, instead of a certificate.
	Error string `json:"error,omitempty"`
}

// ScanRefused is a target the agent would not scan.
type ScanRefused struct {
	Address string `json:"address"`
	Reason  string `json:"reason"`
}

// scanRule is a range an external scan never targets, and why.
type scanRule struct {
	prefix netip.Prefix
	reason string
}

// scanRules are the ranges an external scan refuses, most specific first.
// Private, loopback, link-local, metadata, shared, documentation,
// multicast and reserved ranges are refused by name here, not left to
// whether a connection happens to fail: an external scan only ever
// targets public addresses, and what listens inside a network is read
// from the servers themselves.
var scanRules = func() []scanRule {
	list := []struct{ cidr, reason string }{
		{"169.254.169.254/32", "Cloud metadata service"},
		{"168.63.129.16/32", "Cloud platform service"},
		{"100.100.100.200/32", "Cloud metadata service"},
		{"fd00:ec2::254/128", "Cloud metadata service"},
		{"0.0.0.0/8", "This network"},
		{"10.0.0.0/8", "Private network"},
		{"100.64.0.0/10", "Shared address space (carrier-grade NAT)"},
		{"127.0.0.0/8", "Loopback"},
		{"169.254.0.0/16", "Link-local"},
		{"172.16.0.0/12", "Private network"},
		{"192.0.0.0/24", "Protocol assignments"},
		{"192.0.2.0/24", "Documentation"},
		{"192.88.99.0/24", "6to4 relay"},
		{"192.168.0.0/16", "Private network"},
		{"198.18.0.0/15", "Benchmarking"},
		{"198.51.100.0/24", "Documentation"},
		{"203.0.113.0/24", "Documentation"},
		{"224.0.0.0/4", "Multicast"},
		{"240.0.0.0/4", "Reserved"},
		{"::/128", "Unspecified"},
		{"::1/128", "Loopback"},
		// The rest of ::/96 is the deprecated IPv4-compatible form
		// (::a.b.c.d), which some hosts still route to the IPv4 address
		// through an automatic tunnel; ::ffff:0:a.b.c.d is IPv4-translated
		// (SIIT). Both would carry an IPv4 target past the IPv4 rules.
		{"::/96", "IPv4-compatible address"},
		{"::ffff:0:0:0/96", "IPv4-translated address"},
		{"64:ff9b::/96", "NAT64"},
		{"64:ff9b:1::/48", "NAT64"},
		{"100::/64", "Discard"},
		{"2001::/32", "Teredo"},
		// IETF protocol assignments: benchmarking, ORCHID, AMT, AS112 and
		// the like, never an operator's Server.
		{"2001::/23", "Protocol assignments"},
		{"2001:db8::/32", "Documentation"},
		{"2002::/16", "6to4"},
		{"3fff::/20", "Documentation"},
		{"5f00::/16", "Segment routing"},
		{"fc00::/7", "Unique local (private) network"},
		{"fe80::/10", "Link-local"},
		{"ff00::/8", "Multicast"},
	}
	out := make([]scanRule, 0, len(list))
	for _, r := range list {
		out = append(out, scanRule{netip.MustParsePrefix(r.cidr), r.reason})
	}
	return out
}()

// ScanRefusal says why an external scan may not target an address, or ""
// when it may: only global unicast public addresses without a zone. IPv4
// addresses written as IPv6 are judged as IPv4. Core and the agent both
// apply it.
func ScanRefusal(a netip.Addr) string {
	if !a.IsValid() {
		return "Not an address"
	}
	if a.Zone() != "" {
		return "Scoped address"
	}
	a = a.Unmap()
	for _, r := range scanRules {
		if r.prefix.Contains(a) {
			return r.reason
		}
	}
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return "Not a public address"
	}
	return ""
}
