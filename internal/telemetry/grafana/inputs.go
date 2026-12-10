package grafana

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Data source kinds (internal/telemetry/sources) that Grafana plugin IDs
// map to.
const (
	KindPrometheus     = "prometheus"
	KindLoki           = "loki"
	KindInfluxDB       = "influxdb"
	KindPostgres       = "postgres"
	KindMySQL          = "mysql"
	KindElasticsearch  = "elasticsearch"
	KindCloudWatch     = "cloudwatch"
	KindZabbix         = "zabbix"
	KindJSON           = "json"
	KindJaeger         = "jaeger"
	KindTempo          = "tempo"
	KindMSSQL          = "mssql"
	KindGraphite       = "graphite"
	KindClickHouse     = "clickhouse"
	KindAzureMonitor   = "azuremonitor"
	KindCloudMonitor   = "cloudmonitoring"
	KindZipkin         = "zipkin"
	KindSQLite         = "sqlite"
	KindCSV            = "csv"
	KindGoogleSheets   = "googlesheets"
	KindMixed          = "mixed"
	KindDashboard      = "dashboard"
	KindWMIAnnotations = "wmi-annotations"
)

// Built-in Grafana data source uids.
const (
	MixedUID     = "-- Mixed --"
	DashboardUID = "-- Dashboard --"
	GrafanaUID   = "-- Grafana --"
)

var pluginKinds = map[string]string{
	"prometheus":                        KindPrometheus,
	"loki":                              KindLoki,
	"influxdb":                          KindInfluxDB,
	"grafana-postgresql-datasource":     KindPostgres,
	"postgres":                          KindPostgres,
	"mysql":                             KindMySQL,
	"elasticsearch":                     KindElasticsearch,
	"grafana-opensearch-datasource":     KindElasticsearch,
	"cloudwatch":                        KindCloudWatch,
	"alexanderzobnin-zabbix-datasource": KindZabbix,
	"yesoreyeram-infinity-datasource":   KindJSON,
	"marcusolsson-json-datasource":      KindJSON,
	"jaeger":                            KindJaeger,
	"tempo":                             KindTempo,
	"mssql":                             KindMSSQL,
	"grafana-mssql-datasource":          KindMSSQL,
	"graphite":                          KindGraphite,
	"grafana-clickhouse-datasource":     KindClickHouse,
	"grafana-azure-monitor-datasource":  KindAzureMonitor,
	"stackdriver":                       KindCloudMonitor,
	"zipkin":                            KindZipkin,
	"frser-sqlite-datasource":           KindSQLite,
	"marcusolsson-csv-datasource":       KindCSV,
	"grafana-googlesheets-datasource":   KindGoogleSheets,
	MixedUID:                            KindMixed,
	"mixed":                             KindMixed,
	DashboardUID:                        KindDashboard,
	"dashboard":                         KindDashboard,
	"grafana":                           KindWMIAnnotations,
	GrafanaUID:                          KindWMIAnnotations,
	"testdata":                          KindWMIAnnotations,
	"grafana-testdata-datasource":       KindWMIAnnotations,
	// WeManageIt's own sources, so exported dashboards re-import cleanly.
	"wmi-metrics":     KindPrometheus,
	"wmi-logs":        KindLoki,
	"wmi-traces":      KindTempo,
	"wmi-annotations": KindWMIAnnotations,
}

// KindFor maps a Grafana plugin id (or built-in uid) to a data source kind;
// "" when there is no WeManageIt equivalent.
func KindFor(pluginID string) string { return pluginKinds[pluginID] }

// builtinRef reports whether a uid or name is one of Grafana's built-in
// pseudo data sources, which are never inputs.
func builtinRef(s string) bool {
	switch s {
	case MixedUID, DashboardUID, GrafanaUID, "grafana", "default", "wmi-metrics", "wmi-logs", "wmi-traces", "wmi-annotations":
		return true
	}
	return false
}

// Input is something the importer needs from the user: a data source to
// point a reference at, or a constant's value.
type Input struct {
	Name        string `json:"name"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	// Type is "datasource" or "constant".
	Type       string `json:"type"`
	PluginID   string `json:"pluginId,omitempty"`
	PluginName string `json:"pluginName,omitempty"`
	// Kind is the WeManageIt data source kind for PluginID ("" if none).
	Kind string `json:"kind,omitempty"`
	// Value is a constant's default.
	Value string `json:"value,omitempty"`
	// Declared is true for __inputs entries, false for references found
	// only in panels, variables or annotations ({type, uid} objects with a
	// concrete uid, legacy data source names, undeclared ${DS_X}).
	Declared bool `json:"declared"`
	// UsedBy lists where the input is referenced ("panel 4", "variable job").
	UsedBy []string `json:"usedBy,omitempty"`
}

var varRef = regexp.MustCompile(`^\$\{?([A-Za-z0-9_]+)(?::[^}]*)?\}?$`)

// refName returns the input or variable name in "${DS_X}" / "$DS_X".
func refName(s string) (string, bool) {
	m := varRef.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	return m[1], true
}

type dsRef struct {
	typ, uid string // uid holds the legacy name for string references
	isString bool
}

func parseRef(v any) (dsRef, bool) {
	switch x := v.(type) {
	case string:
		if x == "" {
			return dsRef{}, false
		}
		return dsRef{uid: x, isString: true}, true
	case map[string]any:
		uid, typ := str(x["uid"]), str(x["type"])
		if uid == "" && typ == "" {
			return dsRef{}, false
		}
		return dsRef{typ: typ, uid: uid}, true
	}
	return dsRef{}, false
}

func (d *Dashboard) variableNames() map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, v := range d.Templating {
		if n := str(v["name"]); n != "" {
			out[n] = v
		}
	}
	return out
}

// eachRef calls fn for every datasource reference in the dashboard, with a
// label of where it is.
func (d *Dashboard) eachRef(fn func(where string, ref any)) {
	d.walkPanels(func(p *Panel) {
		where := fmt.Sprintf("panel %d", p.ID)
		if v, ok := p.Fields["datasource"]; ok {
			fn(where, v)
		}
		for _, t := range asList(p.Fields["targets"]) {
			if v, ok := asMap(t)["datasource"]; ok {
				fn(where, v)
			}
		}
	})
	for _, uid := range sortedElementUIDs(d.Elements) {
		m, err := decodeObject(d.Elements[uid].Model)
		if err != nil {
			continue
		}
		where := "library panel " + uid
		if v, ok := m["datasource"]; ok {
			fn(where, v)
		}
		for _, t := range asList(m["targets"]) {
			if v, ok := asMap(t)["datasource"]; ok {
				fn(where, v)
			}
		}
	}
	for _, v := range d.Templating {
		if ds, ok := v["datasource"]; ok {
			fn("variable "+str(v["name"]), ds)
		}
	}
	for _, a := range d.Annotations {
		if ds, ok := a["datasource"]; ok {
			fn("annotation "+str(a["name"]), ds)
		}
	}
}

func sortedElementUIDs(m map[string]LibraryElement) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Inputs lists what an import needs: declared __inputs (data sources and
// constants) first, in order, then data source references found in
// panels, targets, variables and annotations that are not declared.
// References to dashboard variables ($ds) and built-ins (-- Mixed --,
// -- Dashboard --, -- Grafana --) are not inputs.
func Inputs(d *Dashboard) []Input {
	if d == nil {
		return nil
	}
	vars := d.variableNames()
	byName := map[string]*Input{}
	var declared []*Input
	for _, in := range d.Inputs {
		i := &Input{Name: in.Name, Label: in.Label, Description: in.Description, Type: in.Type,
			PluginID: in.PluginID, PluginName: in.PluginName, Value: in.Value, Declared: true}
		if i.Type == "datasource" {
			i.Kind = KindFor(i.PluginID)
		}
		byName[i.Name] = i
		declared = append(declared, i)
	}
	implicit := map[string]*Input{}
	d.eachRef(func(where string, v any) {
		r, ok := parseRef(v)
		if !ok {
			return
		}
		name := ""
		if n, ok := refName(r.uid); ok {
			if _, isVar := vars[n]; isVar {
				return
			}
			name = n
		} else if r.uid == "" || builtinRef(r.uid) {
			return
		}
		if name != "" {
			if in, ok := byName[name]; ok {
				in.UsedBy = appendUnique(in.UsedBy, where)
				if in.PluginID == "" && r.typ != "" {
					in.PluginID, in.Kind = r.typ, KindFor(r.typ)
				}
				return
			}
		} else {
			name = r.uid
		}
		in, ok := implicit[name]
		if !ok {
			in = &Input{Name: name, Label: name, Type: "datasource"}
			implicit[name] = in
		}
		if in.PluginID == "" && r.typ != "" && !strings.HasPrefix(r.typ, "$") {
			in.PluginID, in.Kind = r.typ, KindFor(r.typ)
		}
		in.UsedBy = appendUnique(in.UsedBy, where)
	})
	out := make([]Input, 0, len(declared)+len(implicit))
	for _, i := range declared {
		out = append(out, *i)
	}
	names := make([]string, 0, len(implicit))
	for n := range implicit {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, *implicit[n])
	}
	return out
}

// ApplyInputs points data source inputs at local data source uids
// (datasources: input name → local uid) and fills constants (constants:
// input name → value; a declared constant's default is used when absent).
// "${NAME}" is replaced in every string, as Grafana's import does; implicit
// references (a concrete uid or a legacy data source name) are replaced in
// datasource positions only. A rewritten reference becomes {type, uid}
// with the Grafana plugin id as type. Inputs without a mapping are left.
func ApplyInputs(d *Dashboard, datasources map[string]string, constants map[string]string) error {
	if d == nil {
		return errors.New("no dashboard")
	}
	inputs := Inputs(d)
	known := map[string]Input{}
	for _, in := range inputs {
		known[in.Name] = in
	}
	for name := range datasources {
		if in, ok := known[name]; !ok || in.Type != "datasource" {
			return fmt.Errorf("%q is not a data source input of this dashboard", name)
		}
	}
	// Substitutions inside strings: ${NAME} for declared inputs.
	subst := map[string]string{}
	for _, in := range inputs {
		if !in.Declared {
			continue
		}
		switch in.Type {
		case "datasource":
			if uid, ok := datasources[in.Name]; ok {
				subst[in.Name] = uid
			}
		case "constant":
			if v, ok := constants[in.Name]; ok {
				subst[in.Name] = v
			} else {
				subst[in.Name] = in.Value
			}
		}
	}
	// Whole-reference replacements in datasource positions.
	type target struct{ uid, plugin string }
	refs := map[string]target{}
	for _, in := range inputs {
		if in.Type != "datasource" {
			continue
		}
		if uid, ok := datasources[in.Name]; ok {
			refs[in.Name] = target{uid, in.PluginID}
		}
	}
	replace := func(s string) string {
		if !strings.Contains(s, "$") {
			return s
		}
		for name, v := range subst {
			s = strings.ReplaceAll(s, "${"+name+"}", v)
		}
		return s
	}
	rewriteRef := func(v any) any {
		r, ok := parseRef(v)
		if !ok {
			return v
		}
		name := r.uid
		if n, ok := refName(r.uid); ok {
			name = n
		}
		t, ok := refs[name]
		if !ok {
			return v
		}
		typ := r.typ
		if typ == "" || strings.HasPrefix(typ, "$") {
			typ = t.plugin
		}
		out := map[string]any{"uid": t.uid}
		if typ != "" {
			out["type"] = typ
		}
		return out
	}
	var walk func(v any, key string) any
	walk = func(v any, key string) any {
		if key == "datasource" {
			v = rewriteRef(v)
		}
		switch x := v.(type) {
		case string:
			return replace(x)
		case map[string]any:
			for k, e := range x {
				x[k] = walk(e, k)
			}
			return x
		case []any:
			for i, e := range x {
				x[i] = walk(e, "")
			}
			return x
		}
		return v
	}
	d.walkPanels(func(p *Panel) {
		p.Title = replace(p.Title)
		walk(p.Fields, "")
	})
	for _, list := range [][]map[string]any{d.Templating, d.Annotations, d.Links} {
		for _, m := range list {
			walk(m, "")
		}
	}
	for uid, e := range d.Elements {
		m, err := decodeObject(e.Model)
		if err != nil {
			continue
		}
		walk(m, "")
		if b, err := marshal(m); err == nil {
			e.Model = b
			d.Elements[uid] = e
		}
	}
	d.Title = replace(d.Title)
	d.Description = replace(d.Description)
	// The inputs are consumed.
	var left []InputDecl
	for _, in := range d.Inputs {
		if _, done := subst[in.Name]; !done {
			left = append(left, in)
		}
	}
	d.Inputs = left
	return nil
}
