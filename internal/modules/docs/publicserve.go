package docs

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The public handler of Docs sites. It never reads a session, never
// reaches the API and serves no script: what it answers is decided from
// the site's settings, the published pages and the space's rights as they
// are at that moment.

const (
	// siteRate is how many requests a client may make to one site a
	// minute; gateRate how many passwords it may try in ten minutes.
	siteRate = 240
	gateRate = 10
	// gateSiteRate is how many passwords all clients together may try on
	// one site in ten minutes.
	gateSiteRate  = 100
	maxSitePages  = 2000
	maxSearchHits = 50
	gateDays      = 7
)

// siteCache remembers which host names belong to verified sites, so
// requests for other hosts pass without a query.
type siteCache struct {
	mu    sync.RWMutex
	hosts map[string]bool
	at    time.Time
}

func (c *siteCache) forget() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

func (m *Module) siteHost(ctx context.Context, name string) bool {
	c := &m.sites
	c.mu.RLock()
	fresh := time.Since(c.at) < 15*time.Second
	ok := c.hosts[name]
	c.mu.RUnlock()
	if fresh {
		return ok
	}
	// Only names a DNS record proved, of enabled sites of public spaces,
	// and never a name Core, a tenant or another module holds.
	rows, err := m.DB.Query(ctx, `SELECT s.hostname FROM docs_public_sites s JOIN docs_spaces sp ON sp.id=s.space_id AND sp.tenant_id=s.tenant_id
 WHERE s.host_state='verified' AND s.hostname<>'' AND s.enabled AND sp.visibility='public' AND sp.deleted_at IS NULL`)
	if err != nil {
		return ok
	}
	hosts := map[string]bool{}
	for rows.Next() {
		var h string
		if rows.Scan(&h) == nil {
			hosts[h] = true
		}
	}
	rows.Close()
	for h := range hosts {
		if m.reservedHost(ctx, h) {
			delete(hosts, h)
		}
	}
	c.mu.Lock()
	c.hosts, c.at = hosts, time.Now()
	c.mu.Unlock()
	return hosts[name]
}

// reservedHost says a name belongs to Core, a tenant's domain, a status
// page, the File Share page or website previews.
func (m *Module) reservedHost(ctx context.Context, name string) bool {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if m.CoreNames != nil {
		for _, c := range m.CoreNames() {
			if strings.EqualFold(strings.TrimSuffix(c, "."), name) {
				return true
			}
		}
	}
	return m.HostTaken != nil && m.HostTaken(ctx, name)
}

// HostVerified says a Docs site proved a host name: other modules and
// tenant domains do not take it then.
func (m *Module) HostVerified(ctx context.Context, name string) bool {
	var used bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_public_sites WHERE hostname=$1 AND host_state='verified')`, strings.ToLower(strings.TrimSuffix(name, "."))).Scan(&used); err != nil {
		return true
	}
	return used
}

// limiter counts requests per key in one fixed window, started again as a
// whole when it ends, so the request path never scans it. Past max keys,
// new keys share one overflow count with a larger allowance.
type limiter struct {
	mu     sync.Mutex
	window time.Duration
	max    int
	start  time.Time
	counts map[string]int
}

func (l *limiter) allow(key string, n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.counts == nil || now.Sub(l.start) >= l.window {
		l.counts, l.start = make(map[string]int, 256), now
	}
	if _, ok := l.counts[key]; !ok && len(l.counts) >= l.max {
		key, n = "\x00overflow", n*50
	}
	l.counts[key]++
	return l.counts[key] <= n
}

var (
	siteLimits = &limiter{window: time.Minute, max: 50000}
	gateLimits = &limiter{window: 10 * time.Minute, max: 50000}
)

// clientBucket is the address a limit counts against: an IPv4 address, or
// the /64 of an IPv6 one, which one client usually holds whole.
func clientBucket(r *http.Request) string {
	ip := net.ParseIP(platform.ClientIP(r))
	if ip == nil {
		return "?"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// tooMany answers a client over its limit.
func tooMany(w http.ResponseWriter) {
	siteHeaders(w, "text/plain; charset=utf-8")
	w.Header().Set("Retry-After", "60")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(429)
	_, _ = w.Write([]byte("Too many requests; try again in a minute\n"))
}

// loadSite reads a site by its address, or by the host name a DNS record
// proved, with its space, across tenants.
func (m *Module) loadSite(ctx context.Context, byHost bool, val string) (siteRow, error) {
	where := `s.slug=$1`
	if byHost {
		where = `s.hostname=$1 AND s.host_state='verified'`
	}
	var s siteRow
	err := m.DB.QueryRow(ctx, `SELECT s.tenant_id,s.space_id::text,s.enabled,s.slug,s.title,s.accent,s.footer,s.noindex,s.hostname,s.host_token,s.host_state,s.gate,s.password_hash,s.gate_secret,s.version,
 sp.visibility,sp.deleted_at IS NOT NULL,COALESCE(sp.home_page_id::text,''),sp.name,sp.key,
 s.route_state='made' AND s.route_host=s.hostname AND s.route_made_options LIKE '%cache%'
 FROM docs_public_sites s JOIN docs_spaces sp ON sp.id=s.space_id AND sp.tenant_id=s.tenant_id WHERE `+where, val).Scan(
		&s.t, &s.space, &s.Enabled, &s.Slug, &s.Title, &s.Accent, &s.Footer, &s.NoIndex, &s.Hostname, &s.HostToken, &s.HostState, &s.Gate, &s.passwordHash, &s.gateSecret, &s.Version,
		&s.visibility, &s.spaceDeleted, &s.homePageID, &s.spaceName, &s.key, &s.cached)
	if err != nil || s.t == int64(tenant.Platform) {
		return s, err
	}
	if m.SiteBrand == nil {
		return s, pgx.ErrNoRows
	}
	if s.brand, err = m.SiteBrand(ctx, tenant.ID(s.t)); err == nil && !s.brand.Open {
		err = pgx.ErrNoRows
	}
	return s, err
}

// SiteSurface says a request is for a public site, which carries its own
// robots rules rather than Core's blanket noindex. A tenant's domain, or a
// name another module holds, never is.
func (m *Module) SiteSurface(r *http.Request) bool {
	name := hostOnly(r.Host)
	if strings.HasPrefix(r.URL.Path, sitePrefix) {
		return name == "" || !(m.HostTaken != nil && m.HostTaken(r.Context(), name))
	}
	return name != "" && strings.Contains(name, ".") && m.siteHost(r.Context(), name)
}

func hostOnly(host string) string {
	if strings.HasPrefix(host, "[") {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

// RegisterPublic serves sites at /pub/docs/<slug>/ on Core's address.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc(sitePrefix, func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, sitePrefix)
		slug, path, found := strings.Cut(rest, "/")
		if !siteSlugPattern.MatchString(slug) {
			siteNotFound(w)
			return
		}
		if !found {
			http.Redirect(w, r, sitePrefix+slug+"/", http.StatusMovedPermanently)
			return
		}
		// The limit comes before the site is read.
		if !siteLimits.allow("s|"+slug+"|"+clientBucket(r), siteRate) {
			tooMany(w)
			return
		}
		s, err := m.loadSite(r.Context(), false, slug)
		if err != nil {
			siteNotFound(w)
			return
		}
		m.serveSite(w, r, s, sitePrefix+slug+"/", path)
	})
}

// SiteHosts serves sites on their own verified host names: only the site
// and the proof of the name answer there; the app, the API and everything
// else are not found. Other hosts go to next unchanged.
func (m *Module) SiteHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := hostOnly(r.Host)
		if name == "" || !strings.Contains(name, ".") || !m.siteHost(r.Context(), name) {
			next.ServeHTTP(w, r)
			return
		}
		if !siteLimits.allow("h|"+name+"|"+clientBucket(r), siteRate) {
			tooMany(w)
			return
		}
		s, err := m.loadSite(r.Context(), true, name)
		if err != nil {
			siteNotFound(w)
			return
		}
		p := r.URL.Path
		if tok, ok := strings.CutPrefix(p, wellKnownDoc); ok {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			if s.HostToken != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.HostToken)) == 1 {
				_, _ = w.Write([]byte(s.HostToken))
				return
			}
			siteNotFound(w)
			return
		}
		if strings.HasPrefix(p, "/.well-known/acme-challenge/") {
			next.ServeHTTP(w, r)
			return
		}
		if s.HostState != "verified" {
			siteNotFound(w)
			return
		}
		m.serveSite(w, r, s, "/", strings.TrimPrefix(p, "/"))
	})
}

func siteHeaders(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	h.Del("Set-Cookie")
}

func siteNotFound(w http.ResponseWriter) {
	siteHeaders(w, "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(404)
	_, _ = w.Write([]byte("Not found\n"))
}

// servedPage is a page the site serves right now.
type servedPage struct {
	published
	depth int
}

func (m *Module) serveSite(w http.ResponseWriter, r *http.Request, s siteRow, base, path string) {
	if !s.Enabled || s.spaceDeleted || s.visibility != "public" {
		siteNotFound(w)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" && !(r.Method == "POST" && path == "_gate") {
		siteHeaders(w, "text/plain; charset=utf-8")
		w.WriteHeader(405)
		return
	}
	ctx := tenant.With(platform.WithoutDelegation(r.Context()), tenant.ID(s.t))
	if strings.HasPrefix(path, brandPrefix) {
		m.siteImage(ctx, w, s, path)
		return
	}
	gated := s.Gate == "password" || s.Gate == "signin"
	if gated && !m.gateOpen(r, s) {
		switch {
		case s.Gate == "signin" && path == "_ticket":
			m.ticket(w, r.WithContext(ctx), s, base)
		case s.Gate == "signin":
			writeSitePage(w, r, s, base, nil, "Sign In Required", m.signinPage(ctx, s, base, path), 401, "", false)
		case path == "_gate":
			m.gate(w, r, s, base)
		default:
			writeSitePage(w, r, s, base, nil, "Password Required", gateForm(base, ""), 401, "", false)
		}
		return
	}
	// The space as anyone may read it.
	wd, err := m.loadWorld(ctx, Viewer{UserID: "\x00anyone", Groups: map[string]bool{}}, s.space, false)
	if err != nil {
		siteNotFound(w)
		return
	}
	pub, err := m.publishedPages(ctx, m.DB, s.t, s.space)
	if err != nil {
		siteNotFound(w)
		return
	}
	served, paths := servedPages(wd, pub)
	list := make([]servedPage, 0, len(served))
	for _, p := range served {
		list = append(list, p)
	}
	sort.Slice(list, func(a, b int) bool { return list[a].path < list[b].path })
	if len(list) > maxSitePages {
		list = list[:maxSitePages]
	}
	// Files: only those the published revisions of served pages show.
	live := map[string]published{}
	for _, p := range list {
		live[p.page] = p.published
	}
	files := m.publicFiles(ctx, s.t, s.space, live)
	path = strings.TrimSuffix(path, "/")
	switch {
	case path == "robots.txt":
		siteHeaders(w, "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		body := "User-agent: *\nAllow: /\n"
		if s.NoIndex || gated {
			body = "User-agent: *\nDisallow: /\n"
		} else {
			body += "Sitemap: " + siteOrigin(r, s, base) + "sitemap.xml\n"
		}
		_, _ = w.Write([]byte(body))
		return
	case path == "sitemap.xml":
		if s.NoIndex || gated {
			siteNotFound(w)
			return
		}
		siteHeaders(w, "application/xml; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
		origin := siteOrigin(r, s, base)
		for _, p := range list {
			fmt.Fprintf(&b, "<url><loc>%s</loc><lastmod>%s</lastmod></url>\n", html.EscapeString(origin+escapePath(p.path)), p.at.UTC().Format("2006-01-02"))
		}
		b.WriteString("</urlset>\n")
		edge(w, s, base)
		_, _ = w.Write([]byte(b.String()))
		return
	case strings.HasPrefix(path, "_files/"):
		m.siteFile(ctx, w, s, base, files, strings.TrimPrefix(path, "_files/"))
		return
	case path == "_search":
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) > 100 {
			q = cutBytes(q, 100)
		}
		// Search reads what readers see: the rendered page without its
		// markup, never the stored text.
		text := func(p servedPage) string {
			return pageText(m.renderPublished(s, base, p, paths, files))
		}
		writeSitePage(w, r, s, base, list, "Search", searchResults(base, q, list, text), 200, "", false)
		return
	case path == "_gate":
		http.Redirect(w, r, base, http.StatusSeeOther)
		return
	}
	var page servedPage
	ok := false
	if path == "" {
		if s.homePageID != "" {
			for _, p := range served {
				if p.page == s.homePageID {
					page, ok = p, true
				}
			}
		}
		if !ok {
			edge(w, s, base)
			writeSitePage(w, r, s, base, list, s.Title, indexBody(base, list), 200, "", true)
			return
		}
	} else {
		decoded, err := url.PathUnescape(path)
		if err == nil {
			page, ok = served[decoded]
		}
	}
	if !ok {
		siteNotFound(w)
		return
	}
	// The ETag holds the page and everything around it that shows: the
	// pages served (navigation, links) and the files served.
	etag := fmt.Sprintf(`"%d-%s-%d-%s%s"`, s.Version, page.page[:8], page.revision, siteSum(list, paths, files), s.look())
	if match := r.Header.Get("If-None-Match"); match == etag {
		w.Header().Set("ETag", etag)
		edge(w, s, base)
		w.WriteHeader(304)
		return
	}
	body := m.renderPublished(s, base, page, paths, files)
	w.Header().Set("ETag", etag)
	edge(w, s, base)
	canonical := ""
	if s.HostState == "verified" && s.Hostname != "" {
		canonical = "https://" + s.Hostname + "/" + escapePath(page.path)
	}
	content := "<article><h1>" + html.EscapeString(page.title) + "</h1>\n" + body + "\n<p class=\"updated\">Updated " + page.at.UTC().Format("2 January 2006") + "</p></article>"
	writeSitePage(w, r, s, base, list, page.title, content, 200, canonical, true)
}

// servedPages are the published pages the site serves now, by their site
// path, and the site path of each page's Docs path (for links). A site
// path is made only of the slugs stored when pages were published, of the
// page and of those of its ancestors that are served too: a page that is
// not published, or renamed since, never shows in an address.
func servedPages(wd *world, pub map[string]published) (map[string]servedPage, map[string]string) {
	ids := make([]string, 0, len(pub))
	for id := range pub {
		if blocked(wd, id) == "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	live := map[string]bool{}
	for _, id := range ids {
		live[id] = true
	}
	served := map[string]servedPage{}
	paths := map[string]string{}
	for _, id := range ids {
		var segs []string
		for _, a := range wd.chain(id) {
			if live[a] {
				slug := pub[a].slug
				if slug == "" {
					slug = "page-" + a[:8]
				}
				segs = append(segs, slug)
			}
		}
		p := pub[id]
		p.path = strings.Join(segs, "/")
		if _, taken := served[p.path]; taken {
			continue
		}
		served[p.path] = servedPage{published: p, depth: len(segs) - 1}
		paths[wd.path(id)] = p.path
	}
	return served, paths
}

// siteSum is a short hash of the pages and files a site serves.
func siteSum(list []servedPage, paths map[string]string, files map[string]string) string {
	h := sha256.New()
	for _, p := range list {
		fmt.Fprintf(h, "p|%s|%s|%d|%s\n", p.path, p.page, p.revision, p.title)
	}
	keys := make([]string, 0, len(paths))
	for k, v := range paths {
		keys = append(keys, k+"="+v)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "l|%s\n", k)
	}
	keys = keys[:0]
	for k, v := range files {
		keys = append(keys, k+"="+v)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "f|%s\n", k)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// renders caches rendered pages; the key holds the page's revision and the
// pages and files served, so a change to any renders it again.
var renders = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

func (m *Module) renderPublished(s siteRow, base string, p servedPage, paths map[string]string, files map[string]string) string {
	key := fmt.Sprintf("%s|%d|%d|%s|%s", p.page, p.revision, s.Version, base, siteSum(nil, paths, files))
	renders.Lock()
	if v, ok := renders.m[key]; ok {
		renders.Unlock()
		return v
	}
	renders.Unlock()
	ctx := tenant.With(context.Background(), tenant.ID(s.t))
	var core []string
	if m.CoreNames != nil {
		core = m.CoreNames()
	}
	from := ""
	for docsPath, sitePath := range paths {
		if sitePath == p.path {
			from = docsPath
		}
	}
	out, _ := renderSite(p.body, siteLinks{from: from, pages: paths, files: files, self: p.page, base: base, core: core,
		reserved: func(h string) bool { return m.HostTaken != nil && m.HostTaken(ctx, h) }})
	renders.Lock()
	if len(renders.m) > 2000 {
		renders.m = map[string]string{}
	}
	renders.m[key] = out
	renders.Unlock()
	return out
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// siteOrigin is the site's absolute address for robots and the sitemap.
func siteOrigin(r *http.Request, s siteRow, base string) string {
	if base == "/" && s.Hostname != "" {
		return "https://" + s.Hostname + "/"
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + hostOnlyKeepPort(r.Host) + base
}

var hostChars = regexp.MustCompile(`^[A-Za-z0-9.:\[\]-]{1,260}$`)

func hostOnlyKeepPort(h string) string {
	if !hostChars.MatchString(h) {
		return "localhost"
	}
	return strings.ToLower(h)
}

// siteFile serves a file that a served page's published revision shows,
// when the scanner found it clean (files, from publicFiles).
func (m *Module) siteFile(ctx context.Context, w http.ResponseWriter, s siteRow, base string, files map[string]string, rest string) {
	id, _, _ := strings.Cut(rest, "/")
	if _, ok := files[id]; !ok || !uuidPattern.MatchString(id) {
		siteNotFound(w)
		return
	}
	var kind, contentType, sha, displaySha, scan string
	err := m.DB.QueryRow(ctx, `SELECT kind,content_type,sha256,display_sha256,scan FROM docs_attachments WHERE tenant_id=$1 AND id=$2`, s.t, id).Scan(&kind, &contentType, &sha, &displaySha, &scan)
	if err != nil || scan != "clean" {
		siteNotFound(w)
		return
	}
	// Images are served as shown in Docs: without what the upload held
	// about where it was taken.
	want := sha
	if displaySha != "" {
		want = displaySha
	}
	var data []byte
	err = m.DB.QueryRow(ctx, `SELECT data FROM docs_blobs WHERE tenant_id=$1 AND sha256=$2`, s.t, want).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		err = m.DB.QueryRow(ctx, `SELECT data FROM docs_attachments WHERE tenant_id=$1 AND id=$2 AND data IS NOT NULL`, s.t, id).Scan(&data)
	}
	if err != nil {
		siteNotFound(w)
		return
	}
	if kind == "file" || imageTypes[contentType] == "" {
		siteHeaders(w, "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename=\"download\"")
	} else {
		if displaySha != "" {
			contentType = http.DetectContentType(data)
		}
		siteHeaders(w, contentType)
		w.Header().Set("Content-Disposition", "inline")
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	// Files of a gated site stay out of shared caches, as its pages do.
	if s.Gate == "password" || s.Gate == "signin" {
		w.Header().Set("Cache-Control", "private, no-store")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
		edge(w, s, base)
	}
	_, _ = w.Write(data)
}

// siteImage serves the tenant's logo or icon, which the site's password
// and sign-in pages show too.
func (m *Module) siteImage(ctx context.Context, w http.ResponseWriter, s siteRow, path string) {
	kind, _, _ := strings.Cut(strings.TrimPrefix(path, brandPrefix), "-")
	var img []byte
	if (kind == "logo" || kind == "icon") && path == s.image(kind) && m.BrandImage != nil {
		img, _ = m.BrandImage(ctx, tenant.ID(s.t), kind)
	}
	if len(img) == 0 {
		siteNotFound(w)
		return
	}
	siteHeaders(w, "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(img)
}

// gateOpen says the request carries a valid gate cookie.
func (m *Module) gateOpen(r *http.Request, s siteRow) bool {
	c, err := r.Cookie(gateCookie)
	if err != nil {
		return false
	}
	exp, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	n, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > n {
		return false
	}
	want := gateSign(s, exp)
	return subtle.ConstantTimeCompare([]byte(sig), []byte(want)) == 1
}

const gateCookie = "wmi_docs_site"

func gateSign(s siteRow, exp string) string {
	mac := hmac.New(sha256.New, s.gateSecret)
	mac.Write([]byte(s.space + "|" + exp))
	return hex.EncodeToString(mac.Sum(nil))
}

// gate checks a password and lets the reader in for a week.
func (m *Module) gate(w http.ResponseWriter, r *http.Request, s siteRow, base string) {
	if r.Method != "POST" {
		writeSitePage(w, r, s, base, nil, "Password Required", gateForm(base, ""), 401, "", false)
		return
	}
	// Tries are limited per client and, against many clients at once, per
	// site.
	if !gateLimits.allow(s.space+"|"+clientBucket(r), gateRate) || !gateLimits.allow("site|"+s.space, gateSiteRate) {
		writeSitePage(w, r, s, base, nil, "Password Required", gateForm(base, "Too many tries; wait ten minutes and try again."), 429, "", false)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	pw := r.PostFormValue("password")
	if s.passwordHash == "" || bcrypt.CompareHashAndPassword([]byte(s.passwordHash), []byte(pw)) != nil {
		writeSitePage(w, r, s, base, nil, "Password Required", gateForm(base, "That password is not right."), 401, "", false)
		return
	}
	exp := strconv.FormatInt(time.Now().Add(gateDays*24*time.Hour).Unix(), 10)
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{Name: gateCookie, Value: exp + "." + gateSign(s, exp), Path: base, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: gateDays * 86400})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, base, http.StatusSeeOther)
}

func gateForm(base, msg string) string {
	var b strings.Builder
	b.WriteString("<h1>Password Required</h1><p>This site asks for a password.</p>")
	if msg != "" {
		b.WriteString(`<p class="error" role="alert">` + html.EscapeString(msg) + `</p>`)
	}
	b.WriteString(`<form method="post" action="` + html.EscapeString(base) + `_gate"><label for="pw">Password</label> <input id="pw" name="password" type="password" autocomplete="current-password" required maxlength="72"> <button type="submit">Open Site</button></form>`)
	return b.String()
}

func indexBody(base string, list []servedPage) string {
	if len(list) == 0 {
		return "<h1>Nothing Published Yet</h1><p>No pages are published on this site yet.</p>"
	}
	return "<h1>Pages</h1>" + pageList(base, list, "")
}

func pageList(base string, list []servedPage, current string) string {
	var b strings.Builder
	b.WriteString("<ul>")
	for _, p := range list {
		cur := ""
		if p.path == current {
			cur = ` aria-current="page"`
		}
		fmt.Fprintf(&b, `<li data-depth="%d"><a href="%s"%s>%s</a></li>`, min(p.depth, 6), html.EscapeString(base+escapePath(p.path)), cur, html.EscapeString(p.title))
	}
	b.WriteString("</ul>")
	return b.String()
}

// pageText is the text of rendered HTML, as readers see it.
func pageText(content string) string {
	return strings.Join(strings.Fields(html.UnescapeString(htmlTags.ReplaceAllString(content, " "))), " ")
}

// searchResults matches every word of q in the title or the shown text
// (text) of the pages the site serves, and nothing else.
func searchResults(base, q string, list []servedPage, text func(servedPage) string) string {
	var b strings.Builder
	b.WriteString("<h1>Search</h1>")
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		b.WriteString("<p>Type a word to search this site.</p>")
		return b.String()
	}
	var hits []servedPage
	for _, p := range list {
		hay := strings.ToLower(p.title + "\n" + text(p))
		all := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				all = false
				break
			}
		}
		if all {
			hits = append(hits, p)
		}
		if len(hits) >= maxSearchHits {
			break
		}
	}
	fmt.Fprintf(&b, "<p role=\"status\">%d pages match “%s”.</p>", len(hits), html.EscapeString(q))
	if len(hits) > 0 {
		b.WriteString(pageList(base, hits, ""))
	}
	return b.String()
}

var htmlTags = regexp.MustCompile(`<[^>]*>`)

// describe is a page's first words, for its description.
func describe(content string) string {
	t := pageText(content)
	if len(t) > 160 {
		t = cutBytes(t, 157) + "…"
	}
	return t
}

func siteCSS(accent string) string {
	return `*{box-sizing:border-box}body{margin:0;font:16px/1.6 system-ui,-apple-system,"Segoe UI",sans-serif;color:#1b1f24;background:#fff}
a{color:` + accent + `}a:focus-visible,button:focus-visible,input:focus-visible{outline:3px solid ` + accent + `;outline-offset:2px}
.skip{position:absolute;left:-999px}.skip:focus{left:1rem;top:1rem;background:#fff;padding:.5rem}
header{border-bottom:4px solid ` + accent + `;padding:1rem;display:flex;flex-wrap:wrap;gap:1rem;align-items:center;justify-content:space-between}
header .brand{display:flex;align-items:center;gap:.75rem;font-weight:700;font-size:1.25rem;color:#1b1f24;text-decoration:none}
form.search{display:flex;gap:.5rem}input,button{font:inherit;padding:.4rem .6rem;border:1px solid #6b7280;border-radius:4px}
button{background:` + accent + `;color:#fff;border-color:` + accent + `;cursor:pointer}
.layout{display:flex;flex-wrap:wrap;max-width:72rem;margin:0 auto}nav.pages{flex:1 1 14rem;padding:1rem}nav.pages ul{list-style:none;padding:0;margin:0}
nav.pages li{padding:.15rem 0}[data-depth="1"]{padding-left:1rem}[data-depth="2"]{padding-left:2rem}[data-depth="3"]{padding-left:3rem}[data-depth="4"],[data-depth="5"],[data-depth="6"]{padding-left:4rem}
[aria-current="page"]{font-weight:700}main{flex:3 1 20rem;padding:1rem;min-width:0}pre{overflow:auto;background:#f3f4f6;padding:.75rem;border-radius:4px}
code{font-family:ui-monospace,monospace}table{border-collapse:collapse;display:block;overflow:auto}td,th{border:1px solid #c9ced6;padding:.25rem .5rem}
img{max-width:100%;height:auto}header .brand img{max-height:2.5rem;max-width:12rem;width:auto}.updated,footer{color:#4b5563;font-size:.875rem}footer{border-top:1px solid #d1d5db;padding:1rem;text-align:center}
.error{color:#a01818;font-weight:600}.error::before{content:"Error: "}label{font-weight:600}`
}

// writeSitePage lays out a page of the site: no script, styles allowed by
// their hash only, images from the site only. Pages that are not index
// (search results, the gate) are never indexed and carry no description.
func writeSitePage(w http.ResponseWriter, r *http.Request, s siteRow, base string, list []servedPage, title, content string, status int, canonical string, index bool) {
	css := siteCSS(s.accent())
	sum := sha256.Sum256([]byte(css))
	siteHeaders(w, "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	gated := s.Gate == "password" || s.Gate == "signin"
	if gated {
		w.Header().Set("Cache-Control", "private, no-store")
	} else if w.Header().Get("Cache-Control") == "" || w.Header().Get("Cache-Control") == "no-store" {
		w.Header().Set("Cache-Control", "no-cache")
	}
	noindex := s.NoIndex || gated || status != 200 || !index
	if noindex {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	} else {
		w.Header().Del("X-Robots-Tag")
	}
	pageTitle := title
	if title != s.Title {
		pageTitle = title + " – " + s.Title
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">")
	b.WriteString("<title>" + html.EscapeString(pageTitle) + "</title>")
	if noindex {
		b.WriteString(`<meta name="robots" content="noindex, nofollow">`)
	}
	if d := describe(content); d != "" && status == 200 && index {
		b.WriteString(`<meta name="description" content="` + html.EscapeString(d) + `"><meta property="og:title" content="` + html.EscapeString(title) + `"><meta property="og:description" content="` + html.EscapeString(d) + `">`)
	}
	if canonical != "" {
		b.WriteString(`<link rel="canonical" href="` + html.EscapeString(canonical) + `">`)
	}
	if icon := s.image("icon"); icon != "" {
		b.WriteString(`<link rel="icon" type="image/png" href="` + html.EscapeString(base+icon) + `">`)
	}
	b.WriteString("<style>" + css + "</style></head><body><a class=\"skip\" href=\"#main\">Skip to Content</a>")
	b.WriteString(`<header><a class="brand" href="` + html.EscapeString(base) + `">`)
	if logo := s.image("logo"); logo != "" {
		b.WriteString(`<img src="` + html.EscapeString(base+logo) + `" alt="">`)
	}
	b.WriteString(html.EscapeString(s.Title) + `</a>`)
	if list != nil {
		b.WriteString(`<form class="search" role="search" method="get" action="` + html.EscapeString(base) + `_search"><label for="q" class="skip">Search This Site</label><input id="q" name="q" type="search" maxlength="100" placeholder="Search"><button type="submit">Search</button></form>`)
	}
	b.WriteString("</header><div class=\"layout\">")
	if len(list) > 0 {
		b.WriteString(`<nav class="pages" aria-label="Pages">` + pageList(base, list, "") + `</nav>`)
	}
	b.WriteString(`<main id="main">` + content + `</main></div>`)
	if s.Footer != "" {
		b.WriteString("<footer>" + html.EscapeString(s.Footer) + "</footer>")
	}
	b.WriteString("</body></html>\n")
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, _ = w.Write([]byte(b.String()))
	}
}
