package kubernetes

import (
	buf "bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

// kubectl access: an API proxy that sends a person's requests to the
// cluster as them, so kubectl on their computer works with a WeManageIt
// API key, and kubectl in the browser through the same proxy. The cluster
// decides what each request may do, with the ClusterRoles and bindings
// WeManageIt keeps (see bindings.go); the proxy therefore needs role
// bindings switched on. Writes of whole objects also pass the cluster's
// WeManageIt rules and governance policies, consoles and port forwards
// the terminal settings, and every write is audited.

const proxyLimit = 10 << 20

var (
	terminalPath = regexp.MustCompile(`^/api/v1/namespaces/[^/]+/pods/[^/]+/(exec|attach|portforward)$`)
	pathNS       = regexp.MustCompile(`^/apis?/(?:[^/]+/)?[^/]+/namespaces/([^/]+)/`)
)

// kubectlAllowed are writes code-only clusters still take from kubectl:
// ConfigMaps and Secrets, scaling, evictions, consoles and access reviews.
var kubectlAllowed = regexp.MustCompile(`/(configmaps|secrets)(/|$)|/(scale|eviction|exec|attach|portforward)$|^/apis/(authorization|authentication).k8s.io/`)

// gitOnlyPath reports whether a request creates or changes what Git
// deploys.
func gitOnlyPath(method, path string) bool {
	return (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch) && !kubectlAllowed.MatchString(path)
}

// proxyChecks are what the proxy and the kubectl shell need: some role in
// the cluster, role bindings kept in the cluster, and a direct connection.
func (m *Module) proxyChecks(w http.ResponseWriter, r *http.Request, e environments.Environment) (Access, bool) {
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	switch {
	case !a.Any():
		platform.Error(w, 403, "You have no access to this cluster")
	case strings.HasPrefix(e.Endpoint, "agent://"):
		platform.Error(w, 400, "Clusters connected through an agent are read-only; connect this cluster with credentials to use kubectl")
	case !a.Settings.Bindings:
		platform.Error(w, 409, "kubectl needs role bindings kept in the cluster; a cluster administrator can switch them on in Access")
	default:
		return a, true
	}
	return a, false
}

// proxy serves the Kubernetes API for the person at
// /api/environments/{id}/kubernetes/proxy/….
func (m *Module) proxy(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	// A WebSocket (exec, attach, port-forward, watch) opened with the
	// browser's session cookie must come from Core's own pages, as Core's
	// other sockets must; kubectl authenticates with a bearer key and sends
	// no Origin.
	bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	// Plain requests take only API keys: with the browser's session
	// cookie, a workload's page served through the API server's service,
	// pod or node proxy would run as the person on Core's origin. Core's
	// pages never call the proxy; the browser kubectl runs on Core.
	if !websocketUpgrade(r) && !bearer {
		platform.Error(w, 403, "The Kubernetes API proxy takes API keys: use kubectl with a WeManageIt API key, or the kubectl shell in WeManageIt")
		return
	}
	if websocketUpgrade(r) && !bearer {
		// The Kubernetes API carries its options in the query, so only the
		// origin is checked here.
		bare := r.WithContext(r.Context())
		u := *r.URL
		u.RawQuery = ""
		bare.URL = &u
		if err := platform.WebSocketOrigin(bare, m.Secure); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
	}
	a, ok := m.proxyChecks(w, r, e)
	if !ok {
		return
	}
	m.serveProxy(w, r, e, c, a, "/"+r.PathValue("path"), "proxy")
}

// websocketUpgrade reports whether r asks to switch to a WebSocket.
func websocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

// serveProxy sends one request to the cluster as the person.
func (m *Module) serveProxy(w http.ResponseWriter, r *http.Request, e environments.Environment, c *environments.TLSCredentials, a Access, path, via string) {
	if strings.Contains(path, "..") {
		platform.Error(w, 400, "Invalid path")
		return
	}
	ctx := r.Context()
	write := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
	details := map[string]any{"method": r.Method, "path": path, "via": via}
	if terminalPath.MatchString(path) {
		if !m.containerTerminals(ctx) {
			platform.Error(w, 403, "Administrators have disabled container terminals")
			return
		}
		if err := e.Security.CheckTerminal(e.Name); err != nil {
			platform.Error(w, 403, err.Error())
			return
		}
		write = true
	}
	if write && gitOnlyPath(r.Method, path) {
		ns := ""
		if p := pathNS.FindStringSubmatch(path); p != nil {
			ns = p[1]
		}
		if err := a.gitOnly("kubectl", ns); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	if write && r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, proxyLimit+1))
		if err != nil || len(body) > proxyLimit {
			platform.Error(w, 413, "Request bodies are limited to 10 MiB")
			return
		}
		r.Body, r.ContentLength = io.NopCloser(buf.NewReader(body)), int64(len(body))
		if err := m.checkBody(ctx, e.ID, a, r, path, body); err != nil {
			details["error"] = err.Error()
			m.proxyAudit(e.ID, a, "denied", details)
			platform.Error(w, 403, err.Error())
			return
		}
	}
	cfg, err := TLSConfig(c)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	header, err := m.impersonation(ctx, e, c, a)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if done, err := m.checkPatch(w, e, c, r, path, header); done {
		details["error"] = "the cluster refused the change"
		m.proxyAudit(e.ID, a, "failure", details)
		return
	} else if err != nil {
		details["error"] = err.Error()
		m.proxyAudit(e.ID, a, "denied", details)
		platform.Error(w, 403, err.Error())
		return
	}
	target, err := url.Parse(strings.TrimRight(e.Endpoint, "/"))
	if err != nil {
		platform.Error(w, 502, "Invalid cluster address")
		return
	}
	failed := false
	rp := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = target.Scheme, target.Host, target.Host
			p.Out.URL.Path, p.Out.URL.RawPath = target.Path+path, ""
			p.Out.URL.RawQuery = r.URL.RawQuery
			for k := range p.Out.Header {
				if l := strings.ToLower(k); l == "authorization" || l == "cookie" || strings.HasPrefix(l, "impersonate-") || strings.HasPrefix(l, "x-wmi") || strings.HasPrefix(l, "x-remote-") || l == "origin" {
					p.Out.Header.Del(k)
				}
			}
			for k, v := range header {
				p.Out.Header[k] = v
			}
			if c != nil && c.Token != "" {
				p.Out.Header.Set("Authorization", "Bearer "+c.Token)
			}
		},
		Transport:     netguard.Transport(&http.Transport{TLSClientConfig: cfg, Proxy: http.ProxyFromEnvironment}),
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			failed = true
			platform.Error(w, 502, "Could not reach the cluster: "+err.Error())
		},
		ModifyResponse: func(res *http.Response) error {
			details["status"] = res.StatusCode
			secureProxyResponse(res.Header)
			return nil
		},
	}
	rp.ServeHTTP(w, r)
	if write {
		outcome := "success"
		if s, _ := details["status"].(int); failed || s >= 400 {
			outcome = "failure"
		}
		m.proxyAudit(e.ID, a, outcome, details)
	}
}

// proxyStripped are upstream response headers that would act on Core's
// origin: cookies, service worker scope, site data, redirects and preloads,
// and the upstream's own content and cross-origin policies.
var proxyStripped = []string{"Set-Cookie", "Set-Cookie2", "Service-Worker-Allowed", "Clear-Site-Data", "Refresh", "Link",
	"Content-Security-Policy", "Content-Security-Policy-Report-Only", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials"}

// secureProxyResponse keeps what the cluster (or a workload behind its
// service, pod or node proxy) returns from acting as Core: no cookies or
// service worker scope, a sandbox that runs no script, and active content
// downloaded rather than shown.
func secureProxyResponse(h http.Header) {
	for _, k := range proxyStripped {
		h.Del(k)
	}
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	media, _, _ := strings.Cut(strings.ToLower(h.Get("Content-Type")), ";")
	switch media = strings.TrimSpace(media); {
	case media == "", media == "application/json", strings.HasSuffix(media, "+json"), media == "application/yaml",
		strings.HasPrefix(media, "application/vnd.kubernetes.protobuf"), media == "text/plain", media == "application/octet-stream":
	default:
		h.Set("Content-Disposition", "attachment")
	}
}

// checkBody applies the cluster's WeManageIt rules and governance policies
// to writes of whole objects: creates, replacements and server-side apply.
// Other patches go through checkPatch.
func (m *Module) checkBody(ctx context.Context, env string, a Access, r *http.Request, path string, body []byte) error {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	whole := r.Method == http.MethodPost || r.Method == http.MethodPut || strings.HasPrefix(ct, "application/apply-patch")
	if len(buf.TrimSpace(body)) == 0 {
		return nil
	}
	if !whole {
		return m.checkPatchImages(ctx, env, r.Method, path, ct, body)
	}
	if strings.Contains(ct, "protobuf") || strings.Contains(ct, "cbor") {
		return errors.New("Send writes as JSON or YAML")
	}
	var doc map[string]any
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return errors.New("The request body is not a Kubernetes object")
	}
	doc, _ = normalize(doc).(map[string]any)
	objects := []map[string]any{doc}
	if kind, _ := doc["kind"].(string); strings.HasSuffix(kind, "List") {
		objects = nil
		items, _ := doc["items"].([]any)
		for _, it := range items {
			if o, ok := it.(map[string]any); ok {
				objects = append(objects, o)
			}
		}
	}
	ns := ""
	if p := pathNS.FindStringSubmatch(path); p != nil {
		ns = p[1]
	}
	for _, o := range objects {
		md, _ := o["metadata"].(map[string]any)
		if md == nil {
			md = map[string]any{}
			o["metadata"] = md
		}
		if md["namespace"] == nil && ns != "" {
			md["namespace"] = ns
		}
	}
	for _, o := range objects {
		// The cluster takes a missing kind from the address.
		if kind, _ := o["kind"].(string); kind == "" {
			o["kind"] = pathKind(path)
		}
	}
	if r.URL.Query().Get("dryRun") == "All" {
		return m.checkObjects(ctx, env, a, objects)
	}
	if err := m.checkWrite(ctx, env, a, objects); err != nil {
		return err
	}
	return m.admitImages(ctx, env, objects)
}

// checkPatchImages asks the supply chain rules about the images a patch of
// some fields sets: kubectl set image, edit and debug send those.
func (m *Module) checkPatchImages(ctx context.Context, env, method, path, contentType string, body []byte) error {
	if m.AdmitImages == nil || method != http.MethodPatch {
		return nil
	}
	if strings.Contains(contentType, "protobuf") || strings.Contains(contentType, "cbor") {
		return errors.New("Send writes as JSON or YAML")
	}
	var patch any
	if err := yaml.Unmarshal(body, &patch); err != nil {
		return errors.New("The request body is not a patch")
	}
	refs := images(normalize(patch))
	if len(refs) == 0 {
		return nil
	}
	subject := path
	if _, rest, ok := strings.Cut(path, "/namespaces/"); ok {
		subject = rest
	}
	return m.AdmitImages(ctx, env, subject, refs)
}

func (m *Module) proxyAudit(env string, a Access, outcome string, details map[string]any) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.username, ActorID: a.userID, Action: "kubernetes.proxy", Resource: env, Outcome: outcome, Category: "change", Details: details})
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
