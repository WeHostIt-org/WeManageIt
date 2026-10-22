package grafana

import (
	"fmt"
	"regexp"
	"strconv"
)

// ExportSchemaVersion is the schemaVersion Export writes.
const ExportSchemaVersion = 39

// ExportInput is a WeManageIt dashboard to export.
type ExportInput struct {
	UID         string
	Title       string
	Description string
	Tags        []string
	// Columns is 12 or 24; a 12-column layout is doubled.
	Columns     int
	Time        Time
	Variables   []map[string]any
	Annotations []map[string]any
	Links       []map[string]any
	Widgets     []Widget
	Layout      []Item
}

// ExportInput turns a conversion result back into export input.
func (r *Result) ExportInput() ExportInput {
	return ExportInput{UID: r.UID, Title: r.Title, Description: r.Description, Tags: r.Tags, Columns: r.Columns,
		Time: r.Time, Variables: r.Variables, Annotations: r.Annotations, Links: r.Links, Widgets: r.Widgets, Layout: r.Layout}
}

var panelIDPattern = regexp.MustCompile(`^p(\d+)$`)

// Export writes a Grafana dashboard JSON (schemaVersion 39), best effort.
// Observability widgets become their Grafana panels with the config as the
// panel model; rows nest their children when collapsed; placeholders give
// back the original panel; other WeManageIt widgets become a text panel
// that names them. Import → Export → Import is stable for supported panels.
func Export(in ExportInput) ([]byte, error) {
	scale := 1
	if in.Columns == 12 {
		scale = 2
	}
	layout := map[string]Item{}
	for _, it := range in.Layout {
		layout[it.ID] = it
	}
	byID := map[string]Widget{}
	used := map[int64]bool{}
	var maxID int64
	for _, w := range in.Widgets {
		byID[w.ID] = w
		if m := panelIDPattern.FindStringSubmatch(w.ID); m != nil {
			n, _ := strconv.ParseInt(m[1], 10, 64)
			if n > maxID {
				maxID = n
			}
		}
	}
	panelID := func(wid string) int64 {
		if m := panelIDPattern.FindStringSubmatch(wid); m != nil {
			n, _ := strconv.ParseInt(m[1], 10, 64)
			if !used[n] {
				used[n] = true
				return n
			}
		}
		maxID++
		used[maxID] = true
		return maxID
	}
	gridPos := func(wid string, row bool) map[string]any {
		it, ok := layout[wid]
		if !ok {
			return map[string]any{"x": 0, "y": 0, "w": 24 / map[bool]int{true: 1, false: 2}[row], "h": map[bool]int{true: 1, false: 8}[row]}
		}
		if row {
			return map[string]any{"x": 0, "y": it.Y, "w": 24, "h": 1}
		}
		return map[string]any{"x": it.X * scale, "y": it.Y, "w": it.W * scale, "h": it.H}
	}

	nested := map[string]bool{}
	for _, w := range in.Widgets {
		if w.Type != RowWidget {
			continue
		}
		cfg, _ := decodeObject(w.Config)
		if truthy(cfg["collapsed"]) {
			for _, k := range asList(cfg["panels"]) {
				nested[str(k)] = true
			}
		}
	}

	var panelFor func(w Widget) map[string]any
	panelFor = func(w Widget) map[string]any {
		cfg, err := decodeObject(w.Config)
		if err != nil || cfg == nil {
			cfg = map[string]any{}
		}
		switch w.Type {
		case RowWidget:
			p := map[string]any{"type": "row", "title": w.Title, "collapsed": truthy(cfg["collapsed"]),
				"id": panelID(w.ID), "gridPos": gridPos(w.ID, true)}
			if rep := str(cfg["repeat"]); rep != "" {
				p["repeat"] = rep
			}
			if rd := str(cfg["repeatDirection"]); rd != "" {
				p["repeatDirection"] = rd
			}
			kids := []any{}
			if truthy(cfg["collapsed"]) {
				for _, k := range asList(cfg["panels"]) {
					if cw, ok := byID[str(k)]; ok {
						kids = append(kids, panelFor(cw))
					}
				}
			}
			p["panels"] = kids
			return p
		case PlaceholderWidget:
			orig := asMap(cfg["original"])
			if orig == nil {
				orig = map[string]any{"type": str(cfg["grafanaType"])}
			}
			orig["id"] = panelID(w.ID)
			orig["gridPos"] = gridPos(w.ID, false)
			if w.Title != "" {
				orig["title"] = w.Title
			}
			return orig
		}
		gt, ok := grafanaTypes[w.Type]
		if !ok {
			return map[string]any{"type": "text", "title": w.Title, "id": panelID(w.ID), "gridPos": gridPos(w.ID, false),
				"options": map[string]any{"mode": "markdown",
					"content": fmt.Sprintf("WeManageIt widget `%s` has no Grafana equivalent.", w.Type)}}
		}
		p := cfg
		if w.Type == "feed" {
			delete(p, "url")
		}
		p["type"] = gt
		p["title"] = w.Title
		p["id"] = panelID(w.ID)
		p["gridPos"] = gridPos(w.ID, false)
		return p
	}

	panels := []any{}
	for _, w := range in.Widgets {
		if nested[w.ID] {
			continue
		}
		panels = append(panels, panelFor(w))
	}

	annotations := []any{map[string]any{
		"builtIn": 1, "datasource": map[string]any{"type": "grafana", "uid": GrafanaUID}, "enable": true, "hide": true,
		"iconColor": "rgba(0, 211, 255, 1)", "name": "Annotations & Alerts", "type": "dashboard",
	}}
	for _, a := range in.Annotations {
		annotations = append(annotations, deepCopy(a))
	}
	variables := []any{}
	for _, v := range in.Variables {
		variables = append(variables, deepCopy(v))
	}
	links := []any{}
	for _, l := range in.Links {
		links = append(links, deepCopy(l))
	}
	timepicker := map[string]any{}
	if in.Time.HidePicker {
		timepicker["hidden"] = true
	}
	if len(in.Time.RefreshIntervals) > 0 {
		timepicker["refresh_intervals"] = in.Time.RefreshIntervals
	}
	from, to := in.Time.From, in.Time.To
	if from == "" {
		from = "now-6h"
	}
	if to == "" {
		to = "now"
	}
	d := map[string]any{
		"uid": in.UID, "title": in.Title, "tags": nonNilStrings(in.Tags), "schemaVersion": ExportSchemaVersion,
		"editable": true, "graphTooltip": 0, "version": 1, "timezone": in.Time.Timezone, "refresh": in.Time.Refresh,
		"time": map[string]any{"from": from, "to": to}, "timepicker": timepicker,
		"templating": map[string]any{"list": variables}, "annotations": map[string]any{"list": annotations},
		"links": links, "panels": panels,
	}
	if in.Description != "" {
		d["description"] = in.Description
	}
	if in.Time.WeekStart != "" {
		d["weekStart"] = in.Time.WeekStart
	}
	if in.Time.FiscalYearStartMonth != 0 {
		d["fiscalYearStartMonth"] = in.Time.FiscalYearStartMonth
	}
	return marshalIndent(d)
}
