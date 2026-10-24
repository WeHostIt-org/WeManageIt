package grafana

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Schema versions the importer is tested against. Older dashboards are
// upgraded best effort; newer ones import with a warning.
const (
	MinSchemaVersion = 16
	MaxSchemaVersion = 41
)

// Upgrade parses Grafana dashboard JSON and ports the Grafana migrations
// that matter for import: pre-16 rows to row panels with gridPos, graph to
// time series, singlestat to stat or gauge, table-old to table, the
// piechart and worldmap plugins to the built-in panels, legacy text and
// heatmap options. It accepts the API's {"dashboard": …, "meta": …}
// wrapper. Warnings are dashboard-level; per-panel changes are recorded in
// Panel.Notes.
func Upgrade(raw []byte) (*Dashboard, []string, error) {
	top, err := decodeAny(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("not valid JSON: %w", err)
	}
	obj, ok := top.(map[string]any)
	if !ok {
		return nil, nil, errors.New("a Grafana dashboard must be a JSON object")
	}
	if inner, ok := obj["dashboard"].(map[string]any); ok && obj["panels"] == nil && obj["rows"] == nil {
		if raw, err = marshal(inner); err != nil {
			return nil, nil, err
		}
		obj = inner
	}
	if obj["panels"] == nil && obj["rows"] == nil && obj["title"] == nil && obj["schemaVersion"] == nil {
		return nil, nil, errors.New("this JSON has no panels, rows, title or schemaVersion; it is not a Grafana dashboard")
	}
	d := &Dashboard{}
	if err := json.Unmarshal(raw, d); err != nil {
		return nil, nil, fmt.Errorf("not a Grafana dashboard: %w", err)
	}
	var warnings []string
	switch {
	case d.SchemaVersion == 0:
		warnings = append(warnings, "The dashboard has no schemaVersion; it was read as a very old dashboard and upgraded best effort.")
	case d.SchemaVersion < MinSchemaVersion:
		warnings = append(warnings, fmt.Sprintf("schemaVersion %d is older than %d; it was upgraded best effort.", d.SchemaVersion, MinSchemaVersion))
	case d.SchemaVersion > MaxSchemaVersion:
		warnings = append(warnings, fmt.Sprintf("schemaVersion %d is newer than %d, the newest this importer was tested with; check the result.", d.SchemaVersion, MaxSchemaVersion))
	}

	maxID := int64(0)
	d.walkPanels(func(p *Panel) {
		if p.ID > maxID {
			maxID = p.ID
		}
	})
	for _, r := range d.Rows {
		for _, x := range asList(r["panels"]) {
			if id, ok := num(asMap(x)["id"]); ok && int64(id) > maxID {
				maxID = int64(id)
			}
		}
	}
	nextID := func() int64 { maxID++; return maxID }

	if len(d.Rows) > 0 {
		converted, skipped := rowsToPanels(d.Rows, nextID)
		d.Panels = append(converted, d.Panels...)
		d.Rows = nil
		if skipped > 0 {
			warnings = append(warnings, fmt.Sprintf("%d repeated row copies were dropped; the repeat is rebuilt from the row's \"repeat\" setting.", skipped))
		}
	}

	// Drop the copies Grafana saved for repeated panels and rows: they are
	// rebuilt from "repeat" when the dashboard is viewed.
	clones := 0
	var dropClones func(ps []*Panel) []*Panel
	dropClones = func(ps []*Panel) []*Panel {
		out := ps[:0]
		for _, p := range ps {
			if p.Fields["repeatPanelId"] != nil || p.Fields["repeatedByRow"] != nil {
				clones++
				continue
			}
			p.Panels = dropClones(p.Panels)
			out = append(out, p)
		}
		return out
	}
	d.Panels = dropClones(d.Panels)
	if clones > 0 {
		warnings = append(warnings, fmt.Sprintf("%d repeated panel copies were dropped; repeats are rebuilt from each panel's \"repeat\" setting.", clones))
	}

	d.walkPanels(func(p *Panel) {
		if p.ID == 0 {
			p.ID = nextID()
		}
		migratePanel(p)
	})
	return d, warnings, nil
}

// --- rows (schema < 16) ---

const (
	gridCellHeight  = 30
	gridCellVMargin = 8
	minPanelHeight  = gridCellHeight * 3
	defaultRowPx    = 250
	defaultSpan     = 4
)

// gridHeight converts a pixel height ("250px" or 250) to grid rows, as
// Grafana's schema 16 migration does.
func gridHeight(v any, def int) int {
	px := float64(def)
	if s, ok := v.(string); ok {
		v = strings.TrimSuffix(strings.TrimSpace(s), "px")
	}
	if f, ok := num(v); ok && f > 0 {
		px = f
	}
	if px < minPanelHeight {
		px = minPanelHeight
	}
	return int(math.Ceil(px / (gridCellHeight + gridCellVMargin)))
}

func rowsToPanels(rows []map[string]any, nextID func() int64) ([]*Panel, int) {
	showRows := false
	for _, r := range rows {
		if truthy(r["collapse"]) || truthy(r["showTitle"]) || str(r["repeat"]) != "" {
			showRows = true
		}
	}
	var out []*Panel
	skipped := 0
	y := 0
	for _, r := range rows {
		if r["repeatRowId"] != nil && intOf(r["repeatIteration"]) > 0 {
			skipped++
			continue
		}
		rowH := gridHeight(r["height"], defaultRowPx)
		var rowPanel *Panel
		if showRows {
			rowPanel = &Panel{ID: nextID(), Type: "row", OriginalType: "row", Title: str(r["title"]),
				Collapsed: truthy(r["collapse"]), GridPos: &GridPos{X: 0, Y: y, W: 24, H: 1}, Fields: map[string]any{}}
			if rep := str(r["repeat"]); rep != "" {
				rowPanel.Fields["repeat"] = rep
			}
			out = append(out, rowPanel)
			y++
		}
		// Place panels left to right, wrapping at 24 columns.
		x, lineY, lineH := 0, 0, 0
		used := false
		for _, item := range asList(r["panels"]) {
			pm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			p := &Panel{}
			if err := p.fromMap(pm); err != nil {
				continue
			}
			span := float64(defaultSpan)
			if s, ok := num(p.Fields["span"]); ok && s > 0 {
				span = s
			}
			w := int(math.Floor(span)) * 2
			if w < 1 {
				w = 1
			}
			if w > 24 {
				w = 24
			}
			h := rowH
			if p.Fields["height"] != nil {
				h = gridHeight(p.Fields["height"], defaultRowPx)
			}
			delete(p.Fields, "span")
			delete(p.Fields, "minSpan")
			delete(p.Fields, "height")
			if x+w > 24 {
				lineY += lineH
				x, lineH = 0, 0
			}
			p.GridPos = &GridPos{X: x, Y: y + lineY, W: w, H: h}
			x += w
			if h > lineH {
				lineH = h
			}
			used = true
			if p.ID == 0 {
				p.ID = nextID()
			}
			if rowPanel != nil && rowPanel.Collapsed {
				rowPanel.Panels = append(rowPanel.Panels, p)
			} else {
				out = append(out, p)
			}
		}
		if rowPanel == nil || !rowPanel.Collapsed {
			area := lineY + lineH
			if !used && !showRows {
				area = 0
			}
			if used && area < rowH {
				area = rowH
			}
			y += area
		}
	}
	return out, skipped
}

// --- panels ---

func migratePanel(p *Panel) {
	if p.Fields == nil {
		p.Fields = map[string]any{}
	}
	switch p.Type {
	case "graph":
		migrateGraph(p)
	case "singlestat", "grafana-singlestat-panel":
		migrateSinglestat(p)
	case "table-old":
		migrateTableOld(p)
	case "table":
		// Before Grafana 7 the table panel was what is now table-old.
		if p.Fields["styles"] != nil && p.Fields["fieldConfig"] == nil {
			p.OriginalType = "table-old"
			migrateTableOld(p)
		}
	case "grafana-piechart-panel":
		migratePiechart(p)
	case "grafana-worldmap-panel":
		migrateWorldmap(p)
	case "text":
		migrateText(p)
	case "heatmap":
		migrateHeatmap(p)
	}
}

func (p *Panel) note(format string, args ...any) {
	p.Notes = appendUnique(p.Notes, fmt.Sprintf(format, args...))
}

func fieldConfig(p *Panel) (defaults, custom map[string]any, overrides []any) {
	fc := ensureMap(p.Fields, "fieldConfig")
	defaults = ensureMap(fc, "defaults")
	custom = ensureMap(defaults, "custom")
	overrides = asList(fc["overrides"])
	return
}

func setOverrides(p *Panel, overrides []any) {
	fc := ensureMap(p.Fields, "fieldConfig")
	if overrides == nil {
		overrides = []any{}
	}
	fc["overrides"] = overrides
}

// reducerFor maps Grafana 6 value names to reducer ids.
func reducerFor(name string) string {
	switch name {
	case "avg", "":
		return "mean"
	case "current":
		return "lastNotNull"
	case "total":
		return "sum"
	case "first":
		return "firstNotNull"
	case "last_time":
		return "lastNotNull"
	case "name":
		return "lastNotNull"
	}
	return name // min, max, delta, diff, range, count
}

func deleteKeys(m map[string]any, keys ...string) {
	for _, k := range keys {
		delete(m, k)
	}
}

func aliasColorOverrides(v any) []any {
	ac := asMap(v)
	var out []any
	for _, name := range sortedKeys(ac) {
		c := str(ac[name])
		if c == "" {
			continue
		}
		out = append(out, map[string]any{
			"matcher":    map[string]any{"id": "byName", "options": name},
			"properties": []any{prop("color", map[string]any{"mode": "fixed", "fixedColor": c})},
		})
	}
	return out
}

var graphLegacyKeys = []string{
	"aliasColors", "bars", "dashLength", "dashes", "fill", "fillGradient", "hiddenSeries", "legend",
	"lines", "linewidth", "nullPointMode", "percentage", "pointradius", "points", "renderer",
	"seriesOverrides", "spaceLength", "stack", "steppedLine", "thresholds", "timeRegions",
	"tooltip", "xaxis", "yaxes", "yaxis", "decimals", "dataLinks",
}

func migrateGraph(p *Panel) {
	f := p.Fields
	switch str(asMap(f["xaxis"])["mode"]) {
	case "series":
		p.Type = "barchart"
		p.note("Graph with the x-axis in series mode became a bar chart.")
	case "histogram":
		p.Type = "histogram"
		p.note("Graph with the x-axis in histogram mode became a histogram.")
	default:
		p.Type = "timeseries"
		p.note("Graph panel migrated to time series.")
	}
	defaults, custom, overrides := fieldConfig(p)
	options := ensureMap(f, "options")

	lines := boolOr(f["lines"], true)
	bars := truthy(f["bars"])
	points := truthy(f["points"])
	switch {
	case bars:
		custom["drawStyle"] = "bars"
	case lines:
		custom["drawStyle"] = "line"
	case points:
		custom["drawStyle"] = "points"
	default:
		custom["drawStyle"] = "line"
	}
	if points {
		custom["showPoints"] = "always"
	} else {
		custom["showPoints"] = "never"
	}
	if lw, ok := num(f["linewidth"]); ok {
		custom["lineWidth"] = jsonNum(lw)
	} else {
		custom["lineWidth"] = 1
	}
	if fill, ok := num(f["fill"]); ok {
		custom["fillOpacity"] = jsonNum(fill * 10)
	} else {
		custom["fillOpacity"] = 10
	}
	if bars && !lines {
		custom["fillOpacity"] = 100
	}
	if g, ok := num(f["fillGradient"]); ok && g > 0 {
		custom["gradientMode"] = "opacity"
	} else {
		custom["gradientMode"] = "none"
	}
	if r, ok := num(f["pointradius"]); ok {
		custom["pointSize"] = jsonNum(r*2 + 1)
	}
	if truthy(f["steppedLine"]) {
		custom["lineInterpolation"] = "stepAfter"
	} else {
		custom["lineInterpolation"] = "linear"
	}
	if truthy(f["stack"]) {
		mode := "normal"
		if truthy(f["percentage"]) {
			mode = "percent"
		}
		custom["stacking"] = map[string]any{"mode": mode, "group": "A"}
	} else {
		custom["stacking"] = map[string]any{"mode": "none", "group": "A"}
	}
	switch str(f["nullPointMode"]) {
	case "connected":
		custom["spanNulls"] = true
	case "null as zero":
		custom["spanNulls"] = false
		p.note("nullPointMode \"null as zero\" has no direct equivalent; gaps are shown instead.")
	default:
		custom["spanNulls"] = false
	}
	if truthy(f["dashes"]) {
		dl, sl := 10.0, 10.0
		if v, ok := num(f["dashLength"]); ok {
			dl = v
		}
		if v, ok := num(f["spaceLength"]); ok {
			sl = v
		}
		custom["lineStyle"] = map[string]any{"fill": "dash", "dash": []any{jsonNum(dl), jsonNum(sl)}}
	}

	// Axes.
	yaxes := asList(f["yaxes"])
	var right map[string]any
	if len(yaxes) > 0 {
		left := asMap(yaxes[0])
		applyAxis(defaults, custom, left)
		if left != nil && !boolOr(left["show"], true) {
			custom["axisPlacement"] = "hidden"
		} else {
			custom["axisPlacement"] = "auto"
		}
	}
	if len(yaxes) > 1 {
		right = asMap(yaxes[1])
	}
	if d, ok := num(f["decimals"]); ok {
		defaults["decimals"] = jsonNum(d)
	}
	if links := asList(options["dataLinks"]); len(links) > 0 {
		defaults["links"] = links
	}
	delete(options, "dataLinks")

	// Thresholds.
	if ths := asList(f["thresholds"]); len(ths) > 0 {
		steps := []any{map[string]any{"color": "green", "value": nil}}
		line, area := false, false
		type step struct {
			v float64
			c string
		}
		var ss []step
		for _, t := range ths {
			tm := asMap(t)
			v, ok := num(tm["value"])
			if !ok {
				continue
			}
			c := "red"
			switch str(tm["colorMode"]) {
			case "warning":
				c = "orange"
			case "ok":
				c = "green"
			case "custom":
				if lc := str(tm["lineColor"]); lc != "" {
					c = lc
				} else if fc := str(tm["fillColor"]); fc != "" {
					c = fc
				}
			}
			if boolOr(tm["line"], true) {
				line = true
			}
			if boolOr(tm["fill"], true) {
				area = true
			}
			if str(tm["op"]) == "lt" {
				p.note("A \"below\" threshold at %v was turned into a step; check the colours.", jsonNum(v))
			}
			ss = append(ss, step{v, c})
		}
		sort.SliceStable(ss, func(i, j int) bool { return ss[i].v < ss[j].v })
		for _, s := range ss {
			steps = append(steps, map[string]any{"color": s.c, "value": jsonNum(s.v)})
		}
		defaults["thresholds"] = map[string]any{"mode": "absolute", "steps": steps}
		mode := "off"
		switch {
		case line && area:
			mode = "line+area"
		case line:
			mode = "line"
		case area:
			mode = "area"
		}
		custom["thresholdsStyle"] = map[string]any{"mode": mode}
	}

	// Legend and tooltip.
	lg := asMap(f["legend"])
	legend := map[string]any{"showLegend": true, "displayMode": "list", "placement": "bottom", "calcs": []any{}}
	if lg != nil {
		if !boolOr(lg["show"], true) {
			legend["showLegend"] = false
			legend["displayMode"] = "hidden"
		} else if truthy(lg["alignAsTable"]) {
			legend["displayMode"] = "table"
		}
		if truthy(lg["rightSide"]) {
			legend["placement"] = "right"
		}
		if truthy(lg["values"]) || truthy(lg["alignAsTable"]) {
			var calcs []any
			for _, c := range []struct{ old, new string }{{"min", "min"}, {"max", "max"}, {"avg", "mean"}, {"current", "lastNotNull"}, {"total", "sum"}} {
				if truthy(lg[c.old]) {
					calcs = append(calcs, c.new)
				}
			}
			if calcs != nil {
				legend["calcs"] = calcs
			}
		}
	}
	options["legend"] = legend
	tt := asMap(f["tooltip"])
	tooltip := map[string]any{"mode": "multi", "sort": "none"}
	if tt != nil {
		if !boolOr(tt["shared"], true) {
			tooltip["mode"] = "single"
		}
		switch intOf(tt["sort"]) {
		case 1:
			tooltip["sort"] = "asc"
		case 2:
			tooltip["sort"] = "desc"
		}
	}
	options["tooltip"] = tooltip

	// Series overrides and alias colours.
	overrides = append(overrides, aliasColorOverrides(f["aliasColors"])...)
	for _, so := range asList(f["seriesOverrides"]) {
		sm := asMap(so)
		alias := str(sm["alias"])
		if alias == "" {
			continue
		}
		var props []any
		if c := str(sm["color"]); c != "" {
			props = append(props, prop("color", map[string]any{"mode": "fixed", "fixedColor": c}))
		}
		if intOf(sm["yaxis"]) == 2 {
			props = append(props, prop("custom.axisPlacement", "right"))
			if right != nil {
				if u := str(right["format"]); u != "" {
					props = append(props, prop("unit", u))
				}
				if v := numOrNil(right["min"]); v != nil {
					props = append(props, prop("min", v))
				}
				if v := numOrNil(right["max"]); v != nil {
					props = append(props, prop("max", v))
				}
				if l := str(right["label"]); l != "" {
					props = append(props, prop("custom.axisLabel", l))
				}
				if lb, ok := num(right["logBase"]); ok && lb > 1 {
					props = append(props, prop("custom.scaleDistribution", map[string]any{"type": "log", "log": jsonNum(lb)}))
				}
			}
		}
		if v, ok := sm["bars"]; ok && truthy(v) {
			props = append(props, prop("custom.drawStyle", "bars"))
		} else if v, ok := sm["lines"]; ok {
			if truthy(v) {
				props = append(props, prop("custom.drawStyle", "line"))
			} else if truthy(sm["points"]) {
				props = append(props, prop("custom.drawStyle", "points"))
			} else {
				props = append(props, prop("custom.lineWidth", 0))
			}
		}
		if v, ok := sm["points"]; ok {
			if truthy(v) {
				props = append(props, prop("custom.showPoints", "always"))
			} else {
				props = append(props, prop("custom.showPoints", "never"))
			}
		}
		if v, ok := num(sm["fill"]); ok {
			props = append(props, prop("custom.fillOpacity", jsonNum(v*10)))
		}
		if v, ok := num(sm["linewidth"]); ok {
			props = append(props, prop("custom.lineWidth", jsonNum(v)))
		}
		if v, ok := sm["stack"]; ok {
			if truthy(v) {
				group := "A"
				if s, ok := v.(string); ok && s != "true" {
					group = s
				}
				props = append(props, prop("custom.stacking", map[string]any{"mode": "normal", "group": group}))
			} else {
				props = append(props, prop("custom.stacking", map[string]any{"mode": "none", "group": "A"}))
			}
		}
		if truthy(sm["dashes"]) {
			props = append(props, prop("custom.lineStyle", map[string]any{"fill": "dash", "dash": []any{10, 10}}))
		}
		if v, ok := sm["steppedLine"]; ok && truthy(v) {
			props = append(props, prop("custom.lineInterpolation", "stepAfter"))
		}
		if str(sm["nullPointMode"]) == "connected" {
			props = append(props, prop("custom.spanNulls", true))
		}
		if str(sm["transform"]) == "negative-Y" {
			props = append(props, prop("custom.transform", "negative-Y"))
		}
		if v, ok := sm["legend"]; ok && !truthy(v) {
			props = append(props, prop("custom.hideFrom", map[string]any{"legend": true, "tooltip": false, "viz": false}))
		}
		if truthy(sm["hiddenSeries"]) {
			props = append(props, prop("custom.hideFrom", map[string]any{"legend": false, "tooltip": false, "viz": true}))
		}
		if len(props) == 0 {
			continue
		}
		overrides = append(overrides, map[string]any{"matcher": matcherFor(alias), "properties": props})
	}
	if len(asList(f["seriesOverrides"])) > 0 {
		p.note("Series overrides were turned into field overrides.")
	}
	if len(asMap(f["hiddenSeries"])) > 0 {
		p.note("Series hidden in the legend were shown again.")
	}
	if len(asList(f["timeRegions"])) > 0 {
		p.note("Time regions are not migrated; add them as annotations.")
	}
	setOverrides(p, overrides)
	deleteKeys(f, graphLegacyKeys...)
}

func applyAxis(defaults, custom, axis map[string]any) {
	if axis == nil {
		return
	}
	if u := str(axis["format"]); u != "" {
		defaults["unit"] = u
	}
	if v := numOrNil(axis["min"]); v != nil {
		defaults["min"] = v
	}
	if v := numOrNil(axis["max"]); v != nil {
		defaults["max"] = v
	}
	if v, ok := num(axis["decimals"]); ok {
		defaults["decimals"] = jsonNum(v)
	}
	if l := str(axis["label"]); l != "" {
		custom["axisLabel"] = l
	}
	if lb, ok := num(axis["logBase"]); ok && lb > 1 {
		custom["scaleDistribution"] = map[string]any{"type": "log", "log": jsonNum(lb)}
	} else {
		custom["scaleDistribution"] = map[string]any{"type": "linear"}
	}
}

// thresholdSteps builds steps from Grafana 6 "50,80" strings and a colour list.
func thresholdSteps(thresholds any, colours []any, base string) []any {
	first := base
	if len(colours) > 0 && str(colours[0]) != "" {
		first = str(colours[0])
	}
	steps := []any{map[string]any{"color": first, "value": nil}}
	var vals []float64
	switch t := thresholds.(type) {
	case string:
		for _, s := range strings.Split(t, ",") {
			if v, ok := num(s); ok {
				vals = append(vals, v)
			}
		}
	case []any:
		for _, s := range t {
			if v, ok := num(s); ok {
				vals = append(vals, v)
			}
		}
	}
	for i, v := range vals {
		c := "red"
		if i+1 < len(colours) && str(colours[i+1]) != "" {
			c = str(colours[i+1])
		}
		steps = append(steps, map[string]any{"color": c, "value": jsonNum(v)})
	}
	return steps
}

// legacyMappings converts Grafana 6 valueMaps and rangeMaps.
func legacyMappings(f map[string]any) []any {
	var out []any
	values := map[string]any{}
	idx := 0
	for _, vm := range asList(f["valueMaps"]) {
		m := asMap(vm)
		v, text := str(m["value"]), str(m["text"])
		if v == "null" {
			out = append(out, map[string]any{"type": "special", "options": map[string]any{"match": "null", "result": map[string]any{"text": text, "index": idx}}})
		} else {
			values[v] = map[string]any{"text": text, "index": idx}
		}
		idx++
	}
	if len(values) > 0 {
		out = append([]any{map[string]any{"type": "value", "options": values}}, out...)
	}
	for _, rm := range asList(f["rangeMaps"]) {
		m := asMap(rm)
		r := map[string]any{"text": str(m["text"]), "index": idx}
		out = append(out, map[string]any{"type": "range", "options": map[string]any{
			"from": numOrNil(m["from"]), "to": numOrNil(m["to"]), "result": r}})
		idx++
	}
	return out
}

var singlestatLegacyKeys = []string{
	"cacheTimeout", "colorBackground", "colorPostfix", "colorPrefix", "colorValue", "colors",
	"decimals", "format", "gauge", "mappingType", "mappingTypes", "nullPointMode", "nullText",
	"postfix", "postfixFontSize", "prefix", "prefixFontSize", "rangeMaps", "sparkline",
	"tableColumn", "thresholds", "valueFontSize", "valueMaps", "valueName", "combine", "strokeWidth",
}

func migrateSinglestat(p *Panel) {
	f := p.Fields
	gauge := asMap(f["gauge"])
	isGauge := truthy(gauge["show"])
	if isGauge {
		p.Type = "gauge"
		p.note("Singlestat with a gauge migrated to gauge.")
	} else {
		p.Type = "stat"
		p.note("Singlestat migrated to stat.")
	}
	defaults, _, _ := fieldConfig(p)
	options := ensureMap(f, "options")
	unit := str(f["format"])
	if pre := str(f["prefix"]); pre != "" && (unit == "" || unit == "none" || unit == "short") {
		unit = "prefix:" + pre
		p.note("Prefix %q became a custom unit.", pre)
	} else if post := str(f["postfix"]); post != "" && (unit == "" || unit == "none" || unit == "short") {
		unit = "suffix:" + post
		p.note("Postfix %q became a custom unit.", post)
	} else if str(f["prefix"]) != "" || str(f["postfix"]) != "" {
		p.note("Prefix or postfix text was dropped because the panel already has a unit.")
	}
	if unit != "" {
		defaults["unit"] = unit
	}
	if d, ok := num(f["decimals"]); ok {
		defaults["decimals"] = jsonNum(d)
	}
	if nt := str(f["nullText"]); nt != "" {
		defaults["noValue"] = nt
	}
	if isGauge {
		if v, ok := num(gauge["minValue"]); ok {
			defaults["min"] = jsonNum(v)
		} else {
			defaults["min"] = 0
		}
		if v, ok := num(gauge["maxValue"]); ok {
			defaults["max"] = jsonNum(v)
		} else {
			defaults["max"] = 100
		}
	}
	colours := asList(f["colors"])
	if f["thresholds"] != nil && str(f["thresholds"]) != "" || len(asList(f["thresholds"])) > 0 {
		defaults["thresholds"] = map[string]any{"mode": "absolute", "steps": thresholdSteps(f["thresholds"], colours, "green")}
	} else {
		defaults["thresholds"] = map[string]any{"mode": "absolute", "steps": []any{map[string]any{"color": "green", "value": nil}}}
	}
	defaults["color"] = map[string]any{"mode": "thresholds"}
	if m := legacyMappings(f); len(m) > 0 {
		defaults["mappings"] = m
	}
	valueName := str(f["valueName"])
	fields := ""
	if tc := str(f["tableColumn"]); tc != "" {
		fields = "/^" + regexp.QuoteMeta(tc) + "$/"
	}
	options["reduceOptions"] = map[string]any{"calcs": []any{reducerFor(valueName)}, "fields": fields, "values": false}
	if isGauge {
		options["showThresholdMarkers"] = boolOr(gauge["thresholdMarkers"], true)
		options["showThresholdLabels"] = truthy(gauge["thresholdLabels"])
		options["orientation"] = "auto"
	} else {
		switch {
		case truthy(f["colorBackground"]):
			options["colorMode"] = "background"
		case truthy(f["colorValue"]):
			options["colorMode"] = "value"
		default:
			options["colorMode"] = "none"
		}
		if truthy(asMap(f["sparkline"])["show"]) {
			options["graphMode"] = "area"
		} else {
			options["graphMode"] = "none"
		}
		options["justifyMode"] = "auto"
		options["orientation"] = "horizontal"
		options["textMode"] = "auto"
		if valueName == "name" {
			options["textMode"] = "name"
		}
	}
	if truthy(asMap(f["sparkline"])["show"]) && isGauge {
		p.note("The sparkline was dropped: gauges don't draw one.")
	}
	deleteKeys(f, singlestatLegacyKeys...)
}

var cellRef = regexp.MustCompile(`\$__cell_(\d+)`)

func migrateTableOld(p *Panel) {
	f := p.Fields
	p.Type = "table"
	p.note("Old table panel migrated to table; column styles became overrides.")
	defaults, custom, overrides := fieldConfig(p)
	options := ensureMap(f, "options")
	options["showHeader"] = boolOr(f["showHeader"], true)
	for _, s := range asList(f["styles"]) {
		sm := asMap(s)
		pattern := str(sm["pattern"])
		var props []any
		if a := str(sm["alias"]); a != "" {
			props = append(props, prop("displayName", a))
		}
		switch str(sm["type"]) {
		case "hidden":
			props = append(props, prop("custom.hidden", true))
		case "number":
			if u := str(sm["unit"]); u != "" {
				props = append(props, prop("unit", u))
			}
			if d, ok := num(sm["decimals"]); ok {
				props = append(props, prop("decimals", jsonNum(d)))
			}
		case "date":
			if df := str(sm["dateFormat"]); df != "" {
				props = append(props, prop("unit", "time: "+df))
			} else {
				props = append(props, prop("unit", "dateTimeAsIso"))
			}
		}
		switch str(sm["colorMode"]) {
		case "cell":
			props = append(props, prop("custom.cellOptions", map[string]any{"type": "color-background"}))
		case "value":
			props = append(props, prop("custom.cellOptions", map[string]any{"type": "color-text"}))
		case "row":
			props = append(props, prop("custom.cellOptions", map[string]any{"type": "color-background"}))
			p.note("Row colouring for %q became cell colouring.", pattern)
		}
		if th := sm["thresholds"]; th != nil && (len(asList(th)) > 0 || str(th) != "") {
			props = append(props, prop("thresholds", map[string]any{"mode": "absolute", "steps": thresholdSteps(th, asList(sm["colors"]), "green")}))
		}
		if m := legacyMappings(sm); len(m) > 0 {
			props = append(props, prop("mappings", m))
		}
		if a := str(sm["align"]); a != "" && a != "auto" {
			props = append(props, prop("custom.align", a))
		}
		if truthy(sm["link"]) {
			url := cellRef.ReplaceAllString(str(sm["linkUrl"]), "$${__data.fields[$1]}")
			url = strings.ReplaceAll(url, "$__cell", "${__value.text}")
			props = append(props, prop("links", []any{map[string]any{
				"title": str(sm["linkTooltip"]), "url": url, "targetBlank": truthy(sm["linkTargetBlank"])}}))
		}
		if len(props) == 0 {
			continue
		}
		if pattern == "/.*/" || pattern == "" {
			for _, pr := range props {
				pm := pr.(map[string]any)
				if pm["id"] == "displayName" {
					continue
				}
				setProp(defaults, pm["id"].(string), pm["value"])
			}
			continue
		}
		overrides = append(overrides, map[string]any{"matcher": matcherFor(pattern), "properties": props})
	}
	if len(custom) == 0 {
		custom["align"] = "auto"
		custom["cellOptions"] = map[string]any{"type": "auto"}
	}
	setOverrides(p, overrides)
	var transforms []any
	switch str(f["transform"]) {
	case "timeseries_to_rows":
		transforms = append(transforms, map[string]any{"id": "seriesToRows", "options": map[string]any{}})
	case "timeseries_to_columns":
		transforms = append(transforms, map[string]any{"id": "joinByField", "options": map[string]any{}})
	case "timeseries_aggregations":
		var reducers []any
		for _, c := range asList(f["columns"]) {
			reducers = append(reducers, reducerFor(str(asMap(c)["value"])))
		}
		if reducers == nil {
			reducers = []any{"mean"}
		}
		transforms = append(transforms, map[string]any{"id": "reduce", "options": map[string]any{"reducers": reducers}})
	case "annotations":
		p.note("The annotations table transform is not migrated; use an Annotations list panel.")
	case "json":
		p.note("The JSON data table transform is not migrated; add an Extract fields transformation.")
	}
	if len(transforms) > 0 {
		existing := asList(f["transformations"])
		f["transformations"] = append(transforms, existing...)
		p.note("The table transform %q became a transformation.", str(f["transform"]))
	}
	if sortBy := asMap(f["sort"]); sortBy != nil && sortBy["col"] != nil {
		p.note("Sorting by column %v was not carried over; sort by clicking the column header.", sortBy["col"])
	}
	if ps, ok := num(f["pageSize"]); ok && ps > 0 {
		options["footer"] = map[string]any{"show": false, "reducer": []any{}, "enablePagination": true}
	}
	deleteKeys(f, "styles", "transform", "columns", "sort", "pageSize", "fontSize", "scroll", "showHeader")
}

func migratePiechart(p *Panel) {
	f := p.Fields
	p.Type = "piechart"
	p.note("Pie chart plugin migrated to the built-in pie chart.")
	defaults, _, overrides := fieldConfig(p)
	options := ensureMap(f, "options")
	pieType := str(f["pieType"])
	if pieType != "donut" {
		pieType = "pie"
	}
	options["pieType"] = pieType
	vn := str(f["valueName"])
	if vn == "" {
		vn = "current"
	}
	options["reduceOptions"] = map[string]any{"calcs": []any{reducerFor(vn)}, "fields": "", "values": false}
	lg := asMap(f["legend"])
	legend := map[string]any{"showLegend": boolOr(lg["show"], true), "displayMode": "table", "placement": "right", "values": []any{}}
	if strings.HasPrefix(str(f["legendType"]), "Under") {
		legend["placement"] = "bottom"
	}
	var vals []any
	if truthy(lg["values"]) {
		vals = append(vals, "value")
	}
	if truthy(lg["percentage"]) {
		vals = append(vals, "percent")
	}
	if vals != nil {
		legend["values"] = vals
	}
	options["legend"] = legend
	options["displayLabels"] = []any{"name", "percent"}
	if u := str(f["format"]); u != "" {
		defaults["unit"] = u
	}
	if d, ok := num(f["decimals"]); ok {
		defaults["decimals"] = jsonNum(d)
	}
	overrides = append(overrides, aliasColorOverrides(f["aliasColors"])...)
	setOverrides(p, overrides)
	if t, ok := num(asMap(f["combine"])["threshold"]); ok && t > 0 {
		p.note("Combining slices below %v into one is not migrated; the pie chart groups small slices into \"Other\" by count instead.", jsonNum(t))
	}
	deleteKeys(f, "aliasColors", "breakPoint", "cacheTimeout", "combine", "fontSize", "format", "decimals",
		"legend", "legendType", "nullPointMode", "pieType", "strokeWidth", "valueName", "labelFontSize")
}

var mapCenters = map[string][2]float64{
	"(0°, 0°)": {0, 0}, "North America": {40, -100}, "Europe": {46, 14}, "West Asia": {26, 53},
	"SE Asia": {10, 106}, "Last GeoHash": {0, 0},
}

func migrateWorldmap(p *Panel) {
	f := p.Fields
	p.Type = "geomap"
	p.note("Worldmap plugin migrated to geomap best effort; check the layer and location settings.")
	defaults, _, _ := fieldConfig(p)
	options := ensureMap(f, "options")
	lat, lon := 0.0, 0.0
	if c, ok := mapCenters[str(f["mapCenter"])]; ok {
		lat, lon = c[0], c[1]
	}
	if v, ok := num(f["mapCenterLatitude"]); ok && str(f["mapCenter"]) == "custom" {
		lat = v
	}
	if v, ok := num(f["mapCenterLongitude"]); ok && str(f["mapCenter"]) == "custom" {
		lon = v
	}
	zoom := 1.0
	if v, ok := num(f["initialZoom"]); ok {
		zoom = v
	}
	options["view"] = map[string]any{"id": "coords", "lat": jsonNum(lat), "lon": jsonNum(lon), "zoom": jsonNum(zoom)}
	options["controls"] = map[string]any{"showZoom": true, "mouseWheelZoom": truthy(f["mouseWheelZoom"])}
	options["basemap"] = map[string]any{"type": "default", "name": "Basemap"}
	size := map[string]any{"fixed": 5}
	if v, ok := num(f["circleMinSize"]); ok {
		size["min"] = jsonNum(v)
	}
	if v, ok := num(f["circleMaxSize"]); ok {
		size["max"] = jsonNum(v)
	}
	location := map[string]any{"mode": "auto"}
	tq := asMap(f["tableQueryOptions"])
	switch str(f["locationData"]) {
	case "geohash":
		location = map[string]any{"mode": "geohash", "geohash": str(f["esGeoPoint"])}
	case "table":
		if tq != nil && str(tq["queryType"]) == "geohash" {
			location = map[string]any{"mode": "geohash", "geohash": str(tq["geohashField"])}
		} else if tq != nil {
			location = map[string]any{"mode": "coords", "latitude": str(tq["latitudeField"]), "longitude": str(tq["longitudeField"])}
		}
	case "countries", "countries_3letter":
		location = map[string]any{"mode": "lookup", "gazetteer": "public/gazetteer/countries.json"}
	case "states":
		location = map[string]any{"mode": "lookup", "gazetteer": "public/gazetteer/usa-states.json"}
	case "json endpoint", "jsonp endpoint":
		p.note("Worldmap JSON endpoint locations are not migrated; return coordinates from the query.")
	}
	options["layers"] = []any{map[string]any{
		"type": "markers", "name": "Layer 1",
		"config":   map[string]any{"showLegend": boolOr(f["showLegend"], true), "style": map[string]any{"size": size, "color": map[string]any{"fixed": "green"}}},
		"location": location,
	}}
	if th := f["thresholds"]; th != nil && str(th) != "" {
		defaults["thresholds"] = map[string]any{"mode": "absolute", "steps": thresholdSteps(th, asList(f["colors"]), "green")}
		defaults["color"] = map[string]any{"mode": "thresholds"}
	}
	if d, ok := num(f["decimals"]); ok {
		defaults["decimals"] = jsonNum(d)
	}
	vn := str(f["valueName"])
	options["reduceOptions"] = map[string]any{"calcs": []any{reducerFor(vn)}, "fields": "", "values": false}
	deleteKeys(f, "autoPanLabels", "circleMaxSize", "circleMinSize", "colors", "decimals", "esGeoPoint",
		"esLocationName", "esMetric", "hideEmpty", "hideZero", "initialZoom", "jsonUrl", "jsonpCallback",
		"jsonpUrl", "locationData", "mapCenter", "mapCenterLatitude", "mapCenterLongitude", "mouseWheelZoom",
		"showLegend", "stickyLabels", "tableQueryOptions", "thresholds", "unitPlural", "unitSingle",
		"unitSingular", "valueName")
}

func migrateText(p *Panel) {
	f := p.Fields
	_, hasContent := f["content"]
	_, hasMode := f["mode"]
	if !hasContent && !hasMode {
		return
	}
	options := ensureMap(f, "options")
	mode := str(f["mode"])
	if mode == "" {
		mode = "markdown"
	}
	if mode == "text" {
		mode = "markdown"
	}
	options["mode"] = mode
	options["content"] = str(f["content"])
	deleteKeys(f, "mode", "content")
	p.note("Text panel options moved to the current layout (%s kept).", mode)
}

var heatmapLegacyKeys = []string{
	"cards", "color", "dataFormat", "heatmap", "hideZeroBuckets", "highlightCards", "legend",
	"reverseYBuckets", "tooltip", "tooltipDecimals", "xAxis", "xBucketNumber", "xBucketSize",
	"yAxis", "yBucketBound", "yBucketNumber", "yBucketSize",
}

func migrateHeatmap(p *Panel) {
	f := p.Fields
	options := asMap(f["options"])
	if options != nil && options["calculate"] != nil {
		return // already the Grafana 9 heatmap
	}
	if f["dataFormat"] == nil && f["cards"] == nil && f["color"] == nil && f["yAxis"] == nil {
		return
	}
	options = ensureMap(f, "options")
	p.note("Legacy heatmap options migrated best effort.")
	calculate := str(f["dataFormat"]) != "tsbuckets"
	options["calculate"] = calculate
	yAxis := asMap(f["yAxis"])
	if calculate {
		calc := map[string]any{}
		bucket := func(size, count any) map[string]any {
			if s := str(size); s != "" {
				return map[string]any{"mode": "size", "value": s}
			}
			if c := str(count); c != "" {
				return map[string]any{"mode": "count", "value": c}
			}
			return nil
		}
		if b := bucket(f["xBucketSize"], f["xBucketNumber"]); b != nil {
			calc["xBuckets"] = b
		}
		yb := bucket(f["yBucketSize"], f["yBucketNumber"])
		if lb, ok := num(yAxis["logBase"]); ok && lb > 1 {
			if yb == nil {
				yb = map[string]any{}
			}
			yb["scale"] = map[string]any{"type": "log", "log": jsonNum(lb)}
		}
		if yb != nil {
			calc["yBuckets"] = yb
		}
		options["calculation"] = calc
	}
	c := asMap(f["color"])
	colour := map[string]any{"steps": 64, "reverse": false, "exponent": 0.5}
	if e, ok := num(c["exponent"]); ok {
		colour["exponent"] = jsonNum(e)
	}
	if str(c["mode"]) == "opacity" {
		colour["mode"] = "opacity"
		colour["fill"] = str(c["cardColor"])
		if colour["fill"] == "" {
			colour["fill"] = "#b4ff00"
		}
		if str(c["colorScale"]) == "sqrt" {
			colour["scale"] = "exponential"
		} else {
			colour["scale"] = "linear"
		}
	} else {
		colour["mode"] = "scheme"
		scheme := strings.TrimPrefix(str(c["colorScheme"]), "interpolate")
		if scheme == "" {
			scheme = "Oranges"
		}
		colour["scheme"] = scheme
	}
	if v, ok := num(c["min"]); ok {
		colour["min"] = jsonNum(v)
	}
	if v, ok := num(c["max"]); ok {
		colour["max"] = jsonNum(v)
	}
	options["color"] = colour
	cards := asMap(f["cards"])
	if v, ok := num(cards["cardPadding"]); ok {
		options["cellGap"] = jsonNum(v)
	} else {
		options["cellGap"] = 1
	}
	if v, ok := num(cards["cardRound"]); ok {
		options["cellRadius"] = jsonNum(v)
	}
	ya := map[string]any{"axisPlacement": "left", "reverse": truthy(f["reverseYBuckets"])}
	if yAxis != nil {
		if !boolOr(yAxis["show"], true) {
			ya["axisPlacement"] = "hidden"
		}
		if u := str(yAxis["format"]); u != "" {
			ya["unit"] = u
		}
		if d, ok := num(yAxis["decimals"]); ok {
			ya["decimals"] = jsonNum(d)
		}
		if v := numOrNil(yAxis["min"]); v != nil {
			ya["min"] = v
		}
		if v := numOrNil(yAxis["max"]); v != nil {
			ya["max"] = v
		}
	}
	options["yAxis"] = ya
	switch str(f["yBucketBound"]) {
	case "upper":
		options["rowsFrame"] = map[string]any{"layout": "le"}
	case "lower":
		options["rowsFrame"] = map[string]any{"layout": "ge"}
	case "middle":
		options["rowsFrame"] = map[string]any{"layout": "unknown"}
	}
	options["legend"] = map[string]any{"show": truthy(asMap(f["legend"])["show"])}
	tt := asMap(f["tooltip"])
	options["tooltip"] = map[string]any{"show": boolOr(tt["show"], true), "yHistogram": truthy(tt["showHistogram"])}
	if truthy(f["hideZeroBuckets"]) {
		options["filterValues"] = map[string]any{"le": 1e-9}
	}
	options["exemplars"] = map[string]any{"color": "rgba(255,0,255,0.7)"}
	deleteKeys(f, heatmapLegacyKeys...)
}
