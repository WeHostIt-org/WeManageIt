package api

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// scopeGroups maps a route's first path segment (after /api/) to its
// scope group when they differ: the one place groups are decided.
var scopeGroups = map[string]string{
	"oncall": "incidents", "incident-rules": "incidents", "incident-integrations": "incidents", "incident-assets": "incidents",
	"incident-providers": "incidents", "incident-pages": "incidents", "escalation-policies": "incidents", "action-items": "incidents",
	"alerters": "alerts", "alert-deliveries": "alerts", "notifications": "alerts",
	"flow-runs": "flows", "stack-values": "stacks", "agent-keys": "agents", "kubeconfig": "kubernetes",
	"backup-policies": "backups", "backup-snapshots": "backups", "backup-repositories": "backups", "backup-restores": "backups",
	"backup-servers": "backups",
	"image-updates":  "updates", "update-bot": "updates", "supply-chain": "vulnerabilities", "ipam": "inventory", "devices": "hosts", "host-updates": "hosts", "host-update-runs": "hosts", "worker-groups": "workers",
	"proxmox-update-plans": "proxmox", "proxmox-updates": "proxmox", "shared-values": "configuration",
}

// meGroups are /api/me/... routes that belong to a feature's group.
var meGroups = map[string]string{"contact-methods": "incidents", "notification-rules": "incidents", "oncall": "incidents"}

// finerScopes are routes with their own verb, so a key can be given less
// than its group's write.
var finerScopes = map[string]string{
	"POST /api/incidents/{id}/acknowledge":                   "incidents:acknowledge",
	"POST /api/incidents/{id}/investigate":                   "incidents:acknowledge",
	"POST /api/incidents/{id}/mitigate":                      "incidents:acknowledge",
	"POST /api/incidents/{id}/resolve":                       "incidents:resolve",
	"POST /api/incidents/{id}/reopen":                        "incidents:resolve",
	"POST /api/incidents/{id}/notes":                         "incidents:note",
	"PATCH /api/incidents/{id}/notes/{event}":                "incidents:note",
	"PATCH /api/incidents/{id}":                              "incidents:triage",
	"POST /api/incidents/{id}/signals":                       "incidents:triage",
	"POST /api/incidents/{id}/responders":                    "incidents:triage",
	"POST /api/incidents/{id}/proposals":                     "incidents:propose",
	"POST /api/incidents/{id}/proposals/{proposal}/withdraw": "incidents:propose",
}

// ExplicitScopes are allowed only by their exact scope, never by a
// group's write or a wildcard.
var ExplicitScopes = []string{"incidents:resolve"}

var segment = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// ScopeOf is a route's scope, <group>:<verb>.
func ScopeOf(method, path string) string {
	if s, ok := finerScopes[method+" "+path]; ok {
		return s
	}
	parts := strings.Split(strings.TrimPrefix(path, "/api/"), "/")
	group := parts[0]
	if group == "me" && len(parts) > 1 {
		if g, ok := meGroups[parts[1]]; ok {
			group = g
		} else {
			group = "account"
		}
	}
	if g, ok := scopeGroups[group]; ok {
		group = g
	}
	verb := "write"
	if method == http.MethodGet || method == http.MethodHead {
		verb = "read"
	}
	return group + ":" + verb
}

// ScopeInfo is one scope keys can be given.
type ScopeInfo struct {
	Scope    string `json:"scope"`
	Routes   int    `json:"routes"`
	Explicit bool   `json:"explicit,omitempty"`
}

// Scopes lists every scope the catalog uses, for forms and the CLI.
func Scopes() []ScopeInfo { return scopes(catalog) }

func scopes(routes []route) []ScopeInfo {
	counts := map[string]int{}
	for _, r := range routes {
		if strings.HasPrefix(r.path, "/api/") {
			counts[ScopeOf(r.method, r.path)]++
		}
	}
	out := []ScopeInfo{}
	for s, n := range counts {
		out = append(out, ScopeInfo{Scope: s, Routes: n, Explicit: contains(ExplicitScopes, s)})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Scope < out[b].Scope })
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ValidScope reports whether a key may be given an entry: a scope the
// catalog uses, group:*, *:read, *:write or a finer verb.
func ValidScope(entry string) bool { return validScope(entry, Scopes()) }

func validScope(entry string, known []ScopeInfo) bool {
	group, verb, ok := strings.Cut(entry, ":")
	if !ok || (!segment.MatchString(group) && group != "*") || (!segment.MatchString(verb) && verb != "*") {
		return false
	}
	if group == "*" {
		return verb == "read" || verb == "write" || verb == "*"
	}
	for _, s := range known {
		g, v, _ := strings.Cut(s.Scope, ":")
		if g == group && (verb == "*" || v == verb || verb == "read" || verb == "write") {
			return true
		}
	}
	return false
}
