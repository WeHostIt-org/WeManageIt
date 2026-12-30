package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// Span is how much data Generate makes, ending at its end time. Prometheus'
// head block takes samples up to an hour behind the newest, so it stays
// under that.
const Span = 50 * time.Minute

// Generate makes the series the checks query: counters (one with a reset),
// gauges and a classic histogram, every 15 seconds over Span up to end.
// The same end gives the same data.
func Generate(end time.Time) ingest.Batch {
	end = end.Truncate(time.Minute)
	start := end.Add(-Span)
	var b ingest.Batch
	add := func(labels map[string]string, value func(i int) float64) {
		labels["job"] = "parity"
		s := model.Series{Labels: model.FromMap(labels)}
		i := 0
		for t := start; !t.After(end); t = t.Add(15 * time.Second) {
			s.Samples = append(s.Samples, model.Sample{T: t.UnixMilli(), V: value(i)})
			i++
		}
		b.Series = append(b.Series, s)
	}
	for n, inst := range []string{"a", "b"} {
		for k, code := range []string{"200", "500"} {
			total, step := 0.0, float64(1+n+3*k)
			reset := inst == "b" && code == "500"
			add(map[string]string{"__name__": "parity_requests_total", "instance": inst, "code": code}, func(i int) float64 {
				if reset && i == 100 {
					total = 0
				}
				total += step + float64((i*7+n)%5)
				return total
			})
		}
	}
	for n, room := range []string{"north", "south"} {
		add(map[string]string{"__name__": "parity_temperature", "room": room}, func(i int) float64 {
			return 20 + 5*math.Sin(float64(i)/20+float64(n))
		})
	}
	counts := map[string]float64{}
	for k, le := range []string{"0.1", "0.5", "1", "+Inf"} {
		add(map[string]string{"__name__": "parity_latency_seconds_bucket", "le": le}, func(i int) float64 {
			counts[le] += float64(1 + k + (i*3+k)%4*k)
			return counts[le]
		})
	}
	return b
}

// Sent is one sample of parity_sent_ms: its value is its own time.
func Sent(now time.Time) ingest.Batch {
	return ingest.Batch{Series: []model.Series{{
		Labels:  model.FromMap(map[string]string{"__name__": "parity_sent_ms", "job": "parity"}),
		Samples: []model.Sample{{T: now.UnixMilli(), V: float64(now.UnixMilli())}},
	}}}
}

// Target is a Prometheus-compatible query API.
type Target struct {
	// Base is the address the query API's paths hang off: Prometheus' root,
	// or WeManageIt's address plus /api/prom.
	Base   string
	Header http.Header
	Client *http.Client
}

// Push writes b to a remote-write address.
func Push(ctx context.Context, c *http.Client, address string, header http.Header, b ingest.Batch) error {
	body, err := ingest.EncodeRemoteWrite(b)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("Content-Encoding", "snappy")
	req.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return fmt.Errorf("%s answered %d: %s", address, res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// Result is one check's outcome.
type Result struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Query  string `json:"query"`
	OK     bool   `json:"ok"`
	Series int    `json:"series"`
	Points int    `json:"points"`
	Detail string `json:"detail,omitempty"`
}

// Compare runs every case as a range query on both targets and compares.
func Compare(ctx context.Context, want, got Target, cases []Case, start, end time.Time, step time.Duration) []Result {
	out := make([]Result, 0, len(cases))
	for _, c := range cases {
		r := Result{ID: c.ID, Title: c.Title, Query: c.Query}
		a, err := QueryRange(ctx, want, c.Query, start, end, step)
		if err != nil {
			r.Detail = "Prometheus: " + err.Error()
			out = append(out, r)
			continue
		}
		b, err := QueryRange(ctx, got, c.Query, start, end, step)
		if err != nil {
			r.Detail = "WeManageIt: " + err.Error()
			out = append(out, r)
			continue
		}
		tol := c.Tolerance
		if tol == 0 {
			tol = 1e-6
		}
		r.Series, r.Points, r.Detail = diff(a, b, tol)
		r.OK = r.Detail == ""
		out = append(out, r)
	}
	return out
}

// Matrix is a range query result: values by timestamp (ms) by series.
type matrix map[string]map[int64]float64

func diff(want, got matrix, tol float64) (series, points int, detail string) {
	problems := []string{}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		g, ok := got[k]
		if !ok {
			problems = append(problems, "missing series "+k)
			continue
		}
		series++
		worst, at, missing := 0.0, int64(0), 0
		for t, v := range want[k] {
			w, ok := g[t]
			if !ok {
				missing++
				continue
			}
			points++
			if d := relDiff(v, w); d > tol && d > worst {
				worst, at = d, t
			}
		}
		if missing > 0 {
			problems = append(problems, fmt.Sprintf("%s: %d points missing", k, missing))
		}
		if extra := len(g) - (len(want[k]) - missing); extra > 0 {
			problems = append(problems, fmt.Sprintf("%s: %d extra points", k, extra))
		}
		if worst > 0 {
			problems = append(problems, fmt.Sprintf("%s: off by %.3g at %s (Prometheus %v, WeManageIt %v)", k, worst, time.UnixMilli(at).UTC().Format(time.RFC3339), want[k][at], g[at]))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			problems = append(problems, "extra series "+k)
		}
	}
	if len(problems) > 5 {
		problems = append(problems[:5], fmt.Sprintf("and %d more", len(problems)-5))
	}
	return series, points, strings.Join(problems, "; ")
}

func relDiff(a, b float64) float64 {
	switch {
	case math.IsNaN(a) && math.IsNaN(b), a == b:
		return 0
	case math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) || math.IsInf(b, 0):
		return math.Inf(1)
	}
	d := math.Abs(a - b)
	if s := math.Max(math.Abs(a), math.Abs(b)); s > 1e-9 {
		return d / s
	}
	return d
}

// QueryRange runs a range query and returns its matrix.
func QueryRange(ctx context.Context, t Target, query string, start, end time.Time, step time.Duration) (matrix, error) {
	form := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(t.Base, "/")+"/api/v1/query_range", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	for k, v := range t.Header {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c := t.Client
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	var r struct {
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
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("answered %d: not a query result", res.StatusCode)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("answered %d: %s", res.StatusCode, r.Error)
	}
	if r.Data.ResultType != "matrix" {
		return nil, fmt.Errorf("result type %q, not matrix", r.Data.ResultType)
	}
	out := matrix{}
	for _, s := range r.Data.Result {
		// WeManageIt labels where a series came from; the samples' own
		// labels are what must agree.
		maps.DeleteFunc(s.Metric, func(k, _ string) bool { return strings.HasPrefix(k, "wmi_") })
		k := model.FromMap(s.Metric).String()
		vals := map[int64]float64{}
		for _, p := range s.Values {
			ts, ok1 := p[0].(float64)
			vs, ok2 := p[1].(string)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("a point is not [time, \"value\"]")
			}
			v, err := strconv.ParseFloat(vs, 64)
			if err != nil {
				return nil, fmt.Errorf("value %q: %w", vs, err)
			}
			vals[int64(math.Round(ts*1000))] = v
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("series %s appears twice", k)
		}
		out[k] = vals
	}
	return out, nil
}

// ResultsMarkdown is a run's results as a Markdown table.
func ResultsMarkdown(rs []Result) string {
	var b strings.Builder
	passed := 0
	for _, r := range rs {
		if r.OK {
			passed++
		}
	}
	fmt.Fprintf(&b, "# Grafana Parity Query Checks\n\n%d of %d checks agree with Prometheus.\n\n| Check | Result | Series | Points | Detail |\n|---|---|---|---|---|\n", passed, len(rs))
	for _, r := range rs {
		res := "Agrees"
		if !r.OK {
			res = "**Differs**"
		}
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %s |\n", r.Title, res, r.Series, r.Points, strings.ReplaceAll(r.Detail, "|", `\|`))
	}
	return b.String()
}
