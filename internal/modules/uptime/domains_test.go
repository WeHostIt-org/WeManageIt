package uptime

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestNormalizeHostname(t *testing.T) {
	good := map[string]string{
		"status.example.org":   "status.example.org",
		" Status.Example.ORG.": "status.example.org",
		"bücher.example":       "xn--bcher-kva.example",
		"a-b.c1.example.co.uk": "a-b.c1.example.co.uk",
		"status.lan":           "status.lan",
	}
	for in, want := range good {
		if got, err := normalizeHostname(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	bad := map[string]string{
		"":                                       "Give a host name",
		"localhost":                              "at least one dot",
		"*.example.org":                          "Wildcard",
		"192.0.2.1":                              "not an IP address",
		"[2001:db8::1]":                          "not an IP address",
		"2001:db8::1":                            "not an IP address",
		"https://status.example.org":             "without a scheme",
		"status.example.org:8443":                "without a scheme",
		"status.example.org/x":                   "without a scheme",
		"-bad.example.org":                       "not a valid DNS name",
		"under_score.example.org":                "not a valid DNS name",
		"a..example.org":                         "not a valid DNS name",
		"1.2.3.4.5":                              "not an IP address",
		strings.Repeat("a", 64) + ".example.org": "not a valid DNS name",
		strings.Repeat(strings.Repeat("a", 60)+".", 5) + "org": "253",
	}
	for in, want := range bad {
		if got, err := normalizeHostname(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %q %v, want an error with %q", in, got, err, want)
		}
	}
}

func TestRequestHost(t *testing.T) {
	for in, want := range map[string]string{
		"status.example.org": "status.example.org", "STATUS.Example.org:8443": "status.example.org", "status.example.org.": "status.example.org",
		"bücher.example": "xn--bcher-kva.example", "BÜCHER.example:443": "xn--bcher-kva.example", "[::1]:443": "", "127.0.0.1:80": "127.0.0.1",
	} {
		if got := requestHost(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestCloudflareAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"104.16.132.229": true, "172.67.1.1": true, "188.114.96.3": true, "2606:4700:3030::6815:1": true, "2a06:98c1::1": true,
		"::ffff:104.16.0.1": true, "8.8.8.8": false, "203.0.113.5": false, "2001:db8::1": false, "nonsense": false,
	} {
		if got := cloudflareAddr(addr); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
}

func TestDefaultTLS(t *testing.T) {
	for host, want := range map[string]string{"status.example.org": "acme", "status.example.co.uk": "acme", "status.lan": "internal",
		"status.example.test": "internal", "status.corp.internal": "internal"} {
		if got := defaultTLS(host); got != want {
			t.Errorf("%s: %s, want %s", host, got, want)
		}
	}
}

func TestDomainToken(t *testing.T) {
	a, b := domainToken(), domainToken()
	if len(a) != 32 || a == b || strings.Trim(a, "abcdefghijklmnopqrstuvwxyz234567") != "" {
		t.Fatalf("tokens %q %q", a, b)
	}
}

func TestCleanDomainSettings(t *testing.T) {
	s := Settings{BaseDomain: " Status.Example.org ", DomainTargets: []string{"203.0.113.5", " Manage.Example.org", "2001:db8::1", "203.0.113.5", ""}}
	if err := cleanDomainSettings(&s); err != nil {
		t.Fatal(err)
	}
	if s.BaseDomain != "status.example.org" || s.BaseTLS != "acme" || !slices.Equal(s.DomainTargets, []string{"203.0.113.5", "manage.example.org", "2001:db8::1"}) {
		t.Fatalf("%+v", s)
	}
	for _, bad := range []Settings{{BaseDomain: "*.example.org"}, {BaseTLS: "letsencrypt"}, {DomainTargets: []string{"http://x"}},
		{DomainTargets: make([]string, 11)}} {
		if err := cleanDomainSettings(&bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestDomainAdvice(t *testing.T) {
	core := targets{names: []string{"manage.example.org"}, addrs: []string{"203.0.113.5"}}
	has := func(list []string, part string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return strings.Contains(s, part) })
	}
	nothing := DomainCheck{DNS: DNSViews{System: DNSAnswer{Error: "No such name"}, Cloudflare: DNSAnswer{Error: "No such name"}, Google: DNSAnswer{Error: "No such name"}},
		Routing: RoutingCheck{Error: "no such host"}}
	got := domainAdvice("status.example.org", nothing, core, true, "acme", nil)
	if !has(got, "Create a CNAME record from status.example.org to manage.example.org.") || !has(got, "_wemanageit-status.status.example.org") ||
		has(got, "do not reach") {
		t.Errorf("no records: %q", got)
	}
	got = domainAdvice("status.example.org", nothing, targets{addrs: []string{"203.0.113.5", "2001:db8::5"}}, true, "acme", nil)
	if !has(got, "Create A or AAAA records from status.example.org to 203.0.113.5, 2001:db8::5.") {
		t.Errorf("addresses: %q", got)
	}
	elsewhere := DomainCheck{DNS: DNSViews{System: DNSAnswer{A: []string{"198.51.100.1"}}}, Routing: RoutingCheck{Status: 404, Error: "Answered HTTP 404 instead of the token"}}
	got = domainAdvice("status.example.org", elsewhere, core, true, "acme", nil)
	if !has(got, "status.example.org points at 198.51.100.1, not at this WeManageIt") || !has(got, "Requests for this name do not reach this WeManageIt: Answered HTTP 404") {
		t.Errorf("elsewhere: %q", got)
	}
	proxied := DomainCheck{DNS: DNSViews{System: DNSAnswer{A: []string{"104.16.1.1"}}}, Proxied: "cloudflare", Routing: RoutingCheck{Status: 403, Error: "Cloudflare error 1014 (CNAME Cross-User Banned)"}}
	got = domainAdvice("status.example.org", proxied, core, true, "acme", nil)
	if !has(got, "Cloudflare proxies this name: set SSL/TLS to Full (strict)") || !has(got, "http-01") || !has(got, "Cloudflare error 1014 means") ||
		has(got, "points at") {
		t.Errorf("proxied: %q", got)
	}
	ok := DomainCheck{DNS: DNSViews{System: DNSAnswer{CNAME: "manage.example.org", A: []string{"203.0.113.5"}}}, PointsAtCore: true, Routing: RoutingCheck{OK: true, Status: 200}}
	if got = domainAdvice("status.example.org", ok, core, false, "acme", nil); !has(got, "The proxy in front of WeManageIt provides") {
		t.Errorf("behind a proxy: %q", got)
	}
	if got = domainAdvice("status.example.org", ok, core, true, "acme", &TLSState{State: "failed", Error: "rate limited"}); !has(got, "could not be obtained: rate limited") {
		t.Errorf("certificate failed: %q", got)
	}
	if got = domainAdvice("status.example.org", ok, core, true, "acme", &TLSState{State: "valid"}); len(got) != 0 {
		t.Errorf("all good: %q", got)
	}
	staged := nothing
	staged.TXT = TXTCheck{Found: true, OK: true}
	if got = domainAdvice("status.example.org", staged, core, true, "acme", nil); !has(got, "The TXT record proves") {
		t.Errorf("staged: %q", got)
	}
	// Routing alone (a catch-all proxy answers every name) is not proof.
	reached := DomainCheck{DNS: DNSViews{System: DNSAnswer{A: []string{"198.51.100.1"}}}, Routing: RoutingCheck{OK: true, Status: 200}}
	if got = domainAdvice("status.example.org", reached, core, true, "acme", nil); !has(got, "nothing shows the name is yours") || !has(got, "manage.example.org") {
		t.Errorf("reached without proof: %q", got)
	}
}

// TestDomainState verifies a domain only with routing and a proof of
// ownership: the TXT record or DNS pointing at Core.
func TestDomainState(t *testing.T) {
	routed := RoutingCheck{OK: true, Status: 200}
	for _, c := range []struct {
		check DomainCheck
		row   domainRow
		want  string
	}{
		{DomainCheck{Routing: routed}, domainRow{state: "pending"}, "pending"},
		{DomainCheck{Routing: routed}, domainRow{state: "verified"}, "failed"},
		{DomainCheck{Routing: routed, TXT: TXTCheck{Found: true, OK: true}}, domainRow{state: "pending"}, "verified"},
		{DomainCheck{Routing: routed, PointsAtCore: true}, domainRow{state: "pending"}, "verified"},
		{DomainCheck{PointsAtCore: true, TXT: TXTCheck{OK: true}}, domainRow{state: "pending"}, "pending"},
	} {
		if got := domainState(c.check, c.row); got != c.want {
			t.Errorf("%+v from %s: got %s, want %s", c.check, c.row.state, got, c.want)
		}
	}
}

// TestCoreSite refuses names under Core's own registrable domain.
func TestCoreSite(t *testing.T) {
	m := &Module{CoreNames: func() []string { return []string{"manage.example.org.", "wmi.example.co.uk"} }}
	for host, want := range map[string]bool{"status.example.org": true, "example.org": true, "a.b.example.co.uk": true,
		"status.example.net": false, "example.co.uk": true, "status.other.co.uk": false} {
		if got := m.coreSite(host); got != want {
			t.Errorf("coreSite(%s) = %v, want %v", host, got, want)
		}
	}
}

// dnsZone is a tiny DNS server's records.
type dnsRecord struct {
	cname string
	addrs []string
	txt   []string
}

// serveDNS answers A, AAAA, CNAME and TXT questions over UDP from zone.
func serveDNS(t *testing.T, zone map[string]dnsRecord) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var p dnsmessage.Parser
			h, err := p.Start(buf[:n])
			if err != nil {
				continue
			}
			q, err := p.Question()
			if err != nil {
				continue
			}
			res := dnsmessage.Message{Header: dnsmessage.Header{ID: h.ID, Response: true, Authoritative: true, RecursionDesired: h.RecursionDesired,
				RecursionAvailable: true}, Questions: []dnsmessage.Question{q}}
			name := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
			rec, ok := zone[name]
			if !ok {
				res.RCode = dnsmessage.RCodeNameError
			}
			for hops := 0; ok && hops < 5; hops++ {
				rh := dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(name + "."), Class: dnsmessage.ClassINET, TTL: 60}
				if rec.cname != "" {
					rh.Type = dnsmessage.TypeCNAME
					res.Answers = append(res.Answers, dnsmessage.Resource{Header: rh, Body: &dnsmessage.CNAMEResource{CNAME: dnsmessage.MustNewName(rec.cname + ".")}})
					if q.Type == dnsmessage.TypeCNAME {
						break
					}
					name = rec.cname
					rec, ok = zone[name]
					continue
				}
				for _, s := range rec.addrs {
					a := netip.MustParseAddr(s)
					if a.Is4() && q.Type == dnsmessage.TypeA {
						rh.Type = dnsmessage.TypeA
						res.Answers = append(res.Answers, dnsmessage.Resource{Header: rh, Body: &dnsmessage.AResource{A: a.As4()}})
					}
					if a.Is6() && q.Type == dnsmessage.TypeAAAA {
						rh.Type = dnsmessage.TypeAAAA
						res.Answers = append(res.Answers, dnsmessage.Resource{Header: rh, Body: &dnsmessage.AAAAResource{AAAA: a.As16()}})
					}
				}
				if q.Type == dnsmessage.TypeTXT && len(rec.txt) > 0 {
					rh.Type = dnsmessage.TypeTXT
					res.Answers = append(res.Answers, dnsmessage.Resource{Header: rh, Body: &dnsmessage.TXTResource{TXT: rec.txt}})
				}
				break
			}
			out, err := res.Pack()
			if err == nil {
				_, _ = pc.WriteTo(out, from)
			}
		}
	}()
	return pc.LocalAddr().String()
}

func TestLookupDNS(t *testing.T) {
	addr := serveDNS(t, map[string]dnsRecord{
		"status.example.test":                    {cname: "manage.example.test"},
		"manage.example.test":                    {addrs: []string{"203.0.113.5", "2001:db8::5"}},
		"proxied.example.test":                   {addrs: []string{"104.16.1.1", "2606:4700::1"}},
		"_wemanageit-status.status.example.test": {txt: []string{"tok"}},
	})
	res := resolverAt(addr)
	ctx := context.Background()
	got := lookup(ctx, res, "status.example.test")
	if got.CNAME != "manage.example.test" || !slices.Equal(got.A, []string{"203.0.113.5"}) || !slices.Equal(got.AAAA, []string{"2001:db8::5"}) || got.Error != "" {
		t.Errorf("CNAME: %+v", got)
	}
	got = lookup(ctx, res, "proxied.example.test")
	if got.CNAME != "" || !cloudflareAddr(got.A[0]) || !cloudflareAddr(got.AAAA[0]) {
		t.Errorf("proxied: %+v", got)
	}
	got = lookup(ctx, res, "missing.example.test")
	if got.Error != "No such name" || len(got.A) != 0 {
		t.Errorf("missing: %+v", got)
	}
	txt, err := res.LookupTXT(ctx, "_wemanageit-status.status.example.test")
	if err != nil || !slices.Equal(txt, []string{"tok"}) {
		t.Errorf("TXT: %q %v", txt, err)
	}
}

// proofModule answers routing proofs from handlers: the plain one for
// port 80, and listeners by port otherwise.
func proofModule(plain string) *Module {
	return &Module{ProofDial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, _ := net.SplitHostPort(addr)
		target := "127.0.0.1:" + port
		if port == "80" {
			target = plain
		}
		var d net.Dialer
		return d.DialContext(ctx, network, target)
	}}
}

func TestProveRouting(t *testing.T) {
	const token = "abcdefghijklmnopqrstuvwxyz234567"
	proof := "/.well-known/wemanageit-status/" + token
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == proof && r.Host == "status.example.test" {
			w.Write([]byte(token))
			return
		}
		http.NotFound(w, r)
	}))
	defer direct.Close()
	ctx := context.Background()
	if got := proofModule(direct.Listener.Addr().String()).proveRouting(ctx, "status.example.test", token, false); !got.OK || got.Status != 200 || got.Via != "http" {
		t.Errorf("direct: %+v", got)
	}
	if got := proofModule(direct.Listener.Addr().String()).proveRouting(ctx, "status.example.test", "other", false); got.OK || got.Status != 404 || !strings.Contains(got.Error, "404") {
		t.Errorf("wrong token: %+v", got)
	}

	// HTTP redirects to HTTPS with a self-signed certificate.
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == proof {
			w.Write([]byte(token + "\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer secure.Close()
	_, tlsPort, _ := net.SplitHostPort(secure.Listener.Addr().String())
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://"+r.Host+":"+tlsPort+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer redirect.Close()
	if got := proofModule(redirect.Listener.Addr().String()).proveRouting(ctx, "status.example.test", token, false); !got.OK || got.Via != "https" {
		t.Errorf("redirected to https: %+v", got)
	}

	// Never to another host.
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example.test:"+tlsPort+r.URL.Path, http.StatusFound)
	}))
	defer away.Close()
	if got := proofModule(away.Listener.Addr().String()).proveRouting(ctx, "status.example.test", token, false); got.OK || !strings.Contains(got.Error, "another host") {
		t.Errorf("other host: %+v", got)
	}

	// Another site answering 200, and Cloudflare's 1014.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>welcome</html>")) }))
	defer other.Close()
	if got := proofModule(other.Listener.Addr().String()).proveRouting(ctx, "status.example.test", token, false); got.OK || !strings.Contains(got.Error, "not with this domain's token") {
		t.Errorf("other site: %+v", got)
	}
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "cloudflare")
		w.Header().Set("Cf-Ray", "8a1b2c3d4e5f-AMS")
		w.WriteHeader(403)
		w.Write([]byte("<title>Error 1014</title> CNAME Cross-User Banned"))
	}))
	defer cf.Close()
	got := proofModule(cf.Listener.Addr().String()).proveRouting(ctx, "status.example.test", token, false)
	if got.OK || !strings.Contains(got.Error, "1014") {
		t.Errorf("cloudflare 1014: %+v", got)
	}
	if adv := domainAdvice("status.example.test", DomainCheck{DNS: DNSViews{System: DNSAnswer{A: []string{"104.16.1.1"}}}, Proxied: "cloudflare", Routing: got},
		targets{}, true, "acme", nil); !slices.ContainsFunc(adv, func(s string) bool { return strings.HasPrefix(s, "Cloudflare error 1014 means") }) {
		t.Errorf("1014 advice: %q", adv)
	}

	// Nothing listening.
	dead := proofModule("127.0.0.1:1")
	start := time.Now()
	if got := dead.proveRouting(ctx, "status.example.test", token, false); got.OK || got.Error == "" {
		t.Errorf("refused: %+v", got)
	}
	if time.Since(start) > 15*time.Second {
		t.Error("the proof did not give up in time")
	}
}
