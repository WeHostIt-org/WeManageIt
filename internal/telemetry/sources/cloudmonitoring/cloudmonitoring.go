// Package cloudmonitoring is the Google Cloud Monitoring data source:
// time series through the Monitoring API (a metric type with filters,
// aligner, reducer and group by) and PromQL through Managed Service for
// Prometheus. It signs in with a service account key (googleauth) and,
// like every external source, sends its requests through the guarded
// client.
package cloudmonitoring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/googleauth"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// Scope is the read-only scope the source asks for.
const Scope = "https://www.googleapis.com/auth/cloud-platform.read-only"

// Base URLs; tests point them at a local server.
var (
	monitoringURL      = "https://monitoring.googleapis.com"
	resourceManagerURL = "https://cloudresourcemanager.googleapis.com"
)

// Limits.
const (
	MaxSeries = 2000
	maxPages  = 20
)

func init() {
	sources.Register(sources.Kind{
		ID:            "cloudmonitoring",
		Name:          "Google Cloud Monitoring",
		Description:   "Chart Google Cloud Monitoring metrics by metric type, filters, aligner, reducer and group by, or with PromQL through Managed Service for Prometheus. Signs in with a service account key.",
		Caps:          sources.Capabilities{Metrics: true, Alerting: true},
		QueryLanguage: "cloudmonitoring",
		SecretFields:  []string{"serviceAccountKey", "privateKey"},
		SettingFields: append([]sources.SettingField{
			{Name: "defaultProject", Label: "Default project", Type: "string", Help: "The project queries read when they name none. The key file's project by default."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, googleauth.Settings()...),
		URLRequired: false,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

// Source is a Cloud Monitoring data source.
type Source struct {
	cfg     sources.Config
	deps    sources.Deps
	tokens  *googleauth.Tokens
	project string
	timeout time.Duration
}

var projectPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$|^[a-z0-9.:-]{1,100}$`)

// New checks the key and builds a source.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	k, err := googleauth.ParseKey(cfg)
	if err != nil {
		return nil, err
	}
	project := strings.TrimSpace(cfg.Setting("defaultProject"))
	if project == "" {
		project = k.Project
	}
	return &Source{cfg: cfg, deps: deps, tokens: &googleauth.Tokens{Cfg: cfg, Deps: deps}, project: project, timeout: sourceutil.Timeout(cfg)}, nil
}

// client is a client for base that sends the access token.
func (s *Source) client(ctx context.Context, base string) (*sourceutil.Client, error) {
	tok, err := s.tokens.Token(ctx, Scope)
	if err != nil {
		return nil, err
	}
	cfg := s.cfg
	cfg.URL = base
	c := sourceutil.NewClient(cfg, s.deps)
	c.Timeout = s.timeout
	c.Auth = func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+tok) }
	return c, nil
}

func (s *Source) scrub(err error) error { return sourceutil.NewClient(s.cfg, s.deps).Scrub(err) }

func (s *Source) projectOf(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		p = s.project
	}
	if p == "" {
		return "", errors.New("name a project, or set the source's default project")
	}
	if !projectPattern.MatchString(p) {
		return "", fmt.Errorf("%q is not a project ID", p)
	}
	return p, nil
}

// ListQuery is a time series list query (Grafana's timeSeriesList, or
// the older metricQuery).
type ListQuery struct {
	ProjectName        string   `json:"projectName"`
	MetricType         string   `json:"metricType"`
	Filters            []string `json:"filters"`
	CrossSeriesReducer string   `json:"crossSeriesReducer"`
	PerSeriesAligner   string   `json:"perSeriesAligner"`
	AlignmentPeriod    string   `json:"alignmentPeriod"`
	GroupBys           []string `json:"groupBys"`
	Title              string   `json:"title"`
	AliasBy            string   `json:"aliasBy"`
	// EditorMode and Query are the older target's MQL form.
	EditorMode string `json:"editorMode"`
	Query      string `json:"query"`
}

// Target is a Cloud Monitoring panel target.
type Target struct {
	QueryType      string     `json:"queryType"`
	TimeSeriesList *ListQuery `json:"timeSeriesList"`
	MetricQuery    *ListQuery `json:"metricQuery"`
	PromQLQuery    *struct {
		ProjectName string `json:"projectName"`
		Expr        string `json:"expr"`
		Step        string `json:"step"`
	} `json:"promQLQuery"`
	AliasBy string `json:"aliasBy"`
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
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
	switch t.QueryType {
	case "promQL":
		if t.PromQLQuery == nil || strings.TrimSpace(t.PromQLQuery.Expr) == "" {
			return nil, nil
		}
		return s.promql(ctx, req, q, refID, t)
	case "timeSeriesQuery":
		return nil, errors.New("MQL queries are not supported (Google has deprecated MQL): use a metric query or PromQL")
	case "slo":
		return nil, errors.New("SLO queries are not supported yet: chart the SLO's metric with a metric query")
	case "", "metrics", "timeSeriesList":
	default:
		return nil, fmt.Errorf("the query type %q is not supported", t.QueryType)
	}
	lq := t.TimeSeriesList
	if lq == nil {
		lq = t.MetricQuery
	}
	if lq == nil {
		return nil, nil
	}
	if lq.EditorMode == "mql" {
		return nil, errors.New("MQL queries are not supported (Google has deprecated MQL): use a metric query or PromQL")
	}
	filter, err := Filter(lq.MetricType, lq.Filters)
	if err != nil {
		return nil, err
	}
	if filter == "" {
		return nil, nil
	}
	project, err := s.projectOf(lq.ProjectName)
	if err != nil {
		return nil, err
	}
	p := url.Values{
		"filter":             {filter},
		"interval.startTime": {req.From.UTC().Format(time.RFC3339)},
		"interval.endTime":   {req.To.UTC().Format(time.RFC3339)},
		"view":               {"FULL"},
	}
	aligner := lq.PerSeriesAligner
	if aligner == "" {
		aligner = "ALIGN_MEAN"
	}
	if aligner != "ALIGN_NONE" {
		p.Set("aggregation.perSeriesAligner", aligner)
		p.Set("aggregation.alignmentPeriod", strconv.FormatInt(int64(Alignment(lq.AlignmentPeriod, req.From, req.To, req.Step(q)).Seconds()), 10)+"s")
		if r := lq.CrossSeriesReducer; r != "" && r != "REDUCE_NONE" {
			p.Set("aggregation.crossSeriesReducer", r)
			for _, g := range lq.GroupBys {
				p.Add("aggregation.groupByFields", g)
			}
		}
	}
	c, err := s.client(ctx, monitoringURL)
	if err != nil {
		return nil, err
	}
	alias := lq.AliasBy
	if alias == "" {
		alias = t.AliasBy
	}
	var frames []model.Frame
	for page := 0; page < maxPages; page++ {
		var res struct {
			TimeSeries    []timeSeries `json:"timeSeries"`
			NextPageToken string       `json:"nextPageToken"`
		}
		if err := c.JSON(ctx, http.MethodGet, "v3/projects/"+url.PathEscape(project)+"/timeSeries", p, nil, &res); err != nil {
			return nil, err
		}
		for _, ts := range res.TimeSeries {
			frames = append(frames, ts.frame(refID, filter, alias))
		}
		if len(frames) > MaxSeries {
			return nil, fmt.Errorf("the query returned more than %d series: add filters or a reducer", MaxSeries)
		}
		if res.NextPageToken == "" {
			break
		}
		p.Set("pageToken", res.NextPageToken)
	}
	if len(frames) == 0 {
		frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: filter}, Fields: []model.Field{}}}
	}
	return frames, nil
}

// Alignment picks the alignment period: cloud-monitoring-auto (by range:
// a minute up to a day, five minutes up to a week, an hour beyond),
// grafana-auto (the panel's step), or a fixed "+60s".
func Alignment(setting string, from, to time.Time, step time.Duration) time.Duration {
	switch s := strings.TrimSpace(setting); {
	case s == "grafana-auto":
		if step < time.Minute {
			return time.Minute
		}
		return step
	case strings.HasPrefix(s, "+"):
		if d, err := time.ParseDuration(s[1:]); err == nil && d >= time.Minute {
			return d
		}
	}
	switch r := to.Sub(from); {
	case r <= 24*time.Hour:
		return time.Minute
	case r <= 7*24*time.Hour:
		return 5 * time.Minute
	}
	return time.Hour
}

var filterKey = regexp.MustCompile(`^[a-zA-Z0-9_.]+$`)

// Filter builds a Monitoring filter from Grafana's flat filter list (key,
// operator, value, AND, key, …); metricType, when set, is added first.
func Filter(metricType string, flat []string) (string, error) {
	var parts []string
	if mt := strings.TrimSpace(metricType); mt != "" {
		parts = append(parts, `metric.type = "`+escape(mt)+`"`)
	}
	for i := 0; i < len(flat); {
		if flat[i] == "AND" || flat[i] == "OR" {
			i++
			continue
		}
		if i+2 >= len(flat) {
			return "", errors.New("a filter needs a key, an operator and a value")
		}
		key, op, val := flat[i], flat[i+1], flat[i+2]
		i += 3
		if !filterKey.MatchString(key) {
			return "", fmt.Errorf("%q is not a filter key", key)
		}
		switch op {
		case "=":
			parts = append(parts, key+` = "`+escape(val)+`"`)
		case "!=":
			parts = append(parts, `NOT `+key+` = "`+escape(val)+`"`)
		case "=~":
			parts = append(parts, key+` = monitoring.regex.full_match("`+escape(val)+`")`)
		case "!=~":
			parts = append(parts, `NOT `+key+` = monitoring.regex.full_match("`+escape(val)+`")`)
		default:
			return "", fmt.Errorf("the filter operator %q is not supported", op)
		}
	}
	return strings.Join(parts, " AND "), nil
}

func escape(s string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) }

type timeSeries struct {
	Metric struct {
		Type   string            `json:"type"`
		Labels map[string]string `json:"labels"`
	} `json:"metric"`
	Resource struct {
		Type   string            `json:"type"`
		Labels map[string]string `json:"labels"`
	} `json:"resource"`
	Unit   string `json:"unit"`
	Points []struct {
		Interval struct {
			EndTime string `json:"endTime"`
		} `json:"interval"`
		Value struct {
			DoubleValue       *float64 `json:"doubleValue"`
			Int64Value        *string  `json:"int64Value"`
			BoolValue         *bool    `json:"boolValue"`
			DistributionValue *struct {
				Mean float64 `json:"mean"`
			} `json:"distributionValue"`
		} `json:"value"`
	} `json:"points"`
}

var aliasRef = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.]+)\s*\}\}`)

func (ts timeSeries) frame(refID, filter, alias string) model.Frame {
	labels := map[string]string{"metric.type": ts.Metric.Type, "resource.type": ts.Resource.Type}
	for k, v := range ts.Metric.Labels {
		labels["metric.label."+k] = v
	}
	for k, v := range ts.Resource.Labels {
		labels["resource.label."+k] = v
	}
	type pt struct {
		t int64
		v any
	}
	pts := make([]pt, 0, len(ts.Points))
	for _, p := range ts.Points {
		t, err := time.Parse(time.RFC3339Nano, p.Interval.EndTime)
		if err != nil {
			continue
		}
		var v any
		switch val := p.Value; {
		case val.DoubleValue != nil:
			v = model.Num(*val.DoubleValue)
		case val.Int64Value != nil:
			if f, err := strconv.ParseFloat(*val.Int64Value, 64); err == nil {
				v = f
			}
		case val.BoolValue != nil:
			v = 0.0
			if *val.BoolValue {
				v = 1.0
			}
		case val.DistributionValue != nil:
			v = model.Num(val.DistributionValue.Mean)
		}
		pts = append(pts, pt{t.UnixMilli(), v})
	}
	// The API answers newest first.
	sort.Slice(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
	tv, vv := make([]any, len(pts)), make([]any, len(pts))
	for i, p := range pts {
		tv[i], vv[i] = p.t, p.v
	}
	name := ts.Metric.Type
	var extra []string
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.HasPrefix(k, "metric.label.") || strings.HasPrefix(k, "resource.label.") {
			extra = append(extra, labels[k])
		}
	}
	if len(extra) > 0 {
		name += " " + strings.Join(extra, " ")
	}
	if alias != "" {
		name = aliasRef.ReplaceAllStringFunc(alias, func(m string) string {
			k := aliasRef.FindStringSubmatch(m)[1]
			if v, ok := labels[k]; ok {
				return v
			}
			if v, ok := labels["metric.label."+k]; ok {
				return v
			}
			return labels["resource.label."+k]
		})
	}
	cfg := map[string]any{"displayNameFromDS": name}
	if u := unit(ts.Unit); u != "" {
		cfg["unit"] = u
	}
	return model.Frame{Name: name, RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: filter}, Fields: []model.Field{
		{Name: "Time", Type: model.FieldTime, Values: tv},
		{Name: "Value", Type: model.FieldNumber, Labels: labels, Config: cfg, Values: vv},
	}}
}

// unit maps Monitoring units (UCUM) to panel units where plain.
func unit(u string) string {
	switch u {
	case "", "1":
		return ""
	case "By":
		return "bytes"
	case "By/s":
		return "Bps"
	case "s":
		return "s"
	case "ms":
		return "ms"
	case "us":
		return "µs"
	case "%":
		return "percent"
	case "10^2.%":
		return "percent"
	case "bit/s":
		return "bps"
	}
	return "suffix:" + u
}

func (s *Source) promql(ctx context.Context, req sources.Request, q sources.Query, refID string, t Target) ([]model.Frame, error) {
	project, err := s.projectOf(t.PromQLQuery.ProjectName)
	if err != nil {
		return nil, err
	}
	step := req.Step(q)
	if d, err := time.ParseDuration(strings.TrimSpace(t.PromQLQuery.Step)); err == nil && d >= time.Second {
		step = d
	}
	c, err := s.client(ctx, monitoringURL)
	if err != nil {
		return nil, err
	}
	p := url.Values{"query": {t.PromQLQuery.Expr}, "start": {sourceutil.FormatFloatSeconds(req.From)}, "end": {sourceutil.FormatFloatSeconds(req.To)},
		"step": {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)}}
	var res struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Values [][2]any          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := c.JSON(ctx, http.MethodGet, "v1/projects/"+url.PathEscape(project)+"/location/global/prometheus/api/v1/query_range", p, nil, &res); err != nil {
		return nil, err
	}
	if res.Status == "error" {
		return nil, errors.New(c.Redact(res.Error))
	}
	frames := make([]model.Frame, 0, len(res.Data.Result))
	for _, r := range res.Data.Result {
		tv, vv := make([]any, 0, len(r.Values)), make([]any, 0, len(r.Values))
		for _, pv := range r.Values {
			sec, ok := pv[0].(float64)
			if !ok {
				continue
			}
			tv = append(tv, int64(sec*1000))
			str, _ := pv[1].(string)
			vv = append(vv, model.Num(sourceutil.ParseFloat(str)))
		}
		name := model.FromMap(r.Metric).String()
		frames = append(frames, model.Frame{Name: name, RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: t.PromQLQuery.Expr}, Fields: []model.Field{
			{Name: "Time", Type: model.FieldTime, Values: tv},
			{Name: "Value", Type: model.FieldNumber, Labels: r.Metric, Values: vv},
		}})
		if len(frames) > MaxSeries {
			return nil, fmt.Errorf("the query returned more than %d series", MaxSeries)
		}
	}
	if len(frames) == 0 {
		frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: t.PromQLQuery.Expr}, Fields: []model.Field{}}}
	}
	return frames, nil
}

// Metadata lists projects, metric types (metrics, with Search as a
// prefix) and the labels of a metric type (labels, Params["metricType"]).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	if err != nil {
		return nil, s.scrub(err)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	switch req.What {
	case "projects":
		c, err := s.client(ctx, resourceManagerURL)
		if err != nil {
			return nil, err
		}
		var res struct {
			Projects []struct {
				ProjectID string `json:"projectId"`
			} `json:"projects"`
		}
		if err := c.JSON(ctx, http.MethodGet, "v1/projects", url.Values{"pageSize": {"500"}}, nil, &res); err != nil {
			return nil, err
		}
		out := make([]string, 0, len(res.Projects))
		for _, p := range res.Projects {
			out = append(out, p.ProjectID)
		}
		return out, nil
	case "metrics", "metricTypes", "labels":
		project, err := s.projectOf(req.Params["project"])
		if err != nil {
			return nil, err
		}
		c, err := s.client(ctx, monitoringURL)
		if err != nil {
			return nil, err
		}
		p := url.Values{"pageSize": {"1000"}}
		mt := req.Params["metricType"]
		if req.What == "labels" {
			if mt == "" {
				return nil, errors.New("the metricType parameter is required")
			}
			p.Set("filter", `metric.type = "`+escape(mt)+`"`)
		} else if req.Search != "" {
			p.Set("filter", `metric.type = starts_with("`+escape(req.Search)+`")`)
		}
		var res struct {
			MetricDescriptors []struct {
				Type   string `json:"type"`
				Labels []struct {
					Key string `json:"key"`
				} `json:"labels"`
			} `json:"metricDescriptors"`
		}
		if err := c.JSON(ctx, http.MethodGet, "v3/projects/"+url.PathEscape(project)+"/metricDescriptors", p, nil, &res); err != nil {
			return nil, err
		}
		var out []string
		for _, d := range res.MetricDescriptors {
			if req.What == "labels" {
				for _, l := range d.Labels {
					out = append(out, "metric.label."+l.Key)
				}
				continue
			}
			out = append(out, d.Type)
		}
		return out, nil
	}
	return nil, fmt.Errorf("Cloud Monitoring has no %q metadata; ask for projects, metrics or labels", req.What)
}

// Health signs in and reads one metric descriptor of the default project.
func (s *Source) Health(ctx context.Context) error {
	project, err := s.projectOf("")
	if err != nil {
		return err
	}
	c, err := s.client(ctx, monitoringURL)
	if err != nil {
		return s.scrub(err)
	}
	var out json.RawMessage
	return s.scrub(c.JSON(ctx, http.MethodGet, "v3/projects/"+url.PathEscape(project)+"/metricDescriptors", url.Values{"pageSize": {"1"}}, nil, &out))
}
