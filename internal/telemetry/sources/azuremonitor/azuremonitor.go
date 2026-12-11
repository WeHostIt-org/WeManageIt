// Package azuremonitor is the Azure Monitor data source: platform metrics
// of a resource, Log Analytics (KQL) queries and Azure Resource Graph
// queries. It signs in with an app registration's client secret (the
// OAuth 2.0 client credentials grant) and sends every request through the
// guarded client, as the CloudWatch source does for AWS.
package azuremonitor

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
	"sync"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// Cloud holds one Azure cloud's addresses.
type Cloud struct {
	Login, Management, LogAnalytics string
}

// Clouds are the supported Azure clouds by Grafana's cloudName; tests
// replace them with a local server.
var Clouds = map[string]Cloud{
	"azuremonitor":      {"https://login.microsoftonline.com", "https://management.azure.com", "https://api.loganalytics.io"},
	"chinaazuremonitor": {"https://login.chinacloudapi.cn", "https://management.chinacloudapi.cn", "https://api.loganalytics.azure.cn"},
	"govazuremonitor":   {"https://login.microsoftonline.us", "https://management.usgovcloudapi.net", "https://api.loganalytics.us"},
}

// Limits.
const (
	MaxSeries = 2000
	MaxRows   = 50000
)

func init() {
	sources.Register(sources.Kind{
		ID:            "azuremonitor",
		Name:          "Azure Monitor",
		Description:   "Chart Azure Monitor metrics of your resources, query Log Analytics workspaces with KQL and list resources with Azure Resource Graph. Signs in with an app registration's client secret.",
		Caps:          sources.Capabilities{Metrics: true, Logs: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "azuremonitor",
		SecretFields:  []string{"clientSecret"},
		SettingFields: []sources.SettingField{
			{Name: "cloudName", Label: "Cloud", Type: "select", Options: []string{"azuremonitor", "chinaazuremonitor", "govazuremonitor"}, Help: "azuremonitor is Azure's public cloud (the default); the others are Azure China and Azure US Government."},
			{Name: "tenantId", Label: "Directory (tenant) ID", Type: "string"},
			{Name: "clientId", Label: "Application (client) ID", Type: "string", Help: "Give the app registration the Monitoring Reader role (and Log Analytics Reader for logs)."},
			{Name: "subscriptionId", Label: "Default subscription", Type: "string"},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		},
		URLRequired: false,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

var guidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Source is an Azure Monitor data source.
type Source struct {
	cfg     sources.Config
	deps    sources.Deps
	cloud   Cloud
	timeout time.Duration

	mu      sync.Mutex
	tokens  map[string]string
	expires map[string]time.Time
}

// New checks the settings and builds a source.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	name := cfg.Setting("cloudName")
	if name == "" {
		name = "azuremonitor"
	}
	cloud, ok := Clouds[name]
	if !ok {
		return nil, fmt.Errorf("unknown cloud %q", name)
	}
	if !guidPattern.MatchString(strings.TrimSpace(cfg.Setting("tenantId"))) {
		return nil, errors.New("the directory (tenant) ID must be a GUID")
	}
	if !guidPattern.MatchString(strings.TrimSpace(cfg.Setting("clientId"))) {
		return nil, errors.New("the application (client) ID must be a GUID")
	}
	if sub := strings.TrimSpace(cfg.Setting("subscriptionId")); sub != "" && !guidPattern.MatchString(sub) {
		return nil, errors.New("the default subscription must be a subscription ID")
	}
	return &Source{cfg: cfg, deps: deps, cloud: cloud, timeout: sourceutil.Timeout(cfg), tokens: map[string]string{}, expires: map[string]time.Time{}}, nil
}

func (s *Source) scrub(err error) error { return sourceutil.NewClient(s.cfg, s.deps).Scrub(err) }

// token returns an access token for resource (an API's base address),
// cached until five minutes before it expires.
func (s *Source) token(ctx context.Context, resource string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tokens[resource]; ok && time.Now().Before(s.expires[resource].Add(-5*time.Minute)) {
		return t, nil
	}
	secret := s.cfg.Secrets["clientSecret"]
	if secret == "" {
		return "", errors.New("the client secret is needed")
	}
	cfg := s.cfg
	cfg.URL = s.cloud.Login
	c := sourceutil.NewClient(cfg, s.deps)
	c.Timeout = s.timeout
	c.Auth = func(*http.Request) {}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {strings.TrimSpace(s.cfg.Setting("clientId"))},
		"client_secret": {secret}, "scope": {resource + "/.default"}}
	req, err := c.NewRequest(ctx, http.MethodPost, strings.TrimSpace(s.cfg.Setting("tenantId"))+"/oauth2/v2.0/token", nil, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	b, err := c.Do(ctx, req)
	if err != nil {
		var he *sourceutil.HTTPError
		if errors.As(err, &he) {
			var e struct {
				Description string `json:"error_description"`
			}
			if json.Unmarshal(b, &e) == nil && e.Description != "" {
				d := e.Description
				if i := strings.Index(d, "\r\n"); i > 0 {
					d = d[:i]
				}
				he.Message = c.Redact(d)
			}
		}
		return "", fmt.Errorf("signing in to Azure failed: %w", err)
	}
	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if json.Unmarshal(b, &res) != nil || res.AccessToken == "" {
		return "", errors.New("signing in to Azure failed: no access token in the answer")
	}
	if res.ExpiresIn <= 0 {
		res.ExpiresIn = 3600
	}
	s.tokens[resource], s.expires[resource] = res.AccessToken, time.Now().Add(time.Duration(res.ExpiresIn)*time.Second)
	return res.AccessToken, nil
}

// client returns a client for base that sends a token for base.
func (s *Source) client(ctx context.Context, base string) (*sourceutil.Client, error) {
	tok, err := s.token(ctx, base)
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

// call sends a request and decodes the answer, reading Azure's error
// shape ({"error":{"code","message"}}).
func (s *Source) call(ctx context.Context, base, method, path string, q url.Values, body, out any) error {
	c, err := s.client(ctx, base)
	if err != nil {
		return err
	}
	err = c.JSON(ctx, method, path, q, body, out)
	var he *sourceutil.HTTPError
	if errors.As(err, &he) && he.Message == "" {
		he.Message = "check the app registration's role on this resource"
	}
	return err
}

// Resource names one resource for metrics.
type Resource struct {
	Subscription    string `json:"subscription"`
	ResourceGroup   string `json:"resourceGroup"`
	MetricNamespace string `json:"metricNamespace"`
	ResourceName    string `json:"resourceName"`
}

// MetricsQuery is the metrics part of a target.
type MetricsQuery struct {
	ResourceURI      string     `json:"resourceUri"`
	Resources        []Resource `json:"resources"`
	MetricNamespace  string     `json:"metricNamespace"`
	CustomNamespace  string     `json:"customNamespace"`
	MetricName       string     `json:"metricName"`
	Aggregation      string     `json:"aggregation"`
	TimeGrain        string     `json:"timeGrain"`
	Top              string     `json:"top"`
	Alias            string     `json:"alias"`
	DimensionFilters []struct {
		Dimension string   `json:"dimension"`
		Operator  string   `json:"operator"`
		Filters   []string `json:"filters"`
	} `json:"dimensionFilters"`
}

// LogsQuery is the Log Analytics part of a target.
type LogsQuery struct {
	Query        string   `json:"query"`
	Resources    []string `json:"resources"`
	Workspace    string   `json:"workspace"`
	ResultFormat string   `json:"resultFormat"`
}

// Target is an Azure Monitor panel target.
type Target struct {
	QueryType          string        `json:"queryType"`
	Subscription       string        `json:"subscription"`
	Subscriptions      []string      `json:"subscriptions"`
	AzureMonitor       *MetricsQuery `json:"azureMonitor"`
	AzureLogAnalytics  *LogsQuery    `json:"azureLogAnalytics"`
	AzureResourceGraph *LogsQuery    `json:"azureResourceGraph"`
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		var t Target
		if err := sourceutil.Decode(q, &t); err != nil {
			return nil, s.scrub(err)
		}
		refID := sourceutil.RefID(q)
		var fs []model.Frame
		var err error
		switch t.QueryType {
		case "", "Azure Monitor":
			fs, err = s.metrics(ctx, req, q, refID, t)
		case "Azure Log Analytics":
			fs, err = s.logs(ctx, req, refID, t)
		case "Azure Resource Graph":
			fs, err = s.graph(ctx, req, refID, t)
		default:
			err = fmt.Errorf("the query type %q is not supported", t.QueryType)
		}
		if err != nil {
			return nil, s.scrub(fmt.Errorf("query %s: %w", refID, err))
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

var (
	segment     = regexp.MustCompile(`^[A-Za-z0-9._()-]{1,260}$`)
	namespaceRe = regexp.MustCompile(`^[A-Za-z0-9.]+/[A-Za-z0-9./]+$`)
	resourceURI = regexp.MustCompile(`^/subscriptions/[0-9a-fA-F-]{36}/resourceGroups/[A-Za-z0-9._()-]{1,90}/providers/[A-Za-z0-9.]+(/[A-Za-z0-9._()-]+)+$`)
)

// URI builds and checks a resource's address, so a query can only name a
// resource path under management's /subscriptions.
func (r Resource) URI(defaultSub string) (string, error) {
	sub := r.Subscription
	if sub == "" {
		sub = defaultSub
	}
	if !guidPattern.MatchString(sub) {
		return "", errors.New("choose a subscription")
	}
	if !segment.MatchString(r.ResourceGroup) {
		return "", errors.New("choose a resource group")
	}
	if !namespaceRe.MatchString(r.MetricNamespace) {
		return "", errors.New("choose a resource type, such as Microsoft.Compute/virtualMachines")
	}
	if r.ResourceName == "" {
		return "", errors.New("choose a resource")
	}
	parts := strings.Split(r.MetricNamespace, "/")
	names := strings.Split(r.ResourceName, "/")
	if len(names) != len(parts)-1 {
		return "", fmt.Errorf("the resource name %q does not fit the resource type %s", r.ResourceName, r.MetricNamespace)
	}
	path := "/subscriptions/" + sub + "/resourceGroups/" + r.ResourceGroup + "/providers/" + parts[0]
	for i, p := range parts[1:] {
		if !segment.MatchString(names[i]) {
			return "", fmt.Errorf("%q is not a resource name", names[i])
		}
		path += "/" + p + "/" + names[i]
	}
	return path, nil
}

func (s *Source) defaultSub(t Target) string {
	if t.Subscription != "" {
		return t.Subscription
	}
	return strings.TrimSpace(s.cfg.Setting("subscriptionId"))
}

// Grain converts a panel step to the nearest Azure time grain at or above
// it (ISO 8601).
func Grain(setting string, step time.Duration) string {
	if setting != "" && setting != "auto" {
		return setting
	}
	for _, g := range []struct {
		d time.Duration
		s string
	}{{time.Minute, "PT1M"}, {5 * time.Minute, "PT5M"}, {15 * time.Minute, "PT15M"}, {30 * time.Minute, "PT30M"}, {time.Hour, "PT1H"}, {6 * time.Hour, "PT6H"}, {12 * time.Hour, "PT12H"}} {
		if step <= g.d {
			return g.s
		}
	}
	return "P1D"
}

var grainPattern = regexp.MustCompile(`^P(T\d+[HMS]|\d+D)$`)

func (s *Source) metrics(ctx context.Context, req sources.Request, q sources.Query, refID string, t Target) ([]model.Frame, error) {
	m := t.AzureMonitor
	if m == nil || m.MetricName == "" {
		return nil, nil
	}
	var uris []string
	if m.ResourceURI != "" {
		if !resourceURI.MatchString(m.ResourceURI) {
			return nil, errors.New("the resource URI is not a resource address")
		}
		uris = append(uris, m.ResourceURI)
	}
	for _, r := range m.Resources {
		if r.MetricNamespace == "" {
			r.MetricNamespace = m.MetricNamespace
		}
		u, err := r.URI(s.defaultSub(t))
		if err != nil {
			return nil, err
		}
		uris = append(uris, u)
	}
	if len(uris) == 0 {
		return nil, errors.New("choose a resource")
	}
	grain := Grain(m.TimeGrain, req.Step(q))
	if !grainPattern.MatchString(grain) {
		return nil, fmt.Errorf("%q is not a time grain", grain)
	}
	p := url.Values{"api-version": {"2021-05-01"}, "metricnames": {m.MetricName}, "interval": {grain},
		"timespan": {req.From.UTC().Format(time.RFC3339) + "/" + req.To.UTC().Format(time.RFC3339)}}
	agg := m.Aggregation
	if agg == "" {
		agg = "Average"
	}
	p.Set("aggregation", agg)
	if ns := firstNonEmpty(m.CustomNamespace, m.MetricNamespace); ns != "" {
		p.Set("metricnamespace", ns)
	}
	if filter := dimensionFilter(m); filter != "" {
		p.Set("$filter", filter)
		top := m.Top
		if top == "" {
			top = "10"
		}
		if _, err := strconv.Atoi(top); err != nil {
			return nil, errors.New("top must be a number")
		}
		p.Set("top", top)
	}
	var frames []model.Frame
	for _, uri := range uris {
		var res struct {
			Value []struct {
				Name struct {
					Value string `json:"value"`
				} `json:"name"`
				Unit       string `json:"unit"`
				Timeseries []struct {
					Metadata []struct {
						Name struct {
							Value string `json:"value"`
						} `json:"name"`
						Value string `json:"value"`
					} `json:"metadatavalues"`
					Data []map[string]any `json:"data"`
				} `json:"timeseries"`
			} `json:"value"`
		}
		if err := s.call(ctx, s.cloud.Management, http.MethodGet, uri+"/providers/microsoft.insights/metrics", p, nil, &res); err != nil {
			return nil, err
		}
		resource := uri[strings.LastIndex(uri, "/")+1:]
		key := strings.ToLower(agg)
		for _, v := range res.Value {
			for _, ts := range v.Timeseries {
				labels := map[string]string{"resource": resource}
				for _, md := range ts.Metadata {
					labels[md.Name.Value] = md.Value
				}
				tv, vv := make([]any, 0, len(ts.Data)), make([]any, 0, len(ts.Data))
				for _, d := range ts.Data {
					at, err := time.Parse(time.RFC3339, fmt.Sprint(d["timeStamp"]))
					if err != nil {
						continue
					}
					tv = append(tv, at.UnixMilli())
					vv = append(vv, sourceutil.Number(d[key]))
				}
				name := resource + " " + v.Name.Value
				if m.Alias != "" {
					name = alias(m.Alias, labels, v.Name.Value)
				}
				cfg := map[string]any{"displayNameFromDS": name}
				if u := unit(v.Unit); u != "" {
					cfg["unit"] = u
				}
				frames = append(frames, model.Frame{Name: name, RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: uri + " " + v.Name.Value},
					Fields: []model.Field{{Name: "Time", Type: model.FieldTime, Values: tv}, {Name: v.Name.Value, Type: model.FieldNumber, Labels: labels, Config: cfg, Values: vv}}})
				if len(frames) > MaxSeries {
					return nil, fmt.Errorf("more than %d series: narrow the dimension filters", MaxSeries)
				}
			}
		}
	}
	return frames, nil
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

var dimName = regexp.MustCompile(`^[A-Za-z0-9_. -]{1,128}$`)

// dimensionFilter builds the metrics API's $filter: each dimension with
// eq (any of its values), ne (none of them) or sw (starts with); a
// dimension without values splits by it.
func dimensionFilter(m *MetricsQuery) string {
	var parts []string
	for _, d := range m.DimensionFilters {
		if !dimName.MatchString(d.Dimension) {
			continue
		}
		if len(d.Filters) == 0 {
			parts = append(parts, d.Dimension+" eq '*'")
			continue
		}
		op, join := "eq", " or "
		switch d.Operator {
		case "ne":
			op, join = "ne", " and "
		case "sw":
			op = "sw"
		}
		var vs []string
		for _, f := range d.Filters {
			vs = append(vs, d.Dimension+" "+op+" '"+strings.ReplaceAll(f, "'", "''")+"'")
		}
		parts = append(parts, "("+strings.Join(vs, join)+")")
	}
	return strings.Join(parts, " and ")
}

var aliasRef = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_. -]+?)\s*\}\}`)

func alias(pattern string, labels map[string]string, metric string) string {
	return aliasRef.ReplaceAllStringFunc(pattern, func(m string) string {
		k := strings.ToLower(aliasRef.FindStringSubmatch(m)[1])
		switch k {
		case "metric":
			return metric
		case "resourcename":
			return labels["resource"]
		}
		for lk, v := range labels {
			if strings.EqualFold(lk, k) || strings.EqualFold("dimensionvalue", k) && lk != "resource" {
				return v
			}
		}
		return ""
	})
}

func unit(u string) string {
	switch u {
	case "Percent":
		return "percent"
	case "Bytes":
		return "bytes"
	case "BytesPerSecond":
		return "Bps"
	case "Seconds":
		return "s"
	case "MilliSeconds", "Milliseconds":
		return "ms"
	case "CountPerSecond":
		return "cps"
	}
	return ""
}

var (
	timeFilterMacro = regexp.MustCompile(`\$__timeFilter\(\s*([A-Za-z0-9_]*)\s*\)`)
	timeFromMacro   = regexp.MustCompile(`\$__timeFrom\(\s*\)`)
	timeToMacro     = regexp.MustCompile(`\$__timeTo\(\s*\)`)
)

// KQL expands Grafana's KQL macros: $__timeFilter(column) (TimeGenerated
// when empty), $__timeFrom() and $__timeTo().
func KQL(query string, from, to time.Time) string {
	lit := func(t time.Time) string { return "datetime(" + t.UTC().Format(time.RFC3339Nano) + ")" }
	query = timeFilterMacro.ReplaceAllStringFunc(query, func(m string) string {
		col := timeFilterMacro.FindStringSubmatch(m)[1]
		if col == "" {
			col = "TimeGenerated"
		}
		return col + " >= " + lit(from) + " and " + col + " <= " + lit(to)
	})
	query = timeFromMacro.ReplaceAllString(query, lit(from))
	return timeToMacro.ReplaceAllString(query, lit(to))
}

type table struct {
	Name    string `json:"name"`
	Columns []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"columns"`
	Rows [][]any `json:"rows"`
}

func (tb table) frame(refID string) model.Frame {
	names := make([]string, len(tb.Columns))
	types := make([]model.FieldType, len(tb.Columns))
	for i, c := range tb.Columns {
		names[i] = c.Name
		switch strings.ToLower(c.Type) {
		case "datetime":
			types[i] = model.FieldTime
		case "int", "long", "real", "decimal", "integer", "number":
			types[i] = model.FieldNumber
		case "bool", "boolean":
			types[i] = model.FieldBoolean
		case "string", "guid", "timespan":
			types[i] = model.FieldString
		default:
			types[i] = model.FieldOther
		}
	}
	rows := tb.Rows
	if len(rows) > MaxRows {
		rows = rows[:MaxRows]
	}
	out := make([][]any, len(rows))
	for r, row := range rows {
		o := make([]any, len(names))
		for i := range names {
			if i >= len(row) || row[i] == nil {
				continue
			}
			switch types[i] {
			case model.FieldTime:
				o[i] = sourceutil.ParseTime(row[i])
			case model.FieldNumber:
				o[i] = sourceutil.Number(row[i])
			case model.FieldString:
				o[i] = sourceutil.Text(row[i])
			default:
				o[i] = row[i]
			}
		}
		out[r] = o
	}
	f := model.TableFrame(refID, names, types, out)
	if len(tb.Rows) > MaxRows {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "warning", Text: fmt.Sprintf("Only the first %d rows are shown.", MaxRows)})
	}
	return f
}

func shape(f model.Frame, format, query string) []model.Frame {
	f.Meta.ExecutedQuery = query
	switch format {
	case "time_series":
		return sourceutil.TableToSeries(f)
	case "logs":
		f.Meta.PreferredVisual = "logs"
	}
	return []model.Frame{f}
}

var workspacePattern = guidPattern

func (s *Source) logs(ctx context.Context, req sources.Request, refID string, t Target) ([]model.Frame, error) {
	l := t.AzureLogAnalytics
	if l == nil || strings.TrimSpace(l.Query) == "" {
		return nil, nil
	}
	query := KQL(l.Query, req.From, req.To)
	body := map[string]any{"query": query, "timespan": req.From.UTC().Format(time.RFC3339) + "/" + req.To.UTC().Format(time.RFC3339)}
	var path string
	switch {
	case l.Workspace != "" && workspacePattern.MatchString(l.Workspace):
		path = "v1/workspaces/" + l.Workspace + "/query"
	case len(l.Resources) > 0 && strings.HasPrefix(l.Resources[0], "/subscriptions/") && !strings.Contains(l.Resources[0], ".."):
		path = "v1" + l.Resources[0] + "/query"
	default:
		return nil, errors.New("choose a Log Analytics workspace (its workspace ID) or a resource")
	}
	var res struct {
		Tables []table `json:"tables"`
	}
	if err := s.call(ctx, s.cloud.LogAnalytics, http.MethodPost, path, nil, body, &res); err != nil {
		return nil, err
	}
	if len(res.Tables) == 0 {
		return []model.Frame{model.TableFrame(refID, nil, nil, nil)}, nil
	}
	return shape(res.Tables[0].frame(refID), l.ResultFormat, query), nil
}

func (s *Source) graph(ctx context.Context, req sources.Request, refID string, t Target) ([]model.Frame, error) {
	g := t.AzureResourceGraph
	if g == nil || strings.TrimSpace(g.Query) == "" {
		return nil, nil
	}
	subs := t.Subscriptions
	if len(subs) == 0 && s.defaultSub(t) != "" {
		subs = []string{s.defaultSub(t)}
	}
	for _, sub := range subs {
		if !guidPattern.MatchString(sub) {
			return nil, fmt.Errorf("%q is not a subscription ID", sub)
		}
	}
	query := KQL(g.Query, req.From, req.To)
	body := map[string]any{"subscriptions": subs, "query": query, "options": map[string]any{"resultFormat": "table", "$top": 1000}}
	var res struct {
		Data table `json:"data"`
	}
	if err := s.call(ctx, s.cloud.Management, http.MethodPost, "providers/Microsoft.ResourceGraph/resources", url.Values{"api-version": {"2021-03-01"}}, body, &res); err != nil {
		return nil, err
	}
	return shape(res.Data.frame(refID), g.ResultFormat, query), nil
}

// Metadata answers the editor's lists: subscriptions, resourceGroups
// (subscription), resourceNames (subscription, resourceGroup,
// metricNamespace), metricNames (resourceUri, or the three parts, and
// metricNamespace) and workspaces (subscription).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	if err != nil {
		return nil, s.scrub(err)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	p := req.Params
	sub := p["subscription"]
	if sub == "" {
		sub = strings.TrimSpace(s.cfg.Setting("subscriptionId"))
	}
	needSub := func() error {
		if !guidPattern.MatchString(sub) {
			return errors.New("choose a subscription")
		}
		return nil
	}
	type named struct {
		Value []struct {
			Name           string `json:"name"`
			SubscriptionID string `json:"subscriptionId"`
			Properties     struct {
				CustomerID string `json:"customerId"`
			} `json:"properties"`
		} `json:"value"`
	}
	var res named
	var out []string
	switch req.What {
	case "subscriptions":
		if err := s.call(ctx, s.cloud.Management, http.MethodGet, "subscriptions", url.Values{"api-version": {"2020-01-01"}}, nil, &res); err != nil {
			return nil, err
		}
		for _, v := range res.Value {
			out = append(out, v.SubscriptionID)
		}
	case "resourceGroups":
		if err := needSub(); err != nil {
			return nil, err
		}
		if err := s.call(ctx, s.cloud.Management, http.MethodGet, "subscriptions/"+sub+"/resourceGroups", url.Values{"api-version": {"2021-04-01"}}, nil, &res); err != nil {
			return nil, err
		}
		for _, v := range res.Value {
			out = append(out, v.Name)
		}
	case "resourceNames":
		if err := needSub(); err != nil {
			return nil, err
		}
		rg, ns := p["resourceGroup"], p["metricNamespace"]
		if !segment.MatchString(rg) || !namespaceRe.MatchString(ns) {
			return nil, errors.New("choose a resource group and a resource type")
		}
		q := url.Values{"api-version": {"2021-04-01"}, "$filter": {"resourceType eq '" + ns + "'"}}
		if err := s.call(ctx, s.cloud.Management, http.MethodGet, "subscriptions/"+sub+"/resourceGroups/"+rg+"/resources", q, nil, &res); err != nil {
			return nil, err
		}
		for _, v := range res.Value {
			out = append(out, v.Name)
		}
	case "metricNames":
		uri := p["resourceUri"]
		if uri == "" {
			u, err := Resource{Subscription: sub, ResourceGroup: p["resourceGroup"], MetricNamespace: p["metricNamespace"], ResourceName: p["resourceName"]}.URI(sub)
			if err != nil {
				return nil, err
			}
			uri = u
		} else if !resourceURI.MatchString(uri) {
			return nil, errors.New("the resource URI is not a resource address")
		}
		var defs struct {
			Value []struct {
				Name struct {
					Value string `json:"value"`
				} `json:"name"`
			} `json:"value"`
		}
		q := url.Values{"api-version": {"2018-01-01"}}
		if ns := p["metricNamespace"]; ns != "" {
			q.Set("metricnamespace", ns)
		}
		if err := s.call(ctx, s.cloud.Management, http.MethodGet, uri+"/providers/microsoft.insights/metricDefinitions", q, nil, &defs); err != nil {
			return nil, err
		}
		for _, d := range defs.Value {
			out = append(out, d.Name.Value)
		}
	case "workspaces":
		if err := needSub(); err != nil {
			return nil, err
		}
		if err := s.call(ctx, s.cloud.Management, http.MethodGet, "subscriptions/"+sub+"/providers/Microsoft.OperationalInsights/workspaces", url.Values{"api-version": {"2022-10-01"}}, nil, &res); err != nil {
			return nil, err
		}
		for _, v := range res.Value {
			out = append(out, v.Properties.CustomerID)
		}
	default:
		return nil, fmt.Errorf("Azure Monitor has no %q metadata; ask for subscriptions, resourceGroups, resourceNames, metricNames or workspaces", req.What)
	}
	if search := strings.ToLower(strings.TrimSpace(req.Search)); search != "" {
		kept := out[:0]
		for _, o := range out {
			if strings.Contains(strings.ToLower(o), search) {
				kept = append(kept, o)
			}
		}
		out = kept
	}
	return out, nil
}

// Health signs in and lists subscriptions.
func (s *Source) Health(ctx context.Context) error {
	var out json.RawMessage
	return s.scrub(s.call(ctx, s.cloud.Management, http.MethodGet, "subscriptions", url.Values{"api-version": {"2020-01-01"}}, nil, &out))
}
