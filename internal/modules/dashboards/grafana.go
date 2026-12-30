package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/grafana"
	"wemanageit/internal/telemetry/promql"
)

// NativeMetricsUID is the data source uid of WeManageIt's own metric
// store, whose PromQL is a subset: queries mapped to it are parsed on
// import and what it does not support is reported per panel.
const NativeMetricsUID = "wmi-metrics"

// GrafanaImportInput imports a Grafana dashboard: its JSON, or gnetId and
// revision to fetch from grafana.com.
type GrafanaImportInput struct {
	Dashboard json.RawMessage `json:"dashboard,omitempty"`
	GnetID    int             `json:"gnetId,omitempty"`
	Revision  int             `json:"revision,omitempty"`
	// Inputs maps each data source input (DS_PROMETHEUS…) or reference to
	// a WeManageIt data source uid; Constants sets constant inputs.
	Inputs    map[string]string `json:"inputs,omitempty"`
	Constants map[string]string `json:"constants,omitempty"`
	FolderID  string            `json:"folderId,omitempty"`
	// KeepColours keeps the dashboard's colours instead of mapping them to
	// the Graphite palette.
	KeepColours bool `json:"keepColours,omitempty"`
	// DryRun returns the plan and saves nothing (also ?dryRun=1).
	DryRun bool `json:"dryRun,omitempty"`
}

// GrafanaImportResult is the import plan (inputs to map, the missing ones,
// the conversion report per panel) and, unless it was a dry run, the new
// dashboard. Problems lists why the dashboard could not be saved as is.
type GrafanaImportResult struct {
	Plan      *grafana.Plan `json:"plan"`
	Problems  []string      `json:"problems,omitempty"`
	Dashboard *Dashboard    `json:"dashboard,omitempty"`
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}

func decodeNumbers(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	return d.Decode(v)
}

// normalizeDatasource turns a legacy data source name into {uid}.
func normalizeDatasource(v any) any {
	if s, ok := v.(string); ok {
		return map[string]any{"uid": s}
	}
	if m, ok := v.(map[string]any); ok {
		out := map[string]any{}
		for _, k := range []string{"uid", "type"} {
			if s, ok := m[k].(string); ok {
				out[k] = s
			}
		}
		return out
	}
	return nil
}

// fromResult turns a converted Grafana dashboard into a dashboard input.
// Panel settings WeManageIt does not keep are dropped and reported, and
// library panel references that do not exist here are removed (their
// model was inlined).
func fromResult(res *grafana.Result, local map[string]bool) (Input, []string) {
	var warnings []string
	in := Input{Name: truncate(res.Title, 60), Description: truncate(res.Description, 240), Columns: 24, Widgets: []Widget{},
		Layouts: Layouts{"lg": {}}, KeepColours: &res.KeepColours, Message: "Imported from Grafana"}
	if in.Name == "" {
		in.Name = "Imported dashboard"
	}
	if res.UID != "" && uidPattern.MatchString(res.UID) {
		in.UID = res.UID
	}
	for _, gw := range res.Widgets {
		w := Widget{ID: gw.ID, Type: gw.Type, Title: truncate(gw.Title, 80), Config: gw.Config}
		if w.Type == "feed" {
			w.Type = "obs.news"
		}
		s, ok := spec(w.Type)
		if ok && s.Panel && w.Type != "obs.row" && w.Type != "obs.placeholder" {
			var cfg map[string]any
			if decodeNumbers(gw.Config, &cfg) == nil && cfg != nil {
				allowed := panelKeys
				if w.Type == "obs.news" {
					allowed = append(slices.Clone(panelKeys), "url")
				}
				dropped := []string{}
				for k := range cfg {
					if !slices.Contains(allowed, k) {
						dropped = append(dropped, k)
						delete(cfg, k)
					}
				}
				if len(dropped) > 0 {
					sort.Strings(dropped)
					warnings = append(warnings, fmt.Sprintf("Panel %q: settings WeManageIt does not use were dropped (%s).", gw.Title, strings.Join(dropped, ", ")))
				}
				if ds, ok := cfg["datasource"]; ok && ds != nil {
					cfg["datasource"] = normalizeDatasource(ds)
				}
				if ts, ok := cfg["targets"].([]any); ok {
					for _, t := range ts {
						if tm, ok := t.(map[string]any); ok && tm["datasource"] != nil {
							tm["datasource"] = normalizeDatasource(tm["datasource"])
						}
					}
				}
				for _, k := range []string{"libraryPanel", "library"} {
					uid, _ := libraryRef(config{k: cfg[k]})
					if cfg[k] != nil && !local[uid] {
						delete(cfg, k)
					}
				}
				if b, err := json.Marshal(cfg); err == nil {
					w.Config = b
				}
			}
		}
		in.Widgets = append(in.Widgets, w)
	}
	for _, it := range res.Layout {
		in.Layouts["lg"] = append(in.Layouts["lg"], Item{ID: it.ID, X: it.X, Y: min(it.Y, maxRows), W: it.W, H: min(max(it.H, 1), 60)})
	}
	in.Time, _ = json.Marshal(res.Time)
	in.Variables, _ = json.Marshal(nonNil(res.Variables))
	in.Annotations, _ = json.Marshal(nonNil(res.Annotations))
	links := []map[string]any{}
	for _, l := range nonNil(res.Links) {
		if u, ok := l["url"].(string); ok && safeLink(u) != nil {
			warnings = append(warnings, fmt.Sprintf("Dashboard link %q was dropped: only http, https and relative addresses are kept.", u))
			continue
		}
		links = append(links, l)
	}
	in.Links, _ = json.Marshal(links)
	in.Tags = []string{}
	for _, t := range res.Tags {
		if t = truncate(t, 64); tagPattern.MatchString(t) {
			in.Tags = append(in.Tags, t)
		}
	}
	return in, warnings
}

func nonNil(l []map[string]any) []map[string]any {
	if l == nil {
		return []map[string]any{}
	}
	return l
}

// convertGrafana converts a Grafana dashboard's JSON, keeping only the
// library panels there are.
func (m *Module) convertGrafana(ctx context.Context, raw []byte, inputs, constants map[string]string, keep bool) (*grafana.Plan, Input, error) {
	// Grafana's API wraps the model as {"dashboard": {...}, "meta": {...}}.
	var wrapped struct {
		Dashboard json.RawMessage `json:"dashboard"`
		Panels    json.RawMessage `json:"panels"`
		Rows      json.RawMessage `json:"rows"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && !emptyJSON(wrapped.Dashboard) && wrapped.Panels == nil && wrapped.Rows == nil {
		raw = wrapped.Dashboard
	}
	opts := grafana.ConvertOptions{KeepColours: keep}
	for _, uid := range inputs {
		if uid == NativeMetricsUID {
			opts.Native = true
			opts.CheckPromQL = func(expr string) error { _, err := promql.Parse(expr); return err }
		}
	}
	plan, err := grafana.PlanImport(raw, inputs, constants, opts)
	if err != nil {
		return nil, Input{}, fail(400, "Could not read the Grafana dashboard: "+err.Error())
	}
	local := map[string]bool{}
	refs := []string{}
	for _, gw := range plan.Result.Widgets {
		var c config
		if json.Unmarshal(gw.Config, &c) == nil {
			if uid, _ := libraryRef(c); uid != "" {
				refs = append(refs, uid)
			}
		}
	}
	if len(refs) > 0 {
		if local, err = m.existingLibrary(ctx, refs); err != nil {
			return nil, Input{}, err
		}
	}
	dash, warnings := fromResult(plan.Result, local)
	plan.Result.Report.Warnings = append(plan.Result.Report.Warnings, warnings...)
	return plan, dash, nil
}

func (m *Module) importGrafana(w http.ResponseWriter, r *http.Request) {
	var in GrafanaImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if r.URL.Query().Get("dryRun") == "1" || r.URL.Query().Get("dryRun") == "true" {
		in.DryRun = true
	}
	u := platform.CurrentUser(r)
	raw := []byte(in.Dashboard)
	source := "grafana"
	switch {
	case !emptyJSON(in.Dashboard) && in.GnetID != 0:
		platform.Error(w, 400, "Send the dashboard JSON or a gnetId, not both")
		return
	case in.GnetID != 0:
		if in.GnetID < 0 || in.GnetID > 1_000_000_000 || in.Revision < 0 || in.Revision > 100_000 {
			platform.Error(w, 400, "gnetId and revision must be grafana.com dashboard numbers")
			return
		}
		if m.FetchGrafanaCom == nil {
			platform.Error(w, 400, "Fetching from grafana.com is turned off; paste the JSON instead")
			return
		}
		b, err := m.FetchGrafanaCom(r.Context(), in.GnetID, in.Revision)
		if err != nil {
			platform.Error(w, 502, "Could not fetch the dashboard from grafana.com: "+err.Error())
			return
		}
		raw, source = b, "grafana.com"
	case emptyJSON(in.Dashboard):
		platform.Error(w, 400, "Send the dashboard JSON, or a gnetId to fetch from grafana.com")
		return
	}
	if in.FolderID != "" {
		if !uuidish.MatchString(in.FolderID) {
			platform.Error(w, 400, "folderId must be a folder's ID")
			return
		}
		if err := m.needFolder(r.Context(), u, in.FolderID, levelEdit); err != nil {
			answer(w, err, "Could not import the dashboard")
			return
		}
	}
	plan, dash, err := m.convertGrafana(r.Context(), raw, in.Inputs, in.Constants, in.KeepColours)
	if err != nil {
		answer(w, err, "Could not import the dashboard")
		return
	}
	if in.FolderID != "" {
		dash.FolderID = &in.FolderID
	}
	out := GrafanaImportResult{Plan: plan}
	check := dash
	check.Widgets = slices.Clone(dash.Widgets)
	if err := validate(&check); err != nil {
		out.Problems = append(out.Problems, err.Error())
	}
	if dash.UID != "" {
		var taken bool
		if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM dashboards WHERE uid=$1)`, dash.UID).Scan(&taken); err != nil {
			platform.Error(w, 500, "Could not import the dashboard")
			return
		}
		if taken {
			plan.Result.Report.Warnings = append(plan.Result.Report.Warnings, fmt.Sprintf("A dashboard with uid %s already exists, so the import gets a new uid.", dash.UID))
			dash.UID = ""
		}
	}
	if in.DryRun {
		platform.JSON(w, 200, out)
		return
	}
	if len(plan.Missing) > 0 {
		platform.Error(w, 400, "Choose a data source for "+strings.Join(plan.Missing, ", "))
		return
	}
	if len(out.Problems) > 0 {
		platform.Error(w, 400, out.Problems[0])
		return
	}
	prov := map[string]any{"source": source, "uid": plan.UID, "schemaVersion": plan.SchemaVersion,
		"importedAt": time.Now().UTC().Format(time.RFC3339), "report": plan.Result.Report}
	if in.GnetID != 0 {
		prov["id"], prov["revision"] = in.GnetID, in.Revision
	}
	if len(plan.Result.DraftRules) > 0 {
		prov["draftRules"] = plan.Result.DraftRules
	}
	provenance, _ := json.Marshal(prov)
	d, err := m.insert(r.Context(), u, dash, provenance)
	if err != nil {
		answer(w, err, "Could not import the dashboard")
		return
	}
	out.Dashboard = &d
	platform.JSON(w, 200, out)
}

// exportInput maps a dashboard to the Grafana exporter's input.
func exportInput(d Dashboard) grafana.ExportInput {
	in := grafana.ExportInput{UID: d.UID, Title: d.Name, Description: d.Description, Tags: d.Tags, Columns: d.Columns,
		Variables: []map[string]any{}, Annotations: []map[string]any{}, Links: []map[string]any{}}
	_ = decodeNumbers(d.Time, &in.Time)
	_ = decodeNumbers(d.Variables, &in.Variables)
	_ = decodeNumbers(d.Annotations, &in.Annotations)
	_ = decodeNumbers(d.Links, &in.Links)
	for _, w := range d.Widgets {
		t := w.Type
		if t == "obs.news" {
			t = "feed"
		}
		in.Widgets = append(in.Widgets, grafana.Widget{ID: w.ID, Type: t, Title: w.Title, Config: w.Config})
	}
	for _, it := range d.Layouts["lg"] {
		in.Layout = append(in.Layout, grafana.Item{ID: it.ID, X: it.X, Y: it.Y, W: it.W, H: it.H})
	}
	return in
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	d, _, err := m.find(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if f := r.URL.Query().Get("format"); f != "" && f != "grafana" {
		platform.Error(w, 400, "format is grafana")
		return
	}
	b, err := grafana.Export(exportInput(d))
	if err != nil {
		platform.Error(w, 500, "Could not export the dashboard")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+d.Slug+`.json"`)
	w.WriteHeader(200)
	_, _ = w.Write(b)
}
