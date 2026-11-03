// Package pyroscope is the Grafana Pyroscope data source: profile types,
// labels, merged flame graphs, the difference between two ranges and the
// totals over time, through Pyroscope's querier API (Connect, JSON). The
// built-in "WeManageIt profiles" source is the same client pointed at the
// Pyroscope add-on, with Core's scope added to every selector.
package pyroscope

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/profiles"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "pyroscope",
		Name:          "Pyroscope",
		Description:   "Continuous profiles from Grafana Pyroscope: flame graphs of CPU, memory, goroutines, mutex and block time, and their totals over time.",
		Caps:          sources.Capabilities{Metrics: true},
		QueryLanguage: "profiles",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "orgID", Label: "Tenant (X-Scope-OrgID)", Type: "string", Help: "Sent as the X-Scope-OrgID header for multi-tenant Pyroscope."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New:         New,
	})
}

// Source is a Pyroscope data source. Scope, when set, restricts every
// selector (the built-in source).
type Source struct {
	c     *sourceutil.Client
	Scope *profiles.Scope
}

// New builds a Pyroscope source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	return NewClient(cfg, deps)
}

// NewClient builds the source with its concrete type, for Core's own use.
func NewClient(cfg sources.Config, deps sources.Deps) (*Source, error) {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	if org := strings.TrimSpace(cfg.Setting("orgID")); org != "" {
		if strings.ContainsAny(org, "\r\n") {
			return nil, errors.New("the tenant must be a single line")
		}
		c.Headers = map[string]string{"X-Scope-OrgID": org}
	}
	return &Source{c: c}, nil
}

// Scoped returns a copy that adds sc to every selector.
func (s *Source) Scoped(sc profiles.Scope) *Source {
	return &Source{c: s.c, Scope: &sc}
}

// call posts a Connect JSON request to the querier.
func (s *Source) call(ctx context.Context, method string, in, out any) error {
	err := s.c.JSON(ctx, http.MethodPost, "/querier.v1.QuerierService/"+method, nil, in, out)
	var he *sourceutil.HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return errors.New("this address does not answer as Pyroscope")
	}
	return err
}

// selector parses sel and adds the scope.
func (s *Source) selector(sel string) (string, error) {
	parsed, err := profiles.ParseSelector(sel)
	if err != nil {
		return "", err
	}
	if s.Scope != nil {
		parsed = s.Scope.Restrict(parsed)
	}
	return parsed.String(), nil
}

// matchers is the selector as a matchers list (empty selects everything).
func (s *Source) matchers(sel string) ([]string, error) {
	q, err := s.selector(sel)
	if err != nil {
		return nil, err
	}
	if q == "{}" {
		return nil, nil
	}
	return []string{q}, nil
}

// int64s reads Connect JSON's int64, written as a string or a number.
type int64s int64

func (n *int64s) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseInt(strings.Trim(string(b), `"`), 10, 64)
	*n = int64s(v)
	return err
}

// ProfileType is one kind of profile the store holds.
type ProfileType struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Unit  string `json:"unit"`
	Group string `json:"group"`
}

// typeLabels name the common profile types; others show their own name.
var typeLabels = map[string]string{
	"process_cpu:cpu":                "CPU",
	"process_cpu:samples":            "CPU Samples",
	"memory:alloc_space":             "Memory Allocated",
	"memory:alloc_objects":           "Objects Allocated",
	"memory:inuse_space":             "In-Use Memory",
	"memory:inuse_objects":           "In-Use Objects",
	"goroutines:goroutine":           "Goroutines",
	"goroutine:goroutine":            "Goroutines",
	"mutex:delay":                    "Mutex Wait",
	"mutex:contentions":              "Mutex Contentions",
	"block:delay":                    "Block Wait",
	"block:contentions":              "Block Contentions",
	"wall:wall":                      "Wall Time",
	"exceptions:exceptions":          "Exceptions",
	"process_cpu:alloc_in_new_tlab":  "Memory Allocated (JVM)",
	"memory:alloc_in_new_tlab_bytes": "Memory Allocated (JVM)",
}

// order puts CPU first, then memory, then the rest.
var order = []string{"process_cpu:cpu", "memory:alloc_space", "memory:inuse_space", "goroutines:goroutine", "goroutine:goroutine", "mutex:delay", "block:delay"}

// Types lists the profile types seen in the range.
func (s *Source) Types(ctx context.Context, from, to time.Time) ([]ProfileType, error) {
	var res struct {
		ProfileTypes []struct {
			ID         string `json:"ID"`
			Name       string `json:"name"`
			SampleType string `json:"sampleType"`
			SampleUnit string `json:"sampleUnit"`
		} `json:"profileTypes"`
	}
	if err := s.call(ctx, "ProfileTypes", map[string]any{"start": from.UnixMilli(), "end": to.UnixMilli()}, &res); err != nil {
		return nil, err
	}
	out := []ProfileType{}
	for _, t := range res.ProfileTypes {
		key := t.Name + ":" + t.SampleType
		label := typeLabels[key]
		if label == "" {
			label = t.Name + " " + strings.ReplaceAll(t.SampleType, "_", " ")
		}
		out = append(out, ProfileType{ID: t.ID, Label: label, Unit: t.SampleUnit, Group: t.Name})
	}
	rank := func(p ProfileType) int {
		parts := strings.SplitN(p.ID, ":", 3)
		if len(parts) >= 2 {
			for i, o := range order {
				if o == parts[0]+":"+parts[1] {
					return i
				}
			}
		}
		return len(order)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(out[i]), rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// UnitOf is the unit in a profile type ID
// (name:sample_type:sample_unit:period_type:period_unit).
func UnitOf(typeID string) string {
	parts := strings.Split(typeID, ":")
	if len(parts) >= 3 {
		return parts[2]
	}
	return ""
}

// LabelNames lists label names; Pyroscope's private __*__ names are left
// out.
func (s *Source) LabelNames(ctx context.Context, sel string, from, to time.Time) ([]string, error) {
	ms, err := s.matchers(sel)
	if err != nil {
		return nil, err
	}
	var res struct {
		Names []string `json:"names"`
	}
	if err := s.call(ctx, "LabelNames", map[string]any{"matchers": ms, "start": from.UnixMilli(), "end": to.UnixMilli()}, &res); err != nil {
		return nil, err
	}
	out := []string{}
	for _, n := range res.Names {
		if !strings.HasPrefix(n, "__") {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// LabelValues lists the values of one label.
func (s *Source) LabelValues(ctx context.Context, name, sel string, from, to time.Time) ([]string, error) {
	ms, err := s.matchers(sel)
	if err != nil {
		return nil, err
	}
	var res struct {
		Names []string `json:"names"`
	}
	if err := s.call(ctx, "LabelValues", map[string]any{"name": name, "matchers": ms, "start": from.UnixMilli(), "end": to.UnixMilli()}, &res); err != nil {
		return nil, err
	}
	if res.Names == nil {
		res.Names = []string{}
	}
	sort.Strings(res.Names)
	return res.Names, nil
}

// Node is one function in a flame graph, in depth-first order: a parent
// before its children, children left to right. Level 0 is the root.
type Node struct {
	Level      int    `json:"level"`
	Label      string `json:"label"`
	Total      int64  `json:"total"`
	Self       int64  `json:"self"`
	TotalRight *int64 `json:"totalRight,omitempty"`
	SelfRight  *int64 `json:"selfRight,omitempty"`
}

// FlameGraph is a merged profile.
type FlameGraph struct {
	Nodes      []Node `json:"nodes"`
	Total      int64  `json:"total"`
	TotalRight *int64 `json:"totalRight,omitempty"`
	Unit       string `json:"unit"`
}

type wireGraph struct {
	Names  []string `json:"names"`
	Levels []struct {
		Values []int64s `json:"values"`
	} `json:"levels"`
	Total      int64s `json:"total"`
	LeftTicks  int64s `json:"leftTicks"`
	RightTicks int64s `json:"rightTicks"`
}

// Range is one selection of profiles.
type Range struct {
	Type     string
	Selector string
	From, To time.Time
	Spans    []string
	MaxNodes int
}

func (s *Source) request(r Range) (map[string]any, error) {
	sel, err := s.selector(r.Selector)
	if err != nil {
		return nil, err
	}
	if r.Type == "" || strings.Count(r.Type, ":") < 4 {
		return nil, errors.New("choose a profile type")
	}
	max := r.MaxNodes
	if max <= 0 || max > 16384 {
		max = 4096
	}
	return map[string]any{"profileTypeID": r.Type, "labelSelector": sel, "start": r.From.UnixMilli(), "end": r.To.UnixMilli(), "maxNodes": max}, nil
}

// Flame merges the profiles of a range into one flame graph. With spans,
// only the samples recorded in those spans count.
func (s *Source) Flame(ctx context.Context, r Range) (FlameGraph, error) {
	req, err := s.request(r)
	if err != nil {
		return FlameGraph{}, err
	}
	var res struct {
		Flamegraph wireGraph `json:"flamegraph"`
	}
	method := "SelectMergeStacktraces"
	if len(r.Spans) > 0 {
		for _, id := range r.Spans {
			if !hexID(id) {
				return FlameGraph{}, errors.New("span IDs are 16 hexadecimal characters")
			}
		}
		req["spanSelector"] = r.Spans
		method = "SelectMergeSpanProfile"
	}
	if err := s.call(ctx, method, req, &res); err != nil {
		return FlameGraph{}, err
	}
	nodes, err := decodeLevels(res.Flamegraph, 4)
	if err != nil {
		return FlameGraph{}, err
	}
	return FlameGraph{Nodes: nodes, Total: int64(res.Flamegraph.Total), Unit: UnitOf(r.Type)}, nil
}

func hexID(s string) bool {
	if len(s) != 16 {
		return false
	}
	_, err := strconv.ParseUint(s, 16, 64)
	return err == nil
}

// Diff compares two ranges of the same profile type: Total and Self are
// the baseline, TotalRight and SelfRight the comparison.
func (s *Source) Diff(ctx context.Context, baseline, comparison Range) (FlameGraph, error) {
	if baseline.Type != comparison.Type {
		return FlameGraph{}, errors.New("compare one profile type")
	}
	left, err := s.request(baseline)
	if err != nil {
		return FlameGraph{}, err
	}
	right, err := s.request(comparison)
	if err != nil {
		return FlameGraph{}, err
	}
	var res struct {
		Flamegraph wireGraph `json:"flamegraph"`
	}
	if err := s.call(ctx, "Diff", map[string]any{"left": left, "right": right}, &res); err != nil {
		return FlameGraph{}, err
	}
	nodes, err := decodeLevels(res.Flamegraph, 7)
	if err != nil {
		return FlameGraph{}, err
	}
	l, rt := int64(res.Flamegraph.LeftTicks), int64(res.Flamegraph.RightTicks)
	return FlameGraph{Nodes: nodes, Total: l, TotalRight: &rt, Unit: UnitOf(baseline.Type)}, nil
}

// decodeLevels turns Pyroscope's levels into depth-first nodes. A level
// holds groups of step values: [x, total, self, name] for one profile;
// [xLeft, totalLeft, selfLeft, xRight, totalRight, selfRight, name] for a
// diff. Offsets are delta-encoded from the end of the previous node of the
// level. A diff node sits at xLeft+xRight with width totalLeft+totalRight.
func decodeLevels(g wireGraph, step int) ([]Node, error) {
	type item struct {
		x, w int64
		n    Node
	}
	levels := make([][]item, len(g.Levels))
	for li, l := range g.Levels {
		v := l.Values
		if len(v)%step != 0 {
			return nil, errors.New("the flame graph Pyroscope returned is not valid")
		}
		var prevL, prevR int64
		for i := 0; i < len(v); i += step {
			name := int(v[i+step-1])
			if name < 0 || name >= len(g.Names) {
				return nil, errors.New("the flame graph Pyroscope returned is not valid")
			}
			xl := int64(v[i]) + prevL
			prevL = xl + int64(v[i+1])
			it := item{x: xl, w: int64(v[i+1]), n: Node{Level: li, Label: g.Names[name], Total: int64(v[i+1]), Self: int64(v[i+2])}}
			if step == 7 {
				xr := int64(v[i+3]) + prevR
				prevR = xr + int64(v[i+4])
				tr, sr := int64(v[i+4]), int64(v[i+5])
				it.n.TotalRight, it.n.SelfRight = &tr, &sr
				it.x, it.w = xl+xr, it.n.Total+tr
			}
			levels[li] = append(levels[li], it)
		}
	}
	out := make([]Node, 0, 64)
	if len(levels) == 0 {
		return out, nil
	}
	// Children of a node lie within its span on the next level; nodes of a
	// level are in x order, so a cursor per level walks each once.
	cursor := make([]int, len(levels))
	var visit func(li, i int)
	visit = func(li, i int) {
		it := levels[li][i]
		out = append(out, it.n)
		next := li + 1
		if next >= len(levels) {
			return
		}
		end := it.x + it.w
		for cursor[next] < len(levels[next]) {
			c := levels[next][cursor[next]]
			if c.x >= end {
				break
			}
			if c.x < it.x {
				// Orphaned by a bad offset: skip rather than misplace.
				cursor[next]++
				continue
			}
			cursor[next]++
			visit(next, cursor[next]-1)
		}
	}
	for cursor[0] < len(levels[0]) {
		cursor[0]++
		visit(0, cursor[0]-1)
	}
	return out, nil
}

// Point is one value of a series, at a time in ms.
type Point [2]float64

// Series is a profile type's total over time, per label set.
type Series struct {
	Labels map[string]string `json:"labels"`
	Points []Point           `json:"points"`
}

// SeriesResult is the timeline above a flame graph.
type SeriesResult struct {
	Series []Series `json:"series"`
	Unit   string   `json:"unit"`
}

// Totals reads the profile type's totals over time, one point per step.
func (s *Source) Totals(ctx context.Context, r Range, groupBy []string, step time.Duration) (SeriesResult, error) {
	req, err := s.request(r)
	if err != nil {
		return SeriesResult{}, err
	}
	delete(req, "maxNodes")
	if step < time.Second {
		step = time.Second
	}
	req["step"] = step.Seconds()
	req["groupBy"] = groupBy
	req["limit"] = 50
	var res struct {
		Series []struct {
			Labels []profiles.Label `json:"labels"`
			Points []struct {
				Value     float64 `json:"value"`
				Timestamp int64s  `json:"timestamp"`
			} `json:"points"`
		} `json:"series"`
	}
	if err := s.call(ctx, "SelectSeries", req, &res); err != nil {
		return SeriesResult{}, err
	}
	out := SeriesResult{Series: []Series{}, Unit: UnitOf(r.Type)}
	for _, sr := range res.Series {
		x := Series{Labels: map[string]string{}, Points: make([]Point, 0, len(sr.Points))}
		for _, l := range sr.Labels {
			x.Labels[l.Name] = l.Value
		}
		for _, p := range sr.Points {
			x.Points = append(x.Points, Point{float64(p.Timestamp), p.Value})
		}
		out.Series = append(out.Series, x)
	}
	return out, nil
}

// Health checks that the address answers as Pyroscope.
func (s *Source) Health(ctx context.Context) error {
	now := time.Now()
	_, err := s.Types(ctx, now.Add(-time.Hour), now)
	return err
}

// target is a panel query.
type target struct {
	ProfileType   string   `json:"profileTypeId"`
	LabelSelector string   `json:"labelSelector"`
	QueryType     string   `json:"queryType"`
	SpanSelector  []string `json:"spanSelector"`
	GroupBy       []string `json:"groupBy"`
	MaxNodes      int      `json:"maxNodes"`
}

// Query answers panel targets: a flame graph frame (Grafana's nested-set
// layout: level, value, self, label in depth-first order) and/or a time
// series frame per label set.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var out []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		var t target
		if err := sourceutil.Decode(q, &t); err != nil {
			return nil, err
		}
		if t.QueryType == "" {
			t.QueryType = "both"
		}
		r := Range{Type: t.ProfileType, Selector: t.LabelSelector, From: req.From, To: req.To, Spans: t.SpanSelector, MaxNodes: t.MaxNodes}
		if r.MaxNodes == 0 {
			r.MaxNodes = 1024
		}
		if t.QueryType == "metrics" || t.QueryType == "both" {
			res, err := s.Totals(ctx, r, t.GroupBy, req.Step(q))
			if err != nil {
				return nil, err
			}
			for _, sr := range res.Series {
				ts := make([]any, len(sr.Points))
				vs := make([]any, len(sr.Points))
				for i, p := range sr.Points {
					ts[i], vs[i] = int64(p[0]), model.Num(p[1])
				}
				out = append(out, model.Frame{RefID: q.RefID, Meta: model.FrameMeta{Type: "timeseries-multi", Custom: map[string]string{"unit": res.Unit}},
					Fields: []model.Field{{Name: "Time", Type: model.FieldTime, Values: ts}, {Name: "Value", Type: model.FieldNumber, Labels: sr.Labels, Values: vs, Config: map[string]any{"unit": grafanaUnit(res.Unit)}}}})
			}
		}
		if t.QueryType == "flamegraph" || t.QueryType == "both" {
			fg, err := s.Flame(ctx, r)
			if err != nil {
				return nil, err
			}
			out = append(out, FlameFrame(q.RefID, fg))
		}
	}
	return out, nil
}

// FlameFrame is a flame graph as a data frame.
func FlameFrame(refID string, fg FlameGraph) model.Frame {
	n := len(fg.Nodes)
	level, value, self, label := make([]any, n), make([]any, n), make([]any, n), make([]any, n)
	for i, nd := range fg.Nodes {
		level[i], value[i], self[i], label[i] = float64(nd.Level), float64(nd.Total), float64(nd.Self), nd.Label
	}
	unit := map[string]any{"unit": grafanaUnit(fg.Unit)}
	return model.Frame{Name: "flamegraph", RefID: refID, Meta: model.FrameMeta{PreferredVisual: "flamegraph", Custom: map[string]string{"unit": fg.Unit}},
		Fields: []model.Field{
			{Name: "level", Type: model.FieldNumber, Values: level},
			{Name: "value", Type: model.FieldNumber, Values: value, Config: unit},
			{Name: "self", Type: model.FieldNumber, Values: self, Config: unit},
			{Name: "label", Type: model.FieldString, Values: label},
		}}
}

func grafanaUnit(u string) string {
	switch u {
	case "nanoseconds":
		return "ns"
	case "bytes":
		return "bytes"
	}
	return "short"
}

// Metadata answers editor lookups: profileTypes, labels and values.
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	from, to := req.From, req.To
	if to.IsZero() {
		to = time.Now()
	}
	if from.IsZero() {
		from = to.Add(-time.Hour)
	}
	switch req.What {
	case "profileTypes", "metrics":
		ts, err := s.Types(ctx, from, to)
		if err != nil {
			return nil, err
		}
		out := make([]string, len(ts))
		for i, t := range ts {
			out[i] = t.ID
		}
		return out, nil
	case "labels":
		return s.LabelNames(ctx, req.Match, from, to)
	case "values":
		if req.Label == "" {
			return nil, errors.New("choose a label")
		}
		return s.LabelValues(ctx, req.Label, req.Match, from, to)
	}
	return nil, fmt.Errorf("Pyroscope has no %s to list", req.What)
}
