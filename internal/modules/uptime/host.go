package uptime

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform/tenant"
)

// statusHost is a status domain as host routing knows it.
type statusHost struct {
	slug, token, tls  string
	verified, noindex bool
}

// hostState is the in-memory map of status domains, refreshed when a
// domain or page changes and every minute.
type hostState struct {
	mu      sync.RWMutex
	byHost  map[string]statusHost
	at      time.Time
	loading sync.Mutex
	busy    bool
	// pushed is the last list of names given to SetTLSNames.
	pushed []TLSName
	sent   bool

	once sync.Once
	// status is the status page mux; tests replace it.
	status http.Handler
}

// hostRefresh is how old the map may get before a request refreshes it.
const hostRefresh = time.Minute

// refreshHosts reloads the map of status domains and tells the
// certificates module about every verified one.
func (m *Module) refreshHosts(ctx context.Context) {
	h := &m.hosts
	h.loading.Lock()
	defer h.loading.Unlock()
	ctx, cancel := context.WithTimeout(tenant.AsPlatform(context.WithoutCancel(ctx)), 15*time.Second)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT d.hostname,d.token,d.tls,d.state='verified',p.slug,COALESCE((p.options->>'noindex')::boolean,false)
 FROM uptime_domains d JOIN uptime_pages p ON p.id=d.page_id`)
	if err != nil {
		slog.ErrorContext(ctx, "Uptime: loading status domains failed", "error", err)
		h.mu.Lock()
		h.at = time.Now()
		h.mu.Unlock()
		return
	}
	next := map[string]statusHost{}
	for rows.Next() {
		var name string
		var s statusHost
		if rows.Scan(&name, &s.token, &s.tls, &s.verified, &s.slug, &s.noindex) == nil {
			next[name] = s
		}
	}
	rows.Close()
	if rows.Err() != nil {
		h.mu.Lock()
		h.at = time.Now()
		h.mu.Unlock()
		return
	}
	// Core's own names stay Core's, even when one was added to Core after
	// the domain.
	if m.CoreNames != nil {
		for _, n := range m.CoreNames() {
			delete(next, strings.ToLower(strings.TrimSuffix(n, ".")))
		}
	}
	names := []TLSName{}
	for name, s := range next {
		if !s.verified {
			continue
		}
		mode := s.tls
		if !m.servesTLS() {
			mode = "proxy"
		}
		names = append(names, TLSName{Host: name, Mode: mode})
	}
	slices.SortFunc(names, func(a, b TLSName) int { return strings.Compare(a.Host, b.Host) })
	h.mu.Lock()
	h.byHost, h.at = next, time.Now()
	push := !h.sent || !slices.Equal(names, h.pushed)
	h.pushed, h.sent = names, true
	h.mu.Unlock()
	if push && m.SetTLSNames != nil {
		m.SetTLSNames(names)
	}
}

// lookupHost finds a status domain, loading the map on first use and
// refreshing it in the background when it is old.
func (m *Module) lookupHost(ctx context.Context, host string) (statusHost, bool) {
	h := &m.hosts
	h.mu.RLock()
	s, ok := h.byHost[host]
	at, loaded := h.at, h.byHost != nil || !h.at.IsZero()
	h.mu.RUnlock()
	switch {
	case !loaded:
		m.refreshHosts(ctx)
		h.mu.RLock()
		s, ok = h.byHost[host]
		h.mu.RUnlock()
	case time.Since(at) > hostRefresh:
		h.mu.Lock()
		start := !h.busy
		h.busy = true
		h.mu.Unlock()
		if start {
			go func() {
				m.refreshHosts(context.Background())
				h.mu.Lock()
				h.busy = false
				h.mu.Unlock()
			}()
		}
	}
	return s, ok
}

// hostLoop refreshes the map and the certificate names every minute, on
// every Core (each serves the names).
func (m *Module) hostLoop(ctx context.Context) {
	m.refreshHosts(ctx)
	t := time.NewTicker(hostRefresh)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.refreshHosts(ctx)
		}
	}
}

func (m *Module) statusMux() http.Handler {
	h := &m.hosts
	h.once.Do(func() {
		if h.status == nil {
			mux := http.NewServeMux()
			m.RegisterStatus(mux)
			h.status = mux
		}
	})
	return h.status
}

const (
	wellKnownStatus = "/.well-known/wemanageit-status/"
	wellKnownACME   = "/.well-known/acme-challenge/"
)

// StatusSurface reports whether a request is for a public status page:
// any request on a status domain, or a page's own address on Core's. Core
// leaves these out of its blanket noindex, since a page carries its own.
// Badges and the page's JSON are not pages and stay unlisted.
func (m *Module) StatusSurface(r *http.Request) bool {
	if p := r.URL.Path; strings.HasPrefix(p, "/status/") {
		return true
	}
	host := requestHost(r.Host)
	if host == "" || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return false
	}
	_, ok := m.lookupHost(r.Context(), host)
	return ok
}

// StatusHosts sends requests for status domains to their pages. On a
// status host only the page, its files and feeds, its JSON, badges,
// robots.txt and the two well-known paths answer; everything else
// (the app, the API, agents, SCIM, webhooks) is not found there. Other
// hosts go to next unchanged.
func (m *Module) StatusHosts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := requestHost(r.Host)
		if host == "" || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
			next.ServeHTTP(w, r)
			return
		}
		s, ok := m.lookupHost(r.Context(), host)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		m.serveStatusHost(w, r, s, next)
	})
}

func (m *Module) serveStatusHost(w http.ResponseWriter, r *http.Request, s statusHost, next http.Handler) {
	p := r.URL.Path
	notFound := func() { write(w, r, 404, notFoundPage.header, notFoundPage.body) }
	if tok, ok := strings.CutPrefix(p, wellKnownStatus); ok {
		h := publicHeaders("text/plain; charset=utf-8", 0)
		h["Cache-Control"] = "no-store"
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) == 1 {
			write(w, r, 200, h, []byte(s.token))
			return
		}
		write(w, r, 404, h, []byte("Not found\n"))
		return
	}
	if strings.HasPrefix(p, wellKnownACME) {
		next.ServeHTTP(w, r)
		return
	}
	if !s.verified || (r.Method != "GET" && r.Method != "HEAD") {
		notFound()
		return
	}
	own := "/status/" + s.slug
	target := ""
	switch {
	case p == "/" || p == "":
		target = own
	case p == "/feed.rss" || p == "/feed.atom" || strings.HasPrefix(p, "/assets/"):
		target = own + p
	case p == "/robots.txt":
		body := "User-agent: *\nAllow: /\n"
		if s.noindex {
			body = "User-agent: *\nDisallow: /\n"
		}
		write(w, r, 200, publicHeaders("text/plain; charset=utf-8", 3600), []byte(body))
		return
	case p == own || strings.HasPrefix(p, own+"/"),
		p == "/api/status-page/"+s.slug, p == "/api/status-page/heartbeat/"+s.slug,
		strings.HasPrefix(p, "/api/badge/"):
		target = p
	default:
		notFound()
		return
	}
	r2 := new(http.Request)
	*r2 = *r
	u := *r.URL
	u.Path, u.RawPath = target, ""
	r2.URL = &u
	m.statusMux().ServeHTTP(w, r2)
}
