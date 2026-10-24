package cloudwatch

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

const (
	metricsTarget      = "GraniteServiceVersion20100801."
	metricsContentType = "application/x-amz-json-1.0"
	// maxPages caps paginated calls (GetMetricData, ListMetrics,
	// DescribeLogGroups).
	maxPages = 10
	// maxPoints is about how many points an automatic period yields.
	maxPoints = 1440
)

// Target is a CloudWatch panel target (Grafana's field names).
type Target struct {
	QueryMode  string                     `json:"queryMode"`
	Namespace  string                     `json:"namespace"`
	MetricName string                     `json:"metricName"`
	Dimensions map[string]json.RawMessage `json:"dimensions"`
	Statistic  string                     `json:"statistic"`
	Period     json.RawMessage            `json:"period"`
	ID         string                     `json:"id"`
	Label      string                     `json:"label"`
	// Expression is metric math or SEARCH in Metrics mode, and the Logs
	// Insights query in Logs mode.
	Expression    string   `json:"expression"`
	LogGroupNames []string `json:"logGroupNames"`
	Limit         int      `json:"limit"`
}

// dimensions decodes the dimension values: a string or a list of strings
// each; "*" means any value.
func (t Target) dimensions() (map[string][]string, error) {
	out := map[string][]string{}
	for k, raw := range t.Dimensions {
		var one string
		if json.Unmarshal(raw, &one) == nil {
			out[k] = []string{one}
			continue
		}
		var many []string
		if err := json.Unmarshal(raw, &many); err != nil {
			return nil, fmt.Errorf("dimension %s must be a value or a list of values", k)
		}
		out[k] = many
	}
	return out, nil
}

// Period returns the period in seconds: the target's (a number, "300",
// "5m"), or one chosen from the range so there are at most about 1440
// points, a multiple of 60 and at least 60.
func Period(raw json.RawMessage, from, to time.Time) int {
	var secs float64
	var n float64
	var str string
	switch {
	case json.Unmarshal(raw, &n) == nil:
		secs = n
	case json.Unmarshal(raw, &str) == nil:
		str = strings.TrimSpace(str)
		if f, err := strconv.ParseFloat(str, 64); err == nil {
			secs = f
		} else if d, err := time.ParseDuration(str); err == nil {
			secs = d.Seconds()
		}
	}
	if secs > 0 {
		p := int(math.Ceil(secs))
		switch {
		case p == 1 || p == 5 || p == 10 || p == 30:
			return p // high-resolution periods
		case p < 60:
			return 60
		case p%60 != 0:
			return (p/60 + 1) * 60
		}
		return p
	}
	rng := to.Sub(from).Seconds()
	p := int(math.Ceil(rng / maxPoints / 60))
	if p < 1 {
		p = 1
	}
	return p * 60
}

var idPattern = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]*$`)

// queryID is the GetMetricData Id: the target's id when valid, else one
// derived from the refId.
func queryID(t Target, refID string) string {
	if idPattern.MatchString(t.ID) {
		return t.ID
	}
	var b strings.Builder
	b.WriteString("q_")
	for _, r := range refID {
		if r < 128 && (r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// searchQuote quotes a term for a SEARCH expression.
func searchQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `'`, `\'`)
	return `"` + r.Replace(s) + `"`
}

// Search builds a SEARCH expression for a metric whose dimensions have
// wildcard ("*") or several values.
func Search(namespace, metric string, dims map[string][]string, stat string, period int) string {
	keys := make([]string, 0, len(dims))
	for k := range dims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	schema := []string{searchQuote(namespace)}
	for _, k := range keys {
		schema = append(schema, searchQuote(k))
	}
	terms := []string{"{" + strings.Join(schema, ",") + "}", "MetricName=" + searchQuote(metric)}
	for _, k := range keys {
		var vals []string
		for _, v := range dims[k] {
			if v == "*" {
				vals = nil
				break
			}
			vals = append(vals, searchQuote(v))
		}
		switch len(vals) {
		case 0:
		case 1:
			terms = append(terms, searchQuote(k)+"="+vals[0])
		default:
			terms = append(terms, searchQuote(k)+"=("+strings.Join(vals, " OR ")+")")
		}
	}
	return fmt.Sprintf("REMOVE_EMPTY(SEARCH('%s', '%s', %d))", strings.Join(terms, " "), strings.ReplaceAll(stat, "'", ""), period)
}

type dimension struct {
	Name  string `json:"Name"`
	Value string `json:"Value,omitempty"`
}

type metric struct {
	Namespace  string      `json:"Namespace,omitempty"`
	MetricName string      `json:"MetricName,omitempty"`
	Dimensions []dimension `json:"Dimensions,omitempty"`
}

type metricStat struct {
	Metric metric `json:"Metric"`
	Period int    `json:"Period"`
	Stat   string `json:"Stat"`
}

type metricDataQuery struct {
	ID         string      `json:"Id"`
	MetricStat *metricStat `json:"MetricStat,omitempty"`
	Expression string      `json:"Expression,omitempty"`
	Label      string      `json:"Label,omitempty"`
	Period     int         `json:"Period,omitempty"`
	ReturnData bool        `json:"ReturnData"`
}

type getMetricDataRequest struct {
	MetricDataQueries []metricDataQuery `json:"MetricDataQueries"`
	StartTime         int64             `json:"StartTime"`
	EndTime           int64             `json:"EndTime"`
	ScanBy            string            `json:"ScanBy"`
	NextToken         string            `json:"NextToken,omitempty"`
}

type messageData struct {
	Code  string `json:"Code"`
	Value string `json:"Value"`
}

type metricDataResult struct {
	ID         string        `json:"Id"`
	Label      string        `json:"Label"`
	Timestamps []float64     `json:"Timestamps"`
	Values     []float64     `json:"Values"`
	StatusCode string        `json:"StatusCode"`
	Messages   []messageData `json:"Messages"`
}

type getMetricDataResponse struct {
	MetricDataResults []metricDataResult `json:"MetricDataResults"`
	NextToken         string             `json:"NextToken"`
	Messages          []messageData      `json:"Messages"`
}

// BuildQuery turns a target into the GetMetricData query to send, and the
// text shown as the executed query.
func BuildQuery(t Target, refID string, from, to time.Time) (metricDataQuery, string, error) {
	period := Period(t.Period, from, to)
	stat := strings.TrimSpace(t.Statistic)
	if stat == "" {
		stat = "Average"
	}
	q := metricDataQuery{ID: queryID(t, refID), Label: t.Label, ReturnData: true}
	if expr := strings.TrimSpace(t.Expression); expr != "" {
		q.Expression = expr
		q.Period = period
		return q, expr, nil
	}
	if strings.TrimSpace(t.Namespace) == "" || strings.TrimSpace(t.MetricName) == "" {
		return q, "", nil
	}
	dims, err := t.dimensions()
	if err != nil {
		return q, "", err
	}
	search := false
	for _, vs := range dims {
		if len(vs) != 1 || vs[0] == "*" {
			search = true
		}
	}
	if search {
		q.Expression = Search(t.Namespace, t.MetricName, dims, stat, period)
		q.Period = period
		return q, q.Expression, nil
	}
	m := metric{Namespace: t.Namespace, MetricName: t.MetricName}
	keys := make([]string, 0, len(dims))
	for k := range dims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m.Dimensions = append(m.Dimensions, dimension{Name: k, Value: dims[k][0]})
	}
	q.MetricStat = &metricStat{Metric: m, Period: period, Stat: stat}
	shown := fmt.Sprintf("%s %s %s (%ds)", t.Namespace, t.MetricName, stat, period)
	return q, shown, nil
}

// metrics runs one Metrics target through GetMetricData.
func (s *Source) metrics(ctx context.Context, req sources.Request, q sources.Query, t Target) ([]model.Frame, error) {
	refID := sourceutil.RefID(q)
	mq, shown, err := BuildQuery(t, refID, req.From, req.To)
	if err != nil {
		return nil, err
	}
	if mq.Expression == "" && mq.MetricStat == nil {
		return nil, nil
	}
	in := getMetricDataRequest{
		MetricDataQueries: []metricDataQuery{mq},
		StartTime:         req.From.Unix(),
		EndTime:           req.To.Unix(),
		ScanBy:            "TimestampAscending",
	}
	type acc struct {
		label  string
		points []model.Sample
	}
	var (
		order   []string
		results = map[string]*acc{}
		notices []model.Notice
		partial bool
	)
	for page := 0; page < maxPages; page++ {
		var out getMetricDataResponse
		if err := s.call(ctx, "monitoring", metricsTarget+"GetMetricData", metricsContentType, in, &out); err != nil {
			return nil, err
		}
		for _, m := range out.Messages {
			notices = append(notices, model.Notice{Severity: "warning", Text: strings.TrimSpace(m.Code + " " + m.Value)})
		}
		for _, r := range out.MetricDataResults {
			key := r.ID + "\x00" + r.Label
			a, ok := results[key]
			if !ok {
				a = &acc{label: r.Label}
				results[key] = a
				order = append(order, key)
			}
			for i, ts := range r.Timestamps {
				if i >= len(r.Values) {
					break
				}
				a.points = append(a.points, model.Sample{T: int64(math.Round(ts * 1000)), V: r.Values[i]})
			}
			for _, m := range r.Messages {
				notices = append(notices, model.Notice{Severity: "warning", Text: strings.TrimSpace(m.Code + " " + m.Value)})
			}
			if r.StatusCode == "PartialData" && out.NextToken == "" {
				partial = true
			}
		}
		if out.NextToken == "" {
			break
		}
		if page == maxPages-1 {
			partial = true
		}
		in.NextToken = out.NextToken
	}
	if partial {
		notices = append(notices, model.Notice{Severity: "warning", Text: "CloudWatch returned partial data; narrow the time range or use a longer period."})
	}
	var frames []model.Frame
	for _, key := range order {
		a := results[key]
		sort.SliceStable(a.points, func(i, j int) bool { return a.points[i].T < a.points[j].T })
		labels := model.Labels{}
		if mq.MetricStat != nil {
			ls := map[string]string{}
			for _, d := range mq.MetricStat.Metric.Dimensions {
				ls[d.Name] = d.Value
			}
			labels = model.FromMap(ls)
		}
		f := model.SeriesFrame(refID, model.Series{Labels: labels, Samples: a.points}, a.label)
		f.Name = a.label
		f.Meta.ExecutedQuery = shown
		frames = append(frames, f)
	}
	if len(frames) == 0 {
		frames = append(frames, model.Frame{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: shown}})
	}
	frames[0].Meta.Notices = append(frames[0].Meta.Notices, notices...)
	return frames, nil
}
