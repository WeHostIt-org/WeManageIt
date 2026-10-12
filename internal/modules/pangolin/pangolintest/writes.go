package pangolintest

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func str(body map[string]any, key string) string {
	s, _ := body[key].(string)
	return s
}

func num(body map[string]any, key string) (int, bool) {
	f, ok := body[key].(float64)
	return int(f), ok
}

// writeRoutes change resources, targets and access as Pangolin does,
// validating bodies against the published schema's required fields.
func (s *Server) writeRoutes() []route {
	return []route{
		{"PUT", "/org/{orgId}/public-resource", "createResource", func(v map[string]string, _ *http.Request, _ Key, body map[string]any) answer {
			name := str(body, "name")
			if name == "" || len(name) > 255 {
				return fail(400, "name: Required")
			}
			mode := str(body, "mode")
			if s.Legacy && mode != "" {
				return fail(400, "Unrecognized key(s) in object: 'mode'")
			}
			if mode == "" {
				if h, _ := body["http"].(bool); h {
					mode = "http"
				} else {
					mode = str(body, "protocol")
				}
			}
			res := &Resource{ResourceID: s.ID(), Name: name, Mode: mode, Enabled: true, SSO: mode == "http", Org: v["orgId"], SSL: mode == "http"}
			res.NiceID = strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-" + strconv.Itoa(res.ResourceID)
			if mode == "http" {
				domainID := str(body, "domainId")
				var domain *Domain
				for _, d := range s.Domains {
					if d.DomainID == domainID && d.Org == v["orgId"] {
						domain = d
					}
				}
				if domain == nil {
					return fail(404, "Domain not found")
				}
				full := domain.BaseDomain
				if sub := str(body, "subdomain"); sub != "" {
					full = sub + "." + full
					res.Subdomain = ptr(sub)
				}
				for _, other := range s.Resources {
					if other.FullDomain != nil && *other.FullDomain == full {
						return fail(409, "Resource with that domain already exists")
					}
				}
				res.FullDomain, res.DomainID = ptr(full), ptr(domainID)
			} else {
				port, ok := num(body, "proxyPort")
				if !ok || port < 1 || port > 65535 {
					return fail(400, "proxyPort: Required")
				}
				for _, other := range s.Resources {
					if other.Mode == mode && other.ProxyPort != nil && *other.ProxyPort == port {
						return fail(409, "Resource with that protocol and port already exists")
					}
				}
				res.ProxyPort = ptr(port)
			}
			s.Resources = append(s.Resources, res)
			out := map[string]any{"resourceId": res.ResourceID, "niceId": res.NiceID, "name": res.Name, "fullDomain": res.FullDomain, "domainId": res.DomainID}
			return created(out)
		}},
		{"POST", "/public-resource/{resourceId}", "updateResource", func(v map[string]string, _ *http.Request, key Key, body map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			if name := str(body, "name"); name != "" {
				res.Name = name
			}
			if b, ok := body["sso"].(bool); ok {
				res.SSO = b
			}
			if b, ok := body["blockAccess"].(bool); ok {
				res.BlockAccess = b
			}
			if b, ok := body["enabled"].(bool); ok {
				res.Enabled = b
			}
			if p, ok := num(body, "proxyPort"); ok {
				res.ProxyPort = ptr(p)
			}
			return ok(res)
		}},
		{"DELETE", "/public-resource/{resourceId}", "deleteResource", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			kept := s.Resources[:0]
			for _, r := range s.Resources {
				if r != res {
					kept = append(kept, r)
				}
			}
			s.Resources = kept
			targets := s.Targets[:0]
			for _, t := range s.Targets {
				if t.ResourceID != res.ResourceID {
					targets = append(targets, t)
				}
			}
			s.Targets = targets
			return ok(nil)
		}},
		{"PUT", "/public-resource/{resourceId}/target", "createTarget", func(v map[string]string, _ *http.Request, key Key, body map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			site, _ := num(body, "siteId")
			port, _ := num(body, "port")
			ip := str(body, "ip")
			if s.Legacy && str(body, "mode") != "" {
				return fail(400, "Unrecognized key(s) in object: 'mode'")
			}
			if site <= 0 || ip == "" || port < 1 || port > 65535 {
				return fail(400, "siteId, ip and port are required")
			}
			found := false
			for _, si := range s.Sites {
				found = found || (si.SiteID == site && si.Org == res.Org)
			}
			if !found {
				return fail(404, "Site not found")
			}
			t := &Target{TargetID: s.ID(), ResourceID: res.ResourceID, SiteID: site, IP: ip, Port: port, Mode: res.Mode, Enabled: true, HealthStatus: "unknown"}
			if m := str(body, "method"); m != "" {
				t.Method = ptr(m)
			}
			if b, ok := body["enabled"].(bool); ok {
				t.Enabled = b
			}
			s.Targets = append(s.Targets, t)
			return created(t)
		}},
		{"POST", "/target/{targetId}", "updateTarget", func(v map[string]string, _ *http.Request, key Key, body map[string]any) answer {
			for _, t := range s.Targets {
				if t.TargetID == atoi(v["targetId"]) {
					if _, bad := s.resource(strconv.Itoa(t.ResourceID), key); bad != nil {
						return *bad
					}
					if ip := str(body, "ip"); ip != "" {
						t.IP = ip
					}
					if p, ok := num(body, "port"); ok {
						t.Port = p
					}
					if si, ok := num(body, "siteId"); ok {
						t.SiteID = si
					}
					if m := str(body, "method"); m != "" {
						t.Method = ptr(m)
					}
					if b, ok := body["enabled"].(bool); ok {
						t.Enabled = b
					}
					return ok(t)
				}
			}
			return fail(404, "Target not found")
		}},
		{"DELETE", "/target/{targetId}", "deleteTarget", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			for i, t := range s.Targets {
				if t.TargetID == atoi(v["targetId"]) {
					if _, bad := s.resource(strconv.Itoa(t.ResourceID), key); bad != nil {
						return *bad
					}
					s.Targets = append(s.Targets[:i], s.Targets[i+1:]...)
					return ok(nil)
				}
			}
			return fail(404, "Target not found")
		}},
		{"GET", "/public-resource/{resourceId}/roles", "listResourceRoles", func(v map[string]string, _ *http.Request, key Key, _ map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			out := []map[string]any{}
			for _, id := range res.Roles {
				for _, role := range s.RoleList {
					if role.RoleID == id {
						out = append(out, map[string]any{"roleId": role.RoleID, "name": role.Name, "isAdmin": role.IsAdmin})
					}
				}
			}
			return ok(map[string]any{"roles": out})
		}},
		{"POST", "/public-resource/{resourceId}/roles", "setResourceRoles", func(v map[string]string, _ *http.Request, key Key, body map[string]any) answer {
			res, bad := s.resource(v["resourceId"], key)
			if bad != nil {
				return *bad
			}
			raw, has := body["roleIds"].([]any)
			if !has {
				return fail(400, "roleIds: Required")
			}
			res.Roles = []int{}
			for _, x := range raw {
				id := int(x.(float64))
				known := false
				for _, role := range s.RoleList {
					if role.RoleID == id {
						if role.IsAdmin {
							return fail(400, "Admin role cannot be assigned to resources")
						}
						known = true
					}
				}
				if !known {
					return fail(404, fmt.Sprintf("Role %d not found", id))
				}
				res.Roles = append(res.Roles, id)
			}
			return ok(nil)
		}},
	}
}
