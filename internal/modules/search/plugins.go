package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wemanageit/internal/pluginkit"
)

// Plugins make things searchable by declaring contributes.search in their
// manifest (pluginkit.SearchType) and sending documents with
// ctx.search.upsert and ctx.search.remove (§10). Documents are kept in
// search_plugin_docs, which is backed up (a plugin cannot be asked to send
// them all again), and indexed as type plugin:<id>:<type>.

// schemaV2 stores plugin documents.
const schemaV2 = `
CREATE TABLE search_plugin_docs(plugin text NOT NULL,type text NOT NULL,id text NOT NULL,doc jsonb NOT NULL,
 updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,type,id));
INSERT INTO module_migrations VALUES('search',2);`

// Limits on what a plugin sends.
const (
	pluginBatch   = 500
	pluginMaxDocs = 50000
)

// PluginDoc is a document a plugin sends.
type PluginDoc struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Keywords []string          `json:"keywords,omitempty"`
	Body     string            `json:"body,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
	// Workspace is the workspace whose connection wrote the document,
	// set by Core (never taken from the plugin): only its members and
	// administrators see it.
	Workspace string `json:"workspace,omitempty"`
}

type pluginTypes struct {
	mu   sync.Mutex
	defs map[string]pluginType // by full type name
	live map[string]pluginType
}

type pluginType struct {
	plugin, name string
	def          pluginkit.SearchType
}

func pluginTypeName(plugin, typ string) string { return "plugin:" + plugin + ":" + typ }

// syncPlugins registers the search types the installed plugins declare
// and removes those of plugins that are gone.
func (m *Module) syncPlugins(ctx context.Context) {
	if !hasTable(ctx, m.DB, "plugins") {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id,COALESCE(manifest->>'name',id),COALESCE(manifest->'contributes'->'search','[]'::jsonb) FROM plugins`)
	if err != nil {
		slog.ErrorContext(ctx, "Search: reading plugin types failed", "error", err)
		return
	}
	found := map[string]pluginType{}
	live := map[string]pluginType{}
	for rows.Next() {
		var id, name string
		var raw []byte
		if rows.Scan(&id, &name, &raw) != nil {
			continue
		}
		var types []pluginkit.SearchType
		if json.Unmarshal(raw, &types) != nil {
			continue
		}
		for _, t := range types {
			pt := pluginType{plugin: id, name: name, def: t}
			if t.Mode == "live" {
				live[pluginTypeName(id, t.Type)] = pt
			} else {
				found[pluginTypeName(id, t.Type)] = pt
			}
		}
	}
	rows.Close()
	m.plugins.mu.Lock()
	old := m.plugins.defs
	m.plugins.defs, m.plugins.live = found, live
	m.plugins.mu.Unlock()
	for full := range old {
		if _, ok := found[full]; !ok {
			m.Unregister(ctx, full)
		}
	}
	for full, pt := range found {
		if _, ok := old[full]; ok && m.types.get(full) != nil {
			continue
		}
		m.types.add(m.pluginType(full, pt))
		m.Touch(ctx, nil, full, "")
	}
	// Documents of uninstalled plugins go.
	_, _ = m.DB.Exec(ctx, `DELETE FROM search_plugin_docs d WHERE NOT EXISTS(SELECT 1 FROM plugins p WHERE p.id=d.plugin)`)
}

func (m *Module) pluginType(full string, pt pluginType) *Type {
	fields := make([]Field, 0, len(pt.def.Fields))
	for _, f := range pt.def.Fields {
		fields = append(fields, Field{Name: f.Name, Kind: f.Kind, Facet: f.Facet, Label: f.Name})
	}
	label := pt.def.Label
	if !strings.Contains(strings.ToLower(label), strings.ToLower(pt.name)) {
		label = pt.name + ": " + label
	}
	return &Type{Name: full, Label: label, Icon: pt.def.Icon, Fields: fields, Source: "plugin:" + pt.plugin, Paths: []string{"/api/plugins/" + pt.plugin},
		Load: func(ctx context.Context, ids []string) ([]Doc, error) {
			var filter any
			if ids != nil {
				filter = ids
			}
			rows, err := m.DB.Query(ctx, `SELECT id,doc FROM search_plugin_docs WHERE plugin=$1 AND type=$2 AND ($3::text[] IS NULL OR id=ANY($3))`, pt.plugin, pt.def.Type, filter)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var out []Doc
			for rows.Next() {
				var id string
				var raw []byte
				var pd PluginDoc
				if rows.Scan(&id, &raw) != nil || json.Unmarshal(raw, &pd) != nil {
					continue
				}
				out = append(out, m.pluginDoc(full, pt, pd))
			}
			return out, rows.Err()
		}}
}

// pluginDoc turns a plugin's document into an index document. Who sees it
// comes from the manifest's access, never from the document: without
// access, administrators only.
func (m *Module) pluginDoc(full string, pt pluginType, pd PluginDoc) Doc {
	d := Doc{Type: full, ID: pd.ID, Name: pd.Name, Keywords: pd.Keywords, Body: pd.Body, Source: "plugin:" + pt.plugin,
		ACLAny: []string{"role/admin"}, MinRole: "admin", Facets: map[string]any{"plugin": pt.plugin}}
	for _, f := range pt.def.Fields {
		if v, ok := pd.Fields[f.Name]; ok {
			d.Facets[f.Name] = v
			// Keyword values are found by free text too (an IP, a host).
			if f.Kind == "keyword" {
				d.Keywords = append(d.Keywords, v)
			}
		}
	}
	if a := pt.def.Access; a != nil {
		if target := pd.Fields[a.From]; target != "" {
			d.ACLAny, d.MinRole = []string{a.Kind + "/" + target}, "viewer"
			if a.Kind != "server" && a.Kind != "uptime-monitor" {
				// Kinds whose lists are for administrators: grants stand in
				// for the role in resource mode, as on their list endpoints.
				d.MinRole, d.Grantable = "admin", true
			}
			if a.Kind == "server" {
				d.Refs = []string{"server/" + target}
				d.Facets["server"] = target
			}
		}
	}
	if pt.def.Link != "" {
		d.Facets["tab"] = strings.ReplaceAll(pt.def.Link, "{id}", pd.ID)
	}
	if pd.Workspace != "" {
		// A workspace connection's documents are its members' (and the
		// access target's, when the type names one).
		d.ACLAll = append(d.ACLAll, "workspace/"+pd.Workspace)
		if pt.def.Access == nil {
			d.ACLAny, d.MinRole = []string{"workspace/" + pd.Workspace}, "viewer"
		}
		d.Facets["workspace"] = pd.Workspace
	}
	return d
}

func (m *Module) pluginDef(plugin, typ string) (pluginType, bool) {
	m.plugins.mu.Lock()
	defer m.plugins.mu.Unlock()
	pt, ok := m.plugins.defs[pluginTypeName(plugin, typ)]
	return pt, ok
}

// PluginUpsert stores documents a plugin sent (ctx.search.upsert).
func (m *Module) PluginUpsert(ctx context.Context, plugin, typ string, docs []PluginDoc) error {
	pt, ok := m.pluginDef(plugin, typ)
	if !ok {
		m.syncPlugins(ctx)
		if pt, ok = m.pluginDef(plugin, typ); !ok {
			return fmt.Errorf("search type %q is not declared in contributes.search", typ)
		}
	}
	if len(docs) > pluginBatch {
		return fmt.Errorf("send at most %d documents at a time", pluginBatch)
	}
	var count int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM search_plugin_docs WHERE plugin=$1`, plugin).Scan(&count)
	if count+len(docs) > pluginMaxDocs {
		return fmt.Errorf("a plugin keeps at most %d search documents", pluginMaxDocs)
	}
	allowed := map[string]bool{}
	for _, f := range pt.def.Fields {
		allowed[f.Name] = true
	}
	if pt.def.Access != nil {
		allowed[pt.def.Access.From] = true
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for i, d := range docs {
		switch {
		case d.ID == "" || len(d.ID) > 200:
			return fmt.Errorf("document %d: id is 1–200 characters", i+1)
		case strings.TrimSpace(d.Name) == "" || utf8.RuneCountInString(d.Name) > 200:
			return fmt.Errorf("document %d: name is 1–200 characters", i+1)
		case len(d.Body) > maxBody:
			return fmt.Errorf("document %d: body is at most %d bytes", i+1, maxBody)
		case len(d.Keywords) > 20:
			return fmt.Errorf("document %d: at most 20 keywords", i+1)
		}
		for k, v := range d.Fields {
			if !allowed[k] || len(v) > 200 {
				return fmt.Errorf("document %d: field %q is not declared (or longer than 200 characters)", i+1, k)
			}
		}
		if a := pt.def.Access; a != nil && a.Kind == "server" && d.Fields[a.From] != "" {
			var exists bool
			_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, d.Fields[a.From]).Scan(&exists)
			if !exists {
				return fmt.Errorf("document %d: %s names no server", i+1, a.From)
			}
		}
		raw, _ := json.Marshal(d)
		if _, err := tx.Exec(ctx, `INSERT INTO search_plugin_docs(plugin,type,id,doc) VALUES($1,$2,$3,$4) ON CONFLICT(plugin,type,id) DO UPDATE SET doc=$4,updated_at=now()`, plugin, typ, d.ID, raw); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO search_outbox(type,id) VALUES($1,$2)`, pluginTypeName(plugin, typ), d.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	m.nudge()
	return nil
}

// PluginRemove deletes a plugin's documents (ctx.search.remove); no ids
// removes every document of the type.
func (m *Module) PluginRemove(ctx context.Context, plugin, typ string, ids []string) error {
	if _, ok := m.pluginDef(plugin, typ); !ok {
		return fmt.Errorf("search type %q is not declared in contributes.search", typ)
	}
	full := pluginTypeName(plugin, typ)
	var err error
	if len(ids) == 0 {
		if _, err = m.DB.Exec(ctx, `DELETE FROM search_plugin_docs WHERE plugin=$1 AND type=$2`, plugin, typ); err == nil {
			_, err = m.DB.Exec(ctx, `DELETE FROM search_docs WHERE type=$1`, full)
		}
		return err
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM search_plugin_docs WHERE plugin=$1 AND type=$2 AND id=ANY($3)`, plugin, typ, ids); err != nil {
		return err
	}
	// Removal is visible at once, not after the indexer.
	_, err = m.DB.Exec(ctx, `DELETE FROM search_docs WHERE type=$1 AND id=ANY($2)`, full, ids)
	return err
}

// PluginRun calls a plugin's read handler (set by the server); live search
// types use it.
type PluginRun func(ctx context.Context, plugin, handler string, args map[string]any) (json.RawMessage, error)

// PluginConnection is one of a plugin's instance connections, for live
// types searched per connection (plugin API 17).
type PluginConnection struct{ ID, Name string }

// maxLiveConnections bounds the connections a live type is searched on.
const maxLiveConnections = 10

// liveHits asks live plugin types for palette hits, 300 ms at most, for
// administrators (live results cannot be checked against the index). A
// type that keeps timing out rests for five minutes; a type searched per
// connection rests on that connection only (restKey).
func (m *Module) liveHits(ctx context.Context, s *Scope, raw string) []Group {
	// Plugins' live types answer from the plugin, which knows no tenant.
	if s.InTenant() {
		return nil
	}
	if m.RunPlugin == nil || !s.All {
		return nil
	}
	m.plugins.mu.Lock()
	var list []pluginType
	for _, pt := range m.plugins.live {
		if pt.def.PerConnection || m.awake(restKey(pt, "")) {
			list = append(list, pt)
		}
	}
	m.plugins.mu.Unlock()
	if len(list) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	// A type searched per connection (plugin API 17) runs once on each of
	// its plugin's instance connections, up to maxLiveConnections.
	type target struct {
		pt   pluginType
		conn PluginConnection
	}
	var targets []target
	for _, pt := range list {
		if !pt.def.PerConnection {
			targets = append(targets, target{pt: pt})
			continue
		}
		if m.PluginConnections == nil || m.RunPluginOn == nil {
			continue
		}
		n := 0
		for _, c := range m.PluginConnections(ctx, pt.plugin) {
			if n >= maxLiveConnections {
				break
			}
			m.plugins.mu.Lock()
			ok := m.awake(restKey(pt, c.ID))
			m.plugins.mu.Unlock()
			if ok {
				targets = append(targets, target{pt, c})
				n++
			}
		}
	}
	var mu sync.Mutex
	var out []Group
	var wg sync.WaitGroup
	for _, tg := range targets {
		pt := tg.pt
		wg.Go(func() {
			args := map[string]any{"query": raw, "limit": perGroup}
			var res json.RawMessage
			var err error
			if tg.conn.ID != "" {
				res, err = m.RunPluginOn(ctx, pt.plugin, tg.conn.ID, pt.def.Handler, args)
			} else {
				res, err = m.RunPlugin(ctx, pt.plugin, pt.def.Handler, args)
			}
			full := pluginTypeName(pt.plugin, pt.def.Type)
			if err != nil {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					m.plugins.mu.Lock()
					m.resting[restKey(pt, tg.conn.ID)] = time.Now().Add(5 * time.Minute)
					m.plugins.mu.Unlock()
				}
				return
			}
			var docs []PluginDoc
			if json.Unmarshal(res, &docs) != nil {
				var wrapped struct{ Results []PluginDoc }
				if json.Unmarshal(res, &wrapped) != nil {
					return
				}
				docs = wrapped.Results
			}
			label := pt.name + ": " + pt.def.Label + " (live)"
			if tg.conn.ID != "" {
				label = pt.name + " (" + tg.conn.Name + "): " + pt.def.Label + " (live)"
			}
			g := Group{Type: full, Label: label, Icon: pt.def.Icon, Hits: []Hit{}}
			for i, d := range docs {
				if i >= perGroup || d.ID == "" || d.Name == "" {
					break
				}
				g.Hits = append(g.Hits, Hit{Type: full, ID: d.ID, Name: truncate(d.Name, 200), body: d.Body, Context: []Ref{}, Source: "plugin:" + pt.plugin,
					Nav: Navigation{Plugin: pt.plugin, Tab: strings.ReplaceAll(pt.def.Link, "{id}", d.ID), Connection: tg.conn.ID}})
			}
			if len(g.Hits) > 0 {
				mu.Lock()
				out = append(out, g)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

// restKey names what rests after timing out: a live type, or a live type
// on one connection.
func restKey(pt pluginType, connection string) string {
	if connection == "" {
		return pluginTypeName(pt.plugin, pt.def.Type)
	}
	return pluginTypeName(pt.plugin, pt.def.Type) + "\x00" + connection
}

// awake reports whether key is not resting; m.plugins.mu is held.
func (m *Module) awake(key string) bool {
	until, ok := m.resting[key]
	return !ok || time.Now().After(until)
}
