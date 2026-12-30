package inventory

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Plugin intake (§9): the clean interface Plugin API 6's contributes.assets
// calls. The plugins module validates the manifest, runs the handler in
// the plugin runtime (its egress allowlist and the SSRF guard apply), and
// hands each page of the reply here. Plugins never read the inventory.

// PluginAssetType is a declared asset type (contributes.assets.types).
type PluginAssetType struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Category string `json:"category"`
	// Class is an optional shared class across plugins (cloud.server,
	// storage.bucket …) the map and filters group by.
	Class    string `json:"class"`
	Icon     string `json:"icon"`
	Hardware bool   `json:"hardware"`
	// Facts are the only fact keys kept; Tracked ones are recorded in
	// history.
	Facts []PluginFact `json:"facts"`
	// Identifiers are the schemes the handler may report for this type.
	Identifiers []string `json:"identifiers"`
	// HardwareFacts names facts that fill manufacturer, model and serial.
	HardwareFacts map[string]string `json:"hardwareFacts"`
	// Health maps a fact's value to a health state.
	Health *PluginHealth `json:"health"`
	// Bind ("server", "stack", "swarm") makes the assets readable by whoever
	// reads the Core asset they correlate with on trusted identifiers.
	Bind string `json:"bind"`
}

// PluginFact is a declared fact.
type PluginFact struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Tracked bool   `json:"track"`
	Format  string `json:"format"`
}

// PluginHealth maps a fact to a health state.
type PluginHealth struct {
	Key     string            `json:"key"`
	Map     map[string]string `json:"map"`
	Default string            `json:"default"`
}

// PluginRelationType maps a plugin's relation verb to a Core edge type, or
// to same-as (a correlation hint).
type PluginRelationType struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Label   string `json:"label"`
	Reverse bool   `json:"reverse"`
}

// PluginContribution is one plugin's contributes.assets, as validated.
type PluginContribution struct {
	Plugin    string               `json:"plugin"`
	Types     []PluginAssetType    `json:"types"`
	Relations []PluginRelationType `json:"relations"`
	Interval  time.Duration        `json:"interval"`
}

// PluginRef names a plugin asset, or a Core asset by identifier
// ("mac:…"), as an end of a relation.
type PluginRef struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
}

// PluginAsset is one asset in a handler's reply.
type PluginAsset struct {
	Type        string         `json:"type"`
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Facts       map[string]any `json:"facts"`
	Identifiers map[string]any `json:"identifiers"`
}

// PluginRelation is one relation in a handler's reply.
type PluginRelation struct {
	From     PluginRef      `json:"from"`
	To       PluginRef      `json:"to"`
	Relation string         `json:"relation"`
	Detail   map[string]any `json:"detail"`
}

// PluginReport is one page of a handler's reply: {assets, relations,
// removed?, complete, cursor?}.
type PluginReport struct {
	Assets    []PluginAsset    `json:"assets"`
	Relations []PluginRelation `json:"relations"`
	Removed   []PluginRef      `json:"removed"`
	Complete  bool             `json:"complete"`
	Cursor    string           `json:"cursor"`
}

// Plugin budgets (§9.2).
const (
	pluginAssets    = 20000
	pluginRelations = 100000
	pluginPages     = 100
	factValueMax    = 1024
)

var (
	typeID     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	pluginKind = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,79}$`)
	categories = []string{"compute", "network", "storage", "data", "web", "security", "monitoring", "cloud", "service", "other"}
	binds      = []string{"", "server", "stack", "swarm"}
)

// ValidateContribution checks a plugin's declaration; the plugins module
// calls it at install, so the review can list what the plugin adds.
func ValidateContribution(c PluginContribution) error {
	if !pluginKind.MatchString(c.Plugin) {
		return errors.New("contributes.assets: the plugin ID is not usable in asset kinds")
	}
	if len(c.Types) == 0 || len(c.Types) > 50 {
		return errors.New("contributes.assets declares 1 to 50 types")
	}
	seen := map[string]bool{}
	for _, t := range c.Types {
		if !typeID.MatchString(t.ID) || seen[t.ID] {
			return errors.New("contributes.assets: type IDs are unique, lower case, up to 40 characters")
		}
		seen[t.ID] = true
		if t.Category != "" && !slices.Contains(categories, t.Category) {
			return errors.New("contributes.assets: category " + t.Category + " is not one of " + strings.Join(categories, ", "))
		}
		if !slices.Contains(binds, t.Bind) {
			return errors.New("contributes.assets: bind is server, stack or swarm")
		}
		if len(t.Facts) > 40 {
			return errors.New("contributes.assets: up to 40 facts per type")
		}
		for _, f := range t.Facts {
			if f.Key == "" || secretish.MatchString(f.Key) {
				return errors.New("contributes.assets: fact " + f.Key + " is empty or looks like a secret")
			}
		}
		for _, s := range t.Identifiers {
			if s == "" || strings.ContainsAny(s, " /") {
				return errors.New("contributes.assets: identifier scheme " + s + " is not valid")
			}
		}
	}
	for _, r := range c.Relations {
		if !typeID.MatchString(r.ID) || (r.Type != SameAs && !slices.Contains(EdgeTypes, r.Type)) {
			return errors.New("contributes.assets: relation " + r.ID + " maps to an unknown type " + r.Type)
		}
	}
	if c.Interval != 0 && (c.Interval < 5*time.Minute || c.Interval > 24*time.Hour) {
		return errors.New("contributes.assets: interval is 5m to 24h")
	}
	return nil
}

// pluginKinds lists registered plugin kinds for GET /kinds.
var pluginRegistry sync.Map // source name → PluginContribution

// RegisterPlugin adds a plugin connection's collector (§9). collect is
// called with "" and then each cursor the handler returns, up to 100
// pages. connection is "" for a plugin with one connection.
func (m *Module) RegisterPlugin(c PluginContribution, connection string, collect func(ctx context.Context, cursor string) (PluginReport, error)) error {
	if err := ValidateContribution(c); err != nil {
		return err
	}
	name := "plugin:" + c.Plugin + ":" + connection
	pluginRegistry.Store(name, c)
	interval := c.Interval
	if interval == 0 {
		interval = 15 * time.Minute
	}
	m.AddSource(Source{Name: name, Interval: interval, Collect: func(ctx context.Context) (Batch, error) {
		return m.pluginBatch(ctx, c, connection, collect)
	}})
	return nil
}

// UnregisterPlugin removes a plugin connection's collector; its assets
// are removed at the next sweep of that source (it is collected once
// more, empty).
func (m *Module) UnregisterPlugin(ctx context.Context, plugin, connection string) {
	name := "plugin:" + plugin + ":" + connection
	pluginRegistry.Delete(name)
	m.RemoveSource(name)
	_, _, _ = m.apply(ctx, name, Batch{Complete: true, Removed: m.sourceKeys(ctx, name)})
	m.bump()
}

func (m *Module) sourceKeys(ctx context.Context, source string) []string {
	rows, err := m.DB.Query(ctx, `SELECT key FROM inventory_assets WHERE source=$1 AND state<>'removed'`, source)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			out = append(out, k)
		}
	}
	return out
}

func pluginKey(plugin, typ, connection, id string) string {
	return plugin + ":" + typ + ":" + connection + "/" + id
}

// pluginBatch turns a handler's pages into a Batch: undeclared facts are
// dropped, values are capped, identifiers are limited to declared schemes
// and relations are mapped to Core's edge types.
func (m *Module) pluginBatch(ctx context.Context, c PluginContribution, connection string, collect func(ctx context.Context, cursor string) (PluginReport, error)) (Batch, error) {
	b := Batch{Complete: true}
	types := map[string]PluginAssetType{}
	for _, t := range c.Types {
		types[t.ID] = t
	}
	relations := map[string]PluginRelationType{}
	for _, r := range c.Relations {
		relations[r.ID] = r
	}
	source := "plugin:" + c.Plugin + ":" + connection
	cursor := ""
	relCount := 0
	var sameAs []PluginRelation
	for page := 0; page < pluginPages; page++ {
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rep, err := collect(pctx, cursor)
		cancel()
		if err != nil {
			return b, err
		}
		if !rep.Complete {
			b.Complete = false
		}
		for _, a := range rep.Assets {
			t, ok := types[a.Type]
			if !ok || a.ID == "" || len(a.ID) > 200 {
				continue
			}
			if len(b.Assets) >= pluginAssets {
				return b, errors.New("The plugin reported more than 20,000 assets")
			}
			facts := map[string]any{}
			for _, f := range t.Facts {
				v, ok := a.Facts[f.Key]
				if !ok {
					continue
				}
				switch x := v.(type) {
				case string:
					facts[f.Key] = trim(x, factValueMax)
				case float64, bool, int, int64:
					facts[f.Key] = x
				}
			}
			if t.Health != nil {
				if v, ok := a.Facts[t.Health.Key].(string); ok {
					if st, ok := t.Health.Map[v]; ok {
						facts["state"] = st
					} else if t.Health.Default != "" {
						facts["state"] = t.Health.Default
					}
				}
			}
			for field, fact := range t.HardwareFacts {
				if v, ok := a.Facts[fact].(string); ok && v != "" {
					facts[map[string]string{"manufacturer": "vendor", "model": "model", "serial": "serial"}[field]] = trim(v, 200)
				} else if field == "manufacturer" && fact != "" && !strings.Contains(fact, " ") {
					// A literal vendor name.
					facts["vendor"] = fact
				}
			}
			if t.Class != "" {
				facts["class"] = t.Class
			}
			asset := Asset{Key: pluginKey(c.Plugin, t.ID, connection, a.ID), Kind: c.Plugin + ":" + t.ID, Name: a.Name, Ref: a.ID, PermKind: "plugin", PermID: c.Plugin, Facts: facts}
			for scheme, raw := range a.Identifiers {
				if !slices.Contains(t.Identifiers, scheme) {
					continue
				}
				var values []string
				switch x := raw.(type) {
				case string:
					values = []string{x}
				case []any:
					for _, v := range x {
						if s, ok := v.(string); ok {
							values = append(values, s)
						}
					}
				}
				for _, v := range values[:min(len(values), 20)] {
					asset.Identifiers = append(asset.Identifiers, Identifier{Scheme: scheme, Value: v, Strength: strengthOf(scheme), Trusted: true})
				}
			}
			b.Assets = append(b.Assets, asset)
		}
		for _, r := range rep.Relations {
			rt, ok := relations[r.Relation]
			if !ok {
				continue
			}
			if relCount++; relCount > pluginRelations {
				return b, errors.New("The plugin reported more than 100,000 relations")
			}
			if rt.Type == SameAs {
				sameAs = append(sameAs, r)
				continue
			}
			from, to := r.From, r.To
			if rt.Reverse {
				from, to = to, from
			}
			e := Edge{Type: rt.Type, Label: rt.Label, Via: rt.ID, Origin: FromPlugin, Rule: "plugin." + rt.ID, Evidence: map[string]any{}}
			for k, v := range r.Detail {
				if !secretish.MatchString(k) {
					if s, ok := v.(string); ok {
						e.Evidence[k] = trim(s, 200)
					} else if _, ok := v.(float64); ok {
						e.Evidence[k] = v
					}
				}
			}
			if from.Identifier != "" {
				e.FromIdent = from.Identifier
			} else if types[from.Type].ID != "" {
				e.From = pluginKey(c.Plugin, from.Type, connection, from.ID)
			}
			if to.Identifier != "" {
				e.ToIdent = to.Identifier
			} else if types[to.Type].ID != "" {
				e.To = pluginKey(c.Plugin, to.Type, connection, to.ID)
			}
			if (e.From == "" && e.FromIdent == "") || (e.To == "" && e.ToIdent == "") {
				continue
			}
			b.Edges = append(b.Edges, e)
		}
		for _, r := range rep.Removed {
			if _, ok := types[r.Type]; ok {
				b.Removed = append(b.Removed, pluginKey(c.Plugin, r.Type, connection, r.ID))
			}
		}
		if rep.Cursor == "" || rep.Cursor == cursor {
			break
		}
		cursor = rep.Cursor
	}
	// A same-as relation adds the Core asset's identifier as a weak hint on
	// the plugin asset, so correlation can suggest the pair; it never
	// merges on the plugin's say-so.
	for _, r := range sameAs {
		if r.To.Identifier == "" || r.From.Type == "" {
			continue
		}
		key := pluginKey(c.Plugin, r.From.Type, connection, r.From.ID)
		scheme, value, ok := strings.Cut(r.To.Identifier, ":")
		if !ok {
			continue
		}
		for i := range b.Assets {
			if b.Assets[i].Key == key {
				b.Assets[i].Identifiers = append(b.Assets[i].Identifiers, Identifier{Scheme: scheme, Value: value, Strength: 1, Trusted: true})
			}
		}
	}
	// Bound types are readable with the Core asset they correlate with.
	for i := range b.Assets {
		t := types[strings.TrimPrefix(b.Assets[i].Kind, c.Plugin+":")]
		if t.Bind != "" {
			b.Assets[i].PermKind = "bound:" + t.Bind
			b.Assets[i].PermID = m.boundTo(ctx, t.Bind, b.Assets[i].Identifiers)
			if b.Assets[i].PermID == "" {
				b.Assets[i].PermKind, b.Assets[i].PermID = "plugin", c.Plugin
			}
		}
	}
	_ = source
	return b, nil
}

// boundTo finds the Core asset of a kind a plugin asset correlates with
// on trusted strong or medium identifiers, and returns its permission ID.
func (m *Module) boundTo(ctx context.Context, kind string, idents []Identifier) string {
	for _, i := range idents {
		if i.Strength < 2 {
			continue
		}
		var permID string
		var n int
		_ = m.DB.QueryRow(ctx, `SELECT min(a.perm_id),count(DISTINCT a.id) FROM inventory_identifiers x JOIN inventory_assets a ON a.id=x.asset_id
 WHERE x.scheme=$1 AND x.value=$2 AND x.trusted AND a.kind=$3 AND a.state<>'removed'`, i.Scheme, normalize(i.Scheme, i.Value), kind).Scan(&permID, &n)
		if n == 1 {
			return permID
		}
	}
	return ""
}

// pluginKindList lists registered plugin types for GET /kinds.
func pluginKindList() []KindInfo {
	var out []KindInfo
	seen := map[string]bool{}
	pluginRegistry.Range(func(_, v any) bool {
		c := v.(PluginContribution)
		for _, t := range c.Types {
			kind := c.Plugin + ":" + t.ID
			if seen[kind] {
				continue
			}
			seen[kind] = true
			k := KindInfo{Kind: kind, Label: t.Label, Category: t.Category, Icon: t.Icon, Hardware: t.Hardware, Plugin: c.Plugin, Facts: []FactInfo{}}
			if k.Label == "" {
				k.Label = t.ID
			}
			for _, f := range t.Facts {
				k.Facts = append(k.Facts, FactInfo{Key: f.Key, Label: f.Label, Tracked: f.Tracked})
			}
			out = append(out, k)
		}
		return true
	})
	slices.SortFunc(out, func(a, b KindInfo) int { return strings.Compare(a.Kind, b.Kind) })
	return out
}

// Named answers the assets that identifiers ("scheme:value") name, in
// order. One that names no asset, or several, is left out: Work links what a
// plugin says a request is about.
func (m *Module) Named(ctx context.Context, identifiers []string) []string {
	out := []string{}
	for _, x := range identifiers {
		scheme, value, ok := strings.Cut(x, ":")
		if value = normalize(scheme, value); !ok || value == "" {
			continue
		}
		var id string
		var n int
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(min(COALESCE(a.merged_into,a.id)::text),''),count(DISTINCT COALESCE(a.merged_into,a.id)) FROM inventory_identifiers i
 JOIN inventory_assets a ON a.id=i.asset_id WHERE i.scheme=$1 AND i.value=$2 AND a.state<>'removed'`, scheme, value).Scan(&id, &n)
		if n == 1 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
