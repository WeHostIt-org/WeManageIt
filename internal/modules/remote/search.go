package remote

import (
	"context"
	"strings"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform/tenant"
)

// SearchType makes saved connections searchable (and so reachable from
// Ctrl+K). Servers' automatic connections are found as servers. The ACL
// keys are a first filter: administrators, and the people a grant names
// directly; Visible re-checks every hit with the launch rules, so group
// grants are found too and a grant that went is never shown.
func (m *Module) SearchType() *search.Type {
	return &search.Type{Name: "remote-connection", Label: "Remote connections", Icon: "monitor-smartphone", Weight: 1.1,
		Paths: []string{"/api/remote"},
		Fields: []search.Field{{Name: "protocol", Kind: "enum", Facet: true, Label: "Protocol"},
			{Name: "server", Kind: "ref", Ref: "server", Facet: true, Label: "Server"}, {Name: "host", Kind: "keyword", Label: "Host"}},
		Load: m.searchDocs, Visible: m.searchVisible}
}

func (m *Module) searchDocs(ctx context.Context, ids []string) ([]search.Doc, error) {
	var filter any
	if ids != nil {
		filter = ids
	}
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.name,c.protocol,c.environment_id,c.host,c.tags,c.description,c.tenant_id,
 COALESCE((SELECT array_agg(DISTINCT a.principal) FROM remote_connection_access a WHERE a.tenant_id=c.tenant_id AND a.principal LIKE 'user:%'
  AND (a.scope='connection' AND a.scope_id=c.id::text OR a.scope='folder' AND a.scope_id=c.folder_id::text)),'{}')
 FROM remote_connections c WHERE $1::text[] IS NULL OR c.id::text=ANY($1)`, filter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []search.Doc{}
	for rows.Next() {
		var id, name, protocol, env, host, desc string
		var tags, users []string
		var t int64
		if err = rows.Scan(&id, &name, &protocol, &env, &host, &tags, &desc, &t, &users); err != nil {
			return nil, err
		}
		acl := []string{"role/admin"}
		for _, u := range users {
			acl = append(acl, "user/"+strings.TrimPrefix(u, "user:"))
		}
		facets := map[string]any{"protocol": protocol, "server": env}
		if host != "" {
			facets["host"] = host
		}
		if len(tags) > 0 {
			facets["tag"] = tags
		}
		d := search.Doc{Type: "remote-connection", ID: id, Name: name, Keywords: append([]string{protocol, host}, tags...), Body: desc, Facets: facets,
			ACLAny: acl, MinRole: "viewer", Refs: []string{"server/" + env}, Link: "#Remote%20connections?connection=" + id}
		if t != int64(tenant.Platform) {
			d.Tenant = t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// searchVisible keeps the hits the person may launch.
func (m *Module) searchVisible(ctx context.Context, sc *search.Scope, ids []string) map[string]bool {
	out := map[string]bool{}
	if sc.All {
		for _, id := range ids {
			out[id] = true
		}
		return out
	}
	folders, err := m.folders(ctx)
	if err != nil {
		return out
	}
	grants, err := m.grants(ctx, sc.User)
	if err != nil {
		return out
	}
	for _, id := range ids {
		c, err := m.one(ctx, id)
		if err == nil && m.mayConnect(ctx, sc.User, c, grants, folders) {
			out[id] = true
		}
	}
	return out
}
