package demo

import (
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

// refused are reads of the API contract a demo does not answer: live
// sockets and relays, credentials and one-time links, bulk downloads, and
// reads that ask another system (a registry, a repository, a cloud, a
// remote host) at the time of the request.
var refused = map[string]bool{}

func init() {
	for _, p := range []string{
		// Sockets, streams and relays.
		"/api/ws", "/api/actions/{id}/collaborate", "/api/flows/{id}/collaborate", "/api/terminals/{id}/attach",
		"/api/environments/{id}/kubernetes/exec/{ticket}", "/api/environments/{id}/kubernetes/proxy/{path...}",
		"/api/plugins/{id}/consoles/{console}/socket/{ticket}", "/api/remote/forwards/{terminal}/connect",
		"/api/remote/sessions/{id}/watch", "/api/observe/tail", "/api/search/tail", "/api/mcp", "/api/mcp/tools", "/api/events",
		"/api/flows/{id}/nodes/{node}/listen",
		// Credentials, one-time links and account flows.
		"/api/auth/challenge", "/api/auth/invitations/{token}", "/api/me/ai/oauth/requests/{id}", "/api/push/{token}",
		"/api/proxmox-provisioning/bootstrap/{token}", "/api/swarms/{id}/join", "/api/backup-repositories/{id}/keys",
		"/api/changes/calendar.ics", "/api/work/calendar.ics", "/api/docs/sites/{slug}/sign-in",
		"/api/workspaces/{id}/encryption-key", "/api/share-users/{id}/secrets",
		// Bulk downloads.
		"/api/backups/{name}/download", "/api/backup-downloads/{token}", "/api/service-logs/archive", "/api/tenants/{id}/export",
		"/api/iac/environments/{id}/state/download", "/api/iac/environments/{id}/state", "/api/desktop/release/file",
		"/api/environments/{id}/host/files/download", "/api/ssh-servers/{id}/files/download",
		"/api/file-connections/{id}/files/download", "/api/remote/files/{terminal}/download",
		// Reads that ask another system.
		"/api/proxmox/{id}/cluster-admin", "/api/proxmox/{id}/access", "/api/backup-snapshots/{id}/browse",
		"/api/desktop/release", "/api/ssh-servers/{id}/files", "/api/ssh-servers/{id}/files/content", "/api/remote/files/{terminal}",
		"/api/file-connections/{id}/files", "/api/registries/{id}/repositories", "/api/registries/{id}/tags",
		"/api/kubernetes/helm/charts", "/api/kubernetes/helm/repositories/{repo}/charts/{chart}",
		"/api/kubernetes/helm/repositories/{repo}/charts/{chart}/values", "/api/observe/grafana-com/{id}",
		"/api/firewall/threat-intel/lookup", "/api/ai/providers/{provider}/models", "/api/cloud/providers/{id}/catalog",
		"/api/secret-references/backend", "/api/secret-references/browse", "/api/secret-references/keys",
		"/api/remote-instances/{id}/workspaces", "/api/recovery/cutover-providers/{id}/records",
		"/api/databases/{id}/live", "/api/databases/{id}/sample", "/api/uptime/docker-hosts/{id}/containers",
		"/api/aci/connections/{id}/groups", "/api/aci/connections/{id}/groups/{rg}/{name}",
		"/api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs",
		"/api/teleport/connections/{id}/nodes", "/api/teleport/connections/{id}/rules", "/api/teleport/approvals/{id}",
		"/api/addons/openbao/installations/{installation}/status", "/api/addons/step-ca/status",
		"/api/plugins/{id}/imports/{imp}/{importId}", "/api/work/imports/resolve",
	} {
		refused[p] = true
	}
}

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
		case "files.html", "support.html", "public-dashboard.html":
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
	pruned  time.Time
	total   int
}

type client struct {
	tokens float64
	at     time.Time
	busy   int
}

const (
	// perClient and perDemo are how many requests may run at once.
	perClient = 24
	perDemo   = 256
	// maxClients bounds what the limiter remembers.
	maxClients = 20000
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
		if refused[op.Path] {
			refuse(w)
			return
		}
	} else {
		if !surfaces[first] && !g.Pages[first] {
			refuse(w)
			return
		}
	}
	key := visitor(r)
	if !g.enter(key, first == "api" || first == "status") {
		w.Header().Set("Retry-After", "10")
		platform.JSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many requests for the demo. Try again in a few seconds."})
		return
	}
	defer g.leave(key)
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

// enter admits a request, counting it against the visitor's rate when
// counted (the web app's own files are not).
func (g *Gate) enter(key string, counted bool) bool {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clients == nil {
		g.clients = map[string]*client{}
	}
	if now.Sub(g.pruned) > time.Minute {
		g.pruned = now
		for k, c := range g.clients {
			if c.busy == 0 && now.Sub(c.at) > 2*time.Minute {
				delete(g.clients, k)
			}
		}
	}
	c := g.clients[key]
	if c == nil {
		if len(g.clients) >= maxClients {
			return false
		}
		c = &client{tokens: float64(g.Rate) / 2, at: now}
		g.clients[key] = c
	}
	c.tokens += now.Sub(c.at).Minutes() * float64(g.Rate)
	if most := float64(g.Rate) / 2; c.tokens > most {
		c.tokens = most
	}
	c.at = now
	if c.busy >= perClient || g.total >= perDemo || (counted && c.tokens < 1) {
		return false
	}
	if counted {
		c.tokens--
	}
	c.busy++
	g.total++
	return true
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
