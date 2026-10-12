package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"wemanageit/internal/definitions"
	"wemanageit/internal/platform"
)

// The definition types are the file format's.
type (
	Item     = definitions.Item
	Variable = definitions.Variable
	Bundle   = definitions.Bundle
)

// kind describes how an item kind is read and written through the API.
type kind struct {
	name, api string
	// fields are the input fields kept in the spec.
	fields []string
	// refs map ID fields to spec keys naming another item: actionId →
	// action.
	refs map[string][2]string
	// detail reads each item on its own (lists leave out content).
	detail bool
	// noWorkspace kinds take their workspace from what they run.
	noWorkspace bool
	// table stores the kind, for workspace lookups.
	table string
}

// Kinds in the order they are applied: what is referenced comes first.
var Kinds = []kind{
	{name: "action", api: "/api/actions", detail: true, table: "actions",
		fields: []string{"runtime", "settings", "description", "script", "arguments", "schema", "codebase"}},
	{name: "flow", api: "/api/flows", detail: true, table: "flows", fields: []string{"description", "definition"}},
	{name: "app", api: "/api/apps", detail: true, table: "apps",
		fields: []string{"description", "path", "framework", "files", "access", "runAs", "settings", "tables"}},
	{name: "route", api: "/api/http-routes", table: "http_routes",
		fields: []string{"description", "method", "path", "kind", "mode", "auth", "requestArg", "rawResponse", "timeoutSeconds", "enabled"},
		refs:   map[string][2]string{"actionId": {"action", "action"}, "flowId": {"flow", "flow"}, "preprocessorId": {"action", "preprocessor"}}},
	{name: "schedule", api: "/api/schedules", noWorkspace: true, table: "schedules",
		fields: []string{"kind", "expression", "timezone", "runAt", "missedPolicy", "enabled", "args", "primary"},
		refs: map[string][2]string{"actionId": {"action", "action"}, "flowId": {"flow", "flow"}, "checkActionId": {"action", "checkAction"},
			"errorHandlerId": {"action", "errorHandler"}, "recoveryHandlerId": {"action", "recoveryHandler"}}},
	{name: "trigger", api: "/api/triggers", table: "event_triggers",
		fields: []string{"description", "kind", "config", "secret", "argument", "enabled"},
		refs:   map[string][2]string{"actionId": {"action", "action"}, "flowId": {"flow", "flow"}}},
}

func kindOf(name string) (kind, bool) {
	for _, k := range Kinds {
		if k.name == name {
			return k, true
		}
	}
	return kind{}, false
}

// activating are fields that start runs on their own; forks and
// promotions may turn them off.
var activating = map[string]bool{"route": true, "schedule": true, "trigger": true}

// existing is an item as it is in a workspace.
type existing struct {
	id      string
	version int
	folder  string
	raw     map[string]any
}

// catalog reads a workspace's items of one kind, by name.
func (m *Module) catalog(ctx context.Context, u platform.User, ws string, k kind) (map[string]existing, error) {
	var list []map[string]any
	if err := m.call(ctx, u, "GET", k.api+"?workspace="+url.QueryEscape(ws), nil, &list); err != nil {
		return nil, err
	}
	out := map[string]existing{}
	for _, it := range list {
		if k.noWorkspace {
			if w, _ := it["workspaceId"].(string); w != ws {
				continue
			}
		}
		if k.name == "schedule" {
			if p, _ := it["procedureId"].(string); p != "" {
				// Schedules of Procedures stay with infrastructure.
				continue
			}
		}
		name, _ := it["name"].(string)
		id, _ := it["id"].(string)
		v, _ := it["version"].(float64)
		e := existing{id: id, version: int(v), raw: it}
		if f, _ := it["folderId"].(string); f != "" {
			e.folder = f
		}
		out[name] = e
	}
	return out, nil
}

// names maps IDs to names and back for references and folders.
type names struct {
	byID   map[string]map[string]string
	byName map[string]map[string]string
	folder map[string]string
	envs   map[string]string
	// prefix is the workspace's path prefix.
	prefix string
}

func (n *names) add(kind, id, name string) {
	if n.byID[kind] == nil {
		n.byID[kind], n.byName[kind] = map[string]string{}, map[string]string{}
	}
	n.byID[kind][id], n.byName[kind][name] = name, id
}

func (m *Module) lookups(ctx context.Context, u platform.User, ws string) (*names, error) {
	n := &names{byID: map[string]map[string]string{}, byName: map[string]map[string]string{}, folder: map[string]string{}, envs: map[string]string{}}
	var folders []struct{ ID, Name string }
	if err := m.call(ctx, u, "GET", "/api/workspaces/"+ws+"/folders", nil, &folders); err != nil {
		return nil, err
	}
	for _, f := range folders {
		n.folder[f.ID] = f.Name
	}
	if rules, err := m.rules(ctx, ws); err == nil {
		n.prefix = rules.PathPrefix
	}
	var envs []struct{ ID, Name string }
	if m.call(ctx, u, "GET", "/api/environments", nil, &envs) == nil {
		for _, e := range envs {
			n.envs[e.ID] = e.Name
		}
	}
	return n, nil
}

// spec turns an item as the API shows it into its portable spec.
func (n *names) spec(k kind, raw map[string]any) map[string]any {
	spec := map[string]any{}
	for _, f := range k.fields {
		if v, ok := raw[f]; ok && v != nil {
			spec[f] = v
		}
	}
	for field, ref := range k.refs {
		if id, _ := raw[field].(string); id != "" {
			spec[ref[1]] = n.byID[ref[0]][id]
		}
	}
	if n.prefix != "" {
		n.strip(k.name, spec)
	}
	if s, ok := spec["settings"].(map[string]any); ok && k.name == "action" {
		if id, _ := s["environmentId"].(string); id != "" {
			s = clone(s)
			delete(s, "environmentId")
			s["environment"] = n.envs[id]
			spec["settings"] = s
		}
	}
	return spec
}

// strip removes the workspace's path prefix; prefixed adds it.
func (n *names) strip(kind string, spec map[string]any) {
	p, _ := spec["path"].(string)
	switch kind {
	case "route":
		if p == "/"+n.prefix {
			spec["path"] = "/"
		} else if strings.HasPrefix(p, "/"+n.prefix+"/") {
			spec["path"] = strings.TrimPrefix(p, "/"+n.prefix)
		}
	case "app":
		spec["path"] = strings.TrimPrefix(p, n.prefix+"-")
	case "trigger":
		if c, ok := spec["config"].(map[string]any); ok {
			if a, _ := c["address"].(string); strings.HasPrefix(a, n.prefix+"-") {
				c = clone(c)
				c["address"] = strings.TrimPrefix(a, n.prefix+"-")
				spec["config"] = c
			}
		}
	}
}

func (n *names) prefixed(kind string, body map[string]any) {
	if n.prefix == "" {
		return
	}
	p, _ := body["path"].(string)
	switch kind {
	case "route":
		if p == "/" {
			body["path"] = "/" + n.prefix
		} else if p != "" {
			body["path"] = "/" + n.prefix + p
		}
	case "app":
		if p != "" {
			body["path"] = n.prefix + "-" + p
		}
	case "trigger":
		if c, ok := body["config"].(map[string]any); ok {
			if a, _ := c["address"].(string); a != "" {
				c = clone(c)
				c["address"] = n.prefix + "-" + a
				body["config"] = c
			}
		}
	}
}

func clone(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Export reads a workspace's definitions. Kinds limits it when not empty.
func (m *Module) Export(ctx context.Context, u platform.User, ws string, only ...string) (Bundle, error) {
	ctx = trusted(ctx)
	n, err := m.lookups(ctx, u, ws)
	if err != nil {
		return Bundle{}, err
	}
	b := Bundle{Items: []Item{}}
	for _, k := range Kinds {
		items, err := m.catalog(ctx, u, ws, k)
		if err != nil {
			return b, err
		}
		for name, e := range items {
			n.add(k.name, e.id, name)
		}
		if len(only) > 0 && !contains(only, k.name) {
			continue
		}
		for name, e := range items {
			raw := e.raw
			if k.detail {
				if err := m.call(ctx, u, "GET", k.api+"/"+e.id, nil, &raw); err != nil {
					return b, fmt.Errorf("%s %s: %w", k.name, name, err)
				}
			}
			b.Items = append(b.Items, Item{Kind: k.name, Name: name, Folder: n.folder[e.folder], Spec: n.spec(k, raw)})
		}
	}
	sort.SliceStable(b.Items, func(i, j int) bool { return order(b.Items[i]) < order(b.Items[j]) })
	if len(only) == 0 || contains(only, "variable") {
		var vars []struct {
			Name   string
			Value  string
			Secret bool
		}
		if err := m.call(ctx, u, "GET", "/api/stack-values", nil, &vars); err != nil {
			return b, err
		}
		for _, v := range vars {
			x := Variable{Name: v.Name, Secret: v.Secret}
			if !v.Secret {
				value := v.Value
				x.Value = &value
			}
			b.Variables = append(b.Variables, x)
		}
	}
	return b, nil
}

func order(i Item) string {
	for n, k := range Kinds {
		if k.name == i.Kind {
			return fmt.Sprintf("%02d/%s", n, i.Name)
		}
	}
	return "99/" + i.Name
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ExportItem reads one item's definition by its ID.
func (m *Module) ExportItem(ctx context.Context, u platform.User, kindName, id string) (string, Item, error) {
	k, ok := kindOf(kindName)
	if !ok {
		return "", Item{}, errors.New("unknown kind")
	}
	var ws string
	if err := m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM `+k.table+` WHERE id::text=$1`, id).Scan(&ws); err != nil {
		return "", Item{}, errors.New("item not found")
	}
	ctx = trusted(ctx)
	n, err := m.lookups(ctx, u, ws)
	if err != nil {
		return ws, Item{}, err
	}
	// References need the names of what items refer to.
	for _, other := range Kinds[:2] {
		items, err := m.catalog(ctx, u, ws, other)
		if err != nil {
			return ws, Item{}, err
		}
		for name, e := range items {
			n.add(other.name, e.id, name)
		}
	}
	items, err := m.catalog(ctx, u, ws, k)
	if err != nil {
		return ws, Item{}, err
	}
	for name, e := range items {
		if e.id != id {
			continue
		}
		raw := e.raw
		if k.detail {
			if err := m.call(ctx, u, "GET", k.api+"/"+id, nil, &raw); err != nil {
				return ws, Item{}, err
			}
		}
		return ws, Item{Kind: k.name, Name: name, Folder: n.folder[e.folder], Spec: n.spec(k, raw)}, nil
	}
	return ws, Item{}, errors.New("item not found")
}

// Change is what applying a bundle does to one item.
type Change struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Op is create, update, delete or unchanged.
	Op string `json:"op"`
	// Before and After are the specs, for reviewing the difference.
	Before *Item    `json:"before,omitempty"`
	After  *Item    `json:"after,omitempty"`
	Error  string   `json:"error,omitempty"`
	Diff   string   `json:"diff,omitempty"`
	Notes  []string `json:"notes,omitempty"`
}

// Options control applying a bundle.
type Options struct {
	// Prune deletes items of the included kinds the bundle does not have.
	Prune bool
	// Kinds limits the kinds applied (all when empty).
	Kinds []string
	// Disable saves Routes, Schedules and Triggers disabled.
	Disable bool
	// Message is the deploy message of the versions it creates.
	Message string
	// DryRun only plans.
	DryRun bool
	// DeployApps builds and deploys the Apps it saves.
	DeployApps bool
}

// Plan compares a bundle with a workspace.
func (m *Module) Plan(ctx context.Context, u platform.User, ws string, b Bundle, o Options) ([]Change, error) {
	current, err := m.Export(ctx, u, ws, o.Kinds...)
	if err != nil {
		return nil, err
	}
	have := map[string]Item{}
	for _, it := range current.Items {
		have[it.Key()] = it
	}
	var out []Change
	seen := map[string]bool{}
	for _, it := range b.Items {
		if len(o.Kinds) > 0 && !contains(o.Kinds, it.Kind) {
			continue
		}
		if o.Disable && activating[it.Kind] {
			it.Spec = clone(it.Spec)
			it.Spec["enabled"] = false
		}
		after := it
		seen[it.Key()] = true
		before, ok := have[it.Key()]
		switch {
		case !ok:
			out = append(out, Change{Kind: it.Kind, Name: it.Name, Op: "create", After: &after, Diff: Diff("", Text(after))})
		case !same(before, it):
			b := before
			out = append(out, Change{Kind: it.Kind, Name: it.Name, Op: "update", Before: &b, After: &after, Diff: Diff(Text(before), Text(after))})
		default:
			out = append(out, Change{Kind: it.Kind, Name: it.Name, Op: "unchanged"})
		}
	}
	if o.Prune {
		for i := len(current.Items) - 1; i >= 0; i-- {
			it := current.Items[i]
			if !seen[it.Key()] {
				b := it
				out = append(out, Change{Kind: it.Kind, Name: it.Name, Op: "delete", Before: &b, Diff: Diff(Text(it), "")})
			}
		}
	}
	// Secrets are referenced, never copied: say which the target lacks.
	exists := map[string]bool{}
	for _, v := range current.Variables {
		exists[v.Name] = true
	}
	for i, c := range out {
		if c.After == nil {
			continue
		}
		if s, _ := c.After.Spec["secret"].(string); s != "" && !exists[s] && !hasVariable(b, s) {
			out[i].Notes = append(out[i].Notes, "Set the shared secret "+s+" in the target")
		}
	}
	return out, nil
}

// same says an item already matches a definition: the settings the
// definition gives are equal (those it leaves out keep Core's defaults,
// such as an Action's inferred inputs).
func same(current, want Item) bool {
	if current.Folder != want.Folder {
		return false
	}
	return subset(map[string]any(want.Spec), map[string]any(current.Spec))
}

// subset compares what want gives, at any depth, with have.
func subset(want, have any) bool {
	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)
		if !ok {
			return len(w) == 0 && have == nil
		}
		for k, v := range w {
			if !subset(v, h[k]) {
				return false
			}
		}
		return true
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) != len(w) {
			return len(w) == 0 && have == nil
		}
		for i := range w {
			if !subset(w[i], h[i]) {
				return false
			}
		}
		return true
	}
	a, _ := json.Marshal(want)
	b, _ := json.Marshal(have)
	return string(a) == string(b)
}

func hasVariable(b Bundle, name string) bool {
	for _, v := range b.Variables {
		if v.Name == name && v.Value != nil {
			return true
		}
	}
	return false
}

// Apply makes a workspace match a bundle, item by item: an item that fails
// is reported and the others still apply. It passes production protection
// (callers enforce the workspace's rules).
func (m *Module) Apply(ctx context.Context, u platform.User, ws string, b Bundle, o Options) ([]Change, error) {
	return m.apply(trusted(ctx), u, ws, b, o)
}

// Deploy applies a bundle as the caller, under the workspace's protection
// rules (for clients such as MCP).
func (m *Module) Deploy(ctx context.Context, u platform.User, ws string, b Bundle, o Options) ([]Change, error) {
	return m.apply(ctx, u, ws, b, o)
}

// apply applies a bundle with the caller's trust.
func (m *Module) apply(ctx context.Context, u platform.User, ws string, b Bundle, o Options) ([]Change, error) {
	plan, err := m.Plan(ctx, u, ws, b, o)
	if err != nil || o.DryRun {
		return plan, err
	}
	if o.Message != "" {
		ctx = withMessage(ctx, o.Message)
	}
	// Variables first: items refer to them.
	for _, v := range b.Variables {
		if v.Value == nil {
			continue
		}
		var cur []struct {
			Name    string
			Version int
		}
		_ = m.call(ctx, u, "GET", "/api/stack-values", nil, &cur)
		version := 0
		for _, c := range cur {
			if c.Name == v.Name {
				version = c.Version
			}
		}
		if err := m.call(ctx, u, "PUT", "/api/stack-values/"+url.PathEscape(v.Name), map[string]any{"value": *v.Value, "secret": v.Secret, "version": version}, nil); err != nil {
			return plan, fmt.Errorf("variable %s: %w", v.Name, err)
		}
	}
	n, err := m.lookups(ctx, u, ws)
	if err != nil {
		return plan, err
	}
	folders := map[string]string{}
	for id, name := range n.folder {
		folders[strings.ToLower(name)] = id
	}
	for _, k := range Kinds {
		items, err := m.catalog(ctx, u, ws, k)
		if err != nil {
			return plan, err
		}
		for name, e := range items {
			n.add(k.name, e.id, name)
		}
		for i, c := range plan {
			if c.Kind != k.name || (c.Op != "create" && c.Op != "update") {
				continue
			}
			it := *c.After
			body, err := n.input(k, it)
			if err != nil {
				plan[i].Error = err.Error()
				continue
			}
			if !k.noWorkspace {
				body["workspaceId"] = ws
			}
			var saved struct {
				ID string `json:"id"`
			}
			if c.Op == "create" {
				err = m.call(ctx, u, "POST", k.api, body, &saved)
			} else {
				e := items[it.Name]
				body["version"] = e.version
				saved.ID = e.id
				err = m.call(ctx, u, "PUT", k.api+"/"+e.id, body, nil)
			}
			if err != nil {
				plan[i].Error = err.Error()
				continue
			}
			if saved.ID != "" {
				n.add(k.name, saved.ID, it.Name)
			}
			if err := m.place(ctx, u, ws, k, saved.ID, it.Folder, folders); err != nil {
				plan[i].Notes = append(plan[i].Notes, err.Error())
			}
			if k.name == "app" && o.DeployApps {
				var app struct{ Version int }
				err := m.call(ctx, u, "GET", k.api+"/"+saved.ID, nil, &app)
				if err == nil {
					err = m.call(ctx, u, "POST", k.api+"/"+saved.ID+"/deploy", map[string]any{"version": app.Version}, nil)
				}
				if err != nil {
					plan[i].Notes = append(plan[i].Notes, "Saved, but the deployment did not start: "+err.Error())
				} else {
					plan[i].Notes = append(plan[i].Notes, "Deployment started")
				}
			}
		}
	}
	for i := len(Kinds) - 1; i >= 0; i-- {
		k := Kinds[i]
		items, err := m.catalog(ctx, u, ws, k)
		if err != nil {
			return plan, err
		}
		for j, c := range plan {
			if c.Kind != k.name || c.Op != "delete" {
				continue
			}
			e := items[c.Name]
			if err := m.call(ctx, u, "DELETE", k.api+"/"+e.id, map[string]any{"version": e.version}, nil); err != nil {
				plan[j].Error = err.Error()
			}
		}
	}
	return plan, nil
}

// input turns a spec into the API's input, resolving names to IDs.
func (n *names) input(k kind, it Item) (map[string]any, error) {
	body := map[string]any{"name": it.Name}
	for _, f := range k.fields {
		if v, ok := it.Spec[f]; ok {
			body[f] = v
		}
	}
	for field, ref := range k.refs {
		name, _ := it.Spec[ref[1]].(string)
		if name == "" {
			continue
		}
		id, ok := n.byName[ref[0]][name]
		if !ok {
			return nil, fmt.Errorf("the %s %s it refers to is missing", ref[0], name)
		}
		body[field] = id
	}
	n.prefixed(k.name, body)
	if s, ok := body["settings"].(map[string]any); ok && k.name == "action" {
		if env, _ := s["environment"].(string); env != "" {
			s = clone(s)
			delete(s, "environment")
			for id, name := range n.envs {
				if strings.EqualFold(name, env) {
					s["environmentId"] = id
				}
			}
			if s["environmentId"] == nil {
				return nil, fmt.Errorf("the Docker server %s is missing", env)
			}
			body["settings"] = s
		}
	}
	return body, nil
}

// place puts an item in its folder, creating the folder when needed.
func (m *Module) place(ctx context.Context, u platform.User, ws string, k kind, id, folder string, folders map[string]string) error {
	if k.name == "route" || k.name == "trigger" || id == "" {
		return nil
	}
	var target *string
	if folder != "" {
		fid, ok := folders[strings.ToLower(folder)]
		if !ok {
			var f struct{ ID string }
			if err := m.call(ctx, u, "POST", "/api/workspaces/"+ws+"/folders", map[string]any{"name": folder}, &f); err != nil {
				return fmt.Errorf("could not create the folder %s: %w", folder, err)
			}
			fid, folders[strings.ToLower(folder)] = f.ID, f.ID
		}
		target = &fid
	}
	return m.call(ctx, u, "PUT", "/api/workspaces/"+ws+"/items/"+k.name+"/"+id+"/folder", map[string]any{"folderId": target}, nil)
}
