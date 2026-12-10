package dashboards

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Observability panels are widgets whose config is a Grafana-shaped panel
// model: datasource, targets, transformations, fieldConfig, options and the
// rest. They have no data keys: the browser runs their targets through
// POST /api/observe/query as the viewer.

const panelCategory = "Observability"

// maxPanelConfig is the size limit of one panel's settings.
const maxPanelConfig = 256 << 10

// maxTargets is Grafana's query limit per panel (refId A to Z).
const maxTargets = 26

// panelKeys are the top-level panel settings every panel may hold.
var panelKeys = []string{"datasource", "targets", "transformations", "fieldConfig", "options", "interval", "maxDataPoints",
	"timeFrom", "timeShift", "repeat", "repeatDirection", "maxPerRow", "links", "libraryPanel", "library", "description",
	"transparent", "hideTimeOverride", "cacheTimeout", "queryCachingTTL", "compareTo", "actions", "style"}

var (
	refIDPattern  = regexp.MustCompile(`^[^\x00-\x1f]{1,64}$`)
	schemePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

type panelType struct {
	kind, name, description string
	w, h                    int
}

var panelTypes = []panelType{
	{"obs.timeseries", "Time series", "Lines, bars or points over time, with thresholds, overrides and a legend", 6, 8},
	{"obs.stat", "Stat", "One value per series, with an optional sparkline", 3, 4},
	{"obs.gauge", "Gauge", "A value on an arc with its threshold named in words", 3, 6},
	{"obs.bargauge", "Bar gauge", "Values as horizontal or vertical bars against their thresholds", 4, 6},
	{"obs.barchart", "Bar chart", "Categories as grouped or stacked bars", 6, 8},
	{"obs.table", "Table", "Query results as a table with cell types, sorting and footers", 6, 8},
	{"obs.heatmap", "Heatmap", "Histogram buckets over time on a sequential colour ramp", 6, 8},
	{"obs.histogram", "Histogram", "The distribution of series values in buckets", 6, 8},
	{"obs.logs", "Logs", "Log lines with level, time and labels", 12, 10},
	{"obs.traces", "Traces", "A trace waterfall with span details", 12, 10},
	{"obs.flamegraph", "Flame graph", "A profile as a flame graph and top table", 12, 10},
	{"obs.nodegraph", "Node graph", "Nodes and edges with their rates and errors", 6, 10},
	{"obs.geomap", "Geomap", "Markers and heat on an offline world map", 6, 10},
	{"obs.statetimeline", "State timeline", "State bands over time for each series", 6, 6},
	{"obs.statushistory", "Status history", "A grid of periodic states with text in each cell", 6, 6},
	{"obs.text", "Text panel", "Markdown or sanitized HTML, with variables", 4, 4},
	{"obs.alertlist", "Alert list", "Alert rule states, grouped by folder or label", 6, 8},
	{"obs.piechart", "Pie chart", "A pie or donut with labels and a legend table", 4, 8},
	{"obs.dashlist", "Dashboard list", "Dashboards by search, tag or folder", 4, 8},
	{"obs.annolist", "Annotations list", "Annotations on this or other dashboards", 4, 8},
	{"obs.news", "News", "Items from an RSS or Atom feed", 4, 8},
	{"obs.candlestick", "Candlestick", "Open, high, low and close per interval, with volume", 6, 8},
	{"obs.xychart", "XY chart", "Points or lines of one numeric field against another", 6, 8},
	{"obs.trend", "Trend", "Series over a numeric x field that only grows, such as distance or count", 6, 8},
	{"obs.canvas", "Canvas", "Text, values, shapes and links placed freely and bound to data", 6, 8},
	{"obs.custom", "Custom panel", "Your own visualization, run in a sandbox with the panel's data", 6, 8},
	{"obs.row", "Row", "A heading row that collapses and holds the panels below it", 12, 1},
	{"obs.placeholder", "Unsupported panel", "A panel that can't be drawn here yet, with the original kept", 4, 4},
}

func init() {
	Categories = append(Categories, panelCategory)
	for _, p := range panelTypes {
		s := Spec{Type: p.kind, Category: panelCategory, Name: p.name, Description: p.description,
			MinW: 1, MinH: 1, W: p.w, H: p.h, Role: "viewer", Panel: true, maxConfig: maxPanelConfig, keys: noKeys}
		switch p.kind {
		case "obs.row":
			s.check = checkRow
		case "obs.placeholder":
			s.check = checkPlaceholder
		case "obs.news":
			s.check = checkPanelWith("url")
		case "obs.custom":
			s.check = checkCustom
		case "obs.canvas":
			s.check = checkCanvas
		default:
			s.check = checkPanelWith()
		}
		specs = append(specs, s)
	}
}

// safeLink accepts http(s) and relative addresses (Grafana links are
// often relative or hold variables) and refuses other schemes.
func safeLink(raw string) error {
	s := strings.TrimSpace(raw)
	if len(s) > 2000 {
		return errors.New("addresses hold up to 2000 characters")
	}
	if m := schemePattern.FindString(s); m != "" {
		scheme := strings.ToLower(strings.TrimSuffix(m, ":"))
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("%q is not an http://, https:// or relative address", raw)
		}
	}
	return nil
}

// checkDatasource checks a data source reference: null or {uid, type}.
func checkDatasource(v any) error {
	if v == nil {
		return nil
	}
	ds, ok := v.(map[string]any)
	if !ok {
		return errors.New("datasource must be an object with a uid")
	}
	c := config(ds)
	return checkAll(c.allow("uid", "type"), ignore(c.text("uid", 200)), ignore(c.text("type", 200)))
}

func checkPanelWith(extra ...string) func(c config) error {
	keys := append(slices.Clone(panelKeys), extra...)
	return func(c config) error {
		if err := c.allow(keys...); err != nil {
			return err
		}
		if err := checkDatasource(c["datasource"]); err != nil {
			return err
		}
		if err := checkTargets(c["targets"]); err != nil {
			return err
		}
		for _, k := range []string{"transformations", "links"} {
			if v, ok := c[k]; ok && v != nil {
				list, ok := v.([]any)
				if !ok || len(list) > 50 {
					return fmt.Errorf("%s must be a list of up to 50 entries", k)
				}
				for _, it := range list {
					obj, ok := it.(map[string]any)
					if !ok {
						return fmt.Errorf("%s must be a list of objects", k)
					}
					if k == "links" {
						if u, ok := obj["url"].(string); ok {
							if err := safeLink(u); err != nil {
								return err
							}
						}
					}
				}
			}
		}
		for _, k := range []string{"fieldConfig", "options"} {
			if v, ok := c[k]; ok && v != nil {
				if _, ok := v.(map[string]any); !ok {
					return fmt.Errorf("%s must be an object", k)
				}
			}
		}
		if err := checkAll(ignore(c.text("interval", 64)), ignore(c.text("timeFrom", 64)), ignore(c.text("timeShift", 64)),
			ignore(c.text("cacheTimeout", 64)), ignore(c.text("compareTo", 64)), ignore(c.text("repeat", 64)), ignore(c.choice("repeatDirection", "h", "v")), ignore(c.number("maxPerRow", 1, 48, 4)),
			ignore(c.number("maxDataPoints", 0, 100000, 0)), ignore(c.text("description", 4000)), c.flag("transparent"),
			c.flag("hideTimeOverride")); err != nil {
			return err
		}
		if _, err := libraryRef(c); err != nil {
			return err
		}
		if err := checkActions(c["actions"]); err != nil {
			return err
		}
		if err := checkStyle(c["style"]); err != nil {
			return err
		}
		if u, err := c.text("url", 2000); err != nil {
			return err
		} else if u != "" {
			if err := linkURL(u); err != nil {
				return err
			}
		}
		return nil
	}
}

func checkTargets(v any) error {
	if v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok || len(list) > maxTargets {
		return fmt.Errorf("targets must be a list of up to %d queries", maxTargets)
	}
	seen := map[string]bool{}
	for _, it := range list {
		t, ok := it.(map[string]any)
		if !ok {
			return errors.New("each target must be an object")
		}
		if ref, ok := t["refId"]; ok && ref != nil {
			s, ok := ref.(string)
			if !ok || (s != "" && !refIDPattern.MatchString(s)) {
				return errors.New("refId must be text of up to 64 characters")
			}
			if s != "" {
				if seen[s] {
					return fmt.Errorf("two queries have refId %s", s)
				}
				seen[s] = true
			}
		}
		if err := checkDatasource(t["datasource"]); err != nil {
			return fmt.Errorf("target: %w", err)
		}
	}
	return nil
}

// libraryRef is the library panel uid a panel uses, from library (a uid
// or {uid}) or Grafana's libraryPanel {uid, name}; "" for none.
func libraryRef(c config) (string, error) {
	uid := ""
	switch v := c["library"].(type) {
	case nil:
	case string:
		uid = v
	case map[string]any:
		uid, _ = v["uid"].(string)
	default:
		return "", errors.New("library must be a library panel's uid")
	}
	if v, ok := c["libraryPanel"]; ok && v != nil {
		lp, ok := v.(map[string]any)
		if !ok {
			return "", errors.New("libraryPanel must be {uid, name}")
		}
		if s, _ := lp["uid"].(string); s != "" {
			if uid != "" && uid != s {
				return "", errors.New("library and libraryPanel name different library panels")
			}
			uid = s
		}
	}
	if uid != "" && !uidPattern.MatchString(uid) {
		return "", errors.New("library must be a library panel's uid")
	}
	return uid, nil
}

func checkRow(c config) error {
	if err := checkAll(c.allow("title", "collapsed", "repeat", "repeatDirection", "panels"), ignore(c.text("title", 200)), c.flag("collapsed"),
		ignore(c.text("repeat", 64)), ignore(c.choice("repeatDirection", "h", "v"))); err != nil {
		return err
	}
	kids, err := c.list("panels", maxWidgets24)
	if err != nil {
		return err
	}
	for _, k := range kids {
		if !widgetID.MatchString(k) {
			return errors.New("panels lists the IDs of the row's widgets")
		}
	}
	return nil
}

func checkPlaceholder(c config) error {
	if err := checkAll(c.allow("grafanaType", "original", "reason"), ignore(c.text("grafanaType", 200)), ignore(c.text("reason", 1000))); err != nil {
		return err
	}
	if v, ok := c["original"]; ok && v != nil {
		if _, ok := v.(map[string]any); !ok {
			return errors.New("original must be the panel's JSON object")
		}
	}
	return nil
}

// checkRows checks that rows list widgets on the dashboard, other than
// rows, each in one row at most.
func checkRows(widgets []Widget) error {
	types := map[string]string{}
	for _, w := range widgets {
		types[w.ID] = w.Type
	}
	owner := map[string]string{}
	for _, w := range widgets {
		if w.Type != "obs.row" {
			continue
		}
		c, _ := w.settings()
		kids, _ := c.list("panels", maxWidgets24)
		for _, k := range kids {
			t, ok := types[k]
			if !ok {
				return fmt.Errorf("Row %s holds %s, which is not on the dashboard", w.ID, k)
			}
			if t == "obs.row" {
				return fmt.Errorf("Row %s cannot hold another row", w.ID)
			}
			if o, dup := owner[k]; dup && o != w.ID {
				return fmt.Errorf("%s is in two rows", k)
			}
			owner[k] = w.ID
		}
	}
	return nil
}

// libraryRefs lists the library panels the widgets use.
func libraryRefs(widgets []Widget) []string {
	out := []string{}
	var walk func(ws []Widget)
	walk = func(ws []Widget) {
		for _, w := range ws {
			c, err := w.settings()
			if err != nil {
				continue
			}
			if uid, _ := libraryRef(c); uid != "" && !slices.Contains(out, uid) {
				out = append(out, uid)
			}
			if s, ok := spec(w.Type); ok && s.Container {
				kids, _ := w.children()
				walk(kids)
			}
		}
	}
	walk(widgets)
	return out
}

// checkLibraryRefs refuses widgets that use library panels that do not
// exist.
func (m *Module) checkLibraryRefs(ctx context.Context, widgets []Widget) error {
	refs := libraryRefs(widgets)
	if len(refs) == 0 {
		return nil
	}
	found, err := m.existingLibrary(ctx, refs)
	if err != nil {
		return err
	}
	for _, uid := range refs {
		if !found[uid] {
			return fail(400, fmt.Sprintf("There is no library panel %q", uid))
		}
	}
	return nil
}

func (m *Module) existingLibrary(ctx context.Context, uids []string) (map[string]bool, error) {
	found := map[string]bool{}
	rows, err := m.DB.Query(ctx, `SELECT uid FROM dashboard_library_panels WHERE uid=ANY($1)`, uids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		found[uid] = true
	}
	return found, rows.Err()
}
