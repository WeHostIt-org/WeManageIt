// Package graphite is the Graphite data source: targets (Graphite's
// function language) through the render API, the metric tree through
// metrics/find, and tags through tags/autoComplete. It reads Graphite web,
// graphite-api, carbonapi, go-graphite, VictoriaMetrics' Graphite API and
// anything else that serves the same HTTP API.
package graphite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "graphite",
		Name:          "Graphite",
		Description:   "Chart Graphite metrics with Graphite's functions through its render API, browse the metric tree and use tags. Reads Graphite web, carbonapi and other servers with the same API.",
		Caps:          sources.Capabilities{Metrics: true, Alerting: true},
		QueryLanguage: "graphite",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps), nil
		},
	})
}

// MaxSeries is the most series one target may return.
const MaxSeries = 2000

// Source is a Graphite data source.
type Source struct {
	c *sourceutil.Client
}

// New builds a source.
func New(cfg sources.Config, deps sources.Deps) *Source {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	return &Source{c: c}
}

// Target is a Graphite panel target. TargetFull is the target with other
// queries' references (#A) already expanded, as Grafana stores it.
type Target struct {
	Target     string `json:"target"`
	TargetFull string `json:"targetFull"`
	// Query and Expr let variable queries and Explore send a target.
	Query string `json:"query"`
	Expr  string `json:"expr"`
}

func (t Target) text() string {
	for _, s := range []string{t.TargetFull, t.Target, t.Query, t.Expr} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

type series struct {
	Target     string            `json:"target"`
	Tags       map[string]any    `json:"tags"`
	Datapoints [][2]*json.Number `json:"datapoints"`
}

// Query runs every visible target through /render.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.c.Scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, req sources.Request, q sources.Query) ([]model.Frame, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	refID := sourceutil.RefID(q)
	target := t.text()
	if target == "" {
		return nil, nil
	}
	if strings.ContainsAny(target, "\r\n") {
		return nil, errors.New("a target is one line")
	}
	points := q.MaxDataPoints
	if points <= 0 {
		points = 300
	}
	form := url.Values{
		"target":        {target},
		"from":          {strconv.FormatInt(req.From.Unix(), 10)},
		"until":         {strconv.FormatInt(req.To.Unix(), 10)},
		"format":        {"json"},
		"maxDataPoints": {strconv.Itoa(points)},
	}
	httpReq, err := s.c.NewRequest(ctx, http.MethodPost, "render", nil, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	b, err := s.c.Do(ctx, httpReq)
	if err != nil {
		return nil, err
	}
	var out []series
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, errors.New("Graphite's answer could not be read as render JSON")
	}
	if len(out) > MaxSeries {
		return nil, fmt.Errorf("the target returned %d series, more than %d: narrow it", len(out), MaxSeries)
	}
	frames := make([]model.Frame, 0, len(out))
	for _, se := range out {
		frames = append(frames, Frame(refID, target, se))
	}
	if len(frames) == 0 {
		frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: target}, Fields: []model.Field{}}}
	}
	return frames, nil
}

// Frame converts one render series to a time series frame; its tags
// (other than name) become labels.
func Frame(refID, target string, se series) model.Frame {
	ts := make([]any, 0, len(se.Datapoints))
	vs := make([]any, 0, len(se.Datapoints))
	for _, dp := range se.Datapoints {
		if dp[1] == nil {
			continue
		}
		sec, err := dp[1].Float64()
		if err != nil {
			continue
		}
		ts = append(ts, int64(sec*1000))
		var v any
		if dp[0] != nil {
			if f, err := dp[0].Float64(); err == nil {
				v = model.Num(f)
			}
		}
		vs = append(vs, v)
	}
	labels := map[string]string{}
	for k, v := range se.Tags {
		if k == "name" {
			continue
		}
		labels[k] = sourceutil.Text(v)
	}
	return model.Frame{Name: se.Target, RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: target}, Fields: []model.Field{
		{Name: "Time", Type: model.FieldTime, Values: ts},
		{Name: "Value", Type: model.FieldNumber, Labels: labels, Config: map[string]any{"displayNameFromDS": se.Target}, Values: vs},
	}}
}

type node struct {
	Text       string `json:"text"`
	ID         string `json:"id"`
	Leaf       any    `json:"leaf"`
	Expandable any    `json:"expandable"`
}

// Metadata answers the metric tree and tags:
//   - find (or metrics): nodes matching Search, such as servers.* (a
//     node's last part, as Graphite variable queries show it); Params
//     "full"="true" gives whole paths
//   - labels (tags): tag names; values: values of Label
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var out []string
	switch req.What {
	case "find", "metrics":
		pattern := strings.TrimSpace(req.Search)
		if pattern == "" {
			pattern = strings.TrimSpace(req.Match)
		}
		if pattern == "" {
			pattern = "*"
		} else if req.What == "metrics" && !strings.ContainsAny(pattern, "*{[") {
			pattern += "*"
		}
		p := url.Values{"query": {pattern}}
		if !req.From.IsZero() {
			p.Set("from", strconv.FormatInt(req.From.Unix(), 10))
			p.Set("until", strconv.FormatInt(req.To.Unix(), 10))
		}
		var nodes []node
		if err := s.c.JSON(ctx, http.MethodGet, "metrics/find", p, nil, &nodes); err != nil {
			return nil, s.c.Scrub(err)
		}
		full := req.What == "metrics" || req.Params["full"] == "true"
		for _, n := range nodes {
			if full && n.ID != "" {
				out = append(out, n.ID)
			} else {
				out = append(out, n.Text)
			}
		}
	case "labels", "tags":
		var tags []string
		p := url.Values{}
		if req.Search != "" {
			p.Set("tagPrefix", req.Search)
		}
		if err := s.c.JSON(ctx, http.MethodGet, "tags/autoComplete/tags", p, nil, &tags); err != nil {
			return nil, s.c.Scrub(err)
		}
		out = tags
	case "values":
		if req.Label == "" {
			return nil, errors.New("choose a tag")
		}
		p := url.Values{"tag": {req.Label}}
		if req.Search != "" {
			p.Set("valuePrefix", req.Search)
		}
		if err := s.c.JSON(ctx, http.MethodGet, "tags/autoComplete/values", p, nil, &out); err != nil {
			return nil, s.c.Scrub(err)
		}
	default:
		return nil, fmt.Errorf("Graphite has no %q metadata; ask for find, metrics, tags or values", req.What)
	}
	sort.Strings(out)
	return dedupe(out), nil
}

func dedupe(in []string) []string {
	out := in[:0]
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// Health lists the top of the metric tree.
func (s *Source) Health(ctx context.Context) error {
	var nodes []node
	return s.c.Scrub(s.c.JSON(ctx, http.MethodGet, "metrics/find", url.Values{"query": {"*"}}, nil, &nodes))
}
