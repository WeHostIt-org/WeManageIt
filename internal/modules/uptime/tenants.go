package uptime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// Inside a tenant (docs/STATUS-PAGES.md, "Inside a Tenant") Status is one public
// page with the tenant's own services, updates and domains. These routes
// are all there is: the platform's monitors, agents, imports, designs and
// settings do not exist there. A service is a monitor of the tenant's that
// Core checks from here, and only on the public internet: never on an
// address of the platform's network, and on the hosts the platform allows
// the tenant (EgressHosts) when it limits them.

// TenantLinks is what a tenant's status page needs from the tenancy module.
type TenantLinks struct {
	// Page describes the tenant and its branding.
	Page func(ctx context.Context, id tenant.ID) (TenantOf, error)
	// Image reads its logo or icon (PNG).
	Image func(ctx context.Context, id tenant.ID, kind string) ([]byte, error)
	// Egress is the only hosts checks may reach; empty for every public one.
	Egress func(ctx context.Context, id tenant.ID) ([]string, error)
	// Tell notes something in the inbox of the tenant's Owners and Admins.
	Tell func(ctx context.Context, id tenant.ID, title, body, link, level string) error
	// AllowPrivate lets checks reach private addresses, in tests only.
	AllowPrivate bool
}

// TenantOf is a tenant as its status page knows it.
type TenantOf struct {
	Slug string
	// Runs is false for an archived tenant: nothing is checked. Open is
	// whether its page is shown, which also ends when the platform
	// withholds the section.
	Runs, Open bool
	// AccentLight and AccentDark are #rrggbb or "".
	AccentLight, AccentDark string
	Logo, Icon              bool
	// Version is the branding's, in the images' addresses.
	Version int
}

// PageLook is a tenant page's branding.
type PageLook struct {
	Owner       tenant.ID
	Light, Dark string
	// Logo and Icon are asset names (brand-logo-3), or "".
	Logo, Icon string
}

// brandLogo starts the asset names of a tenant's images.
const brandLogo = "brand-"

func (l PageLook) css() string {
	out := ""
	if l.Dark != "" {
		out += `:root,:root[data-theme="dark"]{--st-accent:` + l.Dark + `}`
	}
	if l.Light != "" {
		out += `:root[data-theme="light"]{--st-accent:` + l.Light + `}@media (prefers-color-scheme:light){:root[data-theme="auto"]{--st-accent:` + l.Light + `}}`
	}
	return out
}

func lookOf(id tenant.ID, t TenantOf) PageLook {
	l := PageLook{Owner: id, Light: t.AccentLight, Dark: t.AccentDark}
	if t.Logo {
		l.Logo = brandLogo + "logo-" + strconv.Itoa(t.Version)
	}
	if t.Icon {
		l.Icon = brandLogo + "icon-" + strconv.Itoa(t.Version)
	}
	return l
}

// publicPage reads a published page for visitors. A tenant's stops with the
// tenant, and when the platform withholds the section.
func (m *Module) publicPage(ctx context.Context, slug string) (Page, PageLook, error) {
	p, err := m.loadPage(ctx, "slug=$1 AND published", slug)
	if err != nil {
		return p, PageLook{}, err
	}
	var owner tenant.ID
	if err := m.DB.QueryRow(ctx, `SELECT tenant_id FROM uptime_pages WHERE id=$1`, p.ID).Scan(&owner); err != nil {
		return p, PageLook{}, err
	}
	if owner == tenant.Platform {
		return p, PageLook{Owner: owner}, nil
	}
	if m.Tenants == nil {
		return p, PageLook{}, pgx.ErrNoRows
	}
	t, err := m.Tenants.Page(ctx, owner)
	if err != nil {
		return p, PageLook{}, err
	}
	if !t.Open {
		return p, PageLook{}, pgx.ErrNoRows
	}
	return p, lookOf(owner, t), nil
}

// tenantLogo serves the logo or icon of a tenant's page.
func (m *Module) tenantLogo(w http.ResponseWriter, r *http.Request, slug, name string) {
	ctx := r.Context()
	kind, _, _ := strings.Cut(strings.TrimPrefix(name, brandLogo), "-")
	_, look, err := m.publicPage(ctx, slug)
	var img []byte
	if err == nil && (name == look.Logo || name == look.Icon) {
		img, err = m.Tenants.Image(ctx, look.Owner, kind)
	}
	if err != nil || len(img) == 0 {
		h := publicHeaders("text/plain; charset=utf-8", 0)
		h["Cache-Control"] = "no-store"
		write(w, r, 404, h, []byte("File not found\n"))
		return
	}
	h := publicHeaders("image/png", 3600)
	h["Cross-Origin-Resource-Policy"] = "cross-origin"
	write(w, r, 200, h, img)
}

// runTenant checks a tenant's service once and records the result. It
// stays out of the platform's health: a tenant's failing services say
// nothing about Core's network.
func (s *scheduler) runTenant(ctx context.Context, id string, owner tenant.ID, typ string, spec probe.Spec) error {
	l := s.m.Tenants
	if l == nil {
		return nil
	}
	if t, err := l.Page(ctx, owner); err != nil || !t.Runs {
		return err
	}
	hosts, err := l.Egress(ctx, owner)
	if err != nil {
		return err
	}
	spec.Type, spec.Public, spec.Hosts = typ, !l.AllowPrivate, hosts
	spec.Proxy, spec.AllowMetadata, spec.SaveResponse, spec.SaveErrorResponse = nil, false, false, false
	host := spec.Hostname
	if typ != "port" {
		if u, err := url.Parse(spec.URL); err == nil {
			host = u.Hostname()
		}
	}
	var r probe.Result
	switch {
	case !slices.Contains([]string{"http", "keyword", "port"}, typ):
		r = probe.Result{Message: "This kind of check is not offered here"}
	case !netguard.HostAllowed(hosts, host):
		r = probe.Result{Message: "This host is not among the outgoing addresses your provider allows"}
	default:
		r = probe.Run(ctx, &spec, &probe.Env{})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	status := Down
	if r.Up {
		status = Up
	}
	latency := int(r.Latency / time.Millisecond)
	s.applyResult(ctx, id, status, &latency, r, "core")
	return nil
}

// tellTenant tells a tenant's Owners and Admins that a service of theirs
// went down or came back.
func (m *Module) tellTenant(ctx context.Context, c Change) {
	if m.Tenants == nil || m.Tenants.Tell == nil || c.Resend {
		return
	}
	title, body, level := c.Name+" is down", "The check failed: "+genericMessage(c.Message, c.To)+".", "critical"
	switch {
	case c.To == Down:
	case c.To == Up && c.From == Down:
		title, body, level = c.Name+" is up again", "The service answers again.", "info"
	default:
		return
	}
	if err := m.Tenants.Tell(ctx, c.Tenant, title, body, "#tenant/status-page", level); err != nil {
		slog.WarnContext(ctx, "Uptime: a tenant was not told about its service", "monitor_id", c.MonitorID, "error", err)
	}
}

// Limits of one tenant's page. The platform can set a lower number of
// services with the Status Page Services quota.
const (
	maxTenantServices = 100
	maxTenantDomains  = 5
)

// TenantStatusPage is a tenant's status page as its members manage it.
type TenantStatusPage struct {
	// Address is where the page is read: a verified domain of its own, or
	// a path on Core.
	Address     string          `json:"address"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Published   bool            `json:"published"`
	NoIndex     bool            `json:"noIndex"`
	Version     int             `json:"version"`
	Services    []TenantService `json:"services"`
	Updates     []Incident      `json:"updates"`
	Domains     []TenantDomain  `json:"domains"`
	UpdatedAt   *time.Time      `json:"updatedAt"`
}

// TenantService is a service on the page and what its checks say.
type TenantService struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Address is an http or https address, or tcp://host:port.
	Address string `json:"address"`
	// Keyword must be on the page for the service to count as up.
	Keyword     string `json:"keyword"`
	ShowAddress bool   `json:"showAddress"`
	Paused      bool   `json:"paused"`
	Version     int    `json:"version"`
	// Status is up, down, pending, paused or unknown.
	Status    string     `json:"status"`
	Problem   string     `json:"problem"`
	LastCheck *time.Time `json:"lastCheck"`
	LatencyMs *int       `json:"latencyMs"`
	// Uptime90 is the share of good checks in the last 90 days, 0 to 1.
	Uptime90 *float64     `json:"uptime90"`
	Days     []ServiceDay `json:"days"`
}

// ServiceDay is one day's checks (UTC).
type ServiceDay struct {
	Day  string `json:"day"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

// TenantDomain is a name the page is served on, with what is left to do.
// It says nothing about what Core's own network sees.
type TenantDomain struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	// Auto names are the platform's, given to every published page.
	Auto  bool   `json:"auto"`
	State string `json:"state"`
	// Record and Token are the TXT record that shows the name is yours;
	// Target is what the name points at (a CNAME), when the platform has a
	// public address.
	Record string `json:"record"`
	Token  string `json:"token"`
	Target string `json:"target"`
	// Proved is the TXT record found, Reached a request for the name that
	// came here.
	Proved    bool       `json:"proved"`
	Reached   bool       `json:"reached"`
	CheckedAt *time.Time `json:"checkedAt"`
}

func (m *Module) registerTenants(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tenant/status-page", m.tenantPage)
	mux.HandleFunc("PUT /api/tenant/status-page", m.saveTenantPage)
	mux.HandleFunc("POST /api/tenant/status-page/services", m.saveTenantService)
	mux.HandleFunc("PUT /api/tenant/status-page/services/{id}", m.saveTenantService)
	mux.HandleFunc("DELETE /api/tenant/status-page/services/{id}", m.removeTenantService)
	mux.HandleFunc("POST /api/tenant/status-page/updates", m.saveTenantUpdate)
	mux.HandleFunc("PUT /api/tenant/status-page/updates/{id}", m.saveTenantUpdate)
	mux.HandleFunc("DELETE /api/tenant/status-page/updates/{id}", m.removeTenantUpdate)
	mux.HandleFunc("POST /api/tenant/status-page/domains", m.addTenantDomain)
	mux.HandleFunc("POST /api/tenant/status-page/domains/{id}/check", m.checkTenantDomain)
	mux.HandleFunc("DELETE /api/tenant/status-page/domains/{id}", m.removeTenantDomain)
}

// inTenant admits requests inside a tenant only; the platform's pages are
// under /api/uptime.
func (m *Module) inTenant(w http.ResponseWriter, r *http.Request) bool {
	if m.Tenants != nil && tenant.Confined(r.Context()) {
		return true
	}
	platform.Error(w, 404, "Not found")
	return false
}

// managesPage admits the tenant's Owners and Admins.
func (m *Module) managesPage(w http.ResponseWriter, r *http.Request) bool {
	if !m.inTenant(w, r) {
		return false
	}
	if tenant.Manages(r.Context(), platform.CurrentUser(r).Role) {
		return true
	}
	platform.Error(w, 403, "Only the tenant's Owners and Admins do this")
	return false
}

// ownPage is the tenant's page; pgx.ErrNoRows before the first change.
func (m *Module) ownPage(ctx context.Context) (Page, error) {
	return m.loadPage(ctx, "tenant_id=$1", int64(tenant.Of(ctx)))
}

// ensurePage makes the tenant's page, unpublished, when it has none. Its
// address is the tenant's slug, or one like it when that is taken.
func (m *Module) ensurePage(ctx context.Context, tx pgx.Tx, r *http.Request) (string, error) {
	id := tenant.Of(ctx)
	// One page a tenant, also when two people start at once.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.uptime.tenant-page'),$1)`, int32(id)); err != nil {
		return "", err
	}
	var page string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM uptime_pages WHERE tenant_id=$1`, int64(id)).Scan(&page); err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return page, err
	}
	t, err := m.Tenants.Page(ctx, id)
	if err != nil {
		return "", err
	}
	slug := t.Slug
	for i := 1; ; i++ {
		var taken bool
		// Other tenants' pages and the platform's count too.
		if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT EXISTS(SELECT 1 FROM uptime_pages WHERE slug=$1 OR name=$1||' (tenant)')`, slug).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			break
		}
		if i > 50 {
			return "", errors.New("no free address")
		}
		slug = clipSlug(t.Slug, 50) + "-status"
		if i > 1 {
			slug += "-" + strconv.Itoa(i)
		}
	}
	page = platform.ID()
	opts, _ := json.Marshal(PageOptions{ShowPoweredBy: true, IncidentDays: 14})
	if _, err := tx.Exec(ctx, `INSERT INTO uptime_pages(id,name,slug,title,options,created_by) VALUES($1,$2,$3,'Service Status',$4,NULLIF($5,'')::uuid)`,
		page, slug+" (tenant)", slug, opts, platform.CurrentUser(r).ID); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO uptime_page_groups(id,page_id,name) VALUES($1,$2,'')`, platform.ID(), page)
	return page, err
}

func clipSlug(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.TrimRight(s, "-")
}

func (m *Module) tenantPage(w http.ResponseWriter, r *http.Request) {
	if !m.inTenant(w, r) {
		return
	}
	out, err := m.tenantView(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "Uptime: loading a tenant's status page failed", "error", err)
		platform.Error(w, 500, "Could not load the status page")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) tenantView(ctx context.Context) (TenantStatusPage, error) {
	out := TenantStatusPage{Title: "Service Status", Services: []TenantService{}, Updates: []Incident{}, Domains: []TenantDomain{}}
	p, err := m.ownPage(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Title, out.Description, out.Published, out.NoIndex, out.Version, out.UpdatedAt = p.Title, p.Description, p.Published, p.Options.NoIndex, p.Version, &p.UpdatedAt
	list, err := m.load(ctx, `WHERE m.tenant_id=$1`, int64(tenant.Of(ctx)))
	if err != nil {
		return out, err
	}
	days, err := m.serviceDays(ctx)
	if err != nil {
		return out, err
	}
	byID := map[string]Monitor{}
	for _, mon := range list {
		byID[mon.ID] = mon
	}
	for _, g := range p.Groups {
		for _, pm := range g.Monitors {
			if mon, ok := byID[pm.MonitorID]; ok {
				out.Services = append(out.Services, tenantService(mon, pm.ShowURL, days[mon.ID]))
			}
		}
	}
	if out.Updates, err = m.Incidents(ctx, p.ID, m.now().AddDate(0, 0, -90), 100); err != nil {
		return out, err
	}
	target := ""
	base := ""
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&base)
	base = strings.TrimRight(base, "/")
	if t := m.domainNames(ctx); len(t) > 0 {
		target = t[0]
	}
	out.Address = base + "/status/" + p.Slug
	rows, err := m.DB.Query(ctx, `SELECT `+domainColumns+` FROM uptime_domains WHERE page_id=$1 ORDER BY auto DESC,hostname`, p.ID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	own := ""
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return out, err
		}
		if d.state == "verified" && (own == "" || !d.auto) {
			own = d.host
		}
		out.Domains = append(out.Domains, tenantDomain(d, target))
	}
	if own != "" {
		out.Address = "https://" + own
	}
	return out, rows.Err()
}

func tenantDomain(d domainRow, target string) TenantDomain {
	return TenantDomain{ID: d.id, Hostname: d.host, Auto: d.auto, State: d.state, Record: "_wemanageit-status." + d.host, Token: d.token, Target: target,
		Proved: d.check.TXT.OK, Reached: d.check.Routing.OK, CheckedAt: d.checkedAt}
}

// domainNames are the names a tenant's CNAME may point at.
func (m *Module) domainNames(ctx context.Context) []string {
	var list []string
	wide := tenant.AsPlatform(ctx)
	_ = m.DB.QueryRow(wide, `SELECT domain_targets FROM uptime_settings WHERE id=1`).Scan(&list)
	if len(list) == 0 {
		var public string
		_ = m.DB.QueryRow(wide, `SELECT public_url FROM auth_settings`).Scan(&public)
		if u, err := url.Parse(public); err == nil && u.Hostname() != "" {
			list = []string{u.Hostname()}
		}
	}
	return slices.DeleteFunc(list, func(s string) bool { return net.ParseIP(s) != nil })
}

// serviceDays reads the last 90 days of every service, today last.
func (m *Module) serviceDays(ctx context.Context) (map[string]map[string]ServiceDay, error) {
	rows, err := m.DB.Query(ctx, `SELECT monitor_id::text,bucket,up,down FROM uptime_stats WHERE tenant_id=$1 AND period='d' AND bucket>$2`,
		int64(tenant.Of(ctx)), m.now().UTC().AddDate(0, 0, -daySlots))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]ServiceDay{}
	for rows.Next() {
		var id string
		var at time.Time
		var d ServiceDay
		if err := rows.Scan(&id, &at, &d.Up, &d.Down); err != nil {
			return nil, err
		}
		d.Day = at.UTC().Format("2006-01-02")
		if out[id] == nil {
			out[id] = map[string]ServiceDay{}
		}
		out[id][d.Day] = d
	}
	return out, rows.Err()
}

func tenantService(mon Monitor, show bool, days map[string]ServiceDay) TenantService {
	var spec probe.Spec
	_ = json.Unmarshal(mon.Spec, &spec)
	s := TenantService{ID: mon.ID, Name: mon.Name, Address: spec.URL, Keyword: spec.Keyword, ShowAddress: show, Paused: !mon.Active, Version: mon.Version,
		Status: mon.State.Status, LastCheck: mon.State.LastCheck, LatencyMs: mon.State.LatencyMs, Days: []ServiceDay{}}
	if mon.Type == "port" {
		s.Address = "tcp://" + net.JoinHostPort(spec.Hostname, strconv.Itoa(spec.Port))
	}
	if s.Status == "down" || s.Status == "pending" {
		s.Problem = genericMessage(mon.State.Message, statusNumber(s.Status))
	}
	var up, down int64
	for _, d := range days {
		s.Days = append(s.Days, d)
		up, down = up+d.Up, down+d.Down
	}
	slices.SortFunc(s.Days, func(a, b ServiceDay) int { return strings.Compare(a.Day, b.Day) })
	if up+down > 0 {
		share := float64(up) / float64(up+down)
		s.Uptime90 = &share
	}
	return s
}

// TenantPageInput changes the page. Version is 0 before the first save.
type TenantPageInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Published   bool   `json:"published"`
	NoIndex     bool   `json:"noIndex"`
	Version     int    `json:"version"`
}

func (m *Module) saveTenantPage(w http.ResponseWriter, r *http.Request) {
	if !m.managesPage(w, r) {
		return
	}
	var in TenantPageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Title, in.Description = strings.TrimSpace(in.Title), strings.TrimSpace(in.Description)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 150 {
		platform.Error(w, 400, "Give the page a title of up to 150 characters")
		return
	}
	if utf8.RuneCountInString(in.Description) > 5000 {
		platform.Error(w, 400, "Keep the description under 5000 characters")
		return
	}
	ctx := r.Context()
	var id string
	ok := m.change(w, r, "Could not save the status page", func(tx pgx.Tx) error {
		var err error
		if id, err = m.ensurePage(ctx, tx, r); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE uptime_pages SET title=$2,description=$3,published=$4,options=options||jsonb_build_object('noindex',$5::boolean),version=version+1,updated_at=now()
 WHERE id=$1 AND (version=$6 OR ($6=0 AND version=1))`, id, in.Title, in.Description, in.Published, in.NoIndex, in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return refusal{409, "The status page changed since you opened it; reload and try again"}
		}
		return platform.AuditTx(ctx, tx, r, "uptime.page.save", "status-page:"+id, "success", nil, in)
	})
	if ok {
		m.pageChanged(id)
		m.domainsChanged(ctx)
		m.tenantPage(w, r)
	}
}

// refusal is an answer to the person rather than a failure.
type refusal struct {
	status int
	text   string
}

func (e refusal) Error() string { return e.text }

// change runs a change of a tenant's page in one transaction.
func (m *Module) change(w http.ResponseWriter, r *http.Request, failed string, do func(tx pgx.Tx) error) bool {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err == nil {
		defer tx.Rollback(ctx)
		if err = do(tx); err == nil {
			err = tx.Commit(ctx)
		}
	}
	var no refusal
	switch {
	case err == nil:
		return true
	case errors.As(err, &no):
		platform.Error(w, no.status, no.text)
	default:
		slog.ErrorContext(ctx, "Uptime: changing a tenant's status page failed", "error", err)
		platform.Error(w, 500, failed)
	}
	return false
}

// TenantServiceInput creates or replaces a service.
type TenantServiceInput struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	Keyword     string `json:"keyword"`
	ShowAddress bool   `json:"showAddress"`
	Paused      bool   `json:"paused"`
	Version     int    `json:"version"`
}

// check turns the input into a monitor's type and settings.
func (in *TenantServiceInput) check(hosts []string) (string, probe.Spec, error) {
	in.Name, in.Address, in.Keyword = strings.TrimSpace(in.Name), strings.TrimSpace(in.Address), strings.TrimSpace(in.Keyword)
	var s probe.Spec
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 150 {
		return "", s, errors.New("Give the service a name of up to 150 characters")
	}
	if utf8.RuneCountInString(in.Keyword) > 500 {
		return "", s, errors.New("Keep the text to look for under 500 characters")
	}
	u, err := url.Parse(in.Address)
	if err != nil || len(in.Address) > 2000 || u.Hostname() == "" || !slices.Contains([]string{"http", "https", "tcp"}, u.Scheme) {
		return "", s, errors.New("Give an address such as https://shop.example.com, or tcp://mail.example.com:993")
	}
	if u.User != nil {
		return "", s, errors.New("Leave user names and passwords out of the address")
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil && netguard.IsPrivate(ip) || err != nil && !strings.Contains(strings.TrimSuffix(host, "."), ".") {
		return "", s, errors.New("Give an address on the public internet: checks run from the platform, which does not look inside private networks")
	}
	if !netguard.HostAllowed(hosts, host) {
		return "", s, errors.New("This host is not among the outgoing addresses your provider allows")
	}
	s.TimeoutMs = 20000
	if u.Scheme == "tcp" {
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
			return "", s, errors.New("A tcp address names a host and a port, such as tcp://mail.example.com:993")
		}
		if in.Keyword != "" {
			return "", s, errors.New("Text can be looked for on a web page only")
		}
		s.Hostname, s.Port = host, port
		return "port", s, nil
	}
	u.Fragment, u.RawFragment = "", ""
	in.Address = u.String()
	s.URL, s.Method = in.Address, "GET"
	if in.Keyword != "" {
		s.Keyword = in.Keyword
		return "keyword", s, nil
	}
	return "http", s, nil
}

func (m *Module) saveTenantService(w http.ResponseWriter, r *http.Request) {
	if !m.inTenant(w, r) {
		return
	}
	var in TenantServiceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	hosts, err := m.Tenants.Egress(ctx, tenant.Of(ctx))
	if err != nil {
		platform.Error(w, 500, "Could not save the service")
		return
	}
	typ, spec, err := in.check(hosts)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	spec.Type = typ
	body, _ := json.Marshal(spec)
	id, page := r.PathValue("id"), ""
	creating := id == ""
	if !creating && !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Service not found")
		return
	}
	if !m.change(w, r, "Could not save the service", func(tx pgx.Tx) error {
		var err error
		if page, err = m.ensurePage(ctx, tx, r); err != nil {
			return err
		}
		action := "uptime.monitor.update"
		if creating {
			action, id = "uptime.monitor.create", platform.ID()
			var n, last int
			if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(pm.position),0) FROM uptime_page_monitors pm JOIN uptime_page_groups g ON g.id=pm.group_id WHERE g.page_id=$1`, page).Scan(&n, &last); err != nil {
				return err
			}
			if n >= maxTenantServices {
				return refusal{400, fmt.Sprintf("A status page has up to %d services", maxTenantServices)}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO uptime_monitors(id,name,type,spec,interval_s,retry_interval_s,max_retries,active,cert_expiry,created_by,vantage)
 VALUES($1,$2,$3,$4,60,60,1,$5,false,NULLIF($6,'')::uuid,'{"where":"core"}')`, id, in.Name, typ, body, !in.Paused, platform.CurrentUser(r).ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO uptime_state(monitor_id,status) VALUES($1,CASE WHEN $2 THEN 'paused' ELSE 'unknown' END)`, id, in.Paused); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO uptime_page_monitors(group_id,monitor_id,position,show_url) SELECT id,$2,$3,$4 FROM uptime_page_groups WHERE page_id=$1 ORDER BY position LIMIT 1`,
				page, id, last+1, in.ShowAddress); err != nil {
				return err
			}
		} else {
			var was bool
			err := tx.QueryRow(ctx, `SELECT active FROM uptime_monitors WHERE id=$1 AND version=$2 FOR UPDATE`, id, in.Version).Scan(&was)
			if errors.Is(err, pgx.ErrNoRows) {
				return refusal{409, "This service changed or was removed since you opened it; reload and try again"}
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE uptime_monitors SET name=$2,type=$3,spec=$4,active=$5,version=version+1,updated_at=now() WHERE id=$1`, id, in.Name, typ, body, !in.Paused); err != nil {
				return err
			}
			if was == in.Paused {
				if _, err := tx.Exec(ctx, `UPDATE uptime_state SET status=CASE WHEN $2 THEN 'paused' ELSE 'unknown' END,retries=0 WHERE monitor_id=$1`, id, in.Paused); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE uptime_page_monitors SET show_url=$2 WHERE monitor_id=$1`, id, in.ShowAddress); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, action, "uptime-monitor:"+id, "success", nil, in)
	}) {
		return
	}
	m.pageChanged(page)
	m.sched.reload(id)
	m.tenantPage(w, r)
}

func (m *Module) removeTenantService(w http.ResponseWriter, r *http.Request) {
	if !m.inTenant(w, r) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var page string
	if !m.change(w, r, "Could not remove the service", func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT g.page_id::text FROM uptime_page_monitors pm JOIN uptime_page_groups g ON g.id=pm.group_id WHERE pm.monitor_id::text=$1`, id).Scan(&page); errors.Is(err, pgx.ErrNoRows) {
			return refusal{404, "Service not found"}
		} else if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `DELETE FROM uptime_monitors WHERE id::text=$1 RETURNING name`, id).Scan(&name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "uptime.monitor.delete", "uptime-monitor:"+id, "success", map[string]string{"name": name}, nil)
	}) {
		return
	}
	m.sched.forget(id)
	m.pageChanged(page)
	m.tenantPage(w, r)
}

// TenantUpdateInput posts an update: a new one starts what visitors read
// under Current Incidents, a later one adds to it.
type TenantUpdateInput struct {
	Title    string   `json:"title"`
	State    string   `json:"state"`
	Body     string   `json:"body"`
	Services []string `json:"services"`
	Version  int      `json:"version"`
}

func (m *Module) saveTenantUpdate(w http.ResponseWriter, r *http.Request) {
	if !m.inTenant(w, r) {
		return
	}
	var u TenantUpdateInput
	if !platform.Decode(w, r, &u) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	creating := id == ""
	in := IncidentInput{Title: u.Title, State: u.State, Body: u.Body, MonitorIDs: u.Services, Version: u.Version}
	if err := in.validate(creating); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !creating && !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Update not found")
		return
	}
	var page string
	if !m.change(w, r, "Could not post the update", func(tx pgx.Tx) error {
		var err error
		if page, err = m.ensurePage(ctx, tx, r); err != nil {
			return err
		}
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM uptime_monitors WHERE id=ANY($1::uuid[])`, in.MonitorIDs).Scan(&known); err != nil {
			return err
		}
		if known != len(in.MonitorIDs) {
			return refusal{400, "One of these services is no longer on the page"}
		}
		if creating {
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO uptime_incidents(id,title,state,page_ids,monitor_ids,resolved_at,created_by)
 VALUES($1,$2,$3,ARRAY[$4::uuid],$5::uuid[],CASE WHEN $3='resolved' THEN now() END,NULLIF($6,'')::uuid)`, id, in.Title, in.State, page, in.MonitorIDs, platform.CurrentUser(r).ID)
		} else {
			var prev string
			err = tx.QueryRow(ctx, `SELECT state FROM uptime_incidents WHERE id=$1 AND version=$2 FOR UPDATE`, id, in.Version).Scan(&prev)
			if errors.Is(err, pgx.ErrNoRows) {
				return refusal{409, "This update changed or was removed since you opened it; reload and try again"}
			}
			if err == nil {
				_, err = tx.Exec(ctx, `UPDATE uptime_incidents SET title=$2,state=$3,monitor_ids=$4::uuid[],resolved_at=CASE WHEN $3='resolved' THEN COALESCE(resolved_at,now()) END,
 version=version+1,updated_at=now() WHERE id=$1`, id, in.Title, in.State, in.MonitorIDs)
			}
			if in.Body == "" && prev != in.State {
				in.Body = "Marked " + in.State + "."
			}
		}
		if err == nil && in.Body != "" {
			// Visitors never see who wrote it; the tenant's members do.
			_, err = tx.Exec(ctx, `INSERT INTO uptime_incident_updates(incident_id,state,body,author) VALUES($1,$2,$3,$4)`, id, in.State, in.Body, platform.CurrentUser(r).Username)
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "uptime.incident.save", "uptime-incident:"+id, "success", nil, u)
	}) {
		return
	}
	m.pageChanged(page)
	m.tenantPage(w, r)
}

func (m *Module) removeTenantUpdate(w http.ResponseWriter, r *http.Request) {
	if !m.inTenant(w, r) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var pages []string
	if !m.change(w, r, "Could not remove the update", func(tx pgx.Tx) error {
		var title string
		err := tx.QueryRow(ctx, `DELETE FROM uptime_incidents WHERE id::text=$1 RETURNING title,page_ids::text[]`, id).Scan(&title, &pages)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal{404, "Update not found"}
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "uptime.incident.delete", "uptime-incident:"+id, "success", map[string]string{"title": title}, nil)
	}) {
		return
	}
	for _, p := range pages {
		m.pageChanged(p)
	}
	m.tenantPage(w, r)
}

func (m *Module) addTenantDomain(w http.ResponseWriter, r *http.Request) {
	if !m.managesPage(w, r) {
		return
	}
	var in struct {
		Hostname string `json:"hostname"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	host, err := normalizeHostname(in.Hostname)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	wide := tenant.AsPlatform(ctx)
	if m.coreName(host) || m.coreSite(host) {
		platform.Error(w, 400, host+" belongs to the platform; use a name of your own domain")
		return
	}
	taken := host + " is already used, or someone is setting it up. Use another name, or try again tomorrow."
	if m.HostTaken != nil && m.HostTaken(wide, host) {
		platform.Error(w, 409, taken)
		return
	}
	// A name somebody else asked for and never proved does not stay theirs.
	if _, err := m.DB.Exec(wide, `DELETE FROM uptime_domains WHERE hostname=$1 AND tenant_id NOT IN (1,$2) AND NOT auto AND verified_at IS NULL AND created_at<now()-interval '1 day'`,
		host, int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not add the domain")
		return
	}
	var page string
	did := platform.ID()
	if !m.change(w, r, "Could not add the domain", func(tx pgx.Tx) error {
		var err error
		if page, err = m.ensurePage(ctx, tx, r); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM uptime_domains WHERE page_id=$1 AND NOT auto`, page).Scan(&n); err != nil {
			return err
		}
		if n >= maxTenantDomains {
			return refusal{400, fmt.Sprintf("A status page has up to %d domains", maxTenantDomains)}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO uptime_domains(id,page_id,hostname,token,tls,created_by) VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid)
 ON CONFLICT(hostname) DO NOTHING`, did, page, host, domainToken(), defaultTLS(host), platform.CurrentUser(r).ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refusal{409, taken}
		}
		return platform.AuditTx(ctx, tx, r, "uptime.page.domain.add", "status-page:"+page, "success", nil, map[string]string{"hostname": host})
	}) {
		return
	}
	m.refreshHosts(ctx)
	m.tenantPage(w, r)
}

func (m *Module) checkTenantDomain(w http.ResponseWriter, r *http.Request) {
	if !m.managesPage(w, r) {
		return
	}
	ctx := r.Context()
	d, err := scanDomain(m.DB.QueryRow(ctx, `SELECT `+domainColumns+` FROM uptime_domains WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Domain not found")
		return
	}
	if d.checkedAt != nil && m.now().Sub(*d.checkedAt) < 5*time.Second {
		m.tenantPage(w, r)
		return
	}
	// The row is the tenant's; the check reads the platform's targets.
	cctx, cancel := context.WithTimeout(tenant.AsPlatform(ctx), 40*time.Second)
	_, err = m.checkDomain(cctx, d)
	cancel()
	if err != nil {
		platform.Error(w, 500, "Could not save the check")
		return
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, "uptime.page.domain.check", "status-page:"+d.pageID, "success", map[string]string{"hostname": d.host})); err != nil {
		slog.WarnContext(ctx, "Uptime: audit", "error", err)
	}
	m.tenantPage(w, r)
}

func (m *Module) removeTenantDomain(w http.ResponseWriter, r *http.Request) {
	if !m.managesPage(w, r) {
		return
	}
	ctx := r.Context()
	if !m.change(w, r, "Could not remove the domain", func(tx pgx.Tx) error {
		var host, page string
		err := tx.QueryRow(ctx, `DELETE FROM uptime_domains WHERE id::text=$1 AND NOT auto RETURNING hostname,page_id::text`, r.PathValue("id")).Scan(&host, &page)
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal{404, "Domain not found"}
		}
		if err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "uptime.page.domain.delete", "status-page:"+page, "success", map[string]string{"hostname": host}, nil)
	}) {
		return
	}
	m.refreshHosts(ctx)
	m.tenantPage(w, r)
}
