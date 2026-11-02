package software

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/search/query"
)

// TextSource is Search's in:software: packages where they run, newest
// index first. name:, version: (3.0, 3.0.*, >=3.0.0), ecosystem:,
// license:, purl: and server: narrow it; other words match the name,
// source package or purl. It shows what runs now, so at: does not apply.
// canRead is auth's CanReadPath.
func (m *Module) TextSource(canRead func(r *http.Request, path string) bool) *search.TextSource {
	return &search.TextSource{Name: "software", Label: "Software",
		Fields: []search.Field{{Name: "name", Kind: "keyword"}, {Name: "version", Kind: "keyword"}, {Name: "ecosystem", Kind: "enum"},
			{Name: "license", Kind: "keyword"}, {Name: "purl", Kind: "keyword"}, {Name: "server", Kind: "ref", Ref: "server"}},
		Allowed: func(r *http.Request, s *search.Scope) bool {
			return canRead == nil || canRead(r, "/api/vulnerabilities/software")
		},
		Search: func(ctx context.Context, sc *search.Scope, q search.TextQuery) ([]search.TextItem, error) {
			return m.searchText(ctx, sc, q)
		}}
}

// textFilter reads a query's positive terms into a Filter.
func textFilter(q search.TextQuery) Filter {
	var f Filter
	words := append([]string{}, q.Words...)
	query.Walk(q.Node, func(t *query.Term, neg bool) {
		if neg {
			return
		}
		v := t.Value
		switch t.Op {
		case query.Greater:
			v = ">" + v
		case query.GreaterEqual:
			v = ">=" + v
		case query.Less:
			v = "<" + v
		case query.LessEqual:
			v = "<=" + v
		case query.Prefix:
			if t.Field == "version" {
				v += "*"
			}
		}
		switch t.Field {
		case "name":
			f.Name = t.Value
		case "version":
			f.Version = v
		case "ecosystem":
			f.Ecosystem = strings.ToLower(t.Value)
		case "license":
			f.License = t.Value
		case "purl":
			words = append(words, t.Value)
		case "server":
			f.Server = t.Value
		}
	})
	f.Query = strings.Join(words, " ")
	return f
}

func (m *Module) searchText(ctx context.Context, sc *search.Scope, q search.TextQuery) ([]search.TextItem, error) {
	f := textFilter(q)
	var a args
	// Every word must match; Filter.Query takes one.
	words := strings.Fields(f.Query)
	f.Query = ""
	where, err := f.where(&a)
	if err != nil {
		return nil, err
	}
	for _, w := range words {
		p := a.add("%" + like(w) + "%")
		where += " AND (lower(c.name) LIKE " + p + " OR lower(c.source) LIKE " + p + " OR lower(c.purl) LIKE " + p + ")"
	}
	scope, err := m.scopeClause(ctx, sc.User, &a)
	if err != nil {
		return nil, err
	}
	if f.Server != "" {
		scope += " AND (l.environment_id::text=" + a.add(f.Server) + " OR lower(e.name)=lower(" + a.add(f.Server) + "))"
	}
	if keyed := sc.Keyed("server"); keyed != nil {
		scope += " AND l.environment_id::text=ANY(" + a.add(keyed) + ")"
	}
	id := `c.artifact_id::text||'/'||c.ref||'/'||l.environment_id::text||'/'||l.resource`
	if !q.After.At.IsZero() {
		scope += " AND (s.indexed_at," + id + ")<(" + a.add(q.After.At) + "," + a.add(q.After.ID) + ")"
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := m.DB.Query(ctx, `SELECT `+id+`,s.indexed_at,c.name,c.version,c.ecosystem,c.purl,array_to_string(c.licenses,', '),c.source,l.kind,l.resource,l.environment_id::text,COALESCE(e.name,''),COALESCE(l.project,'')
 FROM software_components c JOIN software_artifacts s ON s.artifact_id=c.artifact_id JOIN vuln_links l ON l.artifact_id=c.artifact_id LEFT JOIN environments e ON e.id=l.environment_id
 WHERE `+where+` AND `+scope+` ORDER BY s.indexed_at DESC,`+id+` DESC LIMIT `+a.add(limit), a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []search.TextItem{}
	for rows.Next() {
		var it search.TextItem
		var name, version, eco, purl, licenses, source, kind, resource, env, envName, project string
		var at time.Time
		if err = rows.Scan(&it.ID, &at, &name, &version, &eco, &purl, &licenses, &source, &kind, &resource, &env, &envName, &project); err != nil {
			return nil, err
		}
		it.Source, it.At, it.Title = "software", at, name+" "+version
		where := "on the host"
		if kind != "host" {
			where = "in " + resource
		}
		it.Line = strings.TrimSpace(name + " " + version + " " + where + " · " + envName)
		it.Fields = map[string]string{"name": name, "version": version, "ecosystem": eco, "purl": purl, "license": licenses, "source": source, "kind": kind, "resource": resource}
		if project != "" {
			it.Fields["project"] = project
		}
		it.Server = &search.Ref{Type: "server", ID: env}
		it.Link = "#server/" + env + "/software"
		it.Matches = search.Highlight(it.Line, append(words, name))
		out = append(out, it)
	}
	return out, rows.Err()
}

// Annotate sets has:sbom on Servers and Stacks with an indexed SBOM.
func (m *Module) Annotate(ctx context.Context, docs []search.Doc) {
	var servers, stacks []string
	for _, d := range docs {
		switch d.Type {
		case "server":
			servers = append(servers, d.ID)
		case "stack":
			stacks = append(stacks, d.ID)
		}
	}
	if len(servers)+len(stacks) == 0 {
		return
	}
	has := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT 'server/'||l.environment_id::text FROM vuln_links l JOIN software_artifacts s ON s.artifact_id=l.artifact_id WHERE l.environment_id::text=ANY($1)
 UNION SELECT DISTINCT 'stack/'||st.id::text FROM stacks st JOIN vuln_links l ON l.environment_id=st.environment_id AND l.project=st.name JOIN software_artifacts s ON s.artifact_id=l.artifact_id WHERE st.id::text=ANY($2)`, servers, stacks)
	if err != nil {
		return
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, k := range keys {
		has[k] = true
	}
	for i, d := range docs {
		if has[d.Type+"/"+d.ID] {
			if docs[i].Facets == nil {
				docs[i].Facets = map[string]any{}
			}
			docs[i].Facets["sbom"] = "yes"
		}
	}
}
