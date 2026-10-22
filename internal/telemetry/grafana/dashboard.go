// Package grafana imports Grafana dashboards, rule files and alerting
// provisioning into WeManageIt's shapes, and exports dashboards back.
//
// It is pure: no network, no database. The steps match the design
// (docs/design/observability-workspace.md §12.1):
//
//	d, warnings, err := Upgrade(raw)        // parse, port Grafana's migrations
//	inputs := Inputs(d)                      // __inputs and datasource references
//	err = ApplyInputs(d, mapping, constants) // point them at local data sources
//	res, err := Convert(d, opts)             // widgets, layout, variables, report
//
// PlanImport runs the four steps in one call.
package grafana

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// GridPos is a panel's place on Grafana's 24-column grid.
type GridPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Panel is one Grafana panel. The fields the importer reasons about are
// typed; every other property (datasource, targets, fieldConfig, options,
// transformations, links, unknown plugin fields…) stays in Fields exactly as
// decoded, with numbers kept as json.Number so nothing is rounded.
type Panel struct {
	ID        int64
	Type      string
	Title     string
	GridPos   *GridPos
	Collapsed bool
	// Panels holds a row's children when the row is collapsed.
	Panels []*Panel
	Fields map[string]any

	// OriginalType is the type before Upgrade migrated the panel.
	OriginalType string
	// Notes are what Upgrade changed, for the report.
	Notes []string
}

// UnmarshalJSON decodes a panel permissively.
func (p *Panel) UnmarshalJSON(b []byte) error {
	m, err := decodeObject(b)
	if err != nil {
		return err
	}
	return p.fromMap(m)
}

func (p *Panel) fromMap(m map[string]any) error {
	*p = Panel{Fields: m}
	if v, ok := m["id"]; ok {
		if n, ok := num(v); ok {
			p.ID = int64(n)
		}
		delete(m, "id")
	}
	if v, ok := m["type"].(string); ok {
		p.Type = v
	}
	delete(m, "type")
	if v, ok := m["title"].(string); ok {
		p.Title = v
	}
	delete(m, "title")
	if g, ok := m["gridPos"].(map[string]any); ok {
		p.GridPos = &GridPos{X: intOf(g["x"]), Y: intOf(g["y"]), W: intOf(g["w"]), H: intOf(g["h"])}
	}
	delete(m, "gridPos")
	if p.Type == "row" {
		p.Collapsed = truthy(m["collapsed"])
		delete(m, "collapsed")
	}
	if list, ok := m["panels"].([]any); ok {
		for _, x := range list {
			cm, ok := x.(map[string]any)
			if !ok {
				continue
			}
			c := &Panel{}
			if err := c.fromMap(cm); err != nil {
				return err
			}
			p.Panels = append(p.Panels, c)
		}
		delete(m, "panels")
	}
	p.OriginalType = p.Type
	return nil
}

// toMap is the panel as Grafana JSON (a fresh top-level map).
func (p *Panel) toMap() map[string]any {
	m := make(map[string]any, len(p.Fields)+6)
	for k, v := range p.Fields {
		m[k] = v
	}
	if p.ID != 0 {
		m["id"] = p.ID
	}
	if p.Type != "" {
		m["type"] = p.Type
	}
	if p.Title != "" || p.Type == "row" {
		m["title"] = p.Title
	}
	if p.GridPos != nil {
		m["gridPos"] = map[string]any{"x": p.GridPos.X, "y": p.GridPos.Y, "w": p.GridPos.W, "h": p.GridPos.H}
	}
	if p.Type == "row" {
		m["collapsed"] = p.Collapsed
		kids := make([]any, 0, len(p.Panels))
		for _, c := range p.Panels {
			kids = append(kids, c.toMap())
		}
		m["panels"] = kids
	} else if len(p.Panels) > 0 {
		kids := make([]any, 0, len(p.Panels))
		for _, c := range p.Panels {
			kids = append(kids, c.toMap())
		}
		m["panels"] = kids
	}
	return m
}

// MarshalJSON writes the panel back as Grafana JSON.
func (p *Panel) MarshalJSON() ([]byte, error) { return marshal(p.toMap()) }

// TimeRange is the dashboard's default range.
type TimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// InputDecl is one entry of a shared dashboard's __inputs.
type InputDecl struct {
	Name        string `json:"name"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type"`
	PluginID    string `json:"pluginId,omitempty"`
	PluginName  string `json:"pluginName,omitempty"`
	Value       string `json:"value,omitempty"`
}

// LibraryElement is one entry of __elements (library panels exported with
// the dashboard).
type LibraryElement struct {
	UID   string          `json:"uid"`
	Name  string          `json:"name"`
	Kind  int             `json:"kind,omitempty"`
	Model json.RawMessage `json:"model,omitempty"`
}

// Dashboard is a parsed Grafana dashboard. Known fields are typed; unknown
// dashboard-level fields stay in Extra as raw JSON.
type Dashboard struct {
	UID           string
	Title         string
	Description   string
	SchemaVersion int
	Version       int
	Tags          []string
	Timezone      string
	WeekStart     string
	Refresh       string
	Time          TimeRange
	TimePicker    map[string]any
	Templating    []map[string]any
	Annotations   []map[string]any
	Links         []map[string]any
	Panels        []*Panel
	// Rows are pre-schema-16 rows; Upgrade turns them into row panels.
	Rows     []map[string]any
	Inputs   []InputDecl
	Elements map[string]LibraryElement
	Extra    map[string]json.RawMessage
}

var dashboardKnown = map[string]bool{
	"uid": true, "title": true, "description": true, "schemaVersion": true, "version": true,
	"tags": true, "timezone": true, "weekStart": true, "refresh": true, "time": true,
	"timepicker": true, "templating": true, "annotations": true, "links": true, "panels": true,
	"rows": true, "__inputs": true, "__elements": true,
}

// UnmarshalJSON decodes a dashboard permissively.
func (d *Dashboard) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw == nil {
		return fmt.Errorf("dashboard must be a JSON object")
	}
	*d = Dashboard{Extra: map[string]json.RawMessage{}}
	for k, v := range raw {
		if !dashboardKnown[k] {
			d.Extra[k] = v
		}
	}
	str := func(k string) string {
		var s string
		if v, ok := raw[k]; ok {
			_ = json.Unmarshal(v, &s)
		}
		return s
	}
	d.UID, d.Title, d.Description = str("uid"), str("title"), str("description")
	d.Timezone, d.WeekStart, d.Refresh = str("timezone"), str("weekStart"), str("refresh")
	for k, dst := range map[string]*int{"schemaVersion": &d.SchemaVersion, "version": &d.Version} {
		if v, ok := raw[k]; ok {
			var n float64
			if json.Unmarshal(v, &n) == nil {
				*dst = int(n)
			}
		}
	}
	if v, ok := raw["tags"]; ok {
		_ = json.Unmarshal(v, &d.Tags)
	}
	if v, ok := raw["time"]; ok {
		_ = json.Unmarshal(v, &d.Time)
	}
	if v, ok := raw["timepicker"]; ok {
		if m, err := decodeObject(v); err == nil {
			d.TimePicker = m
		}
	}
	d.Templating = listOf(raw["templating"])
	d.Annotations = listOf(raw["annotations"])
	if v, ok := raw["links"]; ok {
		d.Links = objects(v)
	}
	if v, ok := raw["rows"]; ok {
		d.Rows = objects(v)
	}
	if v, ok := raw["panels"]; ok && string(bytes.TrimSpace(v)) != "null" {
		if err := json.Unmarshal(v, &d.Panels); err != nil {
			return fmt.Errorf("panels: %w", err)
		}
	}
	if v, ok := raw["__inputs"]; ok {
		_ = json.Unmarshal(v, &d.Inputs)
	}
	if v, ok := raw["__elements"]; ok {
		d.Elements = map[string]LibraryElement{}
		var asMap map[string]LibraryElement
		var asList []LibraryElement
		if json.Unmarshal(v, &asMap) == nil {
			for k, e := range asMap {
				if e.UID == "" {
					e.UID = k
				}
				d.Elements[e.UID] = e
			}
		} else if json.Unmarshal(v, &asList) == nil {
			for _, e := range asList {
				d.Elements[e.UID] = e
			}
		}
	}
	return nil
}

// MarshalJSON writes the dashboard as Grafana JSON.
func (d *Dashboard) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	for k, v := range d.Extra {
		m[k] = v
	}
	m["uid"] = d.UID
	m["title"] = d.Title
	if d.Description != "" {
		m["description"] = d.Description
	}
	m["schemaVersion"] = d.SchemaVersion
	if d.Version != 0 {
		m["version"] = d.Version
	}
	m["tags"] = nonNilStrings(d.Tags)
	if d.Timezone != "" {
		m["timezone"] = d.Timezone
	}
	if d.WeekStart != "" {
		m["weekStart"] = d.WeekStart
	}
	m["refresh"] = d.Refresh
	m["time"] = d.Time
	if d.TimePicker != nil {
		m["timepicker"] = d.TimePicker
	}
	m["templating"] = map[string]any{"list": nonNilMaps(d.Templating)}
	m["annotations"] = map[string]any{"list": nonNilMaps(d.Annotations)}
	m["links"] = nonNilMaps(d.Links)
	panels := make([]any, 0, len(d.Panels))
	for _, p := range d.Panels {
		panels = append(panels, p.toMap())
	}
	m["panels"] = panels
	if len(d.Rows) > 0 {
		m["rows"] = d.Rows
	}
	if len(d.Inputs) > 0 {
		m["__inputs"] = d.Inputs
	}
	if len(d.Elements) > 0 {
		m["__elements"] = d.Elements
	}
	return marshal(m)
}

// walkPanels calls fn for every panel, including collapsed rows' children.
func (d *Dashboard) walkPanels(fn func(p *Panel)) {
	var walk func(ps []*Panel)
	walk = func(ps []*Panel) {
		for _, p := range ps {
			fn(p)
			walk(p.Panels)
		}
	}
	walk(d.Panels)
}

func listOf(raw json.RawMessage) []map[string]any {
	if len(raw) == 0 {
		return nil
	}
	m, err := decodeObject(raw)
	if err != nil {
		return nil
	}
	list, _ := m["list"].([]any)
	return mapsOf(list)
}

func objects(raw json.RawMessage) []map[string]any {
	v, err := decodeAny(raw)
	if err != nil {
		return nil
	}
	list, _ := v.([]any)
	return mapsOf(list)
}

func mapsOf(list []any) []map[string]any {
	var out []map[string]any
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilMaps(s []map[string]any) []map[string]any {
	if s == nil {
		return []map[string]any{}
	}
	return s
}

func decodeAny(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func decodeObject(b []byte) (map[string]any, error) {
	v, err := decodeAny(b)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a JSON object")
	}
	return m, nil
}

// marshal encodes without HTML escaping, so "<" in markdown stays readable.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// marshalIndent is marshal with two-space indentation, for files people read.
func marshalIndent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
