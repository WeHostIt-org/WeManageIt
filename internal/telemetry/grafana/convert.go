package grafana

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Widget is one dashboard widget in the dashboards module's shape.
type Widget struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Title  string          `json:"title,omitempty"`
	Config json.RawMessage `json:"config,omitempty"`
}

// Item is one layout entry in the dashboards module's shape.
type Item struct {
	ID string `json:"i"`
	X  int    `json:"x"`
	Y  int    `json:"y"`
	W  int    `json:"w"`
	H  int    `json:"h"`
}

// Time holds the dashboard's time settings.
type Time struct {
	From                 string   `json:"from"`
	To                   string   `json:"to"`
	Timezone             string   `json:"timezone,omitempty"`
	Refresh              string   `json:"refresh,omitempty"`
	HidePicker           bool     `json:"hidePicker,omitempty"`
	WeekStart            string   `json:"weekStart,omitempty"`
	RefreshIntervals     []string `json:"refreshIntervals,omitempty"`
	FiscalYearStartMonth int      `json:"fiscalYearStartMonth,omitempty"`
}

// DraftRule is a legacy panel alert carried for review. Nothing evaluates it.
type DraftRule struct {
	Title        string            `json:"title"`
	PanelID      int64             `json:"panelId"`
	WidgetID     string            `json:"widgetId"`
	Conditions   json.RawMessage   `json:"conditions"`
	Targets      json.RawMessage   `json:"targets,omitempty"`
	Datasource   json.RawMessage   `json:"datasource,omitempty"`
	For          string            `json:"for,omitempty"`
	Frequency    string            `json:"frequency,omitempty"`
	NoDataState  string            `json:"noDataState,omitempty"`
	ExecErrState string            `json:"execErrState,omitempty"`
	Message      string            `json:"message,omitempty"`
	Labels       map[string]string `json:"labels,omitempty"`
	Notes        []string          `json:"notes,omitempty"`
}

// Panel outcomes in the report.
const (
	OutcomeAsIs        = "as-is"
	OutcomeChanged     = "changed"
	OutcomePlaceholder = "placeholder"
)

// PanelReport says what happened to one panel.
type PanelReport struct {
	PanelID     int64    `json:"panelId"`
	WidgetID    string   `json:"widgetId"`
	Title       string   `json:"title"`
	GrafanaType string   `json:"grafanaType"`
	WidgetType  string   `json:"widgetType"`
	Outcome     string   `json:"outcome"`
	Notes       []string `json:"notes,omitempty"`
}

// Report is the conversion report shown before saving and kept in
// provenance.
type Report struct {
	Panels       []PanelReport `json:"panels"`
	AsIs         int           `json:"asIs"`
	Changed      int           `json:"changed"`
	Placeholders int           `json:"placeholders"`
	Warnings     []string      `json:"warnings,omitempty"`
}

// ConvertOptions tune Convert.
type ConvertOptions struct {
	// KeepColours keeps imported colours instead of mapping them to the
	// Graphite palette (decision 8).
	KeepColours bool
	// Native is true when Prometheus-like data sources point at the
	// native WeManageIt metrics store, whose PromQL is a subset.
	Native bool
	// CheckPromQL parses an expression against the native subset. Nil
	// skips the check.
	CheckPromQL func(expr string) error
	// LibraryPanels are library panel models by uid (they override
	// __elements in the file).
	LibraryPanels map[string]json.RawMessage
	// DefaultKind is the kind of the default data source (a panel without
	// one). Empty means prometheus.
	DefaultKind string
}

// Result is a converted dashboard in WeManageIt's shapes.
type Result struct {
	UID         string           `json:"uid"`
	Title       string           `json:"title"`
	Description string           `json:"description,omitempty"`
	Tags        []string         `json:"tags"`
	Columns     int              `json:"columns"`
	Time        Time             `json:"time"`
	Variables   []map[string]any `json:"variables"`
	Annotations []map[string]any `json:"annotations"`
	Links       []map[string]any `json:"links"`
	Widgets     []Widget         `json:"widgets"`
	Layout      []Item           `json:"layout"`
	DraftRules  []DraftRule      `json:"draftRules,omitempty"`
	KeepColours bool             `json:"keepColours"`
	Report      Report           `json:"report"`
}

// widgetTypes maps supported Grafana panel types to widget types.
var widgetTypes = map[string]string{
	"timeseries": "obs.timeseries", "stat": "obs.stat", "gauge": "obs.gauge", "bargauge": "obs.bargauge",
	"barchart": "obs.barchart", "table": "obs.table", "heatmap": "obs.heatmap", "histogram": "obs.histogram",
	"logs": "obs.logs", "traces": "obs.traces", "flamegraph": "obs.flamegraph", "nodeGraph": "obs.nodegraph", "geomap": "obs.geomap",
	"state-timeline": "obs.statetimeline", "status-history": "obs.statushistory", "text": "obs.text",
	"alertlist": "obs.alertlist", "piechart": "obs.piechart", "dashlist": "obs.dashlist", "annolist": "obs.annolist",
	"xychart": "obs.xychart", "trend": "obs.trend", "candlestick": "obs.candlestick", "canvas": "obs.canvas", "news": "feed",
}

// grafanaTypes is the reverse, for export.
var grafanaTypes = map[string]string{
	"obs.timeseries": "timeseries", "obs.stat": "stat", "obs.gauge": "gauge", "obs.bargauge": "bargauge",
	"obs.barchart": "barchart", "obs.table": "table", "obs.heatmap": "heatmap", "obs.histogram": "histogram",
	"obs.logs": "logs", "obs.traces": "traces", "obs.flamegraph": "flamegraph", "obs.nodegraph": "nodeGraph", "obs.geomap": "geomap",
	"obs.statetimeline": "state-timeline", "obs.statushistory": "status-history", "obs.text": "text",
	"obs.alertlist": "alertlist", "obs.piechart": "piechart", "obs.dashlist": "dashlist", "obs.annolist": "annolist",
	"obs.xychart": "xychart", "obs.trend": "trend", "obs.candlestick": "candlestick", "obs.canvas": "canvas",
	"feed": "news",
}

// Widget types that are not Grafana panels.
const (
	RowWidget         = "obs.row"
	PlaceholderWidget = "obs.placeholder"
)

var deferredReasons = map[string]string{
	"datagrid":       "Datagrid panels aren't supported: they edit data in the browser. The original is kept.",
	"welcome":        "The Welcome panel has no WeManageIt equivalent. The original is kept.",
	"gettingstarted": "The Getting started panel has no WeManageIt equivalent. The original is kept.",
	"debug":          "The Debug panel has no WeManageIt equivalent. The original is kept.",
}

func placeholderReason(t string) string {
	if r, ok := deferredReasons[t]; ok {
		return r
	}
	if t == "" {
		return "The panel has no type. The original is kept."
	}
	return fmt.Sprintf("Panel plugin %q isn't supported: plugins from the Grafana catalog don't run in WeManageIt. The original is kept.", t)
}

// configDropped are panel properties that live elsewhere in a widget.
var configDropped = []string{"id", "gridPos", "type", "title", "alert", "panels", "collapsed", "pluginVersion"}

// variableFields are the variable properties carried over.
var variableFields = []string{"name", "label", "type", "query", "definition", "datasource", "regex", "sort",
	"refresh", "multi", "includeAll", "allValue", "current", "options", "hide", "auto", "auto_count", "auto_min",
	"description", "filters"}

var variableTypes = map[string]bool{"query": true, "custom": true, "constant": true, "textbox": true,
	"interval": true, "datasource": true, "adhoc": true}

type converter struct {
	d       *Dashboard
	opts    ConvertOptions
	res     *Result
	used    map[string]bool
	library map[string]map[string]any
	vars    map[string]map[string]any
	inputs  map[string]Input
}

// Convert turns an upgraded dashboard into widgets, a 24-column layout,
// variables, annotations, links, time settings, draft rules and a report.
func Convert(d *Dashboard, opts ConvertOptions) (*Result, error) {
	if d == nil {
		return nil, errors.New("no dashboard")
	}
	if len(d.Rows) > 0 {
		return nil, errors.New("the dashboard still has legacy rows; run Upgrade first")
	}
	if opts.DefaultKind == "" {
		opts.DefaultKind = KindPrometheus
	}
	c := &converter{d: d, opts: opts, used: map[string]bool{}, library: map[string]map[string]any{},
		vars: d.variableNames(), inputs: map[string]Input{}}
	for _, in := range Inputs(d) {
		c.inputs[in.Name] = in
	}
	for uid, e := range d.Elements {
		if m, err := decodeObject(e.Model); err == nil {
			c.library[uid] = m
		}
	}
	for uid, raw := range opts.LibraryPanels {
		if m, err := decodeObject(raw); err == nil {
			c.library[uid] = m
		}
	}
	r := &Result{UID: d.UID, Title: d.Title, Description: d.Description, Tags: nonNilStrings(d.Tags),
		Columns: 24, KeepColours: opts.KeepColours, Variables: []map[string]any{}, Annotations: []map[string]any{},
		Links: []map[string]any{}, Widgets: []Widget{}, Layout: []Item{}}
	c.res = r

	r.Time = Time{From: d.Time.From, To: d.Time.To, Timezone: d.Timezone, Refresh: d.Refresh, WeekStart: d.WeekStart}
	if r.Time.From == "" {
		r.Time.From = "now-6h"
	}
	if r.Time.To == "" {
		r.Time.To = "now"
	}
	if d.TimePicker != nil {
		r.Time.HidePicker = truthy(d.TimePicker["hidden"])
		for _, ri := range asList(d.TimePicker["refresh_intervals"]) {
			if s := str(ri); s != "" {
				r.Time.RefreshIntervals = append(r.Time.RefreshIntervals, s)
			}
		}
	}
	if raw, ok := d.Extra["fiscalYearStartMonth"]; ok {
		var n int
		if json.Unmarshal(raw, &n) == nil {
			r.Time.FiscalYearStartMonth = n
		}
	}

	for _, v := range d.Templating {
		out := map[string]any{}
		for _, k := range variableFields {
			if x, ok := v[k]; ok {
				out[k] = deepCopy(x)
			}
		}
		t := str(v["type"])
		if !variableTypes[t] {
			r.Report.Warnings = append(r.Report.Warnings, fmt.Sprintf("Variable %q has type %q, which WeManageIt doesn't support; it was kept but won't resolve.", str(v["name"]), t))
		}
		r.Variables = append(r.Variables, out)
	}
	for _, a := range d.Annotations {
		if truthy(a["builtIn"]) {
			continue // our dashboards provide "Annotations & Alerts"
		}
		out := deepCopy(a).(map[string]any)
		if !opts.KeepColours {
			if _, changes := mapColours(out); len(changes) > 0 {
				r.Report.Warnings = append(r.Report.Warnings, fmt.Sprintf("Annotation %q: colours mapped to the Graphite palette (%s).", str(a["name"]), strings.Join(changes, ", ")))
			}
		}
		r.Annotations = append(r.Annotations, out)
	}
	for _, l := range d.Links {
		r.Links = append(r.Links, deepCopy(l).(map[string]any))
	}

	// Panels, with rows followed by their children.
	var row *rowState
	for _, p := range d.Panels {
		if p.Type == "row" {
			row = c.addRow(p)
			continue
		}
		id := c.addPanel(p)
		if row != nil && !row.collapsed {
			row.children = append(row.children, id)
			row.flush()
		}
	}

	for _, pr := range r.Report.Panels {
		switch pr.Outcome {
		case OutcomeAsIs:
			r.Report.AsIs++
		case OutcomeChanged:
			r.Report.Changed++
		case OutcomePlaceholder:
			r.Report.Placeholders++
		}
	}
	return r, nil
}

type rowState struct {
	collapsed bool
	children  []string
	flush     func()
}

func (c *converter) widgetID(p *Panel) string {
	base := fmt.Sprintf("p%d", p.ID)
	id := base
	for n := 2; c.used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	c.used[id] = true
	return id
}

func (c *converter) addRow(p *Panel) *rowState {
	id := c.widgetID(p)
	repeat := str(p.Fields["repeat"])
	idx := len(c.res.Widgets)
	c.res.Widgets = append(c.res.Widgets, Widget{ID: id, Type: RowWidget, Title: p.Title})
	y := 0
	if p.GridPos != nil {
		y = p.GridPos.Y
	}
	c.res.Layout = append(c.res.Layout, Item{ID: id, X: 0, Y: y, W: 24, H: 1})
	rep := PanelReport{PanelID: p.ID, WidgetID: id, Title: p.Title, GrafanaType: "row", WidgetType: RowWidget, Outcome: OutcomeAsIs}
	c.res.Report.Panels = append(c.res.Report.Panels, rep)
	st := &rowState{collapsed: p.Collapsed}
	st.flush = func() {
		cfg := map[string]any{"collapsed": st.collapsed, "repeat": repeat, "title": p.Title, "panels": nonNilStrings(st.children)}
		if rd := str(p.Fields["repeatDirection"]); rd != "" {
			cfg["repeatDirection"] = rd
		}
		b, _ := marshal(cfg)
		c.res.Widgets[idx].Config = b
	}
	for _, child := range p.Panels {
		st.children = append(st.children, c.addPanel(child))
	}
	if len(p.Panels) > 0 && !p.Collapsed {
		c.res.Report.Warnings = append(c.res.Report.Warnings, fmt.Sprintf("Expanded row %q held nested panels; they were placed after it.", p.Title))
	}
	st.flush()
	return st
}

// addPanel converts one non-row panel and returns its widget id.
func (c *converter) addPanel(p *Panel) string {
	id := c.widgetID(p)
	notes := append([]string(nil), p.Notes...)
	grafanaType := p.OriginalType
	if grafanaType == "" {
		grafanaType = p.Type
	}
	fields := deepCopy(p.Fields).(map[string]any)
	ptype, title := p.Type, p.Title

	placeholder := func(reason string) {
		orig := normalize(p.toMap())
		cfg := map[string]any{"grafanaType": grafanaType, "original": orig, "reason": reason}
		b, _ := marshal(cfg)
		c.res.Widgets = append(c.res.Widgets, Widget{ID: id, Type: PlaceholderWidget, Title: p.Title, Config: b})
		c.res.Layout = append(c.res.Layout, c.item(id, p))
		c.res.Report.Panels = append(c.res.Report.Panels, PanelReport{PanelID: p.ID, WidgetID: id, Title: p.Title,
			GrafanaType: grafanaType, WidgetType: PlaceholderWidget, Outcome: OutcomePlaceholder, Notes: append(notes, reason)})
	}

	// Library panels.
	if lp := asMap(fields["libraryPanel"]); lp != nil {
		uid, name := str(lp["uid"]), str(lp["name"])
		if name == "" {
			name = uid
		}
		if model, ok := c.library[uid]; ok {
			m := deepCopy(model).(map[string]any)
			lib := &Panel{}
			_ = lib.fromMap(m)
			migratePanel(lib)
			for k, v := range lib.Fields {
				if _, has := fields[k]; !has {
					fields[k] = v
				}
			}
			if ptype == "" {
				ptype = lib.Type
				grafanaType = lib.OriginalType
			}
			if title == "" {
				title = lib.Title
			}
			notes = append(notes, lib.Notes...)
			notes = append(notes, fmt.Sprintf("Library panel %q was inlined.", name))
		} else if ptype == "" || (fields["targets"] == nil && fields["options"] == nil && fields["fieldConfig"] == nil) {
			grafanaType = "library-panel"
			placeholder(fmt.Sprintf("library panel %s not found", name))
			return id
		}
	}

	wtype, ok := widgetTypes[ptype]
	if !ok {
		placeholder(placeholderReason(ptype))
		return id
	}
	switch ptype {
	case "canvas":
		if n := canvasUnsupported(fields); n > 0 {
			notes = append(notes, fmt.Sprintf("%d canvas elements of kinds WeManageIt does not draw were kept as text boxes.", n))
		}
	case "news":
		notes = append(notes, "The News panel became a Feed widget.")
		fields["url"] = str(asMap(fields["options"])["feedUrl"])
	}

	// Legacy alert → draft rule.
	if al := asMap(fields["alert"]); al != nil {
		dr := DraftRule{Title: str(al["name"]), PanelID: p.ID, WidgetID: id, For: str(al["for"]),
			Frequency: str(al["frequency"]), NoDataState: str(al["noDataState"]),
			ExecErrState: str(al["executionErrorState"]), Message: str(al["message"])}
		if dr.Title == "" {
			dr.Title = title
		}
		dr.Conditions, _ = marshal(al["conditions"])
		if t, ok := fields["targets"]; ok {
			dr.Targets, _ = marshal(t)
		}
		if ds, ok := fields["datasource"]; ok {
			dr.Datasource, _ = marshal(ds)
		}
		if tags := asMap(al["alertRuleTags"]); len(tags) > 0 {
			dr.Labels = map[string]string{}
			for k, v := range tags {
				dr.Labels[k] = str(v)
			}
		}
		for _, n := range asList(al["notifications"]) {
			nm := asMap(n)
			who := str(nm["uid"])
			if who == "" {
				who = str(nm["id"])
			}
			dr.Notes = append(dr.Notes, fmt.Sprintf("Notified channel %s in Grafana; pick an Alerter.", who))
		}
		dr.Notes = append(dr.Notes, "Legacy dashboard alert: review the conditions and save as a rule.")
		c.res.DraftRules = append(c.res.DraftRules, dr)
		notes = append(notes, fmt.Sprintf("Legacy alert %q carried as a draft alert rule for review.", dr.Title))
	}

	for _, k := range configDropped {
		delete(fields, k)
	}

	if !c.opts.KeepColours {
		if _, changes := mapColours(fields); len(changes) > 0 {
			notes = append(notes, "Colours mapped to the Graphite palette: "+strings.Join(changes, ", ")+".")
		}
	}

	if c.opts.Native && c.opts.CheckPromQL != nil {
		notes = append(notes, c.checkQueries(fields)...)
	}

	cfg, _ := marshal(fields)
	c.res.Widgets = append(c.res.Widgets, Widget{ID: id, Type: wtype, Title: title, Config: cfg})
	c.res.Layout = append(c.res.Layout, c.item(id, p))
	outcome := OutcomeAsIs
	if len(notes) > 0 {
		outcome = OutcomeChanged
	}
	c.res.Report.Panels = append(c.res.Report.Panels, PanelReport{PanelID: p.ID, WidgetID: id, Title: title,
		GrafanaType: grafanaType, WidgetType: wtype, Outcome: outcome, Notes: notes})
	return id
}

func (c *converter) item(id string, p *Panel) Item {
	if p.GridPos == nil {
		maxY := 0
		for _, it := range c.res.Layout {
			if it.Y+it.H > maxY {
				maxY = it.Y + it.H
			}
		}
		c.res.Report.Warnings = appendUnique(c.res.Report.Warnings, "Panels without a grid position were placed at the bottom.")
		return Item{ID: id, X: 0, Y: maxY, W: 12, H: 8}
	}
	g := *p.GridPos
	if g.W <= 0 {
		g.W = 12
	}
	if g.W > 24 {
		g.W = 24
	}
	if g.H <= 0 {
		g.H = 8
	}
	if g.X < 0 {
		g.X = 0
	}
	if g.X+g.W > 24 {
		g.X = 24 - g.W
	}
	return Item{ID: id, X: g.X, Y: g.Y, W: g.W, H: g.H}
}

// kindOf resolves a datasource reference to a kind; "" when unknown.
func (c *converter) kindOf(v any) string {
	if v == nil {
		return c.opts.DefaultKind
	}
	r, ok := parseRef(v)
	if !ok {
		return c.opts.DefaultKind
	}
	if n, ok := refName(r.uid); ok {
		if vr, ok := c.vars[n]; ok && str(vr["type"]) == "datasource" {
			return KindFor(str(vr["query"]))
		}
		if in, ok := c.inputs[n]; ok && in.Kind != "" {
			return in.Kind
		}
	}
	if r.typ != "" && !strings.HasPrefix(r.typ, "$") {
		if k := KindFor(r.typ); k != "" {
			return k
		}
		return ""
	}
	if k := KindFor(r.uid); k != "" {
		return k
	}
	if in, ok := c.inputs[r.uid]; ok && in.Kind != "" {
		return in.Kind
	}
	if r.uid == "default" {
		return c.opts.DefaultKind
	}
	return ""
}

func (c *converter) checkQueries(fields map[string]any) []string {
	panelKind := c.kindOf(fields["datasource"])
	var notes []string
	for _, t := range asList(fields["targets"]) {
		tm := asMap(t)
		kind := panelKind
		if ds, ok := tm["datasource"]; ok && ds != nil {
			if k := c.kindOf(ds); k != "" {
				kind = k
			}
		} else if panelKind == KindMixed {
			kind = c.opts.DefaultKind
		}
		if kind != KindPrometheus {
			continue
		}
		expr := str(tm["expr"])
		if strings.TrimSpace(expr) == "" {
			continue
		}
		if err := c.opts.CheckPromQL(c.interpolate(expr)); err != nil {
			ref := str(tm["refId"])
			if ref == "" {
				ref = "?"
			}
			notes = append(notes, fmt.Sprintf("Query %s: %v", ref, err))
		}
	}
	return notes
}

var templateRef = regexp.MustCompile(`\$\{([A-Za-z0-9_.]+)(?::[^}]*)?\}|\[\[([A-Za-z0-9_.]+)(?::[^\]]*)?\]\]|\$([A-Za-z0-9_]+)`)

// interpolate replaces template variables with neutral values so the
// expression parses: durations where a duration belongs, a label-safe
// identifier elsewhere.
func (c *converter) interpolate(expr string) string {
	var b strings.Builder
	last := 0
	for _, m := range templateRef.FindAllStringSubmatchIndex(expr, -1) {
		name := ""
		for g := 1; g <= 3; g++ {
			if m[2*g] >= 0 {
				name = expr[m[2*g]:m[2*g+1]]
			}
		}
		prev := strings.TrimRight(expr[:m[0]], " ")
		durationSpot := strings.HasSuffix(prev, "[") || strings.HasSuffix(prev, ":") || strings.HasSuffix(prev, "offset")
		repl := "wmi_var"
		switch {
		case strings.HasSuffix(name, "_ms"), strings.HasSuffix(name, "_s"), name == "__from", name == "__to":
			repl = "300"
		case strings.HasPrefix(name, "__") && (strings.Contains(name, "interval") || strings.Contains(name, "range")):
			repl = "5m"
		case str(c.vars[name]["type"]) == "interval":
			repl = "5m"
		case durationSpot:
			repl = "5m"
		}
		b.WriteString(expr[last:m[0]])
		b.WriteString(repl)
		last = m[1]
	}
	b.WriteString(expr[last:])
	return b.String()
}

// Plan is an import plan: what the dashboard needs and what it becomes.
type Plan struct {
	UID           string   `json:"uid"`
	Title         string   `json:"title"`
	SchemaVersion int      `json:"schemaVersion"`
	Inputs        []Input  `json:"inputs"`
	Missing       []string `json:"missing,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	Result        *Result  `json:"result"`
}

// PlanImport runs Upgrade, Inputs, ApplyInputs and Convert. Data source
// inputs without a mapping are listed in Missing; the result still
// converts, with those references left as they were.
func PlanImport(raw []byte, datasources, constants map[string]string, opts ConvertOptions) (*Plan, error) {
	d, warnings, err := Upgrade(raw)
	if err != nil {
		return nil, err
	}
	plan := &Plan{UID: d.UID, Title: d.Title, SchemaVersion: d.SchemaVersion, Inputs: Inputs(d), Warnings: warnings}
	for _, in := range plan.Inputs {
		if in.Type == "datasource" {
			if _, ok := datasources[in.Name]; !ok {
				plan.Missing = append(plan.Missing, in.Name)
			}
		}
	}
	if err := ApplyInputs(d, datasources, constants); err != nil {
		return nil, err
	}
	res, err := Convert(d, opts)
	if err != nil {
		return nil, err
	}
	res.Report.Warnings = append(append([]string(nil), warnings...), res.Report.Warnings...)
	plan.Result = res
	return plan, nil
}

// CanvasKinds are the canvas element kinds WeManageIt draws; others are
// drawn as text boxes that name their kind.
var CanvasKinds = map[string]bool{"text": true, "metric-value": true, "rectangle": true, "ellipse": true,
	"triangle": true, "icon": true, "button": true, "server": true}

// canvasUnsupported counts canvas elements of kinds WeManageIt does not draw.
func canvasUnsupported(fields map[string]any) int {
	root := asMap(asMap(fields["options"])["root"])
	n := 0
	var walk func(list []any)
	walk = func(list []any) {
		for _, e := range list {
			el := asMap(e)
			if el == nil {
				continue
			}
			if t := str(el["type"]); t == "frame" {
				walk(asList(el["elements"]))
			} else if !CanvasKinds[t] {
				n++
			}
		}
	}
	walk(asList(root["elements"]))
	return n
}
