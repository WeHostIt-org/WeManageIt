package uptime

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// schema4 adds status pages' custom domains and the status base domain.
const schema4 = `CREATE TABLE uptime_domains(id uuid PRIMARY KEY,page_id uuid NOT NULL REFERENCES uptime_pages(id) ON DELETE CASCADE,
 hostname text NOT NULL UNIQUE,token text NOT NULL,auto boolean NOT NULL DEFAULT false,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','verified','failed')),
 tls text NOT NULL DEFAULT 'acme' CHECK(tls IN ('acme','internal','proxy')),
 checked_at timestamptz,"check" jsonb NOT NULL DEFAULT '{}',verified_at timestamptz,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX uptime_domains_page ON uptime_domains(page_id);
ALTER TABLE uptime_settings ADD COLUMN base_domain text NOT NULL DEFAULT '',ADD COLUMN base_tls text NOT NULL DEFAULT 'acme',
 ADD COLUMN domain_targets text[] NOT NULL DEFAULT '{}';`

// TLSName is a status host and how its certificate is obtained: acme,
// internal (Core's local authority) or proxy (a proxy in front terminates
// TLS).
type TLSName struct {
	Host string
	Mode string
}

// TLSState is what Core knows about a status host's certificate.
type TLSState struct {
	Mode string `json:"mode"`
	// State is waiting, valid, failed, proxy, internal or unavailable.
	State    string     `json:"state"`
	Error    string     `json:"error,omitempty"`
	NotAfter *time.Time `json:"notAfter,omitempty"`
	Issuer   string     `json:"issuer,omitempty"`
}

// tlsSource names the status pages' names to the certificates module.
const tlsSource = "status-pages"

// Domain is a host name a status page is served on.
type Domain struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	// Auto domains are <slug>.<base domain>, kept by Core.
	Auto  bool   `json:"auto"`
	State string `json:"state"`
	TLS   string `json:"tls"`
	// Token is answered at /.well-known/wemanageit-status/<token> and
	// may be put in a TXT record _wemanageit-status.<hostname>. It is not
	// a secret: it only proves that requests reach this Core.
	Token      string      `json:"token"`
	CheckedAt  *time.Time  `json:"checkedAt"`
	VerifiedAt *time.Time  `json:"verifiedAt"`
	Check      DomainCheck `json:"check"`
	// Certificate is the certificate's state once the domain is verified.
	Certificate *TLSState `json:"certificate"`
}

// DNSAnswer is what one resolver says about a name.
type DNSAnswer struct {
	A     []string `json:"a"`
	AAAA  []string `json:"aaaa"`
	CNAME string   `json:"cname"`
	Error string   `json:"error"`
}

// DNSViews are the answers of the system resolver and two public ones.
type DNSViews struct {
	System     DNSAnswer `json:"system"`
	Cloudflare DNSAnswer `json:"cloudflare"`
	Google     DNSAnswer `json:"google"`
}

// RoutingCheck is the routing proof's result.
type RoutingCheck struct {
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	Error  string `json:"error"`
	// Via is http or https: the scheme that answered last.
	Via string `json:"via"`
}

// TXTCheck is the optional ownership proof.
type TXTCheck struct {
	Found bool `json:"found"`
	OK    bool `json:"ok"`
}

// DomainCheck is the last check of a domain.
type DomainCheck struct {
	DNS DNSViews `json:"dns"`
	// Targets are what the name should point at: a host for a CNAME, or
	// addresses.
	Targets      []string     `json:"targets"`
	PointsAtCore bool         `json:"pointsAtCore"`
	Proxied      string       `json:"proxied"`
	Routing      RoutingCheck `json:"routing"`
	TXT          TXTCheck     `json:"txt"`
	Advice       []string     `json:"advice"`
}

func (c *DomainCheck) normalize() {
	for _, a := range []*DNSAnswer{&c.DNS.System, &c.DNS.Cloudflare, &c.DNS.Google} {
		if a.A == nil {
			a.A = []string{}
		}
		if a.AAAA == nil {
			a.AAAA = []string{}
		}
	}
	if c.Targets == nil {
		c.Targets = []string{}
	}
	if c.Advice == nil {
		c.Advice = []string{}
	}
}

// DNSResolver is what the check asks; *net.Resolver is one.
type DNSResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// publicResolvers are asked beside the system resolver, so the check shows
// what the world sees as well as what Core's own network says. Tests point
// them at a local server.
var publicResolvers = []struct{ Name, Addr string }{{"cloudflare", "1.1.1.1:53"}, {"google", "8.8.8.8:53"}}

// resolverAt is the system resolver for "" and otherwise a resolver that
// asks the DNS server at addr.
func resolverAt(addr string) DNSResolver {
	if addr == "" {
		return net.DefaultResolver
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		d := netguard.Guard(&net.Dialer{Timeout: 3 * time.Second})
		return d.DialContext(ctx, network, addr)
	}}
}

func (m *Module) resolver(addr string) DNSResolver {
	if m.Resolver != nil {
		return m.Resolver(addr)
	}
	return resolverAt(addr)
}

// Cloudflare's published ranges, from https://www.cloudflare.com/ips/
// (ips-v4 and ips-v6; the list Cloudflare has published unchanged since
// 2023, recorded here on 2026-10-18). Update it when Cloudflare does.
var cloudflareRanges = func() []netip.Prefix {
	list := []string{"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
		"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14",
		"172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32"}
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}()

// cloudflareAddr says whether an address is one of Cloudflare's, as a
// proxied (orange-cloud) name answers.
func cloudflareAddr(s string) bool {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range cloudflareRanges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// normalizeHostname checks a DNS name and returns it lower-case, in ASCII
// (IDNA), without a trailing dot.
func normalizeHostname(raw string) (string, error) {
	h := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	switch {
	case h == "":
		return "", errors.New("Give a host name, such as status.example.org")
	case strings.Contains(h, "*"):
		return "", errors.New("Wildcard names are not supported: add each name")
	case strings.ContainsAny(h, "/:@ \\?#[]"):
		if net.ParseIP(strings.Trim(h, "[]")) != nil {
			return "", errors.New("Give a DNS name, not an IP address")
		}
		return "", errors.New("Give the name only, without a scheme, port or path")
	case net.ParseIP(h) != nil:
		return "", errors.New("Give a DNS name, not an IP address")
	}
	a, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", fmt.Errorf("%q is not a valid DNS name", raw)
	}
	a = strings.ToLower(a)
	if len(a) > 253 {
		return "", errors.New("A DNS name has at most 253 characters")
	}
	labels := strings.Split(a, ".")
	if len(labels) < 2 {
		return "", errors.New("Give a full name with at least one dot, such as status.example.org")
	}
	for _, l := range labels {
		if !dnsLabel.MatchString(l) {
			return "", fmt.Errorf("%q is not a valid DNS name: each part is 1–63 letters, digits and dashes", raw)
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", errors.New("Give a DNS name, not an IP address")
	}
	return a, nil
}

// requestHost is a request's Host as status domains are stored, or "" for
// an address.
func requestHost(host string) string {
	if strings.HasPrefix(host, "[") {
		return ""
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 {
			a, err := idna.Lookup.ToASCII(host)
			if err != nil {
				return ""
			}
			return strings.ToLower(a)
		}
	}
	return host
}

// defaultTLS is acme for public names and internal for the rest
// (status.lan, names under .test or .internal).
func defaultTLS(host string) string {
	if _, icann := publicsuffix.PublicSuffix(host); icann {
		return "acme"
	}
	return "internal"
}

var tlsModes = []string{"acme", "internal", "proxy"}

// domainToken is 32 random lower-case letters and digits.
func domainToken() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[b[i]&31]
	}
	return string(b)
}

// coreSite says whether host shares a registrable domain with one of
// Core's names (status.example.org beside wmi.example.org): such a page is
// same-site with Core, and its scripts could send requests that carry
// Core's SameSite cookies.
func (m *Module) coreSite(host string) bool {
	if m.CoreNames == nil {
		return false
	}
	site, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return false
	}
	for _, n := range m.CoreNames() {
		n = strings.ToLower(strings.TrimSuffix(n, "."))
		if s, err := publicsuffix.EffectiveTLDPlusOne(n); err == nil && s == site {
			return true
		}
	}
	return false
}

// coreName says whether host is one of Core's own names.
func (m *Module) coreName(host string) bool {
	if m.CoreNames == nil {
		return false
	}
	for _, n := range m.CoreNames() {
		if strings.EqualFold(strings.TrimSuffix(n, "."), host) {
			return true
		}
	}
	return false
}

func (m *Module) servesTLS() bool { return m.ServesTLS == nil || m.ServesTLS() }

type domainRow struct {
	id, pageID, host, token, state, tls string
	auto                                bool
	checkedAt, verifiedAt               *time.Time
	tenant                              tenant.ID
	check                               DomainCheck
}

const domainColumns = `id::text,page_id::text,hostname,token,auto,state,tls,checked_at,"check",verified_at,tenant_id`

func scanDomain(row pgx.Row) (domainRow, error) {
	var d domainRow
	var raw []byte
	err := row.Scan(&d.id, &d.pageID, &d.host, &d.token, &d.auto, &d.state, &d.tls, &d.checkedAt, &raw, &d.verifiedAt, &d.tenant)
	if err == nil {
		_ = json.Unmarshal(raw, &d.check)
	}
	return d, err
}

func (m *Module) domainView(d domainRow) Domain {
	out := Domain{ID: d.id, Hostname: d.host, Auto: d.auto, State: d.state, TLS: d.tls, Token: d.token, CheckedAt: d.checkedAt,
		VerifiedAt: d.verifiedAt, Check: d.check}
	out.Check.normalize()
	if d.state == "verified" && m.TLSState != nil {
		st := m.TLSState(d.host)
		out.Certificate = &st
	}
	return out
}

// pageDomain reads one of a page's domains, by ID or name.
func (m *Module) pageDomain(ctx context.Context, pageID, domain string) (domainRow, error) {
	if !uuidPattern.MatchString(pageID) {
		return domainRow{}, pgx.ErrNoRows
	}
	return scanDomain(m.DB.QueryRow(ctx, `SELECT `+domainColumns+` FROM uptime_domains WHERE page_id=$1 AND (id::text=$2 OR hostname=$2)`,
		pageID, strings.ToLower(domain)))
}

func (m *Module) listDomains(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var exists bool
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM uptime_pages WHERE id=$1)`, id).Scan(&exists) != nil || !exists {
		platform.Error(w, 404, "Status page not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+domainColumns+` FROM uptime_domains WHERE page_id=$1 ORDER BY auto DESC,hostname`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the domains")
		return
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load the domains")
			return
		}
		out = append(out, m.domainView(d))
	}
	platform.JSON(w, 200, out)
}

// maxPageDomains bounds one page's domains.
const maxPageDomains = 100

func (m *Module) addDomain(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Hostname string `json:"hostname"`
		TLS      string `json:"tls"`
		// SameSite allows a name under Core's own domain.
		SameSite bool `json:"sameSite"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	host, err := normalizeHostname(in.Hostname)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.TLS == "" {
		in.TLS = defaultTLS(host)
	}
	if !slices.Contains(tlsModes, in.TLS) {
		platform.Error(w, 400, "The certificate comes from acme, internal or proxy")
		return
	}
	if m.coreName(host) {
		platform.Error(w, 400, host+" is one of WeManageIt's own names; give the status page a name of its own")
		return
	}
	if m.HostTaken != nil && m.HostTaken(r.Context(), host) {
		platform.Error(w, 409, host+" is used by a public Docs site; give the status page a name of its own")
		return
	}
	if !in.SameSite && m.coreSite(host) {
		platform.Error(w, 400, host+" is under WeManageIt's own domain, so the page would be same-site with WeManageIt; use a separate domain, or confirm a name under WeManageIt's domain")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Status page not found")
		return
	}
	var exists bool
	var count int
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_pages WHERE id=$1),(SELECT count(*) FROM uptime_domains WHERE page_id=$1)`, id).Scan(&exists, &count); err != nil || !exists {
		platform.Error(w, 404, "Status page not found")
		return
	}
	if count >= maxPageDomains {
		platform.Error(w, 400, fmt.Sprintf("A page has up to %d domains", maxPageDomains))
		return
	}
	did := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO uptime_domains(id,page_id,hostname,token,tls,created_by) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid)
 ON CONFLICT(hostname) DO NOTHING`, did, id, host, domainToken(), in.TLS, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not add the domain")
		return
	}
	if tag.RowsAffected() == 0 {
		var other string
		_ = m.DB.QueryRow(ctx, `SELECT p.title FROM uptime_domains d JOIN uptime_pages p ON p.id=d.page_id WHERE d.hostname=$1`, host).Scan(&other)
		platform.Error(w, 409, fmt.Sprintf("%s already belongs to the status page %q", host, other))
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "uptime.page.domain.add", "status-page:"+id, "success", nil, map[string]string{"hostname": host, "tls": in.TLS})
	m.refreshHosts(ctx)
	d, err := m.pageDomain(ctx, id, did)
	if err != nil {
		platform.Error(w, 500, "Could not load the domain")
		return
	}
	platform.JSON(w, 200, m.domainView(d))
}

func (m *Module) setDomain(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		TLS string `json:"tls"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if !slices.Contains(tlsModes, in.TLS) {
		platform.Error(w, 400, "The certificate comes from acme, internal or proxy")
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	d, err := m.pageDomain(ctx, id, r.PathValue("domain"))
	if err != nil {
		platform.Error(w, 404, "Domain not found")
		return
	}
	if d.auto {
		platform.Error(w, 400, "This name comes from the status base domain: choose its certificate in the Status settings")
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE uptime_domains SET tls=$2 WHERE id=$1`, d.id, in.TLS); err != nil {
		platform.Error(w, 500, "Could not save the domain")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "uptime.page.domain.save", "status-page:"+id, "success", map[string]string{"hostname": d.host, "tls": d.tls},
		map[string]string{"hostname": d.host, "tls": in.TLS})
	m.refreshHosts(ctx)
	d.tls = in.TLS
	platform.JSON(w, 200, m.domainView(d))
}

func (m *Module) removeDomain(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	d, err := m.pageDomain(ctx, id, r.PathValue("domain"))
	if err != nil {
		platform.Error(w, 404, "Domain not found")
		return
	}
	if d.auto {
		platform.Error(w, 400, "This name comes from the status base domain: clear the base domain in the Status settings or unpublish the page")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM uptime_domains WHERE id=$1`, d.id); err != nil {
		platform.Error(w, 500, "Could not remove the domain")
		return
	}
	_ = platform.AuditTx(ctx, m.DB, r, "uptime.page.domain.delete", "status-page:"+id, "success", map[string]string{"hostname": d.host}, nil)
	m.refreshHosts(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) checkDomainNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	d, err := m.pageDomain(ctx, id, r.PathValue("domain"))
	if err != nil {
		platform.Error(w, 404, "Domain not found")
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	d, err = m.checkDomain(cctx, d)
	cancel()
	if err != nil {
		platform.Error(w, 500, "Could not save the check")
		return
	}
	platform.Audit(m.DB, r, "uptime.page.domain.check", "status-page:"+id, "success")
	platform.JSON(w, 200, m.domainView(d))
}

// targets are what status domains should point at.
type targets struct {
	// names are hosts a CNAME may point at; addrs the addresses A and
	// AAAA records may hold.
	names []string
	addrs []string
}

func (t targets) list() []string {
	return append(append([]string{}, t.names...), t.addrs...)
}

// domainTargets reads the settings' targets, or Core's public URL host and
// its addresses.
func (m *Module) domainTargets(ctx context.Context) targets {
	var list []string
	_ = m.DB.QueryRow(ctx, `SELECT domain_targets FROM uptime_settings WHERE id=1`).Scan(&list)
	if len(list) == 0 {
		var public string
		_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
		if u, err := url.Parse(public); err == nil && u.Hostname() != "" {
			list = []string{u.Hostname()}
		}
	}
	var t targets
	res := m.resolver("")
	for _, v := range list {
		if a, err := netip.ParseAddr(v); err == nil {
			t.addrs = append(t.addrs, a.Unmap().String())
			continue
		}
		t.names = append(t.names, strings.ToLower(v))
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		addrs, _ := res.LookupNetIP(lctx, "ip", v)
		cancel()
		for _, a := range addrs {
			if s := a.Unmap().String(); !slices.Contains(t.addrs, s) {
				t.addrs = append(t.addrs, s)
			}
		}
	}
	return t
}

// lookup asks one resolver for a name's addresses and CNAME.
func lookup(ctx context.Context, res DNSResolver, host string) DNSAnswer {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out := DNSAnswer{A: []string{}, AAAA: []string{}}
	var errA, errAAAA error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		var list []netip.Addr
		list, errA = res.LookupNetIP(ctx, "ip4", host)
		for _, a := range list {
			out.A = append(out.A, a.Unmap().String())
		}
	}()
	go func() {
		defer wg.Done()
		var list []netip.Addr
		list, errAAAA = res.LookupNetIP(ctx, "ip6", host)
		for _, a := range list {
			if a.Is6() && !a.Is4In6() {
				out.AAAA = append(out.AAAA, a.String())
			}
		}
	}()
	go func() {
		defer wg.Done()
		if c, err := res.LookupCNAME(ctx, host); err == nil {
			if c = strings.ToLower(strings.TrimSuffix(c, ".")); c != host {
				out.CNAME = c
			}
		}
	}()
	wg.Wait()
	if len(out.A) == 0 && len(out.AAAA) == 0 {
		err := errA
		if err == nil {
			err = errAAAA
		}
		out.Error = dnsError(err)
	}
	slices.Sort(out.A)
	slices.Sort(out.AAAA)
	return out
}

func dnsError(err error) string {
	var de *net.DNSError
	switch {
	case err == nil:
		return "No address records"
	case errors.As(err, &de) && de.IsNotFound:
		return "No such name"
	case errors.As(err, &de) && de.IsTimeout, errors.Is(err, context.DeadlineExceeded):
		return "The resolver did not answer in time"
	case errors.As(err, &de):
		return de.Err
	}
	return err.Error()
}

// proveRouting fetches the domain's token over HTTP, following up to three
// redirects on the same host (to HTTPS too, without checking its
// certificate: the token is public). With public, a name that leads to a
// private address is not followed: a tenant chose it.
func (m *Module) proveRouting(ctx context.Context, host, token string, public bool) RoutingCheck {
	dial := m.ProofDial
	if dial == nil {
		dial = netguard.Guard(&net.Dialer{Timeout: 5 * time.Second}).DialContext
		if public {
			dial = netguard.GuardedDialer(false, 5*time.Second).DialContext
		}
	}
	tr := &http.Transport{Proxy: nil, DialContext: dial, TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host},
		DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return errors.New("more than 3 redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return fmt.Errorf("redirected to %s", req.URL.Scheme)
		}
		if !strings.EqualFold(req.URL.Hostname(), host) {
			return fmt.Errorf("redirected to another host (%s)", req.URL.Hostname())
		}
		return nil
	}}
	out := RoutingCheck{Via: "http"}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+host+"/.well-known/wemanageit-status/"+token, nil)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	req.Header.Set("User-Agent", "WeManageIt status domain check")
	res, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			if u, perr := url.Parse(ue.URL); perr == nil {
				out.Via = u.Scheme
			}
			err = ue.Err
		}
		out.Error = err.Error()
		return out
	}
	defer res.Body.Close()
	out.Status, out.Via = res.StatusCode, res.Request.URL.Scheme
	body, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	cloudflare := res.Header.Get("Cf-Ray") != "" || strings.EqualFold(res.Header.Get("Server"), "cloudflare")
	switch {
	case res.StatusCode == 200 && strings.TrimRight(string(body), "\r\n") == token:
		out.OK = true
	case cloudflare && strings.Contains(string(body), "1014"):
		out.Error = "Cloudflare error 1014 (CNAME Cross-User Banned)"
	case res.StatusCode == 200:
		out.Error = "Something answered, but not with this domain's token: another server or site answers this name"
	case cloudflare && res.StatusCode >= 520 && res.StatusCode <= 530:
		out.Error = fmt.Sprintf("Cloudflare could not reach the origin (HTTP %d)", res.StatusCode)
	default:
		out.Error = fmt.Sprintf("Answered HTTP %d instead of the token", res.StatusCode)
	}
	return out
}

// checkDomain checks a domain's DNS, routing and TXT record, stores the
// result and returns the row.
func (m *Module) checkDomain(ctx context.Context, d domainRow) (domainRow, error) {
	t := m.domainTargets(ctx)
	var c DomainCheck
	var wg sync.WaitGroup
	views := []*DNSAnswer{&c.DNS.System, &c.DNS.Cloudflare, &c.DNS.Google}
	addrs := []string{""}
	for _, p := range publicResolvers {
		addrs = append(addrs, p.Addr)
	}
	for i := range views {
		wg.Add(1)
		go func() {
			defer wg.Done()
			*views[i] = lookup(ctx, m.resolver(addrs[i]), d.host)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.Routing = m.proveRouting(ctx, d.host, d.token, d.tenant > tenant.Platform)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		tctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		list, err := m.resolver("").LookupTXT(tctx, "_wemanageit-status."+d.host)
		if err == nil && len(list) > 0 {
			c.TXT.Found = true
			for _, v := range list {
				if strings.TrimSpace(v) == d.token {
					c.TXT.OK = true
				}
			}
		}
	}()
	wg.Wait()
	c.Targets = t.list()
	for _, v := range views {
		if v.CNAME != "" && slices.Contains(t.names, v.CNAME) {
			c.PointsAtCore = true
		}
		for _, a := range append(append([]string{}, v.A...), v.AAAA...) {
			if slices.Contains(t.addrs, a) {
				c.PointsAtCore = true
			}
			if cloudflareAddr(a) {
				c.Proxied = "cloudflare"
			}
		}
	}
	state := domainState(c, d)
	var cert *TLSState
	if state == "verified" && m.TLSState != nil {
		st := m.TLSState(d.host)
		cert = &st
	}
	c.Advice = domainAdvice(d.host, c, t, m.servesTLS(), d.tls, cert)
	if state != "verified" && c.Routing.OK && c.PointsAtCore && !c.TXT.OK {
		c.Advice = []string{fmt.Sprintf("Requests reach this WeManageIt. To show that the name is yours, create a TXT record _wemanageit-status.%s holding the token.", d.host)}
	}
	c.normalize()
	raw, _ := json.Marshal(c)
	err := m.DB.QueryRow(ctx, `UPDATE uptime_domains SET "check"=$2,checked_at=now(),
 verified_at=CASE WHEN $3='verified' AND state<>'verified' THEN now() ELSE verified_at END,state=$3 WHERE id=$1 RETURNING `+domainColumns,
		d.id, raw, state).Scan(&d.id, &d.pageID, &d.host, &d.token, &d.auto, &d.state, &d.tls, &d.checkedAt, &raw, &d.verifiedAt, &d.tenant)
	if err != nil {
		return d, err
	}
	d.check = c
	m.refreshHosts(ctx)
	return d, nil
}

// domainState is a domain's state after check c. Answering the token
// proves only that requests reach this Core, which a catch-all proxy or a
// shared host does for any name. The name must also be the owner's: a TXT
// record holding the token, or DNS pointing at the configured targets.
//
// A tenant's name needs the TXT record: a record someone else once pointed
// here says nothing about which tenant the name belongs to.
func domainState(c DomainCheck, d domainRow) string {
	switch {
	case c.Routing.OK && (c.TXT.OK || c.PointsAtCore && d.tenant <= tenant.Platform):
		return "verified"
	case d.verifiedAt != nil || d.state != "pending":
		return "failed"
	}
	return "pending"
}

// domainAdvice says in plain words what to do next.
func domainAdvice(host string, c DomainCheck, t targets, servesTLS bool, mode string, cert *TLSState) []string {
	out := []string{}
	dns := c.DNS.System
	if dns.Error != "" && c.DNS.Cloudflare.Error == "" {
		dns = c.DNS.Cloudflare
	}
	if dns.Error != "" && c.DNS.Google.Error == "" {
		dns = c.DNS.Google
	}
	none := len(dns.A) == 0 && len(dns.AAAA) == 0 && dns.CNAME == ""
	create := func() string {
		switch {
		case len(t.names) > 0:
			return fmt.Sprintf("Create a CNAME record from %s to %s.", host, t.names[0])
		case len(t.addrs) > 0:
			return fmt.Sprintf("Create A or AAAA records from %s to %s.", host, strings.Join(t.addrs, ", "))
		}
		return fmt.Sprintf("Point %s at this WeManageIt (set the public URL in Settings, or the domain targets in the Status settings, so the check knows its address).", host)
	}
	switch {
	case none:
		out = append(out, create())
	case !c.PointsAtCore && c.Proxied == "" && !c.Routing.OK:
		seen := dns.CNAME
		if seen == "" {
			seen = strings.Join(append(append([]string{}, dns.A...), dns.AAAA...), ", ")
		}
		out = append(out, fmt.Sprintf("%s points at %s, not at this WeManageIt. %s", host, seen, create()))
	}
	if c.Proxied == "cloudflare" {
		line := "Cloudflare proxies this name: set SSL/TLS to Full (strict), and keep /.well-known/ free of challenges, \"Under Attack\" mode and redirects to other hosts."
		if mode == "acme" && servesTLS {
			line += " Core gets the certificate with http-01 through Cloudflare (tls-alpn-01 cannot pass its proxy)."
		}
		out = append(out, line)
	}
	if !c.Routing.OK {
		switch {
		case strings.Contains(c.Routing.Error, "1014"):
			out = append(out, "Cloudflare error 1014 means a proxied CNAME points into a name in another Cloudflare account: make the record DNS-only (grey cloud) to the origin, keep both zones in one account, or use Cloudflare for SaaS.")
		case !none:
			why := c.Routing.Error
			if why == "" {
				why = "no answer"
			}
			out = append(out, fmt.Sprintf("Requests for this name do not reach this WeManageIt: %s. Every proxy in front must pass %s to WeManageIt with the Host header kept (in Traefik, a router for the name or a low-priority catch-all).", why, host))
		}
		if c.TXT.Found && !c.TXT.OK {
			out = append(out, fmt.Sprintf("The TXT record _wemanageit-status.%s does not hold this domain's token.", host))
		} else if c.TXT.OK {
			out = append(out, "The TXT record proves the name is yours; the page is served once requests for the name reach this WeManageIt.")
		} else if none {
			out = append(out, fmt.Sprintf("To stage the name before moving traffic, you can create a TXT record _wemanageit-status.%s holding the token.", host))
		}
		return out
	}
	if !c.TXT.OK && !c.PointsAtCore {
		line := fmt.Sprintf("Requests reach this WeManageIt, but nothing shows the name is yours: create a TXT record _wemanageit-status.%s holding the token", host)
		if len(t.list()) > 0 {
			line += ", or point the name's DNS at " + strings.Join(t.list(), ", ")
		}
		return append(out, line+".")
	}
	switch {
	case !servesTLS || mode == "proxy":
		out = append(out, "The proxy in front of WeManageIt provides this name's certificate.")
	case cert != nil && cert.State == "failed":
		out = append(out, "The certificate could not be obtained: "+cert.Error)
	case cert != nil && cert.State == "unavailable" && cert.Error != "":
		out = append(out, "No certificate: "+cert.Error)
	case mode == "internal":
		out = append(out, "The certificate comes from WeManageIt's own authority: browsers trust it only where that authority is installed.")
	}
	return out
}

// syncAutoDomains keeps a <slug>.<base domain> row for every published
// page. It reports whether anything changed.
func (m *Module) syncAutoDomains(ctx context.Context) (bool, error) {
	ctx = tenant.AsPlatform(ctx)
	var base, mode string
	if err := m.DB.QueryRow(ctx, `SELECT base_domain,base_tls FROM uptime_settings WHERE id=1`).Scan(&base, &mode); err != nil {
		return false, err
	}
	changed := false
	if base == "" {
		tag, err := m.DB.Exec(ctx, `DELETE FROM uptime_domains WHERE auto`)
		return err == nil && tag.RowsAffected() > 0, err
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM uptime_domains d WHERE auto AND NOT EXISTS(SELECT 1 FROM uptime_pages p WHERE p.id=d.page_id AND p.published AND d.hostname=p.slug||'.'||$1)`, base)
	if err != nil {
		return false, err
	}
	changed = tag.RowsAffected() > 0
	if tag, err = m.DB.Exec(ctx, `UPDATE uptime_domains SET tls=$1 WHERE auto AND tls<>$1`, mode); err != nil {
		return changed, err
	}
	changed = changed || tag.RowsAffected() > 0
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.slug FROM uptime_pages p WHERE p.published AND NOT EXISTS(SELECT 1 FROM uptime_domains d WHERE d.hostname=p.slug||'.'||$1)`, base)
	if err != nil {
		return changed, err
	}
	type want struct{ id, host string }
	var add []want
	for rows.Next() {
		var id, slug string
		if rows.Scan(&id, &slug) == nil {
			if h, err := normalizeHostname(slug + "." + base); err == nil && !m.coreName(h) {
				add = append(add, want{id, h})
			}
		}
	}
	rows.Close()
	for _, a := range add {
		tag, err := m.DB.Exec(ctx, `INSERT INTO uptime_domains(id,page_id,hostname,token,auto,tls,tenant_id) SELECT $1::uuid,p.id,$3,$4,true,$5,p.tenant_id FROM uptime_pages p WHERE p.id=$2::uuid ON CONFLICT(hostname) DO NOTHING`,
			platform.ID(), a.id, a.host, domainToken(), mode)
		if err != nil {
			return changed, err
		}
		changed = changed || tag.RowsAffected() > 0
	}
	return changed, nil
}

// domainsChanged follows a change of pages or settings: base domain rows
// are kept, and the host map and certificates follow.
func (m *Module) domainsChanged(ctx context.Context) {
	if _, err := m.syncAutoDomains(ctx); err != nil {
		slog.ErrorContext(ctx, "Uptime: syncing the status base domain failed", "error", err)
	}
	m.refreshHosts(ctx)
}

// checkDueDomains checks pending and failed domains every 10 minutes and
// verified ones daily.
func (m *Module) checkDueDomains(ctx context.Context) {
	if _, err := m.syncAutoDomains(ctx); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "Uptime: syncing the status base domain failed", "error", err)
	}
	rows, err := m.DB.Query(ctx, `SELECT `+domainColumns+` FROM uptime_domains WHERE checked_at IS NULL
 OR (state<>'verified' AND checked_at<now()-interval '10 minutes') OR checked_at<now()-interval '24 hours' ORDER BY checked_at NULLS FIRST LIMIT 20`)
	if err != nil {
		return
	}
	var due []domainRow
	for rows.Next() {
		if d, err := scanDomain(rows); err == nil {
			due = append(due, d)
		}
	}
	rows.Close()
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		cctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		if _, err := m.checkDomain(cctx, d); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Uptime: checking a status domain failed", "host", d.host, "error", err)
		}
		cancel()
	}
	m.refreshHosts(ctx)
}

// statusDomains starts a sweep of due status domains at most once a
// minute, one at a time.
func (s *scheduler) statusDomains(ctx context.Context) {
	now := s.m.now()
	if s.statusBusy.Load() || now.Before(s.statusNext) {
		return
	}
	s.statusNext = now.Add(time.Minute)
	s.statusBusy.Store(true)
	s.inflight.Add(1)
	go func() {
		defer s.inflight.Done()
		defer s.statusBusy.Store(false)
		s.m.checkDueDomains(ctx)
	}()
}

// cleanDomainSettings checks the base domain and the targets.
func cleanDomainSettings(s *Settings) error {
	s.BaseDomain = strings.TrimSpace(s.BaseDomain)
	if s.BaseDomain != "" {
		h, err := normalizeHostname(s.BaseDomain)
		if err != nil {
			return errors.New("The status base domain: " + err.Error())
		}
		s.BaseDomain = h
	}
	if s.BaseTLS == "" {
		s.BaseTLS = "acme"
	}
	if !slices.Contains(tlsModes, s.BaseTLS) {
		return errors.New("The base domain's certificates come from acme, internal or proxy")
	}
	if len(s.DomainTargets) > 10 {
		return errors.New("Give up to 10 domain targets")
	}
	out := []string{}
	for _, v := range s.DomainTargets {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if a, err := netip.ParseAddr(strings.Trim(v, "[]")); err == nil {
			v = a.Unmap().String()
		} else {
			h, err := normalizeHostname(v)
			if err != nil {
				return fmt.Errorf("Domain targets are IP addresses or host names: %v", err)
			}
			v = h
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	s.DomainTargets = out
	return nil
}
