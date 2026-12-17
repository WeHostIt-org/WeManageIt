package remote

import (
	"context"
	"strings"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform/tenant"
)

// SearchType makes saved connections searchable (and so reachable from
// Ctrl+K). Servers' automatic connections are found as servers. The ACL
// keys are a first filter: administrators, the people a grant on the
// connection or a folder above it names, and the members of the groups
// it names (everyone for the Everyone group). Grants, folder moves and
// group changes re-index the type (Paths); Visible re-checks every hit
// with the launch rules, so a grant that went is never shown.
func (m *Module) SearchType() *search.Type {
	return &search.Type{Name: "remote-connection", Label: "Remote connections", Icon: "monitor-smartphone", Weight: 1.1,
		Paths: []string{"/api/remote", "/api/iam/groups"},
		Fields: []search.Field{{Name: "protocol", Kind: "enum", Facet: true, Label: "Protocol"},
			{Name: "server", Kind: "ref", Ref: "server", Facet: true, Label: "Server"}, {Name: "host", Kind: "keyword", Label: "Host"}},
		Load: m.searchDocs, Visible: m.searchVisible}
}

// searchPrincipals is the principals a grant on each connection names: on
// the connection, on its folder or on a folder above it (in the
// connection's tenant).
const searchPrincipals = `WITH RECURSIVE up(conn,folder,depth) AS (
 SELECT c.id,c.folder_id,0 FROM remote_connections c WHERE c.folder_id IS NOT NULL AND ($1::text[] IS NULL OR c.id::text=ANY($1))
 UNION ALL SELECT up.conn,f.parent_id,up.depth+1 FROM up JOIN remote_connection_folders f ON f.id=up.folder WHERE f.parent_id IS NOT NULL AND up.depth<64)
SELECT c.id::text,c.name,c.protocol,c.environment_id,c.host,c.tags,c.description,c.tenant_id,
 COALESCE((SELECT array_agg(DISTINCT a.principal) FROM remote_connection_access a WHERE a.tenant_id=c.tenant_id AND a.access='connect'
  AND (a.scope='connection' AND a.scope_id=c.id::text OR a.scope='folder' AND a.scope_id IN (SELECT up.folder::text FROM up WHERE up.conn=c.id))),'{}')
 FROM remote_connections c WHERE $1::text[] IS NULL OR c.id::text=ANY($1)`

func (m *Module) searchDocs(ctx context.Context, ids []string) ([]search.Doc, error) {
	var filter any
	if ids != nil {
		filter = ids
	}
	rows, err := m.DB.Query(ctx, searchPrincipals, filter)
	if err != nil {
		return nil, err
	}
	type row struct {
		id, name, protocol, env, host, desc string
		tags, principals                    []string
		tenant                              int64
	}
	var list []row
	groups := map[string]bool{}
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.id, &r.name, &r.protocol, &r.env, &r.host, &r.tags, &r.desc, &r.tenant, &r.principals); err != nil {
			rows.Close()
			return nil, err
		}
		for _, p := range r.principals {
			if g, ok := strings.CutPrefix(p, "group:"); ok {
				groups[g] = true
			}
		}
		list = append(list, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	members := m.groupMembers(ctx, groups)
	out := []search.Doc{}
	for _, r := range list {
		acl := []string{"role/admin"}
		seen := map[string]bool{}
		add := func(key string) {
			if !seen[key] {
				seen[key] = true
				acl = append(acl, key)
			}
		}
		for _, p := range r.principals {
			if u, ok := strings.CutPrefix(p, "user:"); ok {
				add("user/" + u)
			} else if g, ok := strings.CutPrefix(p, "group:"); ok {
				for _, key := range members[g] {
					add(key)
				}
			}
		}
		facets := map[string]any{"protocol": r.protocol, "server": r.env}
		if r.host != "" {
			facets["host"] = r.host
		}
		if len(r.tags) > 0 {
			facets["tag"] = r.tags
		}
		d := search.Doc{Type: "remote-connection", ID: r.id, Name: r.name, Keywords: append([]string{r.protocol, r.host}, r.tags...), Body: r.desc, Facets: facets,
			ACLAny: acl, MinRole: "viewer", Refs: []string{"server/" + r.env}, Link: "#Remote%20connections?connection=" + r.id}
		if r.tenant != int64(tenant.Platform) {
			d.Tenant = r.tenant
		}
		out = append(out, d)
	}
	return out, nil
}

// groupMembers are the ACL keys of each group's members: user/<id>, or
// role/viewer (everyone) for the Everyone group.
func (m *Module) groupMembers(ctx context.Context, groups map[string]bool) map[string][]string {
	out := map[string][]string{}
	if len(groups) == 0 {
		return out
	}
	ids := make([]string, 0, len(groups))
	for g := range groups {
		ids = append(ids, g)
	}
	rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.everyone,COALESCE(array_agg(x.user_id::text) FILTER (WHERE x.user_id IS NOT NULL),'{}')
 FROM iam_groups g LEFT JOIN iam_group_members x ON x.group_id=g.id WHERE g.id::text=ANY($1) GROUP BY g.id,g.everyone`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var everyone bool
		var users []string
		if rows.Scan(&id, &everyone, &users) != nil {
			continue
		}
		if everyone {
			out[id] = []string{"role/viewer"}
			continue
		}
		for _, u := range users {
			out[id] = append(out[id], "user/"+u)
		}
	}
	return out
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
