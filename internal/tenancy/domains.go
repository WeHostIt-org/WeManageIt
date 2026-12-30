package tenancy

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Tenant domains (phase TN6, docs/TENANTS.md "Your Own Domain"). A
// tenant's Owners and Admins connect a domain such as panel.example.com:
// they add it, publish a TXT record that proves they control its DNS, and
// verify it. From then on a request whose Host is that domain belongs to
// that tenant and to nothing else:
//
//   - The gate pins it (access.go): whatever the request names (the tenant
//     header, the session's choice, an in-process tenant, an API key), it
//     acts in the domain's tenant or is refused with the one answer for a
//     tenant the person may not enter. Platform staff who are not members
//     act there only through support access, entered there.
//   - Sign-in on the domain is the tenant's sign-in address: a password
//     sign-in names the domain's tenant whatever the request says.
//   - DomainHosts serves only the web app, its sign-in steps, the brand and
//     invitation pages and the API behind sign-in on the domain; every
//     other route Core serves without a session (agents, webhooks, share
//     links, status pages, single sign-on callbacks) answers 404 there.
//
// TLS and routing to Core are the platform's reverse proxy's (docs/TENANTS.md
// "Your Own Domain"): Core reads the Host header as the proxy passes it.
// Rows are marked removed, never deleted; a removed domain stops mapping at
// once, and another tenant can claim it only with a new token in DNS.

// DomainRecord is the TXT record's name prefix: _wemanageit-tenant.<domain>.
const DomainRecord = "_wemanageit-tenant."

// maxDomains is how many domains a tenant may have that are not removed.
const maxDomains = 5

// Domain is one of a tenant's domains.
type Domain struct {
	ID          string     `json:"id"`
	Domain      string     `json:"domain"`
	Status      string     `json:"status"`
	RecordName  string     `json:"recordName"`
	RecordValue string     `json:"recordValue"`
	CreatedAt   time.Time  `json:"createdAt"`
	CreatedBy   string     `json:"createdBy"`
	CheckedAt   *time.Time `json:"checkedAt,omitempty"`
	CheckError  string     `json:"checkError"`
	VerifiedAt  *time.Time `json:"verifiedAt,omitempty"`
	RemovedAt   *time.Time `json:"removedAt,omitempty"`
	RemovedBy   string     `json:"removedBy,omitempty"`
	// NeedsApproval says why the domain maps only once the platform
	// approves it (domaincheck.go); "" for most names.
	NeedsApproval string     `json:"needsApproval,omitempty"`
	ApprovedAt    *time.Time `json:"approvedAt,omitempty"`
	ApprovedBy    string     `json:"approvedBy,omitempty"`
	// FailingSince is when the daily check of a verified domain's record
	// started failing; it is disconnected 7 days later.
	FailingSince *time.Time `json:"failingSince,omitempty"`
}

// DomainInput adds a domain.
type DomainInput struct {
	Domain string `json:"domain"`
}

var domainLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeDomain checks a domain a tenant gives and returns it lower-case,
// in ASCII (IDNA), without a trailing dot: a DNS name with at least two
// labels, not an address, a wildcard or a local name.
func NormalizeDomain(raw string) (string, error) {
	h := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	switch {
	case h == "":
		return "", errors.New("Give a domain, such as panel.example.com")
	case strings.Contains(h, "*"):
		return "", errors.New("Wildcard domains are not supported: add each name")
	case net.ParseIP(strings.Trim(h, "[]")) != nil:
		return "", errors.New("Give a domain, not an IP address")
	case strings.ContainsAny(h, "/:@ \\?#[]"):
		return "", errors.New("Give the domain only, without a scheme, port or path")
	}
	a, err := idna.Lookup.ToASCII(h)
	if err != nil {
		return "", errors.New("That is not a valid domain")
	}
	a = strings.ToLower(a)
	if len(a) > 253 {
		return "", errors.New("A domain has at most 253 characters")
	}
	labels := strings.Split(a, ".")
	if len(labels) < 2 {
		return "", errors.New("Give a full domain with at least one dot, such as panel.example.com")
	}
	for _, l := range labels {
		if !domainLabel.MatchString(l) {
			return "", errors.New("That is not a valid domain: each part is 1 to 63 letters, digits and dashes")
		}
	}
	last := labels[len(labels)-1]
	if strings.Trim(last, "0123456789") == "" {
		return "", errors.New("Give a domain, not an IP address")
	}
	if last == "localhost" || last == "local" || last == "internal" || last == "arpa" {
		return "", errors.New("Use a public domain")
	}
	// A public suffix (co.uk) or a shared hosting suffix (github.io) is
	// nobody's own name: under it every customer of that registry or host
	// would be the tenant's.
	if suffix, _ := publicsuffix.PublicSuffix(a); suffix == a {
		return "", errors.New("Give a name under your own domain, such as panel.example.co.uk")
	}
	return a, nil
}

// relatedName reports whether a is b, a name under b, or a name above b.
func relatedName(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

// RequestHost is a request's Host as domains are stored: lower case,
// without a port or trailing dot, in ASCII; "" for an address or a name
// that is not valid.
func RequestHost(host string) string {
	if strings.HasPrefix(host, "[") {
		return ""
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	// No stored domain is longer than DNS allows, so a longer Host is no
	// tenant's and costs no lookup.
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return ""
	}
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

// domainToken is a domain's proof: 32 random lower-case letters and digits.
func domainToken() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[b[i]&31]
	}
	return string(b)
}

// recordValue is what the TXT record holds.
func recordValue(token string) string { return "wmi-tenant=" + token }

// domainInUse reports a domain that belongs to the installation itself:
// one of Core's own names, a name under one or above one (the shared
// address's parent zone, or a name the platform's own certificate or
// previews may cover), or a name a status page or File Sharing serves.
// Such a name is refused for every tenant, whatever its DNS says.
func (m *Module) domainInUse(ctx context.Context, d string) bool {
	if m.CoreNames != nil {
		for _, n := range m.CoreNames() {
			n = strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(n, "."), "*."))
			if n != "" && relatedName(d, n) {
				return true
			}
		}
	}
	return m.HostTaken != nil && m.HostTaken(ctx, d)
}

const domainColumns = `id::text,domain,status,token,created_at,created_by,checked_at,check_error,verified_at,removed_at,removed_by,needs_approval,approved_at,approved_by,recheck_failed_since`

func scanDomain(row interface{ Scan(...any) error }) (Domain, error) {
	var d Domain
	var token string
	err := row.Scan(&d.ID, &d.Domain, &d.Status, &token, &d.CreatedAt, &d.CreatedBy, &d.CheckedAt, &d.CheckError, &d.VerifiedAt, &d.RemovedAt, &d.RemovedBy, &d.NeedsApproval, &d.ApprovedAt, &d.ApprovedBy, &d.FailingSince)
	d.RecordName = DomainRecord + d.Domain
	d.RecordValue = recordValue(token)
	return d, err
}

// listDomains lists a tenant's domains, newest first; removed ones only
// when all is set.
func (m *Module) listDomains(ctx context.Context, id tenant.ID, all bool) ([]Domain, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+domainColumns+` FROM tenant_domains WHERE tenant_id=$1 AND ($2 OR status<>'removed') ORDER BY created_at DESC LIMIT 200`, int64(id), all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// OwnDomains is the Domains tab: the tenant's Owners and Admins.
func (m *Module) OwnDomains(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	list, err := m.listDomains(r.Context(), a.Tenant, false)
	if err != nil {
		platform.Error(w, 500, "Could not load the domains")
		return
	}
	platform.JSON(w, 200, list)
}

// AddDomain adds a domain, pending until its TXT record is verified.
func (m *Module) AddDomain(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in DomainInput
	if !platform.Decode(w, r, &in) {
		return
	}
	d, err := NormalizeDomain(in.Domain)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	if m.domainInUse(ctx, d) {
		platform.Error(w, 409, domainRefused)
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	// The tenant's row is locked so two adds cannot both pass the count.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(a.Tenant)); err != nil {
		platform.Error(w, 500, "Could not add the domain")
		return
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_domains WHERE tenant_id=$1 AND status<>'removed'`, int64(a.Tenant)).Scan(&n); err != nil {
		platform.Error(w, 500, "Could not add the domain")
		return
	}
	if n >= maxDomains {
		platform.Error(w, 409, "A tenant has at most 5 domains; remove one first")
		return
	}
	id := platform.ID()
	// A look-alike or internationalised name maps only once the platform
	// approves it too (domaincheck.go).
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_domains(id,tenant_id,domain,token,created_by,needs_approval) VALUES($1::uuid,$2,$3,$4,$5,$6)`, id, int64(a.Tenant), d, domainToken(), platform.CurrentUser(r).Username, m.approvalNeeded(d)); err != nil {
		if uniqueViolation(err) {
			platform.Error(w, 409, "This domain is already on the list")
			return
		}
		platform.Error(w, 500, "Could not add the domain")
		return
	}
	if err := both(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.domain.add", id, "success", map[string]any{"domain": d})); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not add the domain")
		return
	}
	dom, err := scanDomain(m.DB.QueryRow(ctx, `SELECT `+domainColumns+` FROM tenant_domains WHERE id=$1::uuid`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the domain")
		return
	}
	platform.JSON(w, 201, dom)
}

// domainRefused is the one answer for a domain that cannot be the tenant's
// once its record is right: another tenant's verified domain, or one the
// installation itself uses. It names neither.
const domainRefused = "This domain cannot be connected. Ask your provider."

// ownDomain reads one of the tenant's domains that is not removed; every
// other ID answers 404 "Domain not found".
func (m *Module) ownDomain(w http.ResponseWriter, r *http.Request, t tenant.ID) (Domain, string, bool) {
	id := r.PathValue("id")
	if !uuidShape.MatchString(id) {
		platform.Error(w, 404, "Domain not found")
		return Domain{}, "", false
	}
	var token string
	d, err := scanDomain(m.DB.QueryRow(r.Context(), `SELECT `+domainColumns+` FROM tenant_domains WHERE id=$1::uuid AND tenant_id=$2 AND status<>'removed'`, id, int64(t)))
	if err == nil {
		token = strings.TrimPrefix(d.RecordValue, "wmi-tenant=")
	}
	if err != nil {
		platform.Error(w, 404, "Domain not found")
		return Domain{}, "", false
	}
	return d, token, true
}

// lookupTXT asks DNS for a domain's proof record.
func (m *Module) lookupTXT(ctx context.Context, name string) ([]string, error) {
	if m.LookupTXT != nil {
		return m.LookupTXT(ctx, name)
	}
	return net.DefaultResolver.LookupTXT(ctx, name)
}

// VerifyDomain looks up the domain's TXT record and, when it holds the
// domain's token, connects the domain. Ten tries a minute per tenant.
func (m *Module) VerifyDomain(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	d, token, ok := m.ownDomain(w, r, a.Tenant)
	if !ok {
		return
	}
	if d.Status == "verified" {
		platform.JSON(w, 200, d)
		return
	}
	if m.Limited != nil && m.Limited("tenant-domain:"+a.Tenant.String()) {
		platform.Error(w, 429, "Too many attempts. Try again in a minute.")
		return
	}
	ctx := r.Context()
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	values, lerr := m.lookupTXT(lctx, DomainRecord+d.Domain)
	cancel()
	found := false
	for _, v := range values {
		if strings.TrimSpace(v) == recordValue(token) {
			found = true
		}
	}
	problem := ""
	switch {
	case found && m.domainInUse(ctx, d.Domain):
		problem = domainRefused
	case found:
	case lerr != nil:
		problem = "No TXT record " + DomainRecord + d.Domain + " was found yet. DNS changes can take a while to appear; try again later."
	default:
		problem = "The TXT record " + DomainRecord + d.Domain + " does not hold this domain's value yet."
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if problem == "" {
		_, err = tx.Exec(ctx, `UPDATE tenant_domains SET status='verified',verified_at=now(),checked_at=now(),check_error='' WHERE id=$1::uuid AND tenant_id=$2 AND status='pending'`, d.ID, int64(a.Tenant))
		if uniqueViolation(err) {
			// Another tenant's verified domain: the same answer as a name the
			// installation uses, which names no tenant.
			problem, err = domainRefused, nil
			_ = tx.Rollback(ctx)
			if tx, err = m.DB.Begin(ctx); err != nil {
				platform.Error(w, 503, "Database unavailable")
				return
			}
			defer tx.Rollback(ctx)
		}
	}
	if err == nil && problem != "" {
		_, err = tx.Exec(ctx, `UPDATE tenant_domains SET checked_at=now(),check_error=$3 WHERE id=$1::uuid AND tenant_id=$2 AND status='pending'`, d.ID, int64(a.Tenant), truncate(problem, 300))
	}
	outcome := "success"
	if problem != "" {
		outcome = "refused"
	}
	if err == nil {
		err = both(ctx, tx, a.Tenant, platform.Entry(r, "tenancy.domain.verify", d.ID, outcome, map[string]any{"domain": d.Domain}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not verify the domain")
		return
	}
	m.refreshDomains(ctx)
	if problem != "" {
		status := 400
		if problem == domainRefused {
			status = 409
		}
		platform.Error(w, status, problem)
		return
	}
	d, _, _ = m.ownDomain(w, r, a.Tenant)
	platform.JSON(w, 200, d)
}

// RemoveDomain disconnects one of the tenant's domains at once.
func (m *Module) RemoveDomain(w http.ResponseWriter, r *http.Request) {
	a, ok := m.brandWriter(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	d, _, ok := m.ownDomain(w, r, a.Tenant)
	if !ok {
		return
	}
	m.removeDomain(w, r, a.Tenant, d)
}

func (m *Module) removeDomain(w http.ResponseWriter, r *http.Request, t tenant.ID, d Domain) {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE tenant_domains SET status='removed',removed_at=now(),removed_by=$3 WHERE id=$1::uuid AND tenant_id=$2 AND status<>'removed'`, d.ID, int64(t), platform.CurrentUser(r).Username)
	if err == nil && tag.RowsAffected() != 1 {
		platform.Error(w, 404, "Domain not found")
		return
	}
	if err == nil {
		err = both(ctx, tx, t, platform.Entry(r, "tenancy.domain.remove", d.ID, "success", map[string]any{"domain": d.Domain, "was": d.Status}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the domain")
		return
	}
	m.refreshDomains(ctx)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// PlatformDomains lists a tenant's domains, removed ones included, for
// platform staff (who route them in the reverse proxy).
func (m *Module) PlatformDomains(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	list, err := m.listDomains(r.Context(), id, true)
	if err != nil {
		platform.Error(w, 500, "Could not load the domains")
		return
	}
	platform.JSON(w, 200, list)
}

// PlatformRemoveDomain disconnects a tenant's domain (a takedown), audited
// in both trails.
func (m *Module) PlatformRemoveDomain(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	did := r.PathValue("domain")
	if !uuidShape.MatchString(did) {
		platform.Error(w, 404, "Domain not found")
		return
	}
	d, err := scanDomain(m.DB.QueryRow(r.Context(), `SELECT `+domainColumns+` FROM tenant_domains WHERE id=$1::uuid AND tenant_id=$2 AND status<>'removed'`, did, int64(id)))
	if err != nil {
		platform.Error(w, 404, "Domain not found")
		return
	}
	m.removeDomain(w, r, id, d)
}

// domainSessionsTable records the browser sessions issued on a tenant's
// verified domain. Such a session is good on that domain only (the gate's
// wrongAddress): whoever controls the domain's DNS could point it elsewhere
// and receive its cookie. Platform-global, removed with its session.
const domainSessionsTable = `CREATE TABLE IF NOT EXISTS tenant_domain_sessions(
 session_id uuid PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 domain text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now())`

// BindSession is auth's TenantSession hook: a browser session issued on a
// tenant's verified domain is recorded, in the transaction that makes it,
// as that domain's. A lookup error fails the sign-in rather than issue a
// session that would be good everywhere.
func (m *Module) BindSession(ctx context.Context, tx pgx.Tx, sessionID string, r *http.Request) error {
	if err := m.sessionRoom(ctx, tx, sessionID); err != nil {
		return err
	}
	host := m.domainHost(r)
	if host == "" {
		return nil
	}
	var h hostHit
	err := tx.QueryRow(tenant.AsPlatform(ctx), domainSQL, host).Scan(&h.Tenant, &h.Slug, &h.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO tenant_domain_sessions(session_id,tenant_id,domain) VALUES($1::uuid,$2,$3)`, sessionID, int64(h.Tenant), host)
	return err
}

// hostHit is the tenant a verified domain belongs to.
type hostHit struct {
	Tenant tenant.ID
	Slug   string
	Name   string
}

// domainSQL finds the tenant of a verified domain: a tenant that is active
// or suspended (an archived tenant's domains stop mapping), approved by the
// platform when it needs to be (domaincheck.go), and from which the
// platform has not withheld its Domains section (a takedown).
const domainSQL = `SELECT d.tenant_id,t.slug,t.name FROM tenant_domains d JOIN tenants t ON t.id=d.tenant_id
 WHERE d.domain=$1 AND d.status='verified' AND (d.needs_approval='' OR d.approved_at IS NOT NULL) AND t.id<>1 AND t.status IN ('active','suspended')
 AND NOT EXISTS(SELECT 1 FROM tenant_sections s WHERE s.tenant_id IN (t.id,t.parent_tenant_id) AND s.audience='tenant' AND s.section='tenant/domains' AND s.hidden)`

// HostTenant is the tenant whose verified domain r's Host is, read from
// the database (exact, for decisions).
func (m *Module) HostTenant(r *http.Request) (hostHit, bool) {
	if m == nil {
		return hostHit{}, false
	}
	host := m.domainHost(r)
	if host == "" {
		return hostHit{}, false
	}
	var h hostHit
	err := m.DB.QueryRow(tenant.AsPlatform(r.Context()), domainSQL, host).Scan(&h.Tenant, &h.Slug, &h.Name)
	return h, err == nil
}

// domainHost is r's Host as domains are stored, "" for an address or a
// name with no dot. Decisions (the gate, sign-in, the brand, invitations)
// look it up in the database every time: the cache is never asked, so a
// domain verified on another Core, or a moment ago, pins at once instead
// of serving the platform until the cache's next refresh. The gate sends
// the lookup in the batch it already makes, so it costs no round trip.
func (m *Module) domainHost(r *http.Request) string {
	return RequestHost(r.Host)
}

// DomainSlug is HostTenant's slug, for the sign-in check (auth's
// TenantDomain hook): a password sign-in on a tenant's domain is a sign-in
// at that tenant's address. "" elsewhere.
func (m *Module) DomainSlug(r *http.Request) string {
	if h, ok := m.HostTenant(r); ok {
		return h.Slug
	}
	return ""
}

// hostAllows reports whether a request may act for tenant t given its Host:
// on a tenant's domain only that tenant; anywhere else any tenant.
func (m *Module) hostAllows(r *http.Request, t tenant.ID) bool {
	h, ok := m.HostTenant(r)
	return !ok || h.Tenant == t
}

// DomainBrand is what a tenant domain's sign-in page shows: the tenant's
// name and slug, and its branding unless the platform withheld it. Empty
// on every other host.
type DomainBrand struct {
	Name  string `json:"name,omitempty"`
	Slug  string `json:"slug,omitempty"`
	Brand *Brand `json:"brand,omitempty"`
}

// PublicBrand answers GET /api/tenancy/brand without sign-in.
func (m *Module) PublicBrand(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	h, ok := m.HostTenant(r)
	if !ok {
		platform.JSON(w, 200, DomainBrand{})
		return
	}
	out := DomainBrand{Name: h.Name, Slug: h.Slug}
	ctx := tenant.AsPlatform(r.Context())
	withheld, err := withheldSections(ctx, m.DB, h.Tenant)
	if err == nil && !containsString(withheld, "tenant/branding") {
		if b, err := readBrand(ctx, m.DB, h.Tenant); err == nil {
			b.UpdatedAt, b.UpdatedBy = nil, ""
			out.Brand = &b
		}
	}
	platform.JSON(w, 200, out)
}

// PublicBrandAsset serves the logo or icon of the Host's tenant, without
// sign-in; 404 on every other host.
func (m *Module) PublicBrandAsset(w http.ResponseWriter, r *http.Request) {
	h, ok := m.HostTenant(r)
	if !ok {
		platform.Error(w, 404, "Not found")
		return
	}
	withheld, err := withheldSections(tenant.AsPlatform(r.Context()), m.DB, h.Tenant)
	if err != nil || containsString(withheld, "tenant/branding") {
		platform.Error(w, 404, "Not found")
		return
	}
	m.serveAsset(w, r.WithContext(tenant.AsPlatform(r.Context())), h.Tenant, "public")
}

// domainCache maps verified domains to their tenants for DomainHosts. It is
// read for every request, so it is kept in memory and refreshed every 15
// seconds and when this Core changes a domain; decisions (the gate, sign-in,
// the brand) read the database instead.
type domainCache struct {
	mu    sync.RWMutex
	at    time.Time
	hosts map[string]tenant.ID
	busy  bool
}

const domainRefresh = 15 * time.Second

// refreshDomains reloads the cache, as the platform: tenant_domains is a
// platform table.
func (m *Module) refreshDomains(ctx context.Context) {
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(context.WithoutCancel(ctx)), 5*time.Second)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT d.domain,d.tenant_id FROM tenant_domains d JOIN tenants t ON t.id=d.tenant_id
 WHERE d.status='verified' AND (d.needs_approval='' OR d.approved_at IS NOT NULL) AND t.id<>1 AND t.status IN ('active','suspended')
 AND NOT EXISTS(SELECT 1 FROM tenant_sections s WHERE s.tenant_id IN (t.id,t.parent_tenant_id) AND s.audience='tenant' AND s.section='tenant/domains' AND s.hidden)`)
	if err != nil {
		return
	}
	defer rows.Close()
	hosts := map[string]tenant.ID{}
	for rows.Next() {
		var d string
		var id tenant.ID
		if rows.Scan(&d, &id) == nil {
			hosts[d] = id
		}
	}
	if rows.Err() != nil {
		return
	}
	c := &m.domains
	c.mu.Lock()
	c.hosts, c.at = hosts, time.Now()
	c.mu.Unlock()
}

// cachedDomain looks a host up in the cache, loading it the first time and
// refreshing it in the background when it is old.
func (m *Module) cachedDomain(ctx context.Context, host string) bool {
	c := &m.domains
	c.mu.RLock()
	loaded, at := c.hosts != nil, c.at
	_, ok := c.hosts[host]
	c.mu.RUnlock()
	switch {
	case !loaded:
		m.refreshDomains(ctx)
		c.mu.RLock()
		_, ok = c.hosts[host]
		c.mu.RUnlock()
	case time.Since(at) > domainRefresh:
		c.mu.Lock()
		start := !c.busy
		c.busy = true
		c.mu.Unlock()
		if start {
			go func() {
				m.refreshDomains(context.Background())
				c.mu.Lock()
				c.busy = false
				c.mu.Unlock()
			}()
		}
	}
	return ok
}

// domainTenant is the tenant a cached verified domain belongs to.
func (m *Module) domainTenant(host string) tenant.ID {
	c := &m.domains
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hosts[host]
}

// domainPublic are the routes served without sign-in that answer on a
// tenant's domain: sign-in and its second step, the password reset, the
// domain's brand and the tenant's invitation pages. Every other route
// served without sign-in answers 404 there.
var domainPublic = map[string]bool{
	"GET /api/auth/status":                  true,
	"POST /api/auth/login":                  true,
	"POST /api/auth/logout":                 true,
	"GET /api/auth/challenge":               true,
	"POST /api/auth/factor/totp":            true,
	"POST /api/auth/factor/passkey/begin":   true,
	"POST /api/auth/factor/passkey/finish":  true,
	"POST /api/auth/password-reset":         true,
	"POST /api/auth/password-reset/confirm": true,
	"GET /api/maintenance":                  true,
	"GET /api/tenancy/brand":                true,
	"GET /api/tenancy/sign-in":              true,
	"GET /api/tenancy/brand/{asset}":        true,
	"POST /api/tenancy/invitations/offer":   true,
	"POST /api/tenancy/invitations/accept":  true,
}

// DomainPublic lists those routes, for tests and the documentation.
func DomainPublic() []string {
	out := make([]string, 0, len(domainPublic))
	for p := range domainPublic {
		out = append(out, p)
	}
	return out
}

// DomainHosts serves a tenant's verified domain: the web app (GET and HEAD
// of the pages and their files), the API behind sign-in (pattern "/api/",
// where the gate pins the tenant) and domainPublic. Everything else Core
// serves without sign-in answers 404 there. pattern is the public mux's
// pattern for a request. Other hosts go to next unchanged. A request it
// lets through carries OnDomain, so the status page, File Sharing and
// preview host routers leave a tenant's domain alone even when one of
// them was later given the same name: the tenant who proved the name
// keeps it.
//
// This filter reads the cache, so for up to domainRefresh after a domain
// is verified on another Core the other public routes still answer there
// (each needs its own secret); decisions never read the cache.
func (m *Module) DomainHosts(next http.Handler, pattern func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := RequestHost(r.Host)
		if host == "" || !m.cachedDomain(r.Context(), host) {
			next.ServeHTTP(w, r)
			return
		}
		p := pattern(r)
		page := p == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasPrefix(r.URL.Path, "/api/")
		// Requests without sign-in on a tenant's domain that do work (sign-in,
		// password reset, accepting an invitation: not the cheap reads of the
		// brand and pages) are counted per address for
		// every Core (Performance settings), so a flood at one tenant's
		// address cannot wear down Core for every tenant.
		if domainPublic[p] && m.Limits != nil && domainCounted(r) {
			source := RequestHost(r.RemoteAddr)
			if m.LimitKey != nil {
				source = m.LimitKey(r)
			}
			if m.Limits.Over(r.Context(), m.domainTenant(host), perfcache.LimitDomain, host+"|"+source, 1) {
				w.Header().Set("Retry-After", "60")
				platform.Error(w, 429, "Too many requests. Try again in a minute.")
				return
			}
		}
		if p == "/api/" || domainPublic[p] || page {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), onDomainKey{}, true)))
			return
		}
		platform.Error(w, 404, "Not found")
	})
}

type onDomainKey struct{}

// OnDomain reports a request DomainHosts let through on a tenant's
// verified domain. The host routers of other modules (status pages, File
// Sharing, website previews) are skipped for it (server.go).
func OnDomain(ctx context.Context) bool {
	on, _ := ctx.Value(onDomainKey{}).(bool)
	return on
}

// domainCounted reports whether a request on a tenant's domain counts
// against the domain limit: one that does work (not GET, HEAD or OPTIONS).
// A session cookie does not exempt it: anyone can send one, and these
// routes are the ones served without sign-in.
func domainCounted(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}
