package search

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/tenancy/workload"
)

// sqlType builds a type whose documents come from one query. The query
// returns id,name,keywords,body,tags,refs,facets(jsonb) and takes the id
// filter as $1 (NULL for all).
type sqlSpec struct {
	name, label, icon, table string
	fields                   []Field
	weight                   float64
	paths                    []string
	query                    string
	acl                      func(id string, refs []string, facets map[string]any) (any, all []string)
	minRole                  string
	grantable                bool
}

func (m *Module) sqlType(s sqlSpec) *Type {
	m.sqlTables[s.name] = s.table
	return &Type{Name: s.name, Label: s.label, Icon: s.icon, Fields: s.fields, Weight: s.weight, Paths: s.paths,
		Load: func(ctx context.Context, ids []string) ([]Doc, error) {
			if s.table != "" && !hasTable(ctx, m.DB, s.table) {
				return nil, nil
			}
			var filter any
			if ids != nil {
				filter = ids
			}
			rows, err := m.DB.Query(ctx, s.query, filter)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []Doc
			for rows.Next() {
				var d Doc
				var tags []string
				if err := rows.Scan(&d.ID, &d.Name, &d.Keywords, &d.Body, &tags, &d.Refs, &d.Facets); err != nil {
					return nil, err
				}
				d.Type = s.name
				if d.Facets == nil {
					d.Facets = map[string]any{}
				}
				if len(tags) > 0 {
					d.Facets["tag"] = tags
					d.Keywords = append(d.Keywords, tags...)
				}
				d.ACLAny, d.ACLAll = s.acl(d.ID, d.Refs, d.Facets)
				d.MinRole, d.Grantable = s.minRole, s.grantable
				out = append(out, d)
			}
			if err := rows.Err(); err != nil {
				return nil, err
			}
			rows.Close()
			return out, m.ownTenants(ctx, s.table, out)
		}}
}

// ownTenants sets each document's Tenant from the tenant_id of its row in
// table (the row the document is read from), so a document is a tenant's
// exactly when its source row is. A table without tenant_id (people,
// plugins: platform-global) leaves every document the platform's.
func (m *Module) ownTenants(ctx context.Context, table string, docs []Doc) error {
	if table == "" || len(docs) == 0 || !m.hasTenantColumn(ctx, table) {
		return nil
	}
	ids := make([]string, len(docs))
	for i, d := range docs {
		ids[i] = d.ID
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,tenant_id FROM `+pgx.Identifier{table}.Sanitize()+` WHERE tenant_id<>1 AND id::text=ANY($1)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	by := map[string]int64{}
	for rows.Next() {
		var id string
		var t int64
		if err := rows.Scan(&id, &t); err != nil {
			return err
		}
		by[id] = t
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range docs {
		docs[i].Tenant = by[docs[i].ID]
	}
	return nil
}

// hasTenantColumn reports whether table has the tenancy column (a bigint
// tenant_id); aci_connections' text tenant_id is the Azure tenant, not one.
func (m *Module) hasTenantColumn(ctx context.Context, table string) bool {
	if v, ok := m.tenantCols.Load(table); ok {
		return v.(bool)
	}
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='tenant_id' AND data_type='bigint')`, table).Scan(&ok)
	if ok {
		// Only a column that exists is remembered: one added later (by
		// adoption on another Core) is seen on the next load.
		m.tenantCols.Store(table, true)
	}
	return ok
}

// own is the ACL of a resource-mode permission kind.
func own(kind string) func(string, []string, map[string]any) ([]string, []string) {
	return func(id string, _ []string, _ map[string]any) ([]string, []string) {
		return []string{kind + "/" + id}, nil
	}
}

func onlyAdmin(string, []string, map[string]any) ([]string, []string) {
	return []string{"role/admin"}, nil
}

// tagsOf reads a catalog kind's tags from resource_metadata.
func tagsOf(kind, id string) string {
	return `COALESCE((SELECT md.tags FROM resource_metadata md WHERE md.kind='` + kind + `' AND md.id=` + id + `),'{}')`
}

func descOf(kind, id, fallback string) string {
	return `COALESCE((SELECT NULLIF(md.description,'') FROM resource_metadata md WHERE md.kind='` + kind + `' AND md.id=` + id + `),` + fallback + `)`
}

var serverRef = Field{Name: "server", Kind: "ref", Ref: "server", Facet: true, Label: "Server"}
var workspaceRef = Field{Name: "workspace", Kind: "ref", Ref: "workspace", Facet: true, Label: "Workspace"}

// coreTypes registers the types Core itself holds.
func (m *Module) coreTypes() {
	add := func(t *Type) { m.types.add(t) }
	add(m.sqlType(sqlSpec{name: "server", label: "Servers", icon: "server", table: "environments", weight: 1.5, paths: []string{"/api/environments", "/api/resources", "/api/agents"},
		fields: []Field{{Name: "kind", Kind: "enum", Facet: true, Label: "Kind"}},
		query: `SELECT e.id::text,e.name,ARRAY[CASE WHEN e.kind='kubernetes' THEN 'kubernetes' WHEN e.endpoint LIKE 'agent://%' THEN 'agent' ELSE 'docker' END],
 '',e.tags,'{}'::text[],jsonb_build_object('kind',CASE WHEN e.kind='kubernetes' THEN 'kubernetes' WHEN e.endpoint LIKE 'agent://%' THEN 'agent' ELSE 'docker' END)
 FROM environments e WHERE $1::text[] IS NULL OR e.id::text=ANY($1)`,
		acl: own("server"), minRole: "viewer"}))
	add(m.sqlType(sqlSpec{name: "stack", label: "Compose stacks", icon: "layers", table: "stacks", weight: 1.3, paths: []string{"/api/stacks", "/api/resources"},
		fields: []Field{serverRef},
		query: `SELECT s.id::text,s.name,'{}'::text[],` + descOf("stack", "s.id::text", "''") + `,` + tagsOf("stack", "s.id::text") + `,ARRAY['server/'||s.environment_id::text],
 jsonb_build_object('server',s.environment_id::text,'environmentId',s.environment_id::text) FROM stacks s WHERE $1::text[] IS NULL OR s.id::text=ANY($1)`,
		acl: own("stack"), minRole: "admin", grantable: true}))
	catalog := []struct {
		name, label, icon, kind, table, perm, query string
		paths                                       []string
	}{
		{"repository", "Git repositories", "git-branch", "repository", "git_repositories", "repository",
			`SELECT r.id::text,r.name,ARRAY[r.url],` + descOf("repository", "r.id::text", "''") + `,` + tagsOf("repository", "r.id::text") + `,'{}'::text[],'{}'::jsonb FROM git_repositories r WHERE $1::text[] IS NULL OR r.id::text=ANY($1)`,
			[]string{"/api/git", "/api/resources"}},
		{"checkout", "Checkouts", "folder-git", "checkout", "checkouts", "checkout",
			`SELECT c.id::text,c.name,'{}'::text[],` + descOf("checkout", "c.id::text", "''") + `,` + tagsOf("checkout", "c.id::text") + `,CASE WHEN c.environment_id IS NULL THEN '{}'::text[] ELSE ARRAY['server/'||c.environment_id::text] END,
 jsonb_strip_nulls(jsonb_build_object('server',c.environment_id::text)) FROM checkouts c WHERE $1::text[] IS NULL OR c.id::text=ANY($1)`,
			[]string{"/api/checkouts", "/api/resources"}},
		{"build", "Image builds", "hammer", "build", "builds", "build",
			`SELECT b.id::text,b.name,'{}'::text[],` + descOf("build", "b.id::text", "''") + `,` + tagsOf("build", "b.id::text") + `,'{}'::text[],'{}'::jsonb FROM builds b WHERE $1::text[] IS NULL OR b.id::text=ANY($1)`,
			[]string{"/api/builds", "/api/resources"}},
		{"builder", "Build runners", "factory", "builder", "builders", "",
			`SELECT b.id::text,b.name,ARRAY[b.kind],` + descOf("builder", "b.id::text", "''") + `,` + tagsOf("builder", "b.id::text") + `,'{}'::text[],'{}'::jsonb FROM builders b WHERE $1::text[] IS NULL OR b.id::text=ANY($1)`,
			[]string{"/api/builders", "/api/resources"}},
		{"sync", "Resource syncs", "refresh-cw", "sync", "gitops_syncs", "",
			`SELECT g.id::text,g.name,ARRAY[g.path],` + descOf("sync", "g.id::text", "''") + `,` + tagsOf("sync", "g.id::text") + `,'{}'::text[],'{}'::jsonb FROM gitops_syncs g WHERE $1::text[] IS NULL OR g.id::text=ANY($1)`,
			[]string{"/api/gitops", "/api/resources"}},
		{"registry", "Registries", "package", "registry", "registries", "registry",
			`SELECT g.id::text,g.name,ARRAY[g.address],` + descOf("registry", "g.id::text", "''") + `,` + tagsOf("registry", "g.id::text") + `,'{}'::text[],'{}'::jsonb FROM registries g WHERE $1::text[] IS NULL OR g.id::text=ANY($1)`,
			[]string{"/api/registries", "/api/resources"}},
		{"webhook", "Git webhooks", "webhook", "webhook", "webhook_triggers", "",
			`SELECT w.id::text,w.name,ARRAY[w.action],` + descOf("webhook", "w.id::text", "''") + `,` + tagsOf("webhook", "w.id::text") + `,'{}'::text[],'{}'::jsonb FROM webhook_triggers w WHERE $1::text[] IS NULL OR w.id::text=ANY($1)`,
			[]string{"/api/webhooks", "/api/resources"}},
		{"route", "HTTP routes", "route", "", "http_routes", "",
			`SELECT h.id::text,h.name,ARRAY[h.method,h.path],h.description,'{}'::text[],ARRAY['workspace/'||h.workspace_id::text],jsonb_build_object('workspace',h.workspace_id::text) FROM http_routes h WHERE $1::text[] IS NULL OR h.id::text=ANY($1)`,
			[]string{"/api/http-routes"}},
		{"swarm", "Docker Swarms", "network", "", "swarms", "swarm",
			`SELECT s.id::text,s.name,'{}'::text[],s.description,'{}'::text[],'{}'::text[],'{}'::jsonb FROM swarms s WHERE $1::text[] IS NULL OR s.id::text=ANY($1)`,
			[]string{"/api/swarms"}},
	}
	for _, c := range catalog {
		spec := sqlSpec{name: c.name, label: c.label, icon: c.icon, table: c.table, paths: c.paths, query: c.query, acl: onlyAdmin, minRole: "admin"}
		if c.perm != "" {
			spec.acl, spec.grantable = own(c.perm), true
		}
		if c.name == "swarm" {
			spec.minRole, spec.grantable = "viewer", false
		}
		if c.name == "checkout" {
			spec.fields = []Field{serverRef}
		}
		if c.name == "route" {
			spec.fields = []Field{workspaceRef, {Name: "method", Kind: "enum", Facet: true}}
		}
		add(m.sqlType(spec))
	}
	// Workspace items: visible as workspaces.ItemLevel decides.
	items := []struct{ kind, label, icon, table, extra string }{
		{"action", "Actions", "zap", "actions", "''"},
		{"flow", "Flows", "workflow", "flows", "''"},
		{"app", "Apps", "app-window", "apps", "''"},
		{"procedure", "Procedures", "list-checks", "procedures", "''"},
		{"schedule", "Schedules", "calendar-clock", "schedules", "i.expression"},
		{"resource", "Connection resources", "plug", "connection_resources", "i.type"},
		{"pipeline", "Pipelines", "git-merge", "pipelines", "''"},
	}
	for _, it := range items {
		kind := it.kind
		// Hits are re-checked with workspaces.ItemLevel, so an item moved
		// to another workspace or a restricted folder drops out at once,
		// before the index catches up.
		visible := func(ctx context.Context, s *Scope, ids []string) map[string]bool {
			out := map[string]bool{}
			for _, id := range ids {
				if level, found := workspaces.ItemLevel(ctx, m.DB, s.User, kind, id); found && level > 0 {
					out[id] = true
				}
			}
			return out
		}
		desc := "''"
		if it.kind != "schedule" {
			desc = "COALESCE(i.description,'')"
		}
		t := m.sqlType(sqlSpec{name: it.kind, label: it.label, icon: it.icon, table: it.table, weight: 1,
			paths:  []string{"/api/" + it.table, "/api/workspaces", "/api/resources", "/api/" + it.kind + "s"},
			fields: []Field{workspaceRef, {Name: "folder", Kind: "keyword", Facet: true, Label: "Folder"}},
			query: `SELECT i.id::text,i.name,ARRAY[COALESCE(NULLIF(` + it.extra + `,''),'')]::text[],` + desc + `,` + tagsOf(it.kind, "i.id::text") + `,ARRAY['workspace/'||i.workspace_id::text],
 jsonb_strip_nulls(jsonb_build_object('workspace',i.workspace_id::text,'folder',(SELECT f.name FROM workspace_folders f WHERE f.id=i.folder_id)))
 FROM ` + it.table + ` i WHERE $1::text[] IS NULL OR i.id::text=ANY($1)`,
			acl: func(kind string) func(string, []string, map[string]any) ([]string, []string) {
				return func(id string, _ []string, _ map[string]any) ([]string, []string) {
					return []string{"item/" + kind + "/" + id}, nil
				}
			}(it.kind), minRole: "viewer"})
		t.Visible = visible
		add(t)
	}
	add(m.sqlType(sqlSpec{name: "workspace", label: "Workspaces", icon: "briefcase", table: "workspaces", weight: 1.2, paths: []string{"/api/workspaces"},
		query: `SELECT w.id::text,w.name,'{}'::text[],w.description,'{}'::text[],'{}'::text[],'{}'::jsonb FROM workspaces w WHERE $1::text[] IS NULL OR w.id::text=ANY($1)`,
		acl:   own("workspace"), minRole: "viewer"}))
	add(m.sqlType(sqlSpec{name: "website", label: "Websites", icon: "globe", table: "website_sites", weight: 1.3, paths: []string{"/api/websites"},
		fields: []Field{{Name: "domain", Kind: "keyword", Label: "Domain"}},
		query: `SELECT s.id::text,s.name,s.domains,'',ARRAY[]::text[],CASE WHEN s.environment_id IS NULL THEN '{}'::text[] ELSE ARRAY['server/'||s.environment_id::text] END,
 jsonb_build_object('domain',to_jsonb(s.domains)) FROM website_sites s WHERE $1::text[] IS NULL OR s.id::text=ANY($1)`,
		acl: func(id string, _ []string, _ map[string]any) ([]string, []string) { return []string{"site/" + id}, nil }, minRole: "viewer"}))
	add(m.sqlType(sqlSpec{name: "backup-policy", label: "Backup policies", icon: "archive", table: "backup_policies", paths: []string{"/api/backup-policies"},
		fields: []Field{serverRef, {Name: "enabled", Kind: "enum", Facet: true}},
		query: `SELECT p.id::text,p.name,'{}'::text[],'','{}'::text[],ARRAY['server/'||p.environment_id::text],
 jsonb_build_object('server',p.environment_id::text,'enabled',CASE WHEN p.enabled THEN 'yes' ELSE 'no' END) FROM backup_policies p WHERE $1::text[] IS NULL OR p.id::text=ANY($1)`,
		acl: own("backup-policy"), minRole: "admin", grantable: true}))
	add(m.sqlType(sqlSpec{name: "monitor", label: "Uptime monitors", icon: "activity", table: "uptime_monitors", weight: 1.1, paths: []string{"/api/uptime/monitors", "/api/uptime"},
		fields: []Field{{Name: "kind", Kind: "enum", Facet: true}, {Name: "active", Kind: "enum", Facet: true}, {Name: "state", Kind: "enum", Facet: true}},
		// Only the monitor's address is a keyword; its spec may hold more.
		query: `SELECT m.id::text,m.name,ARRAY[COALESCE(m.spec->>'url',m.spec->>'hostname','')],m.description,'{}'::text[],'{}'::text[],
 jsonb_strip_nulls(jsonb_build_object('kind',m.type,'active',CASE WHEN m.active THEN 'yes' ELSE 'no' END,'state',(SELECT NULLIF(st.status,'unknown') FROM uptime_state st WHERE st.monitor_id=m.id)))
 FROM uptime_monitors m WHERE m.tenant_id=1 AND ($1::text[] IS NULL OR m.id::text=ANY($1))`,
		acl: own("uptime-monitor"), minRole: "viewer"}))
	add(m.sqlType(sqlSpec{name: "status-page", label: "Status pages", icon: "panels-top-left", table: "uptime_pages", paths: []string{"/api/uptime/pages"},
		query: `SELECT p.id::text,p.name,ARRAY[p.slug],p.title,'{}'::text[],'{}'::text[],'{}'::jsonb FROM uptime_pages p WHERE p.tenant_id=1 AND ($1::text[] IS NULL OR p.id::text=ANY($1))`,
		acl:   own("status-page"), minRole: "viewer"}))
	add(m.sqlType(sqlSpec{name: "user", label: "People", icon: "user", paths: []string{"/api/users", "/api/me", "/api/auth", "/api/iam"},
		fields: []Field{{Name: "role", Kind: "enum", Facet: true}, {Name: "status", Kind: "enum", Facet: true}},
		// Everyone finds themselves; administrators find everyone.
		query: `SELECT u.id::text,u.username,ARRAY[COALESCE(u.display_name,''),COALESCE(u.email,'')],'','{}'::text[],'{}'::text[],
 jsonb_build_object('role',u.role,'status',u.status) FROM users u WHERE u.status<>'deleted' AND ($1::text[] IS NULL OR u.id::text=ANY($1))`,
		acl: func(id string, _ []string, _ map[string]any) ([]string, []string) {
			return []string{"role/admin", "user/" + id}, nil
		}, minRole: "viewer"}))
	add(m.sqlType(sqlSpec{name: "group", label: "Groups", icon: "users", table: "iam_groups", paths: []string{"/api/iam"},
		query: `SELECT g.id::text,g.name,'{}'::text[],g.description,'{}'::text[],'{}'::text[],'{}'::jsonb FROM iam_groups g WHERE $1::text[] IS NULL OR g.id::text=ANY($1)`,
		acl:   onlyAdmin, minRole: "admin"}))
	add(m.sqlType(sqlSpec{name: "plugin", label: "Plugins", icon: "puzzle", table: "plugins", paths: []string{"/api/plugins"},
		query: `SELECT p.id,COALESCE(p.manifest->>'name',p.id),ARRAY[p.id,p.version],COALESCE(p.manifest->>'description',''),'{}'::text[],'{}'::text[],
 jsonb_build_object('tier',p.tier) FROM plugins p WHERE $1::text[] IS NULL OR p.id=ANY($1)`,
		acl: onlyAdmin, minRole: "admin"}))
	add(m.sqlType(sqlSpec{name: "plugin-page", label: "Plugin pages", icon: "panel-top", table: "plugins", paths: []string{"/api/plugins"},
		// A plugin's page and its tabs, by title only.
		query: `SELECT p.id||'/'||COALESCE(t.value->>'id',''),COALESCE(t.value->>'title',p.manifest->'page'->>'title',p.manifest->>'name',p.id),ARRAY[COALESCE(p.manifest->>'name',p.id)],'','{}'::text[],'{}'::text[],
 jsonb_build_object('plugin',p.id,'tab',COALESCE(t.value->>'id','')) FROM plugins p LEFT JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p.manifest->'page'->'tabs')='array' THEN p.manifest->'page'->'tabs' WHEN jsonb_typeof(p.manifest->'tabs')='array' THEN p.manifest->'tabs' ELSE '[]'::jsonb END) t ON true
 WHERE (p.manifest ? 'page' OR p.manifest ? 'tabs') AND ($1::text[] IS NULL OR p.id||'/'||COALESCE(t.value->>'id','')=ANY($1))`,
		acl: onlyAdmin, minRole: "admin"}))
	if m.Services != nil {
		add(&Type{Name: "service", Label: "Stack services", Icon: "box", Paths: []string{"/api/stacks"}, Fields: []Field{serverRef, {Name: "image", Kind: "keyword", Label: "Image"}},
			Load: func(ctx context.Context, ids []string) ([]Doc, error) {
				stacks, err := m.Services(ctx)
				if err != nil {
					return nil, err
				}
				var out []Doc
				// A service is its stack's tenant's.
				owner := make([]Doc, len(stacks))
				for i, s := range stacks {
					owner[i].ID = s.ID
				}
				if err := m.ownTenants(ctx, "stacks", owner); err != nil {
					return nil, err
				}
				for i, s := range stacks {
					for _, svc := range s.Services {
						id := s.ID + "/" + svc.Name
						if ids != nil && !contains(ids, id) {
							continue
						}
						out = append(out, Doc{Type: "service", ID: id, Name: svc.Name, Keywords: []string{svc.Image}, ACLAny: []string{"stack/" + s.ID},
							MinRole: "admin", Grantable: true, Refs: []string{"stack/" + s.ID, "server/" + s.EnvironmentID}, Tenant: owner[i].Tenant,
							Facets: map[string]any{"server": s.EnvironmentID, "image": svc.Image, "stackId": s.ID, "environmentId": s.EnvironmentID}})
					}
				}
				return out, nil
			}})
	}
	if m.Containers != nil {
		m.liveTypes["container"] = true
		add(&Type{Name: "container", Label: "Containers", Icon: "container", Weight: 0.8, Fields: []Field{serverRef, {Name: "image", Kind: "keyword", Label: "Image"}, {Name: "state", Kind: "enum", Facet: true, Label: "State"}},
			Load: m.loadContainers})
	}
}

// loadContainers reads every Docker server's containers (the agent's
// current list) with a short deadline per server; servers that do not
// answer keep their previous documents.
func (m *Module) loadContainers(ctx context.Context, ids []string) ([]Doc, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments WHERE kind<>'kubernetes'`)
	if err != nil {
		return nil, err
	}
	envs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	var out []Doc
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, env := range envs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			list, err := m.Containers(c, env)
			var docs []Doc
			if err != nil {
				// Keep what the index has for a server that did not answer.
				if prev, err := m.existing(ctx, "container", env); err == nil {
					docs = prev
				}
			} else {
				for _, row := range list {
					name, image, state := containerName(row), text(row, "Image"), text(row, "State")
					id := env + "/" + text(row, "Id")
					docs = append(docs, Doc{Type: "container", ID: id, Name: name, Keywords: []string{image}, ACLAny: []string{"server/" + env},
						MinRole: "viewer", Refs: []string{"server/" + env}, Tenant: workload.OwnerOf(label(row, workload.Label), name),
						Facets: map[string]any{"server": env, "image": image, "state": state, "environmentId": env, "container": name}})
				}
			}
			mu.Lock()
			out = append(out, docs...)
			mu.Unlock()
		})
	}
	wg.Wait()
	if ids != nil {
		var kept []Doc
		for _, d := range out {
			if contains(ids, d.ID) {
				kept = append(kept, d)
			}
		}
		out = kept
	}
	return out, nil
}

// existing reads back a server's indexed containers.
func (m *Module) existing(ctx context.Context, typ, env string) ([]Doc, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,name,keywords,body,facets,acl_any,acl_all,min_role,grantable,refs,link,tenant_id FROM search_docs WHERE type=$1 AND facets->>'server'=$2`, typ, env)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		d := Doc{Type: typ}
		if err := rows.Scan(&d.ID, &d.Name, &d.Keywords, &d.Body, &d.Facets, &d.ACLAny, &d.ACLAll, &d.MinRole, &d.Grantable, &d.Refs, &d.Link, &d.Tenant); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func containerName(row map[string]any) string {
	if names, ok := row["Names"].([]any); ok && len(names) > 0 {
		if s, ok := names[0].(string); ok {
			return strings.TrimPrefix(s, "/")
		}
	}
	return text(row, "Name")
}

func text(row map[string]any, key string) string { s, _ := row[key].(string); return s }

// label is one of a Docker list row's labels.
func label(row map[string]any, key string) string {
	labels, _ := row["Labels"].(map[string]any)
	s, _ := labels[key].(string)
	return s
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
