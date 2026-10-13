// Package pangolintest is a stand-in for Pangolin's Integration API, built
// from Pangolin 1.24.0's published OpenAPI document and route handlers:
// the same paths, {data, success, error, message, status} answers, Bearer
// API keys scoped to an organization or the server, and per-key actions.
package pangolintest

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Key is an API key: one organization's, or a root key; Actions limits
// what it may do (nil allows everything).
type Key struct {
	Org     string
	Root    bool
	Actions map[string]bool
}

type Site struct {
	SiteID       int    `json:"siteId"`
	NiceID       string `json:"niceId"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Online       bool   `json:"online"`
	Address      string `json:"address"`
	NewtVersion  string `json:"newtVersion"`
	Status       string `json:"status"`
	Org          string `json:"-"`
	NewtID       string `json:"-"`
	Secret       string `json:"-"`
	ExitNodeName string `json:"exitNodeName"`
}

type Target struct {
	TargetID     int     `json:"targetId"`
	ResourceID   int     `json:"resourceId"`
	SiteID       int     `json:"siteId"`
	IP           string  `json:"ip"`
	Port         int     `json:"port"`
	Mode         string  `json:"mode"`
	Method       *string `json:"method"`
	Enabled      bool    `json:"enabled"`
	HealthStatus string  `json:"healthStatus"`
	HCEnabled    bool    `json:"hcEnabled"`
	HCPath       *string `json:"hcPath"`
}

type Resource struct {
	ResourceID  int     `json:"resourceId"`
	NiceID      string  `json:"niceId"`
	Name        string  `json:"name"`
	Mode        string  `json:"mode"`
	FullDomain  *string `json:"fullDomain"`
	Subdomain   *string `json:"subdomain"`
	DomainID    *string `json:"domainId"`
	ProxyPort   *int    `json:"proxyPort"`
	SSL         bool    `json:"ssl"`
	SSO         bool    `json:"sso"`
	BlockAccess bool    `json:"blockAccess"`
	Enabled     bool    `json:"enabled"`
	PasswordID  *int    `json:"passwordId"`
	PincodeID   *int    `json:"pincodeId"`
	Whitelist   bool    `json:"whitelist"`
	Health      *string `json:"health"`
	Org         string  `json:"-"`
	Roles       []int   `json:"-"`
}

type PrivateResource struct {
	SiteResourceID     int     `json:"siteResourceId"`
	SiteID             int     `json:"siteId"`
	NiceID             string  `json:"niceId"`
	Name               string  `json:"name"`
	Mode               string  `json:"mode"`
	Destination        string  `json:"destination"`
	Alias              *string `json:"alias"`
	TCPPortRangeString string  `json:"tcpPortRangeString"`
	UDPPortRangeString string  `json:"udpPortRangeString"`
	Enabled            bool    `json:"enabled"`
	Org                string  `json:"-"`
}

// ActionLogEntry is a row of the action audit log.
type ActionLogEntry struct {
	OrgID     string         `json:"orgId"`
	Action    string         `json:"action"`
	ActorType string         `json:"actorType"`
	ActorID   string         `json:"actorId"`
	Actor     string         `json:"actor"`
	Timestamp int64          `json:"timestamp"`
	Metadata  map[string]any `json:"metadata"`
}

type Domain struct {
	DomainID   string `json:"domainId"`
	BaseDomain string `json:"baseDomain"`
	Verified   bool   `json:"verified"`
	Type       string `json:"type"`
	Org        string `json:"-"`
}

type Role struct {
	RoleID  int    `json:"roleId"`
	Name    string `json:"name"`
	IsAdmin bool   `json:"isAdmin"`
	Org     string `json:"-"`
}

// Server is the stand-in.
type Server struct {
	*httptest.Server
	mu        sync.Mutex
	Keys      map[string]Key
	Orgs      map[string]string
	Sites     []*Site
	Resources []*Resource
	Targets   []*Target
	Private   []*PrivateResource
	Domains   []*Domain
	RoleList  []*Role
	// Users are organization members; SingleRole answers as editions
	// that give each person one role.
	Users      []*User
	SingleRole bool
	// Legacy serves only the older /resource routes, as releases before
	// the public-resource names did.
	Legacy bool
	// Unlicensed features answer 403 as an unlicensed Community edition
	// does.
	Unlicensed map[string]bool
	// Fail answers the next n requests to a path with 503.
	Fail map[string]int
	// Healthy and Unhealthy decide what health checks report for target
	// addresses; others stay unknown, as before a first check.
	Healthy, Unhealthy map[string]bool
	// ActionLog is the organization's action audit log; Destinations are
	// event streaming destinations created.
	ActionLog    []ActionLogEntry
	Destinations []map[string]any
	// Violations are requests that broke Pangolin's published contract.
	Violations []string
	// Blueprints are the decoded blueprints applied, in order.
	Blueprints []string
	// EchoKey repeats a refused key in the error, as a careless proxy
	// might.
	EchoKey  bool
	Requests []string
	next     int
}

// New starts a stand-in over TLS with one organization, "acme", and an
// organization key "org-key" allowed everything.
func New() *Server {
	s := &Server{Keys: map[string]Key{"org-key": {Org: "acme"}}, Orgs: map[string]string{"acme": "Acme"}, Unlicensed: map[string]bool{}, Fail: map[string]int{}, Healthy: map[string]bool{}, Unhealthy: map[string]bool{}, next: 100}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	return s
}

// Contract fails a test whose requests broke Pangolin's published
// contract, even where WeManageIt tolerated the error.
func (s *Server) Contract(t interface {
	Helper()
	Errorf(string, ...any)
	Cleanup(func())
}) {
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, v := range s.Violations {
			t.Errorf("contract: %s", v)
		}
	})
}

// ID hands out the next object ID.
func (s *Server) ID() int {
	s.next++
	return s.next
}

// Connect marks the site with a Newt ID and secret online, as a connector
// presenting them would; it reports whether one matched.
func (s *Server) Connect(newtID, secret string) bool {
	s.Lock()
	defer s.Unlock()
	for _, site := range s.Sites {
		if site.NewtID == newtID && site.Secret == secret {
			site.Online = true
			return true
		}
	}
	return false
}

// Rekey gives a site new credentials and takes it offline, as Pangolin's
// dashboard does when credentials are regenerated.
func (s *Server) Rekey(siteID int, newtID, secret string) {
	s.Lock()
	defer s.Unlock()
	for _, site := range s.Sites {
		if site.SiteID == siteID {
			site.NewtID, site.Secret, site.Online = newtID, secret, false
		}
	}
}

// Lock and Unlock guard direct changes to the stand-in's state.
func (s *Server) Lock()   { s.mu.Lock() }
func (s *Server) Unlock() { s.mu.Unlock() }

// URL of the Integration API.
func (s *Server) API() string { return s.Server.URL + "/v1" }

// CA is the stand-in's certificate as PEM, for a connection's private CA.
func (s *Server) CA() string {
	return pemCert(s.Certificate().Raw)
}

type answer struct {
	status int
	data   any
	msg    string
}

func ok(data any) answer             { return answer{200, data, "OK"} }
func created(data any) answer        { return answer{201, data, "Created"} }
func fail(code int, m string) answer { return answer{code, nil, m} }

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	s.Requests = append(s.Requests, r.Method+" "+path)
	write := func(a answer) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_ = json.NewEncoder(w).Encode(map[string]any{"data": a.data, "success": a.status < 300, "error": a.status >= 300, "message": a.msg, "status": a.status})
	}
	if !strings.HasPrefix(r.URL.Path, "/v1/") {
		write(fail(404, "Not found"))
		return
	}
	if n := s.Fail[path]; n > 0 {
		s.Fail[path] = n - 1
		write(fail(503, "Service unavailable"))
		return
	}
	auth, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	key, known := s.Keys[auth]
	if !found || !known {
		msg := "Invalid API key"
		if s.EchoKey {
			msg += ": " + auth
		}
		write(fail(401, msg))
		return
	}
	var raw []byte
	if r.Body != nil {
		raw, _ = io.ReadAll(r.Body)
	}
	// Requests must keep to Pangolin's published contract, which Pangolin
	// enforces with validation errors.
	if problem := checkContract(r.Method, path, r.URL.Query(), raw); problem != "" {
		s.Violations = append(s.Violations, r.Method+" "+path+": "+problem)
		write(fail(400, "Validation error: "+problem))
		return
	}
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	write(s.route(r.Method, path, r, key, body))
}

// match reads a route pattern such as /org/{orgId}/sites against a path.
func match(pattern, path string) (map[string]string, bool) {
	pp, ps := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(pp) != len(ps) {
		return nil, false
	}
	vars := map[string]string{}
	for i := range pp {
		if strings.HasPrefix(pp[i], "{") {
			vars[strings.Trim(pp[i], "{}")] = ps[i]
		} else if pp[i] != ps[i] {
			return nil, false
		}
	}
	return vars, true
}

func (s *Server) allowed(key Key, action string) bool {
	return key.Actions == nil || key.Actions[action]
}

func (s *Server) orgAccess(key Key, org string) bool {
	return key.Root || key.Org == org
}

type route struct {
	method, pattern, action string
	handle                  func(vars map[string]string, r *http.Request, key Key, body map[string]any) answer
}

func (s *Server) route(method, path string, r *http.Request, key Key, body map[string]any) answer {
	for _, rt := range append(append(s.routes(), s.writeRoutes()...), s.userRoutes()...) {
		patterns := []string{rt.pattern}
		// Both names of resource routes, unless legacy.
		if strings.Contains(rt.pattern, "public-resource") {
			legacy := strings.ReplaceAll(rt.pattern, "public-resource", "resource")
			if s.Legacy {
				patterns = []string{legacy}
			} else {
				patterns = append(patterns, legacy)
			}
		}
		for _, p := range patterns {
			vars, matched := match(p, path)
			if !matched || rt.method != method {
				continue
			}
			if org, has := vars["orgId"]; has && !s.orgAccess(key, org) {
				return fail(403, "Key does not have access to this organization")
			}
			if !s.allowed(key, rt.action) {
				return fail(403, "Key does not have permission perform this action")
			}
			return rt.handle(vars, r, key, body)
		}
	}
	return fail(404, "Not found")
}

// Except is every action but those named, for keys that lack a
// permission.
func (s *Server) Except(names ...string) map[string]bool {
	out := map[string]bool{}
	for _, rt := range append(s.routes(), s.writeRoutes()...) {
		out[rt.action] = true
	}
	for _, n := range names {
		delete(out, n)
	}
	return out
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func (s *Server) resource(id string, key Key) (*Resource, *answer) {
	for _, res := range s.Resources {
		if res.ResourceID == atoi(id) {
			if !s.orgAccess(key, res.Org) {
				a := fail(403, "Key does not have access to this resource")
				return nil, &a
			}
			return res, nil
		}
	}
	a := fail(404, "Resource not found")
	return nil, &a
}

func (s *Server) routes() []route {
	return []route{
		{"GET", "/orgs", "listOrgs", func(_ map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			if !key.Root {
				return fail(403, "Key is not root")
			}
			out := []map[string]any{}
			for id, name := range s.Orgs {
				out = append(out, map[string]any{"orgId": id, "name": name})
			}
			return ok(map[string]any{"orgs": out})
		}},
		{"GET", "/org/{orgId}", "getOrg", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			name, found := s.Orgs[v["orgId"]]
			if !found {
				return fail(404, "Organization not found")
			}
			return ok(map[string]any{"org": map[string]any{"orgId": v["orgId"], "name": name}})
		}},
		{"GET", "/org/{orgId}/sites", "listSites", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			out := []*Site{}
			for _, site := range s.Sites {
				if site.Org == v["orgId"] {
					out = append(out, site)
				}
			}
			return ok(map[string]any{"sites": out, "pagination": map[string]any{"total": len(out), "pageSize": 1000, "page": 1}})
		}},
		{"GET", "/org/{orgId}/domains", "listOrgDomains", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			out := []*Domain{}
			for _, d := range s.Domains {
				if d.Org == v["orgId"] {
					out = append(out, d)
				}
			}
			return ok(map[string]any{"domains": out, "pagination": map[string]any{"total": len(out), "limit": 1000, "offset": 0}})
		}},
		{"GET", "/org/{orgId}/public-resources", "listResources", func(v map[string]string, r *http.Request, _ Key, _ map[string]any) answer {
			type withTargets struct {
				*Resource
				Targets []map[string]any `json:"targets"`
			}
			out := []withTargets{}
			for _, res := range s.Resources {
				if res.Org != v["orgId"] {
					continue
				}
				x := withTargets{res, []map[string]any{}}
				for _, t := range s.Targets {
					if t.ResourceID == res.ResourceID {
						x.Targets = append(x.Targets, map[string]any{"targetId": t.TargetID, "ip": t.IP, "port": t.Port, "enabled": t.Enabled, "healthStatus": t.HealthStatus})
					}
				}
				out = append(out, x)
			}
			sort.Slice(out, func(i, j int) bool { return out[i].ResourceID < out[j].ResourceID })
			return ok(map[string]any{"resources": out, "pagination": map[string]any{"total": len(out), "pageSize": 1000, "page": 1}})
		}},
		{"GET", "/public-resource/{resourceId}", "getResource", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			return ok(res)
		}},
		{"GET", "/public-resource/{resourceId}/targets", "listTargets", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			out := []*Target{}
			for _, t := range s.Targets {
				if t.ResourceID == res.ResourceID {
					if t.HCEnabled && t.Enabled && s.Healthy[t.IP] {
						t.HealthStatus = "healthy"
					} else if t.HCEnabled && t.Enabled && s.Unhealthy[t.IP] {
						t.HealthStatus = "unhealthy"
					}
					out = append(out, t)
				}
			}
			return ok(map[string]any{"targets": out, "pagination": map[string]any{"total": len(out), "limit": 1000, "offset": 0}})
		}},
		{"GET", "/org/{orgId}/private-resources", "listSiteResources", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			out := []*PrivateResource{}
			for _, p := range s.Private {
				if p.Org == v["orgId"] {
					out = append(out, p)
				}
			}
			return ok(map[string]any{"siteResources": out, "pagination": map[string]any{"total": len(out), "pageSize": 1000, "page": 1}})
		}},
		{"GET", "/org/{orgId}/roles", "listRoles", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			out := []*Role{}
			for _, role := range s.RoleList {
				if role.Org == v["orgId"] {
					out = append(out, role)
				}
			}
			return ok(map[string]any{"roles": out, "pagination": map[string]any{"total": len(out), "limit": 1000, "offset": 0}})
		}},
		{"GET", "/org/{orgId}/health-checks", "listHealthChecks", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			out := []map[string]any{}
			for _, t := range s.Targets {
				if t.HCEnabled {
					out = append(out, map[string]any{"targetId": t.TargetID, "resourceId": t.ResourceID, "siteId": t.SiteID, "hcHealth": t.HealthStatus, "hcEnabled": true, "hcPath": t.HCPath})
				}
			}
			return ok(map[string]any{"healthChecks": out, "pagination": map[string]any{"total": len(out), "limit": 1000, "offset": 0}})
		}},
		{"GET", "/org/{orgId}/pick-site-defaults", "createSite", func(v map[string]string, _ *http.Request, _ Key, _ map[string]any) answer {
			n := s.ID()
			return ok(map[string]any{"exitNodeId": 1, "address": "100.89.128.1/24", "publicKey": "pk", "name": "exit", "listenPort": 51820, "endpoint": "pangolin.example.com",
				"subnet": fmt.Sprintf("100.89.128.%d/30", n%250), "newtId": fmt.Sprintf("newt%d", n), "newtSecret": fmt.Sprintf("secret%d", n), "clientAddress": fmt.Sprintf("100.89.128.%d", n%250)})
		}},
		{"GET", "/org/{orgId}/logs/action", "exportLogs", func(v map[string]string, r *http.Request, _ Key, _ map[string]any) answer {
			if s.Unlicensed["logs"] {
				return fail(403, "This feature requires an Enterprise license")
			}
			// As Pangolin: after timeStart (seconds), newest first, paged.
			start := time.Now().Add(-7 * 24 * time.Hour).Unix()
			if t, err := time.Parse(time.RFC3339, r.URL.Query().Get("timeStart")); err == nil {
				start = t.Unix()
			}
			end := time.Now().Unix() + 1
			if t, err := time.Parse(time.RFC3339, r.URL.Query().Get("timeEnd")); err == nil {
				end = t.Unix()
			}
			limit, offset := 1000, 0
			if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil {
				limit = n
			}
			if n, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil {
				offset = n
			}
			matched := []ActionLogEntry{}
			for _, e := range s.ActionLog {
				if e.OrgID == v["orgId"] && e.Timestamp > start && e.Timestamp < end {
					matched = append(matched, e)
				}
			}
			sort.Slice(matched, func(i, j int) bool { return matched[i].Timestamp > matched[j].Timestamp })
			page := []ActionLogEntry{}
			for i := offset; i < len(matched) && i < offset+limit; i++ {
				page = append(page, matched[i])
			}
			return ok(map[string]any{"log": page, "pagination": map[string]any{"total": len(matched), "limit": limit, "offset": offset}})
		}},
		{"PUT", "/org/{orgId}/event-streaming-destination", "createEventStreamingDestination", func(v map[string]string, _ *http.Request, _ Key, body map[string]any) answer {
			if s.Unlicensed["streaming"] {
				return fail(403, "Event streaming requires an Enterprise license")
			}
			if str(body, "type") == "" || str(body, "config") == "" {
				return fail(400, "type and config are required")
			}
			body["destinationId"] = len(s.Destinations) + 1
			s.Destinations = append(s.Destinations, body)
			return created(map[string]any{"destinationId": body["destinationId"]})
		}},
	}
}

func pemCert(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
