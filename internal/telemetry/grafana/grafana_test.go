package grafana

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/promql"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// get walks decoded JSON by a dotted path; numeric parts index lists.
func get(v any, path string) any {
	for _, p := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[p]
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

// js renders a value as compact JSON for comparisons.
func js(t *testing.T, v any) string {
	t.Helper()
	b, err := marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func eq(t *testing.T, what string, got any, want string) {
	t.Helper()
	if g := js(t, got); g != want {
		t.Errorf("%s = %s, want %s", what, g, want)
	}
}

func upgrade(t *testing.T, name string) (*Dashboard, []string) {
	t.Helper()
	d, w, err := Upgrade(fixture(t, name))
	if err != nil {
		t.Fatalf("Upgrade(%s): %v", name, err)
	}
	return d, w
}

func panelByID(d *Dashboard, id int64) *Panel {
	var found *Panel
	d.walkPanels(func(p *Panel) {
		if p.ID == id {
			found = p
		}
	})
	return found
}

func widget(t *testing.T, r *Result, id string) (Widget, map[string]any) {
	t.Helper()
	for _, w := range r.Widgets {
		if w.ID == id {
			cfg, err := decodeObject(w.Config)
			if err != nil {
				t.Fatalf("widget %s config: %v", id, err)
			}
			return w, cfg
		}
	}
	t.Fatalf("no widget %s", id)
	return Widget{}, nil
}

func report(t *testing.T, r *Result, id string) PanelReport {
	t.Helper()
	for _, p := range r.Report.Panels {
		if p.WidgetID == id {
			return p
		}
	}
	t.Fatalf("no report for %s", id)
	return PanelReport{}
}

func layoutOf(t *testing.T, r *Result, id string) Item {
	t.Helper()
	for _, it := range r.Layout {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("no layout item %s", id)
	return Item{}
}

func hasNote(notes []string, sub string) bool {
	for _, n := range notes {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
}

func checkPromQL(expr string) error {
	_, err := promql.Parse(expr)
	return err
}

var modernSources = map[string]string{"DS_PROMETHEUS": "wmi-metrics", "DS_LOKI": "wmi-logs", "pg-main": "local-pg", "tempo-main": "wmi-traces"}

func importModern(t *testing.T, opts ConvertOptions) (*Dashboard, *Result) {
	t.Helper()
	d, _ := upgrade(t, "modern_all_panels.json")
	if err := ApplyInputs(d, modernSources, map[string]string{"VAR_CLUSTER": "eu-2"}); err != nil {
		t.Fatal(err)
	}
	r, err := Convert(d, opts)
	if err != nil {
		t.Fatal(err)
	}
	return d, r
}

func importLegacy(t *testing.T, opts ConvertOptions) (*Dashboard, *Result) {
	t.Helper()
	d, _ := upgrade(t, "legacy_v16_rows.json")
	if err := ApplyInputs(d, map[string]string{"DS_PROMETHEUS": "local-prom"}, nil); err != nil {
		t.Fatal(err)
	}
	r, err := Convert(d, opts)
	if err != nil {
		t.Fatal(err)
	}
	return d, r
}

// --- Upgrade ---

func TestUpgradeRowsToGrid(t *testing.T) {
	d, warnings := upgrade(t, "legacy_v16_rows.json")
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
	if len(d.Rows) != 0 {
		t.Fatal("rows were not converted")
	}
	var got []string
	for _, p := range d.Panels {
		s := fmt.Sprintf("%d:%s:%v", p.ID, p.Type, *p.GridPos)
		if p.Type == "row" {
			s += fmt.Sprintf(":collapsed=%v:kids=%d", p.Collapsed, len(p.Panels))
		}
		got = append(got, s)
	}
	want := []string{
		"6:row:{0 0 24 1}:collapsed=false:kids=0",
		"1:timeseries:{0 1 16 7}",
		"2:gauge:{16 1 8 7}",
		"7:row:{0 8 24 1}:collapsed=true:kids=3",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("panels\n got %v\nwant %v", got, want)
	}
	row := d.Panels[3]
	eq(t, "row repeat", row.Fields["repeat"], `"instance"`)
	var kids []string
	for _, k := range row.Panels {
		kids = append(kids, fmt.Sprintf("%d:%s:%v", k.ID, k.Type, *k.GridPos))
	}
	wantKids := []string{"3:table:{0 9 24 8}", "4:text:{0 17 12 8}", "5:stat:{12 17 12 4}"}
	if !reflect.DeepEqual(kids, wantKids) {
		t.Errorf("row children\n got %v\nwant %v", kids, wantKids)
	}
	for _, k := range row.Panels {
		if _, ok := k.Fields["span"]; ok {
			t.Errorf("panel %d kept span", k.ID)
		}
	}
}

func TestUpgradeGraph(t *testing.T) {
	d, _ := upgrade(t, "legacy_v16_rows.json")
	p := panelByID(d, 1)
	if p.Type != "timeseries" || p.OriginalType != "graph" {
		t.Fatalf("type %s (from %s)", p.Type, p.OriginalType)
	}
	f := p.Fields
	eq(t, "unit", get(f, "fieldConfig.defaults.unit"), `"reqps"`)
	eq(t, "min", get(f, "fieldConfig.defaults.min"), `0`)
	eq(t, "max", get(f, "fieldConfig.defaults.max"), `null`)
	eq(t, "custom", get(f, "fieldConfig.defaults.custom"),
		`{"axisLabel":"Requests","axisPlacement":"auto","drawStyle":"line","fillOpacity":10,"gradientMode":"none","lineInterpolation":"linear","lineWidth":2,"scaleDistribution":{"type":"linear"},"showPoints":"never","spanNulls":true,"stacking":{"group":"A","mode":"none"},"thresholdsStyle":{"mode":"line+area"}}`)
	eq(t, "thresholds", get(f, "fieldConfig.defaults.thresholds"),
		`{"mode":"absolute","steps":[{"color":"green","value":null},{"color":"red","value":100}]}`)
	eq(t, "overrides", get(f, "fieldConfig.overrides"), `[`+
		`{"matcher":{"id":"byName","options":"errors"},"properties":[{"id":"color","value":{"fixedColor":"#E24D42","mode":"fixed"}}]},`+
		`{"matcher":{"id":"byName","options":"p99 latency"},"properties":[{"id":"color","value":{"fixedColor":"#1F78C1","mode":"fixed"}},{"id":"custom.axisPlacement","value":"right"},{"id":"unit","value":"s"},{"id":"custom.axisLabel","value":"Latency"},{"id":"custom.scaleDistribution","value":{"log":2,"type":"log"}},{"id":"custom.drawStyle","value":"line"},{"id":"custom.fillOpacity","value":0},{"id":"custom.lineWidth","value":1}]},`+
		`{"matcher":{"id":"byRegexp","options":"errors.*"},"properties":[{"id":"custom.drawStyle","value":"bars"},{"id":"custom.stacking","value":{"group":"A","mode":"normal"}}]}]`)
	eq(t, "legend", get(f, "options.legend"), `{"calcs":["max","lastNotNull"],"displayMode":"table","placement":"bottom","showLegend":true}`)
	eq(t, "tooltip", get(f, "options.tooltip"), `{"mode":"multi","sort":"desc"}`)
	for _, k := range []string{"yaxes", "xaxis", "seriesOverrides", "aliasColors", "lines", "fill", "legend", "thresholds", "span"} {
		if _, ok := f[k]; ok {
			t.Errorf("legacy key %q kept", k)
		}
	}
	if f["alert"] == nil {
		t.Error("alert dropped by Upgrade; Convert needs it")
	}
	if !hasNote(p.Notes, "Graph panel migrated to time series") || !hasNote(p.Notes, "Series overrides") {
		t.Errorf("notes %v", p.Notes)
	}
}

func TestUpgradeSinglestatAndTableOld(t *testing.T) {
	d, _ := upgrade(t, "legacy_v16_rows.json")
	g := panelByID(d, 2)
	if g.Type != "gauge" {
		t.Fatalf("singlestat with gauge.show became %s", g.Type)
	}
	eq(t, "gauge defaults", get(g.Fields, "fieldConfig.defaults"),
		`{"color":{"mode":"thresholds"},"custom":{},"decimals":1,"max":100,"min":0,"thresholds":{"mode":"absolute","steps":[{"color":"#299c46","value":null},{"color":"rgba(237, 129, 40, 0.89)","value":70},{"color":"#d44a3a","value":90}]},"unit":"percent"}`)
	eq(t, "gauge options", g.Fields["options"],
		`{"orientation":"auto","reduceOptions":{"calcs":["lastNotNull"],"fields":"","values":false},"showThresholdLabels":false,"showThresholdMarkers":true}`)

	s := panelByID(d, 5)
	if s.Type != "stat" {
		t.Fatalf("singlestat became %s", s.Type)
	}
	eq(t, "stat unit", get(s.Fields, "fieldConfig.defaults.unit"), `"suffix: up"`)
	eq(t, "stat mappings", get(s.Fields, "fieldConfig.defaults.mappings"),
		`[{"options":{"0":{"index":0,"text":"Down"},"1":{"index":1,"text":"Up"}},"type":"value"},{"options":{"match":"null","result":{"index":2,"text":"N/A"}},"type":"special"}]`)
	eq(t, "stat options", s.Fields["options"],
		`{"colorMode":"background","graphMode":"area","justifyMode":"auto","orientation":"horizontal","reduceOptions":{"calcs":["mean"],"fields":"","values":false},"textMode":"auto"}`)

	tb := panelByID(d, 3)
	if tb.Type != "table" || tb.OriginalType != "table-old" {
		t.Fatalf("old table became %s (from %s)", tb.Type, tb.OriginalType)
	}
	eq(t, "table defaults", get(tb.Fields, "fieldConfig.defaults"), `{"custom":{"align":"auto","cellOptions":{"type":"auto"}},"decimals":2,"unit":"short"}`)
	eq(t, "table overrides", get(tb.Fields, "fieldConfig.overrides"), `[`+
		`{"matcher":{"id":"byName","options":"Time"},"properties":[{"id":"unit","value":"time: YYYY-MM-DD HH:mm:ss"}]},`+
		`{"matcher":{"id":"byRegexp","options":".*used.*"},"properties":[{"id":"unit","value":"bytes"},{"id":"decimals","value":1},{"id":"custom.cellOptions","value":{"type":"color-background"}},{"id":"thresholds","value":{"mode":"absolute","steps":[{"color":"#73BF69","value":null},{"color":"#FF9830","value":80},{"color":"#F2495C","value":95}]}}]},`+
		`{"matcher":{"id":"byName","options":"mountpoint"},"properties":[{"id":"displayName","value":"Mount"},{"id":"links","value":[{"targetBlank":false,"title":"Open","url":"/d/disk?var-mount=${__value.text}&var-host=${__data.fields[2]}"}]}]}]`)
	eq(t, "table transformations", tb.Fields["transformations"], `[{"id":"reduce","options":{"reducers":["lastNotNull","max"]}}]`)
	eq(t, "table footer", get(tb.Fields, "options.footer.enablePagination"), `true`)
	if !hasNote(tb.Notes, "Sorting by column 1") {
		t.Errorf("table notes %v", tb.Notes)
	}

	txt := panelByID(d, 4)
	eq(t, "text options", txt.Fields["options"], `{"content":"<p>Disk usage for <b>$instance</b></p>","mode":"html"}`)
}

func TestUpgradeLegacyPlugins(t *testing.T) {
	d, _ := upgrade(t, "legacy_plugins.json")
	types := map[int64]string{}
	d.walkPanels(func(p *Panel) { types[p.ID] = p.Type })
	want := map[int64]string{1: "piechart", 2: "geomap", 3: "heatmap", 4: "table", 5: "stat", 6: "histogram", 7: "text"}
	if !reflect.DeepEqual(types, want) {
		t.Errorf("types %v, want %v", types, want)
	}
	pie := panelByID(d, 1)
	eq(t, "pie options", pie.Fields["options"],
		`{"displayLabels":["name","percent"],"legend":{"displayMode":"table","placement":"bottom","showLegend":true,"values":["value","percent"]},"pieType":"donut","reduceOptions":{"calcs":["sum"],"fields":"","values":false}}`)
	eq(t, "pie overrides", get(pie.Fields, "fieldConfig.overrides"),
		`[{"matcher":{"id":"byName","options":"api"},"properties":[{"id":"color","value":{"fixedColor":"#7EB26D","mode":"fixed"}}]}]`)
	if !hasNote(pie.Notes, "Combining slices") {
		t.Errorf("pie notes %v", pie.Notes)
	}

	geo := panelByID(d, 2)
	eq(t, "geo view", get(geo.Fields, "options.view"), `{"id":"coords","lat":46,"lon":14,"zoom":3}`)
	eq(t, "geo location", get(geo.Fields, "options.layers.0.location"), `{"gazetteer":"public/gazetteer/countries.json","mode":"lookup"}`)
	eq(t, "geo size", get(geo.Fields, "options.layers.0.config.style.size"), `{"fixed":5,"max":30,"min":2}`)
	eq(t, "geo steps", len(asList(get(geo.Fields, "fieldConfig.defaults.thresholds.steps"))), `3`)

	hm := panelByID(d, 3)
	eq(t, "heatmap options", hm.Fields["options"],
		`{"calculate":false,"cellGap":2,"cellRadius":4,"color":{"exponent":0.5,"mode":"scheme","reverse":false,"scheme":"Spectral","steps":64},"exemplars":{"color":"rgba(255,0,255,0.7)"},"filterValues":{"le":1e-9},"legend":{"show":true},"rowsFrame":{"layout":"le"},"tooltip":{"show":true,"yHistogram":true},"yAxis":{"axisPlacement":"left","decimals":1,"reverse":false,"unit":"s"}}`)
	for _, k := range []string{"dataFormat", "cards", "color", "yAxis"} {
		if _, ok := hm.Fields[k]; ok {
			t.Errorf("heatmap kept %s", k)
		}
	}

	tb := panelByID(d, 4)
	eq(t, "table-old overrides", get(tb.Fields, "fieldConfig.overrides"), `[`+
		`{"matcher":{"id":"byName","options":"Value"},"properties":[{"id":"unit","value":"percent"},{"id":"custom.cellOptions","value":{"type":"color-text"}},{"id":"thresholds","value":{"mode":"absolute","steps":[{"color":"green","value":null},{"color":"yellow","value":50},{"color":"red","value":80}]}}]},`+
		`{"matcher":{"id":"byName","options":"job"},"properties":[{"id":"custom.hidden","value":true}]}]`)
	eq(t, "table-old transformations", tb.Fields["transformations"], `[{"id":"joinByField","options":{}}]`)

	st := panelByID(d, 5)
	eq(t, "stat unit", get(st.Fields, "fieldConfig.defaults.unit"), `"reqps"`)
	eq(t, "stat mappings", get(st.Fields, "fieldConfig.defaults.mappings"), `[{"options":{"from":0,"result":{"index":0,"text":"Quiet"},"to":10},"type":"range"}]`)
	eq(t, "stat graph", get(st.Fields, "options.graphMode"), `"area"`)
	eq(t, "stat colour", get(st.Fields, "options.colorMode"), `"value"`)
	eq(t, "stat calcs", get(st.Fields, "options.reduceOptions.calcs"), `["max"]`)
	if !hasNote(st.Notes, "Prefix or postfix text was dropped") {
		t.Errorf("stat notes %v", st.Notes)
	}

	eq(t, "legacy text", panelByID(d, 7).Fields["options"], `{"content":"Plain **markdown**","mode":"markdown"}`)
}

func TestUpgradeVersionsAndErrors(t *testing.T) {
	cases := []struct {
		json, warn, err string
	}{
		{`{"schemaVersion": 45, "title": "x", "panels": []}`, "newer than 41", ""},
		{`{"schemaVersion": 12, "title": "x", "rows": []}`, "older than 16", ""},
		{`{"title": "x", "panels": []}`, "no schemaVersion", ""},
		{`{"schemaVersion": 39, "title": "x", "panels": []}`, "", ""},
		{`[1,2]`, "", "JSON object"},
		{`{"foo": 1}`, "", "not a Grafana dashboard"},
		{`{"schemaVersion": 39, "panels": "nope"}`, "", "panels"},
		{`not json`, "", "not valid JSON"},
	}
	for _, c := range cases {
		_, w, err := Upgrade([]byte(c.json))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err %v, want %q", c.json, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.json, err)
			continue
		}
		if c.warn == "" && len(w) > 0 || c.warn != "" && !hasNote(w, c.warn) {
			t.Errorf("%s: warnings %v, want %q", c.json, w, c.warn)
		}
	}

	// The API's {"dashboard": …, "meta": …} wrapper, panel ids filled in,
	// saved repeat copies dropped.
	wrapped := `{"meta": {"slug": "x"}, "dashboard": {"schemaVersion": 39, "title": "Wrapped", "panels": [
		{"type": "stat", "title": "a", "gridPos": {"x":0,"y":0,"w":6,"h":4}, "repeat": "host"},
		{"id": 9, "type": "stat", "title": "a", "gridPos": {"x":6,"y":0,"w":6,"h":4}, "repeatPanelId": 10, "scopedVars": {}},
		{"id": 10, "type": "stat", "title": "b", "gridPos": {"x":12,"y":0,"w":6,"h":4}}]}}`
	d, w, err := Upgrade([]byte(wrapped))
	if err != nil {
		t.Fatal(err)
	}
	if d.Title != "Wrapped" || len(d.Panels) != 2 {
		t.Fatalf("title %q, %d panels", d.Title, len(d.Panels))
	}
	if d.Panels[0].ID != 11 {
		t.Errorf("missing id became %d, want 11", d.Panels[0].ID)
	}
	if !hasNote(w, "1 repeated panel copies were dropped") {
		t.Errorf("warnings %v", w)
	}
}

// --- Inputs ---

func TestInputs(t *testing.T) {
	d, _ := upgrade(t, "modern_all_panels.json")
	ins := Inputs(d)
	var got []string
	for _, in := range ins {
		got = append(got, fmt.Sprintf("%s/%s/%s/%s/%v", in.Name, in.Type, in.PluginID, in.Kind, in.Declared))
	}
	want := []string{
		"DS_PROMETHEUS/datasource/prometheus/prometheus/true",
		"DS_LOKI/datasource/loki/loki/true",
		"VAR_CLUSTER/constant///true",
		"pg-main/datasource/grafana-postgresql-datasource/postgres/false",
		"tempo-main/datasource/tempo/tempo/false",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inputs\n got %v\nwant %v", got, want)
	}
	if !hasNote(ins[0].UsedBy, "library panel lib-cpu") || !hasNote(ins[0].UsedBy, "variable job") || !hasNote(ins[1].UsedBy, "annotation Deploys") {
		t.Errorf("usedBy %v / %v", ins[0].UsedBy, ins[1].UsedBy)
	}

	legacy, _ := upgrade(t, "legacy_v16_rows.json")
	ins = Inputs(legacy)
	if len(ins) != 2 || ins[0].Name != "DS_PROMETHEUS" || ins[1].Name != "VAR_ENV" || ins[1].Value != "staging" {
		t.Errorf("legacy inputs %+v", ins)
	}

	plugins, _ := upgrade(t, "legacy_plugins.json")
	ins = Inputs(plugins)
	if len(ins) != 1 || ins[0].Name != "Prometheus" || ins[0].Declared || ins[0].PluginID != "" {
		t.Errorf("legacy name reference %+v", ins)
	}
}

func TestApplyInputs(t *testing.T) {
	d, _ := upgrade(t, "modern_all_panels.json")
	if err := ApplyInputs(d, map[string]string{"DS_NOPE": "x"}, nil); err == nil {
		t.Error("an unknown input name was accepted")
	}
	if err := ApplyInputs(d, modernSources, map[string]string{"VAR_CLUSTER": "eu-2"}); err != nil {
		t.Fatal(err)
	}
	eq(t, "panel ds", panelByID(d, 1).Fields["datasource"], `{"type":"prometheus","uid":"wmi-metrics"}`)
	mixed := panelByID(d, 28)
	eq(t, "mixed ds", mixed.Fields["datasource"], `{"type":"datasource","uid":"-- Mixed --"}`)
	eq(t, "mixed A", get(mixed.Fields, "targets.0.datasource"), `{"type":"prometheus","uid":"wmi-metrics"}`)
	eq(t, "mixed B", get(mixed.Fields, "targets.1.datasource"), `{"type":"loki","uid":"wmi-logs"}`)
	eq(t, "mixed C", get(mixed.Fields, "targets.2.datasource"), `{"type":"grafana-postgresql-datasource","uid":"local-pg"}`)
	eq(t, "variable ds", panelByID(d, 33).Fields["datasource"], `{"type":"grafana-postgresql-datasource","uid":"$pgsource"}`)
	eq(t, "constant", d.Templating[0]["query"], `"eu-2"`)
	eq(t, "text", get(panelByID(d, 15).Fields, "options.content"), `"# On call\nCluster **$cluster** (eu-2)."`)
	eq(t, "annotation", d.Annotations[1]["datasource"], `{"type":"loki","uid":"wmi-logs"}`)
	model, _ := decodeObject(d.Elements["lib-cpu"].Model)
	eq(t, "library model", model["datasource"], `{"type":"prometheus","uid":"wmi-metrics"}`)
	if len(d.Inputs) != 0 {
		t.Errorf("inputs left %+v", d.Inputs)
	}
	for _, in := range Inputs(d) {
		if in.Declared || strings.HasPrefix(in.Name, "DS_") {
			t.Errorf("input %s still referenced after apply", in.Name)
		}
	}

	// Old string references become {type, uid}; a constant without a value
	// takes the declared default.
	legacy, _ := upgrade(t, "legacy_v16_rows.json")
	if err := ApplyInputs(legacy, map[string]string{"DS_PROMETHEUS": "local-prom"}, nil); err != nil {
		t.Fatal(err)
	}
	eq(t, "legacy ds", panelByID(legacy, 1).Fields["datasource"], `{"type":"prometheus","uid":"local-prom"}`)
	eq(t, "legacy var ds", legacy.Templating[1]["datasource"], `{"type":"prometheus","uid":"local-prom"}`)
	eq(t, "legacy constant", legacy.Templating[0]["query"], `"staging"`)

	// Implicit legacy name.
	plugins, _ := upgrade(t, "legacy_plugins.json")
	if err := ApplyInputs(plugins, map[string]string{"Prometheus": "wmi-metrics"}, nil); err != nil {
		t.Fatal(err)
	}
	eq(t, "legacy name", panelByID(plugins, 1).Fields["datasource"], `{"uid":"wmi-metrics"}`)
}

func TestKindFor(t *testing.T) {
	cases := map[string]string{
		"prometheus": "prometheus", "loki": "loki", "influxdb": "influxdb", "grafana-postgresql-datasource": "postgres",
		"postgres": "postgres", "mysql": "mysql", "elasticsearch": "elasticsearch", "grafana-opensearch-datasource": "elasticsearch",
		"cloudwatch": "cloudwatch", "alexanderzobnin-zabbix-datasource": "zabbix", "yesoreyeram-infinity-datasource": "json",
		"marcusolsson-json-datasource": "json", "jaeger": "jaeger", "tempo": "tempo", "-- Mixed --": "mixed",
		"-- Dashboard --": "dashboard", "grafana": "wmi-annotations", "grafana-testdata-datasource": "wmi-annotations",
		"mssql": "mssql", "grafana-mssql-datasource": "mssql", "graphite": "graphite", "grafana-clickhouse-datasource": "clickhouse",
		"grafana-azure-monitor-datasource": "azuremonitor", "stackdriver": "cloudmonitoring", "zipkin": "zipkin",
		"frser-sqlite-datasource": "sqlite", "marcusolsson-csv-datasource": "csv", "grafana-googlesheets-datasource": "googlesheets",
		"vertamedia-clickhouse-datasource": "", "some-plugin": "",
	}
	for id, want := range cases {
		if got := KindFor(id); got != want {
			t.Errorf("KindFor(%q) = %q, want %q", id, got, want)
		}
	}
}

// --- Convert ---

func TestConvertModern(t *testing.T) {
	_, r := importModern(t, ConvertOptions{Native: true, CheckPromQL: checkPromQL})
	var types []string
	for _, w := range r.Widgets {
		types = append(types, w.ID+"="+w.Type)
	}
	want := []string{
		"p1=obs.timeseries", "p2=obs.stat", "p3=obs.gauge", "p4=obs.bargauge", "p5=obs.barchart", "p6=obs.table",
		"p7=obs.heatmap", "p8=obs.histogram", "p9=obs.logs", "p10=obs.traces", "p11=obs.nodegraph", "p12=obs.geomap",
		"p13=obs.statetimeline", "p14=obs.statushistory", "p15=obs.text", "p16=obs.alertlist", "p17=obs.piechart",
		"p18=obs.dashlist", "p19=obs.annolist", "p20=obs.timeseries", "p21=obs.timeseries", "p22=feed",
		"p23=obs.placeholder", "p24=obs.flamegraph", "p25=obs.placeholder", "p26=obs.placeholder", "p27=obs.timeseries",
		"p28=obs.timeseries", "p29=obs.row", "p30=obs.timeseries", "p31=obs.stat", "p32=obs.row", "p33=obs.table",
	}
	if !reflect.DeepEqual(types, want) {
		t.Errorf("widgets\n got %v\nwant %v", types, want)
	}
	if r.Columns != 24 || len(r.Layout) != len(r.Widgets) {
		t.Errorf("columns %d, %d layout items for %d widgets", r.Columns, len(r.Layout), len(r.Widgets))
	}
	for id, want := range map[string]Item{
		"p1":  {ID: "p1", X: 0, Y: 0, W: 12, H: 8},
		"p3":  {ID: "p3", X: 18, Y: 0, W: 6, H: 4},
		"p29": {ID: "p29", X: 0, Y: 64, W: 24, H: 1},
		"p31": {ID: "p31", X: 12, Y: 65, W: 12, H: 6},
		"p33": {ID: "p33", X: 0, Y: 66, W: 24, H: 8},
	} {
		if got := layoutOf(t, r, id); got != want {
			t.Errorf("layout %s = %+v, want %+v", id, got, want)
		}
	}

	// The panel model is the config, minus what lives on the widget.
	w, cfg := widget(t, r, "p1")
	if w.Title != "Request rate" {
		t.Errorf("title %q", w.Title)
	}
	for _, k := range []string{"id", "gridPos", "type", "title", "pluginVersion"} {
		if _, ok := cfg[k]; ok {
			t.Errorf("config kept %s", k)
		}
	}
	for _, k := range []string{"datasource", "targets", "transformations", "fieldConfig", "options", "interval", "maxDataPoints", "timeFrom", "timeShift", "links"} {
		if _, ok := cfg[k]; !ok {
			t.Errorf("config lost %s", k)
		}
	}
	// Colours mapped to the palette.
	eq(t, "override colour", get(cfg, "fieldConfig.overrides.0.properties.0.value"), `{"fixedColor":"red","mode":"fixed"}`)
	eq(t, "threshold colours", get(cfg, "fieldConfig.defaults.thresholds.steps"), `[{"color":"green","value":null},{"color":"blue","value":80}]`)
	eq(t, "mapping colour", get(cfg, "fieldConfig.defaults.mappings.0.options.0.color"), `"green"`)
	rp := report(t, r, "p1")
	if rp.Outcome != OutcomeChanged || !hasNote(rp.Notes, "#FF0000 → red") || !hasNote(rp.Notes, "semi-dark-blue → blue") || !hasNote(rp.Notes, "#73BF69 → green") {
		t.Errorf("p1 report %+v", rp)
	}
	// PromQL against the native subset: a native histogram function is reported, the
	// templated query A parses.
	if !hasNote(rp.Notes, "Query B: ") || !hasNote(rp.Notes, "histogram_count") || hasNote(rp.Notes, "Query A") {
		t.Errorf("p1 query notes %v", rp.Notes)
	}

	// Mixed panel: only the Prometheus target is checked and it parses.
	if rp := report(t, r, "p28"); rp.Outcome != OutcomeAsIs {
		t.Errorf("p28 report %+v", rp)
	}
	// Loki panel isn't checked as PromQL.
	if rp := report(t, r, "p9"); rp.Outcome != OutcomeAsIs {
		t.Errorf("p9 report %+v", rp)
	}

	// Rows.
	_, row := widget(t, r, "p29")
	eq(t, "collapsed row", row, `{"collapsed":true,"panels":["p30","p31"],"repeat":"host","title":"Per host"}`)
	_, row = widget(t, r, "p32")
	eq(t, "expanded row", row, `{"collapsed":false,"panels":["p33"],"repeat":"","title":"Database"}`)
	_, st := widget(t, r, "p31")
	eq(t, "panel repeat", []any{st["repeat"], st["repeatDirection"]}, `["core","h"]`)

	// Placeholders.
	for id, reason := range map[string]string{
		"p23": "Canvas panels aren't supported yet. The original is kept.",
		"p25": `Panel plugin "grafana-clock-panel" isn't supported`,
		"p26": "library panel Old latency panel not found",
	} {
		_, cfg := widget(t, r, id)
		if !strings.Contains(str(cfg["reason"]), reason) {
			t.Errorf("%s reason %q, want %q", id, cfg["reason"], reason)
		}
		rp := report(t, r, id)
		if rp.Outcome != OutcomePlaceholder || !hasNote(rp.Notes, reason) {
			t.Errorf("%s report %+v", id, rp)
		}
	}
	_, canvas := widget(t, r, "p23")
	eq(t, "canvas type", canvas["grafanaType"], `"canvas"`)
	eq(t, "canvas original colour kept", get(canvas, "original.options.root.elements.0.background.color.fixed"), `"#FF00FF"`)
	eq(t, "canvas original id", get(canvas, "original.id"), `23`)
	eq(t, "library type", report(t, r, "p26").GrafanaType, `"library-panel"`)

	// Library panel from __elements, inlined.
	w, lib := widget(t, r, "p27")
	if w.Title != "Shared CPU" {
		t.Errorf("library title %q", w.Title)
	}
	eq(t, "library ds", lib["datasource"], `{"type":"prometheus","uid":"wmi-metrics"}`)
	eq(t, "library ref", lib["libraryPanel"], `{"name":"Shared CPU panel","uid":"lib-cpu"}`)
	if rp := report(t, r, "p27"); !hasNote(rp.Notes, `Library panel "Shared CPU panel" was inlined`) {
		t.Errorf("p27 report %+v", rp)
	}

	// XY chart, trend, news.
	if rp := report(t, r, "p20"); rp.Outcome != OutcomeChanged || !hasNote(rp.Notes, "XY chart panels are shown as a time series") {
		t.Errorf("p20 report %+v", rp)
	}
	if rp := report(t, r, "p21"); !hasNote(rp.Notes, "Trend panels") {
		t.Errorf("p21 report %+v", rp)
	}
	_, news := widget(t, r, "p22")
	eq(t, "feed url", news["url"], `"https://status.example.test/feed.xml"`)
	if rp := report(t, r, "p22"); !hasNote(rp.Notes, "Feed widget") {
		t.Errorf("p22 report %+v", rp)
	}

	// As-is panels.
	for _, id := range []string{"p2", "p3", "p4", "p5", "p6", "p7", "p8", "p10", "p11", "p14", "p16", "p17", "p18", "p19", "p24", "p30", "p33"} {
		if rp := report(t, r, id); rp.Outcome != OutcomeAsIs {
			t.Errorf("%s outcome %s: %v", id, rp.Outcome, rp.Notes)
		}
	}
	// Named Grafana colours on geomap and state timeline map too.
	_, geo := widget(t, r, "p12")
	eq(t, "geomap colour", get(geo, "options.layers.0.config.style.color.fixed"), `"green"`)
	if rp := report(t, r, "p13"); rp.Outcome != OutcomeAsIs {
		t.Errorf("state timeline already uses palette names: %+v", rp)
	}

	if r.Report.Placeholders != 3 || r.Report.AsIs+r.Report.Changed+r.Report.Placeholders != len(r.Report.Panels) {
		t.Errorf("counts %d as-is, %d changed, %d placeholders of %d", r.Report.AsIs, r.Report.Changed, r.Report.Placeholders, len(r.Report.Panels))
	}
}

func TestConvertDashboardSettings(t *testing.T) {
	_, r := importModern(t, ConvertOptions{})
	if r.UID != "all-panels" || r.Title != "All panels" || !strings.HasPrefix(r.Description, "Every panel") {
		t.Errorf("identity %q %q %q", r.UID, r.Title, r.Description)
	}
	eq(t, "tags", r.Tags, `["test","all-panels"]`)
	eq(t, "time", r.Time, `{"from":"now-24h","to":"now","timezone":"utc","refresh":"1m","weekStart":"monday","refreshIntervals":["30s","1m","5m"],"fiscalYearStartMonth":4}`)
	var types []string
	for _, v := range r.Variables {
		types = append(types, str(v["name"])+":"+str(v["type"]))
	}
	eq(t, "variables", types, `["cluster:constant","job:query","env:custom","search:textbox","step:interval","pgsource:datasource","filters:adhoc","host:query","trace_id:textbox","db:custom"]`)
	eq(t, "job variable", r.Variables[1],
		`{"allValue":".*","current":{"selected":true,"text":["All"],"value":["$__all"]},"datasource":{"type":"prometheus","uid":"wmi-metrics"},"definition":"label_values(up, job)","includeAll":true,"label":"Job","multi":true,"name":"job","options":[],"query":{"query":"label_values(up, job)","refId":"PrometheusVariableQueryEditor-VariableQuery"},"refresh":2,"regex":"/^(api|web).*/","sort":1,"type":"query"}`)
	eq(t, "interval variable", r.Variables[4], `{"auto":true,"auto_count":30,"auto_min":"10s","current":{"text":"auto","value":"$__auto_interval_step"},"name":"step","query":"1m,5m,10m,1h","type":"interval"}`)
	eq(t, "adhoc filters", r.Variables[6]["filters"], `[{"key":"job","operator":"=","value":"api"}]`)
	if len(r.Annotations) != 1 || r.Annotations[0]["name"] != "Deploys" {
		t.Fatalf("annotations %v", r.Annotations)
	}
	eq(t, "annotation colour", r.Annotations[0]["iconColor"], `"red"`)
	if !hasNote(r.Report.Warnings, `Annotation "Deploys": colours mapped`) {
		t.Errorf("warnings %v", r.Report.Warnings)
	}
	if len(r.Links) != 2 {
		t.Errorf("links %v", r.Links)
	}

	_, legacy := importLegacy(t, ConvertOptions{})
	for _, v := range legacy.Variables {
		for _, k := range []string{"tags", "tagsQuery", "useTags"} {
			if _, ok := v[k]; ok {
				t.Errorf("variable %s kept %s", v["name"], k)
			}
		}
	}
	eq(t, "legacy time", legacy.Time, `{"from":"now-1h","to":"now","timezone":"browser","refresh":"30s","refreshIntervals":["10s","30s","1m"]}`)
	if len(legacy.Annotations) != 0 {
		t.Errorf("built-in annotation kept: %v", legacy.Annotations)
	}
}

func TestConvertKeepColours(t *testing.T) {
	_, r := importModern(t, ConvertOptions{KeepColours: true})
	if !r.KeepColours {
		t.Error("KeepColours not recorded")
	}
	_, cfg := widget(t, r, "p1")
	eq(t, "override colour", get(cfg, "fieldConfig.overrides.0.properties.0.value.fixedColor"), `"#FF0000"`)
	eq(t, "threshold colour", get(cfg, "fieldConfig.defaults.thresholds.steps.1.color"), `"semi-dark-blue"`)
	if rp := report(t, r, "p1"); rp.Outcome != OutcomeAsIs {
		t.Errorf("p1 with colours kept and no PromQL check: %+v", rp)
	}
	eq(t, "annotation colour", r.Annotations[0]["iconColor"], `"#FF0000"`)

	// Legacy: series colours and threshold steps map unless kept.
	_, mapped := importLegacy(t, ConvertOptions{})
	_, g := widget(t, mapped, "p2")
	eq(t, "gauge steps", get(g, "fieldConfig.defaults.thresholds.steps"), `[{"color":"green","value":null},{"color":"orange","value":70},{"color":"red","value":90}]`)
	_, kept := importLegacy(t, ConvertOptions{KeepColours: true})
	_, g = widget(t, kept, "p2")
	eq(t, "gauge steps kept", get(g, "fieldConfig.defaults.thresholds.steps.0.color"), `"#299c46"`)
}

func TestConvertLegacyDashboard(t *testing.T) {
	_, r := importLegacy(t, ConvertOptions{Native: true, CheckPromQL: checkPromQL})
	var types []string
	for _, w := range r.Widgets {
		types = append(types, w.ID+"="+w.Type)
	}
	eq(t, "widgets", types, `["p6=obs.row","p1=obs.timeseries","p2=obs.gauge","p7=obs.row","p3=obs.table","p4=obs.text","p5=obs.stat"]`)
	_, row := widget(t, r, "p6")
	eq(t, "row 1", row, `{"collapsed":false,"panels":["p1","p2"],"repeat":"","title":"Overview"}`)
	_, row = widget(t, r, "p7")
	eq(t, "row 2", row, `{"collapsed":true,"panels":["p3","p4","p5"],"repeat":"instance","title":"Per instance"}`)
	eq(t, "layout", r.Layout, `[{"i":"p6","x":0,"y":0,"w":24,"h":1},{"i":"p1","x":0,"y":1,"w":16,"h":7},{"i":"p2","x":16,"y":1,"w":8,"h":7},{"i":"p7","x":0,"y":8,"w":24,"h":1},{"i":"p3","x":0,"y":9,"w":24,"h":8},{"i":"p4","x":0,"y":17,"w":12,"h":8},{"i":"p5","x":12,"y":17,"w":12,"h":4}]`)
	for _, pr := range r.Report.Panels {
		want := OutcomeChanged
		if pr.GrafanaType == "row" {
			want = OutcomeAsIs
		}
		if pr.Outcome != want {
			t.Errorf("%s (%s) outcome %s", pr.WidgetID, pr.GrafanaType, pr.Outcome)
		}
	}
	if rp := report(t, r, "p1"); rp.GrafanaType != "graph" || rp.WidgetType != "obs.timeseries" {
		t.Errorf("p1 report %+v", rp)
	}

	// Legacy alert → draft rule.
	if len(r.DraftRules) != 1 {
		t.Fatalf("draft rules %+v", r.DraftRules)
	}
	dr := r.DraftRules[0]
	if dr.Title != "High request rate" || dr.PanelID != 1 || dr.WidgetID != "p1" || dr.For != "5m" || dr.Frequency != "1m" ||
		dr.Labels["team"] != "web" || dr.Message != "Too many requests" || dr.NoDataState != "no_data" || dr.ExecErrState != "alerting" {
		t.Errorf("draft rule %+v", dr)
	}
	if !strings.Contains(string(dr.Conditions), `"evaluator"`) || !strings.Contains(string(dr.Targets), "http_requests_total") {
		t.Errorf("conditions %s targets %s", dr.Conditions, dr.Targets)
	}
	if !hasNote(dr.Notes, "ops-email") {
		t.Errorf("draft notes %v", dr.Notes)
	}
	_, cfg := widget(t, r, "p1")
	if _, ok := cfg["alert"]; ok {
		t.Error("alert kept in the widget config")
	}
	if !hasNote(report(t, r, "p1").Notes, `Legacy alert "High request rate" carried as a draft alert rule`) {
		t.Errorf("p1 notes %v", report(t, r, "p1").Notes)
	}
}

func TestConvertLibraryPanelsOption(t *testing.T) {
	d, _ := upgrade(t, "modern_all_panels.json")
	lib := json.RawMessage(`{"type":"graph","title":"Old latency","datasource":{"type":"prometheus","uid":"wmi-metrics"},
		"targets":[{"refId":"A","expr":"rate(x[5m])"}],"yaxes":[{"format":"s"},{"format":"short"}]}`)
	r, err := Convert(d, ConvertOptions{LibraryPanels: map[string]json.RawMessage{"lib-gone": lib}})
	if err != nil {
		t.Fatal(err)
	}
	w, cfg := widget(t, r, "p26")
	if w.Type != "obs.timeseries" {
		t.Fatalf("p26 became %s", w.Type)
	}
	eq(t, "unit", get(cfg, "fieldConfig.defaults.unit"), `"s"`)
	rp := report(t, r, "p26")
	if rp.GrafanaType != "graph" || !hasNote(rp.Notes, "Graph panel migrated") || !hasNote(rp.Notes, "inlined") {
		t.Errorf("p26 report %+v", rp)
	}
	if w.Title != "Missing library panel" {
		t.Errorf("dashboard title for the panel should win: %q", w.Title)
	}
}

func TestConvertNeedsUpgrade(t *testing.T) {
	d := &Dashboard{Rows: []map[string]any{{}}}
	if _, err := Convert(d, ConvertOptions{}); err == nil {
		t.Error("legacy rows accepted by Convert")
	}
	if _, err := Convert(nil, ConvertOptions{}); err == nil {
		t.Error("nil accepted")
	}
}

func TestDuplicateAndMissingIDs(t *testing.T) {
	raw := `{"schemaVersion": 39, "title": "dupes", "panels": [
		{"id": 4, "type": "stat", "title": "a", "gridPos": {"x":0,"y":0,"w":6,"h":4}},
		{"id": 4, "type": "stat", "title": "b", "gridPos": {"x":6,"y":0,"w":6,"h":4}},
		{"id": 5, "type": "stat", "title": "c"},
		{"id": 6, "type": "stat", "title": "d", "gridPos": {"x":20,"y":0,"w":30,"h":0}}]}`
	d, _, err := Upgrade([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Convert(d, ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "layout", r.Layout, `[{"i":"p4","x":0,"y":0,"w":6,"h":4},{"i":"p4-2","x":6,"y":0,"w":6,"h":4},{"i":"p5","x":0,"y":4,"w":12,"h":8},{"i":"p6","x":0,"y":0,"w":24,"h":8}]`)
	if !hasNote(r.Report.Warnings, "without a grid position") {
		t.Errorf("warnings %v", r.Report.Warnings)
	}
}

// --- Colours ---

func TestNearestPaletteColour(t *testing.T) {
	cases := map[string]string{
		"#73BF69": "green", "green": "green", "dark-green": "green", "semi-dark-blue": "blue", "#1F78C1": "blue",
		"#FF0000": "red", "#F2495C": "red", "#E24D42": "red", "dark-red": "red", "#FADE2A": "yellow",
		"#e5ac0e": "yellow", "#FF9830": "orange", "dark-orange": "orange", "rgba(237, 129, 40, 0.89)": "orange",
		"#B877D9": "purple", "dark-purple": "purple", "#00CED1": "teal", "#808080": "gray", "#ffffff": "text",
		"black": "text", "#fff": "text", "rgb(31, 120, 193)": "blue", "#299c46": "green", "#d44a3a": "red",
		"teal": "teal", "text": "text",
	}
	for in, want := range cases {
		got, ok := NearestPaletteColour(in)
		if !ok || got != want {
			t.Errorf("NearestPaletteColour(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"transparent", "auto", "", "#12", "rgba(0,0,0,0)", "#00000000", "dash"} {
		if got, ok := NearestPaletteColour(bad); ok {
			t.Errorf("NearestPaletteColour(%q) = %q, want not a colour", bad, got)
		}
	}
	for _, p := range Palette {
		if got, _ := NearestPaletteColour(p.Hex); got != p.Name {
			t.Errorf("palette %s hex maps to %s", p.Name, got)
		}
		if PaletteHex(p.Name) != p.Hex {
			t.Errorf("PaletteHex(%s)", p.Name)
		}
	}
}

// --- Export ---

func TestExportRoundTrip(t *testing.T) {
	type imp func(t *testing.T, opts ConvertOptions) (*Dashboard, *Result)
	plugins := func(t *testing.T, opts ConvertOptions) (*Dashboard, *Result) {
		d, _ := upgrade(t, "legacy_plugins.json")
		if err := ApplyInputs(d, map[string]string{"Prometheus": "wmi-metrics"}, nil); err != nil {
			t.Fatal(err)
		}
		r, err := Convert(d, opts)
		if err != nil {
			t.Fatal(err)
		}
		return d, r
	}
	for name, fn := range map[string]imp{"modern": importModern, "legacy": importLegacy, "plugins": plugins} {
		for _, keep := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/keep=%v", name, keep), func(t *testing.T) {
				opts := ConvertOptions{KeepColours: keep}
				_, r1 := fn(t, opts)
				out1, err := Export(r1.ExportInput())
				if err != nil {
					t.Fatal(err)
				}
				d2, w, err := Upgrade(out1)
				if err != nil {
					t.Fatal(err)
				}
				if len(w) != 0 {
					t.Errorf("export warnings %v", w)
				}
				if d2.SchemaVersion != ExportSchemaVersion {
					t.Errorf("schemaVersion %d", d2.SchemaVersion)
				}
				r2, err := Convert(d2, opts)
				if err != nil {
					t.Fatal(err)
				}
				for what, pair := range map[string][2]any{
					"widgets": {r1.Widgets, r2.Widgets}, "layout": {r1.Layout, r2.Layout},
					"variables": {r1.Variables, r2.Variables}, "annotations": {r1.Annotations, r2.Annotations},
					"links": {r1.Links, r2.Links}, "time": {r1.Time, r2.Time}, "tags": {r1.Tags, r2.Tags},
					"identity": {[]string{r1.UID, r1.Title, r1.Description}, []string{r2.UID, r2.Title, r2.Description}},
				} {
					a, b := js(t, pair[0]), js(t, pair[1])
					if a != b {
						t.Errorf("%s changed in the round trip\nfirst  %s\nsecond %s", what, a, b)
					}
				}
				// Second-generation panels are imported as they are.
				for _, pr := range r2.Report.Panels {
					if pr.Outcome == OutcomeChanged && !hasNote(pr.Notes, "Library panel") && !hasNote(pr.Notes, "XY chart") &&
						!hasNote(pr.Notes, "Trend") && !hasNote(pr.Notes, "Feed widget") {
						t.Errorf("re-import changed %s: %v", pr.WidgetID, pr.Notes)
					}
				}
				out2, err := Export(r2.ExportInput())
				if err != nil {
					t.Fatal(err)
				}
				if string(out1) != string(out2) {
					t.Error("export is not stable across a round trip")
				}
			})
		}
	}
}

func TestExportShapes(t *testing.T) {
	in := ExportInput{
		UID: "x", Title: "Native", Columns: 12, Time: Time{From: "now-1h", To: "now", HidePicker: true},
		Widgets: []Widget{
			{ID: "p3", Type: "obs.stat", Title: "Stat", Config: json.RawMessage(`{"targets":[{"refId":"A","expr":"up"}]}`)},
			{ID: "w-servers", Type: "servers", Title: "Servers"},
			{ID: "r1", Type: RowWidget, Title: "Hidden", Config: json.RawMessage(`{"collapsed":true,"panels":["p9"],"repeat":"host"}`)},
			{ID: "p9", Type: "obs.text", Title: "Inside", Config: json.RawMessage(`{"options":{"mode":"markdown","content":"hi"}}`)},
		},
		Layout: []Item{{ID: "p3", X: 0, Y: 0, W: 3, H: 4}, {ID: "w-servers", X: 3, Y: 0, W: 9, H: 4}, {ID: "r1", Y: 4}, {ID: "p9", X: 6, Y: 5, W: 6, H: 3}},
	}
	out, err := Export(in)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := decodeAny(out)
	eq(t, "stat", get(v, "panels.0"), `{"gridPos":{"h":4,"w":6,"x":0,"y":0},"id":3,"targets":[{"expr":"up","refId":"A"}],"title":"Stat","type":"stat"}`)
	eq(t, "native widget", get(v, "panels.1.type"), `"text"`)
	eq(t, "native widget id", get(v, "panels.1.id"), `10`)
	eq(t, "row", get(v, "panels.2"), `{"collapsed":true,"gridPos":{"h":1,"w":24,"x":0,"y":4},"id":11,"panels":[{"gridPos":{"h":3,"w":12,"x":12,"y":5},"id":9,"options":{"content":"hi","mode":"markdown"},"title":"Inside","type":"text"}],"repeat":"host","title":"Hidden","type":"row"}`)
	if len(asList(get(v, "panels"))) != 3 {
		t.Error("collapsed child also emitted at top level")
	}
	eq(t, "timepicker", get(v, "timepicker"), `{"hidden":true}`)
	eq(t, "built-in annotation", get(v, "annotations.list.0.name"), `"Annotations & Alerts"`)
}

// --- Plan ---

func TestPlanImport(t *testing.T) {
	plan, err := PlanImport(fixture(t, "modern_all_panels.json"), map[string]string{"DS_PROMETHEUS": "wmi-metrics"}, nil,
		ConvertOptions{Native: true, CheckPromQL: checkPromQL})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "missing", plan.Missing, `["DS_LOKI","pg-main","tempo-main"]`)
	if plan.UID != "all-panels" || plan.SchemaVersion != 39 || len(plan.Inputs) != 5 || plan.Result == nil {
		t.Errorf("plan %+v", plan)
	}
	// Unmapped Loki references stay as they were.
	_, cfg := widget(t, plan.Result, "p9")
	eq(t, "loki ds", cfg["datasource"], `{"type":"loki","uid":"${DS_LOKI}"}`)
	// The constant took its default.
	eq(t, "constant", plan.Result.Variables[0]["query"], `"eu-1"`)
	if _, err := json.Marshal(plan); err != nil {
		t.Errorf("plan is not JSON-encodable: %v", err)
	}

	old, err := PlanImport([]byte(`{"title":"old","schemaVersion":45,"panels":[]}`), nil, nil, ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !hasNote(old.Result.Report.Warnings, "newer than") {
		t.Errorf("upgrade warnings not in the report: %v", old.Result.Report.Warnings)
	}
	if _, err := PlanImport([]byte(`{`), nil, nil, ConvertOptions{}); err == nil {
		t.Error("bad JSON planned")
	}
}

func TestInterpolateForCheck(t *testing.T) {
	d, _ := upgrade(t, "modern_all_panels.json")
	c := &converter{d: d, vars: d.variableNames()}
	cases := map[string]string{
		`rate(x{job=~"$job"}[$__rate_interval])`: `rate(x{job=~"wmi_var"}[5m])`,
		`rate(x[${step}])`:                       `rate(x[5m])`,
		`sum(rate(x[$__interval])) by ($label)`:  `sum(rate(x[5m])) by (wmi_var)`,
		`x{a="[[job]]"} / $__range_s`:            `x{a="wmi_var"} / 300`,
		`max_over_time(x[1h:$res])`:              `max_over_time(x[1h:5m])`,
		`x{a="${job:regex}"} offset $off`:        `x{a="wmi_var"} offset 5m`,
		`up`:                                     `up`,
	}
	for in, want := range cases {
		if got := c.interpolate(in); got != want {
			t.Errorf("interpolate(%q) = %q, want %q", in, got, want)
		}
		if _, err := promql.Parse(c.interpolate(in)); err != nil {
			t.Errorf("interpolated %q does not parse: %v", in, err)
		}
	}
}

// --- Rules ---

func TestParseRuleFile(t *testing.T) {
	groups, err := ParseRuleFile(fixture(t, "rules_prometheus.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "groups", groups, `[{"name":"node","interval":"30s","rules":[`+
		`{"record":"instance:node_cpu_utilisation:rate5m","expr":"1 - avg without (cpu) (rate(node_cpu_seconds_total{mode=\"idle\"}[5m]))","labels":{"source":"recording"}},`+
		`{"alert":"NodeHighCPU","expr":"instance:node_cpu_utilisation:rate5m > 0.9","for":"10m","keepFiringFor":"5m","labels":{"severity":"warning"},"annotations":{"runbook_url":"https://runbooks.example.test/node-cpu","summary":"CPU on {{ $labels.instance }} is above 90%"}}]},`+
		`{"name":"api","queryOffset":"1m","limit":10,"rules":[{"alert":"APIDown","expr":"up{job=\"api\"} == 0","for":"1m","labels":{"severity":"critical"}}]}]`)
	for _, r := range groups[0].Rules {
		if _, err := promql.Parse(r.Expr); err != nil {
			t.Errorf("fixture expr %q: %v", r.Expr, err)
		}
	}

	bad := map[string]string{
		"both":       "groups:\n- name: a\n  rules:\n  - alert: A\n    record: b\n    expr: up\n",
		"neither":    "groups:\n- name: a\n  rules:\n  - expr: up\n",
		"no expr":    "groups:\n- name: a\n  rules:\n  - alert: A\n",
		"duration":   "groups:\n- name: a\n  rules:\n  - alert: A\n    expr: up\n    for: 5 minutes\n",
		"interval":   "groups:\n- name: a\n  interval: soon\n  rules: []\n",
		"duplicate":  "groups:\n- name: a\n  rules: []\n- name: a\n  rules: []\n",
		"no name":    "groups:\n- rules: []\n",
		"record":     "groups:\n- name: a\n  rules:\n  - record: not a name\n    expr: up\n",
		"record for": "groups:\n- name: a\n  rules:\n  - record: a:b\n    expr: up\n    for: 5m\n",
		"label":      "groups:\n- name: a\n  rules:\n  - alert: A\n    expr: up\n    labels:\n      bad-name: x\n",
		"yaml":       "groups: [",
		"empty":      "",
	}
	for name, y := range bad {
		if _, err := ParseRuleFile([]byte(y)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// JSON is YAML.
	if g, err := ParseRuleFile([]byte(`{"groups":[{"name":"j","rules":[{"alert":"A","expr":"up == 0"}]}]}`)); err != nil || g[0].Rules[0].Alert != "A" {
		t.Errorf("JSON rule file: %v %v", g, err)
	}
}

func TestParseGrafanaAlertProvisioning(t *testing.T) {
	p, err := ParseGrafanaAlertProvisioning(fixture(t, "alerting_provisioning.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Groups) != 1 || len(p.Groups[0].Rules) != 1 {
		t.Fatalf("groups %+v", p.Groups)
	}
	g := p.Groups[0]
	if g.Name != "web" || g.Folder != "Production" || g.Interval != "1m" || g.OrgID != 1 {
		t.Errorf("group %+v", g)
	}
	r := g.Rules[0]
	if r.UID != "web-error-rate" || r.Condition != "C" || r.For != "5m" || r.NoDataState != "NoData" || r.ExecErrState != "Error" ||
		r.Labels["severity"] != "critical" || r.Annotations["summary"] != "Error rate above 5%" || len(r.Data) != 3 {
		t.Errorf("rule %+v", r)
	}
	eq(t, "query A", r.Data[0], `{"refId":"A","datasourceUid":"prom-main","relativeTimeRange":{"from":600,"to":0},"model":{"expr":"sum(rate(http_requests_total{code=~\"5..\"}[5m])) / sum(rate(http_requests_total[5m]))","intervalMs":1000,"maxDataPoints":43200,"refId":"A"}}`)
	eq(t, "threshold model", get(mustDecode(t, r.Data[2].Model), "conditions.0.evaluator"), `{"params":[0.05],"type":"gt"}`)

	if len(p.ContactPoints) != 1 || len(p.ContactPoints[0].Receivers) != 2 {
		t.Fatalf("contact points %+v", p.ContactPoints)
	}
	eq(t, "email receiver", p.ContactPoints[0].Receivers[0], `{"uid":"ops-email","type":"email","settings":{"addresses":"ops@example.test","singleEmail":true}}`)
	eq(t, "policies", p.Policies, `[{"orgId":1,"receiver":"ops","groupBy":["grafana_folder","alertname"],"groupWait":"30s","routes":[{"receiver":"ops","objectMatchers":[["severity","=","critical"]],"continue":true,"muteTimeIntervals":["weekends"]}]}]`)
	eq(t, "mute times", p.MuteTimes, `[{"orgId":1,"name":"weekends","timeIntervals":[{"times":[{"end_time":"23:59","start_time":"00:00"}],"weekdays":["saturday","sunday"]}]}]`)
	if len(p.Templates) != 1 || !strings.Contains(p.Templates[0].Template, "alertname") {
		t.Errorf("templates %+v", p.Templates)
	}

	bad := map[string]string{
		"version":   "apiVersion: 2\n",
		"condition": "apiVersion: 1\ngroups:\n- name: g\n  folder: f\n  interval: 1m\n  rules:\n  - uid: a\n    title: A\n    condition: Z\n    data:\n    - refId: A\n      datasourceUid: x\n      model: {}\n",
		"no uid":    "apiVersion: 1\ngroups:\n- name: g\n  folder: f\n  interval: 1m\n  rules:\n  - title: A\n    condition: A\n    data:\n    - refId: A\n      datasourceUid: x\n",
		"state":     "apiVersion: 1\ngroups:\n- name: g\n  folder: f\n  interval: 1m\n  rules:\n  - uid: a\n    title: A\n    condition: A\n    noDataState: Maybe\n    data:\n    - refId: A\n      datasourceUid: x\n",
		"no folder": "apiVersion: 1\ngroups:\n- name: g\n  interval: 1m\n  rules: []\n",
		"receiver":  "apiVersion: 1\ncontactPoints:\n- name: c\n  receivers:\n  - uid: r\n",
		"yaml":      "apiVersion: [",
	}
	for name, y := range bad {
		if _, err := ParseGrafanaAlertProvisioning([]byte(y)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func mustDecode(t *testing.T, b []byte) any {
	t.Helper()
	v, err := decodeAny(b)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
