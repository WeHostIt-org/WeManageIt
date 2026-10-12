package pangolintest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// applyBlueprint applies a base64 JSON blueprint as Pangolin documents it:
// resources are matched by identifier (niceId), created or updated, and
// their targets replaced; undeclared resources are left alone; duplicate
// domains and proxy ports are refused before anything changes.
func (s *Server) applyBlueprint(org, encoded string) answer {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return fail(400, "blueprint must be base64 encoded")
	}
	var b map[string]map[string]map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		return fail(400, "blueprint must be a JSON object of sections")
	}
	keys := make([]string, 0, len(b["public-resources"]))
	for k := range b["public-resources"] {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	field := func(def map[string]any, name string) string {
		switch v := def[name].(type) {
		case string:
			return v
		case float64:
			return strconv.Itoa(int(v))
		}
		return ""
	}
	// Validate first: a domain or proxy port used by another resource.
	for _, key := range keys {
		def := b["public-resources"][key]
		for _, r := range s.Resources {
			if r.Org != org || r.NiceID == key {
				continue
			}
			if d := field(def, "full-domain"); d != "" && r.FullDomain != nil && *r.FullDomain == d {
				return fail(409, fmt.Sprintf("Validation error: full-domain %s of %s is already used by %s", d, key, r.NiceID))
			}
			if p := field(def, "proxy-port"); p != "" && r.ProxyPort != nil && strconv.Itoa(*r.ProxyPort) == p && r.Mode == field(def, "mode") {
				return fail(409, fmt.Sprintf("Validation error: proxy-port %s of %s is already used by %s", p, key, r.NiceID))
			}
		}
	}
	for _, key := range keys {
		def := b["public-resources"][key]
		var res *Resource
		for _, r := range s.Resources {
			if r.Org == org && r.NiceID == key {
				res = r
			}
		}
		if res == nil {
			res = &Resource{ResourceID: s.ID(), NiceID: key, Org: org, Enabled: true}
			s.Resources = append(s.Resources, res)
		}
		res.Name = field(def, "name")
		res.Mode = field(def, "mode")
		if res.Mode == "" {
			res.Mode = "http"
		}
		if d := field(def, "full-domain"); d != "" {
			res.FullDomain = ptr(d)
		}
		if p := field(def, "proxy-port"); p != "" {
			n, _ := strconv.Atoi(p)
			res.ProxyPort = ptr(n)
		}
		res.SSO = false
		if auth, ok := def["auth"].(map[string]any); ok {
			if sso, ok := auth["sso-enabled"].(bool); ok {
				res.SSO = sso
			}
		}
		kept := s.Targets[:0]
		for _, t := range s.Targets {
			if t.ResourceID != res.ResourceID {
				kept = append(kept, t)
			}
		}
		s.Targets = kept
		targets, _ := def["targets"].([]any)
		for _, t := range targets {
			tm, _ := t.(map[string]any)
			siteID := 0
			for _, site := range s.Sites {
				if site.Org == org && site.NiceID == field(tm, "site") {
					siteID = site.SiteID
				}
			}
			if siteID == 0 {
				return fail(400, fmt.Sprintf("Validation error: site %s of %s not found", field(tm, "site"), key))
			}
			port, _ := strconv.Atoi(field(tm, "port"))
			target := &Target{TargetID: s.ID(), ResourceID: res.ResourceID, SiteID: siteID, IP: field(tm, "hostname"), Port: port, Mode: res.Mode, Enabled: true, HealthStatus: "unknown"}
			if m := field(tm, "method"); m != "" {
				target.Method = ptr(m)
			}
			s.Targets = append(s.Targets, target)
		}
	}
	s.Blueprints = append(s.Blueprints, string(raw))
	return ok(map[string]any{"blueprintId": len(s.Blueprints), "succeeded": true, "message": "Blueprint applied: " + strings.Join(keys, ", ")})
}
