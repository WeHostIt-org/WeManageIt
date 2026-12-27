package demo

import (
	"container/list"
	"context"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/platform"
)

// ReadOnlyMessage is what a visitor who tries to change something is told.
const ReadOnlyMessage = "This is a read-only demo with sample data, so nothing can be changed here"

// surfaces are the paths outside /api/ a demo answers besides the web app's
// own files (Pages): health checks, public status pages and the resource
// sync schema. Everything else a Core serves (File Sharing, the support
// portal, apps, sign-in handoffs, provisioning, ingestion, metrics, shared
// links) is refused.
var surfaces = map[string]bool{"healthz": true, "readyz": true, "livez": true, "status": true, "schemas": true}

// Pages lists the web app's own files in webDir by the first segment of
// their address; the File Share, support and public dashboard pages are
// apps of their own that a demo leaves out.
func Pages(webDir string) (map[string]bool, error) {
	entries, err := os.ReadDir(webDir)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{"": true}
	for _, e := range entries {
		switch e.Name() {
		case "files.html", "support.html", "public-dashboard.html", "public-form.html":
		default:
			out[e.Name()] = true
		}
	}
	return out, nil
}

// Gate is everything between a visitor and Core.
type Gate struct {
	Next http.Handler
	// Operations is the API contract (api.AuthOperations).
	Operations []auth.Operation
	// Pages are the web app's own files (see Pages).
	Pages map[string]bool
	// Rate is how many API requests a minute one visitor may make.
	Rate int

	mu      sync.Mutex
	clients map[string]*client
	// recent orders the clients by their last request, newest first.
	recent list.List
	total  int
}

type client struct {
	key    string
	place  *list.Element
	tokens float64
	at     time.Time
	busy   int
}

const (
	// perClient and perDemo are how many requests may run at once.
	perClient = 12
	perDemo   = 256
	// maxClients bounds what the limiter remembers: past it, the visitors
	// seen longest ago are forgotten, never a new one refused.
	maxClients = 20000
	// answerWithin is how long one read may take, and the visitor may take
	// to receive it.
	answerWithin = 20 * time.Second
)

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	default:
		refuse(w)
		return
	}
	if r.Header.Get("Upgrade") != "" || r.ContentLength > 0 || len(r.TransferEncoding) > 0 {
		refuse(w)
		return
	}
	path := r.URL.Path
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if first == "api" {
		op, ok := auth.MatchOperation(g.Operations, http.MethodGet, r.URL.EscapedPath())
		if !ok {
			platform.Error(w, http.StatusNotFound, "Route not found")
			return
		}
		if !allowed[op.Path] {
			refuse(w)
			return
		}
	} else {
		if !surfaces[first] && !g.Pages[first] {
			refuse(w)
			return
		}
	}
	// The web app's own files are small, cached and cost nothing to send, so
	// they take no place in the limits and always load.
	if first != "api" && first != "status" {
		g.serve(w, r)
		return
	}
	key := visitor(r)
	if !g.enter(key) {
		w.Header().Set("Retry-After", "10")
		platform.JSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many requests for the demo. Try again in a few seconds."})
		return
	}
	defer g.leave(key)
	ctx, cancel := context.WithTimeout(r.Context(), answerWithin)
	defer cancel()
	// A visitor who reads the answer slowly does not keep a place: the
	// connection is cut. Servers without deadlines (tests) skip it.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(answerWithin + 10*time.Second))
	g.serve(w, r.WithContext(ctx))
}

func (g *Gate) serve(w http.ResponseWriter, r *http.Request) {
	// Nobody signs in here, so nothing a visitor sends identifies them and
	// nothing Core sets is kept.
	r = r.Clone(r.Context())
	r.Body = http.NoBody
	for _, h := range []string{"Cookie", "Authorization", "Proxy-Authorization", "X-Api-Key", "X-Wmi-Step-Up", "X-Wmi-Tenant"} {
		r.Header.Del(h)
	}
	g.Next.ServeHTTP(&noCookies{ResponseWriter: w}, r)
}

func refuse(w http.ResponseWriter) {
	platform.JSON(w, http.StatusForbidden, map[string]any{"error": ReadOnlyMessage, "demo": true})
}

// visitor is the key requests are counted under: the client's address, an
// IPv6 one by its /64.
func visitor(r *http.Request) string {
	ip := platform.ClientIP(r)
	if a, err := netip.ParseAddr(ip); err == nil && a.Unmap().Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip
}

// enter admits a request and counts it against the visitor's rate.
func (g *Gate) enter(key string) bool {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clients == nil {
		g.clients = map[string]*client{}
	}
	c := g.clients[key]
	if c == nil {
		g.forget(now)
		c = &client{key: key, tokens: float64(g.Rate) / 2, at: now}
		c.place = g.recent.PushFront(c)
		g.clients[key] = c
	} else {
		g.recent.MoveToFront(c.place)
	}
	c.tokens += now.Sub(c.at).Minutes() * float64(g.Rate)
	if most := float64(g.Rate) / 2; c.tokens > most {
		c.tokens = most
	}
	c.at = now
	if c.busy >= perClient || g.total >= perDemo || c.tokens < 1 {
		return false
	}
	c.tokens--
	c.busy++
	g.total++
	return true
}

// forget drops clients that have been quiet for two minutes, by when their
// allowance is full again, and the oldest ones while there are too many.
// Clients with a request running stay, so their count stays right; there
// are at most perDemo of those.
func (g *Gate) forget(now time.Time) {
	for e := g.recent.Back(); e != nil; {
		c, before := e.Value.(*client), e.Prev()
		if len(g.clients) < maxClients && now.Sub(c.at) <= 2*time.Minute {
			return
		}
		if c.busy == 0 {
			g.recent.Remove(e)
			delete(g.clients, c.key)
		}
		e = before
	}
}

func (g *Gate) leave(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.total--
	if c := g.clients[key]; c != nil {
		c.busy--
	}
}

// noCookies drops cookies Core sets.
type noCookies struct {
	http.ResponseWriter
	wrote bool
}

func (w *noCookies) WriteHeader(code int) {
	if !w.wrote {
		w.wrote = true
		w.Header().Del("Set-Cookie")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *noCookies) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *noCookies) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *noCookies) Flush() {
	// Flushing sends the headers, so the cookies have to go first.
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
