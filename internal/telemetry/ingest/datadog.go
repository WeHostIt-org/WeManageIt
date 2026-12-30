package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// The Datadog agent's intake API: series (JSON v1 and protobuf v2),
// distributions (sketches), service checks, events and logs. Names keep
// their words with dots as underscores (system.cpu.idle becomes
// system_cpu_idle), and tags become labels.
//
// Datadog counts are deltas, so they are added up into a counter that
// rate() reads. A rate is a count divided by its interval (it is how the
// agent sends DogStatsD counters), so it becomes a counter too; one without
// an interval stays a gauge.

// ddQuantiles are the quantiles kept of a distribution; 0 and 1 are its
// lowest and highest value.
var ddQuantiles = []float64{0, 0.5, 0.75, 0.9, 0.95, 0.99, 1}

const (
	ddCount = 1
	ddRate  = 2
	ddGauge = 3
)

type ddPoint struct {
	t int64 // seconds
	v float64
}

type ddSeries struct {
	metric    string
	host      string
	device    string
	resources [][2]string
	tags      []string
	kind      int
	interval  int64 // seconds
	points    []ddPoint
}

// ddLabels turns tags into labels. A tag without a value is "true", and a
// tag given twice keeps every value.
func ddLabels(tags []string) map[string]string {
	seen := map[string][]string{}
	for _, t := range tags {
		k, v, ok := strings.Cut(t, ":")
		if !ok || v == "" {
			v = "true"
		}
		if n := sanitizeLabel(k); n != "" && !slices.Contains(seen[n], v) {
			seen[n] = append(seen[n], v)
		}
	}
	out := make(map[string]string, len(seen)+2)
	for k, vs := range seen {
		slices.Sort(vs)
		out[k] = strings.Join(vs, ",")
	}
	return out
}

func (s ddSeries) labels() map[string]string {
	m := ddLabels(s.tags)
	for _, r := range s.resources {
		if n := sanitizeLabel(r[0]); n != "" && r[1] != "" {
			m[n] = r[1]
		}
	}
	if s.host != "" {
		m["host"] = s.host
	}
	if s.device != "" {
		m["device"] = s.device
	}
	return m
}

// ddBatch converts series, adding counts up in conv.
func ddBatch(conv *DeltaConverter, list []ddSeries) (Batch, PushReport) {
	var rep PushReport
	sb := newSeriesBuilder()
	for i, s := range list {
		if s.metric == "" {
			rep.Reject(i+1, "a series needs a metric name", "")
			continue
		}
		name := sanitizeMetricName(s.metric)
		ls := withName(s.labels(), name)
		kind, per := "gauge", 1.0
		if s.kind == ddRate && s.interval > 0 {
			s.kind, per = ddCount, float64(s.interval)
		}
		if s.kind == ddCount {
			kind = "counter"
		}
		sb.metadata(Metadata{Metric: name, Type: kind})
		slices.SortStableFunc(s.points, func(a, b ddPoint) int { return int(a.t - b.t) })
		for _, p := range s.points {
			if p.t <= 0 || math.IsNaN(p.v) || math.IsInf(p.v, 0) {
				rep.Reject(i+1, "a point needs a time and a number", s.metric)
				continue
			}
			v := p.v
			if s.kind == ddCount {
				var ok bool
				if v, ok = conv.Add(ls.Key(), 0, uint64(p.t)*1e9, v*per); !ok {
					rep.Drop("repeated count", 1)
					continue
				}
			}
			sb.add(ls, model.Sample{T: p.t * 1000, V: v})
		}
	}
	b := sb.finish()
	rep.Accept(b)
	return b, rep
}

// DecodeDatadogSeriesJSON reads POST /api/v1/series, and the JSON form of
// /api/v2/series.
func DecodeDatadogSeriesJSON(conv *DeltaConverter, body []byte) (Batch, PushReport, error) {
	var in struct {
		Series []struct {
			Metric    string            `json:"metric"`
			Points    []json.RawMessage `json:"points"`
			Tags      []string          `json:"tags"`
			Host      string            `json:"host"`
			Device    string            `json:"device"`
			Type      json.RawMessage   `json:"type"`
			Interval  int64             `json:"interval"`
			Resources []struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"resources"`
		} `json:"series"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return Batch{}, PushReport{}, errors.New("the body is not Datadog series JSON")
	}
	list := make([]ddSeries, 0, len(in.Series))
	for _, s := range in.Series {
		x := ddSeries{metric: s.Metric, tags: s.Tags, host: s.Host, device: s.Device, interval: s.Interval}
		switch strings.Trim(string(s.Type), `"`) {
		case "count", "1":
			x.kind = ddCount
		case "rate", "2":
			x.kind = ddRate
		default:
			x.kind = ddGauge
		}
		for _, r := range s.Resources {
			x.resources = append(x.resources, [2]string{r.Type, r.Name})
		}
		for _, raw := range s.Points {
			// v1 points are [time, value]; v2 points are objects. One that
			// is neither is refused with its series below.
			var pair []float64
			var obj struct {
				Timestamp int64   `json:"timestamp"`
				Value     float64 `json:"value"`
			}
			switch {
			case json.Unmarshal(raw, &pair) == nil && len(pair) == 2 && pair[0] < 1e12:
				x.points = append(x.points, ddPoint{int64(pair[0]), pair[1]})
			case json.Unmarshal(raw, &obj) == nil:
				x.points = append(x.points, ddPoint{obj.Timestamp, obj.Value})
			default:
				x.points = append(x.points, ddPoint{})
			}
		}
		list = append(list, x)
	}
	b, rep := ddBatch(conv, list)
	return b, rep, nil
}

// DecodeDatadogSeries reads the protobuf MetricPayload of /api/v2/series.
func DecodeDatadogSeries(conv *DeltaConverter, body []byte) (Batch, PushReport, error) {
	var list []ddSeries
	err := pbEach(body, func(d *pbDec, field, wt int) error {
		if field != 1 {
			return d.skip(wt)
		}
		var s ddSeries
		err := pbSub(d, wt, func(d *pbDec, field, wt int) error {
			var err error
			switch field {
			case 1: // resources
				var r [2]string
				err = pbSub(d, wt, func(d *pbDec, field, wt int) error {
					var err error
					switch field {
					case 1:
						r[0], err = d.str(wt)
					case 2:
						r[1], err = d.str(wt)
					default:
						err = d.skip(wt)
					}
					return err
				})
				s.resources = append(s.resources, r)
			case 2:
				s.metric, err = d.str(wt)
			case 3:
				var t string
				t, err = d.str(wt)
				s.tags = append(s.tags, t)
			case 4: // points
				var p ddPoint
				err = pbSub(d, wt, func(d *pbDec, field, wt int) error {
					var err error
					switch field {
					case 1:
						p.v, err = d.double(wt)
					case 2:
						var u uint64
						u, err = d.u64(wt)
						p.t = int64(u)
					default:
						err = d.skip(wt)
					}
					return err
				})
				s.points = append(s.points, p)
			case 5:
				var u uint64
				u, err = d.u64(wt)
				s.kind = int(u)
			case 8:
				var u uint64
				u, err = d.u64(wt)
				s.interval = int64(u)
			default:
				err = d.skip(wt)
			}
			return err
		})
		list = append(list, s)
		return err
	})
	if err != nil {
		return Batch{}, PushReport{}, err
	}
	b, rep := ddBatch(conv, list)
	return b, rep, nil
}

type ddSketch struct {
	t             int64
	cnt           uint64
	min, max, sum float64
	k             []int32
	n             []uint32
}

// A sketch's bins are powers of ddGamma, numbered so that the smallest
// value it tells from zero (1e-9) is bin 1. These are the agent's fixed
// settings (1/128 relative accuracy).
var (
	ddGamma = 1 + 2.0/128
	ddBias  = 1 - int(math.Floor(math.Log(1e-9)/math.Log1p(2.0/128)))
)

func ddBinValue(k int32) float64 {
	switch {
	case k < 0:
		return -ddBinValue(-k)
	case k == 0:
		return 0
	}
	return math.Pow(ddGamma, float64(int(k)-ddBias))
}

// quantile is the value at q, within the sketch's accuracy.
func (s ddSketch) quantile(q float64) float64 {
	if q <= 0 || len(s.k) == 0 {
		return s.min
	}
	if q >= 1 {
		return s.max
	}
	rank := q * float64(s.cnt-1)
	seen := 0.0
	for i, n := range s.n {
		seen += float64(n)
		if seen > rank {
			return min(max(ddBinValue(s.k[i]), s.min), s.max)
		}
	}
	return s.max
}

// DecodeDatadogSketches reads the SketchPayload of /api/beta/sketches: a
// distribution is kept as a summary, with its count and sum added up and
// its quantiles for each interval.
func DecodeDatadogSketches(conv *DeltaConverter, body []byte) (Batch, PushReport, error) {
	var rep PushReport
	sb := newSeriesBuilder()
	n := 0
	err := pbEach(body, func(d *pbDec, field, wt int) error {
		if field != 1 {
			return d.skip(wt)
		}
		n++
		var s ddSeries
		var sketches []ddSketch
		if err := pbSub(d, wt, func(d *pbDec, field, wt int) error {
			var err error
			switch field {
			case 1:
				s.metric, err = d.str(wt)
			case 2:
				s.host, err = d.str(wt)
			case 4:
				var t string
				t, err = d.str(wt)
				s.tags = append(s.tags, t)
			case 7:
				var k ddSketch
				k, err = ddReadSketch(d, wt)
				sketches = append(sketches, k)
			default:
				err = d.skip(wt)
			}
			return err
		}); err != nil {
			return err
		}
		if s.metric == "" {
			rep.Reject(n, "a distribution needs a metric name", "")
			return nil
		}
		name := sanitizeMetricName(s.metric)
		base := s.labels()
		sb.metadata(Metadata{Metric: name, Type: "summary"})
		for _, k := range sketches {
			if k.t <= 0 || k.cnt == 0 || len(k.k) != len(k.n) {
				rep.Reject(n, "a distribution needs a time, a count and matching bins", s.metric)
				continue
			}
			count, sum := withName(base, name+"_count"), withName(base, name+"_sum")
			c, ok := conv.Add(count.Key(), 0, uint64(k.t)*1e9, float64(k.cnt))
			if !ok {
				rep.Drop("repeated count", 1)
				continue
			}
			total, _ := conv.Add(sum.Key(), 0, uint64(k.t)*1e9, k.sum)
			sb.add(count, model.Sample{T: k.t * 1000, V: c})
			sb.add(sum, model.Sample{T: k.t * 1000, V: total})
			for _, q := range ddQuantiles {
				sb.add(withName(base, name, "quantile", fmtFloat(q)), model.Sample{T: k.t * 1000, V: k.quantile(q)})
			}
		}
		return nil
	})
	if err != nil {
		return Batch{}, PushReport{}, err
	}
	b := sb.finish()
	rep.Accept(b)
	return b, rep, nil
}

func ddReadSketch(d *pbDec, wt int) (ddSketch, error) {
	var s ddSketch
	err := pbSub(d, wt, func(d *pbDec, field, wt int) error {
		var err error
		var u uint64
		switch field {
		case 1:
			u, err = d.u64(wt)
			s.t = int64(u)
		case 2:
			s.cnt, err = d.u64(wt)
		case 3:
			s.min, err = d.double(wt)
		case 4:
			s.max, err = d.double(wt)
		case 6:
			s.sum, err = d.double(wt)
		case 7, 8:
			var vs []uint64
			vs, err = d.packedVarint(wt, nil)
			for _, v := range vs {
				if field == 7 {
					s.k = append(s.k, int32(uint32(v)>>1)^-int32(v&1))
				} else {
					s.n = append(s.n, uint32(v))
				}
			}
		default:
			err = d.skip(wt)
		}
		return err
	})
	return s, err
}

// DecodeDatadogChecks reads POST /api/v1/check_run: each service check is
// the gauge datadog_service_check, 0 for OK, 1 warning, 2 critical and 3
// unknown, labelled with the check.
func DecodeDatadogChecks(body []byte, now time.Time) (Batch, PushReport, error) {
	type run struct {
		Check     string   `json:"check"`
		Host      string   `json:"host_name"`
		Timestamp int64    `json:"timestamp"`
		Status    int      `json:"status"`
		Tags      []string `json:"tags"`
	}
	var runs []run
	if ddOne(body) {
		body = append(append([]byte{'['}, body...), ']')
	}
	if err := json.Unmarshal(body, &runs); err != nil {
		return Batch{}, PushReport{}, errors.New("the body is not Datadog service checks")
	}
	var rep PushReport
	sb := newSeriesBuilder()
	for i, r := range runs {
		if r.Check == "" || r.Status < 0 || r.Status > 3 {
			rep.Reject(i+1, "a service check needs a name and a status from 0 to 3", r.Check)
			continue
		}
		t := r.Timestamp
		if t <= 0 {
			t = now.Unix()
		}
		m := ddSeries{host: r.Host, tags: r.Tags}.labels()
		sb.add(withName(m, "datadog_service_check", "check", r.Check), model.Sample{T: t * 1000, V: float64(r.Status)})
	}
	if len(runs) > 0 {
		sb.metadata(Metadata{Metric: "datadog_service_check", Type: "gauge", Help: "Service check status: 0 OK, 1 warning, 2 critical, 3 unknown"})
	}
	b := sb.finish()
	rep.Accept(b)
	return b, rep, nil
}

// ddOne reports whether a JSON body is one object rather than a list.
func ddOne(body []byte) bool { return bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) }

// ddLogLabels are the tags few enough to select logs by; the others are a
// line's attributes. A container's name takes the agent's own label.
var ddLogLabels = map[string]string{"env": "env", "container_name": "container", "kube_namespace": "kube_namespace"}

// ddLog is a log line from its tags and labels.
func ddLog(t int64, body, severity, host, service, source string, tags []string) model.LogLine {
	labels := map[string]string{"source": source, "host": host, "service_name": service}
	var attrs map[string]string
	for k, v := range ddLabels(tags) {
		if l := ddLogLabels[k]; l != "" {
			labels[l] = v
			continue
		}
		if attrs == nil {
			attrs = map[string]string{}
		}
		attrs[k] = v
	}
	for k, v := range labels {
		if v == "" {
			delete(labels, k)
		}
	}
	return model.LogLine{T: t, Labels: model.FromMap(labels), Severity: severity, Body: body, Attrs: attrs}
}

// DecodeDatadogLogs reads POST /api/v2/logs: one log or a list of them.
// The agent calls a file's lines info whatever they say, so a level found
// in the line wins.
func DecodeDatadogLogs(body []byte, now time.Time) (Batch, PushReport, error) {
	type entry struct {
		Message   json.RawMessage `json:"message"`
		Status    string          `json:"status"`
		Timestamp json.RawMessage `json:"timestamp"`
		Hostname  string          `json:"hostname"`
		Service   string          `json:"service"`
		Source    string          `json:"ddsource"`
		Tags      string          `json:"ddtags"`
	}
	var list []json.RawMessage
	if ddOne(body) {
		list = []json.RawMessage{body}
	} else if err := json.Unmarshal(body, &list); err != nil {
		return Batch{}, PushReport{}, errors.New("the body is not Datadog logs JSON")
	}
	var b Batch
	var rep PushReport
	for i, raw := range list {
		var e entry
		if json.Unmarshal(raw, &e) != nil {
			rep.Reject(i+1, "not a log object", string(raw))
			continue
		}
		var msg string
		if json.Unmarshal(e.Message, &msg) != nil {
			msg = string(e.Message)
		}
		if msg == "" || msg == "null" {
			// The agent's connectivity check sends an empty object.
			if string(bytes.Join(bytes.Fields(raw), nil)) != "{}" {
				rep.Reject(i+1, "a log needs a message", string(raw))
			}
			continue
		}
		t := now.UnixNano()
		var ts any
		dec := json.NewDecoder(bytes.NewReader(e.Timestamp))
		dec.UseNumber()
		if dec.Decode(&ts) == nil {
			if at, ok := parseTime(ts, "auto"); ok {
				t = at.UnixNano()
			}
		}
		sev := DetectLevel(msg)
		if sev == "unknown" {
			if s := normalLevel(e.Status); s != "" {
				sev = s
			}
		}
		var tags []string
		if e.Tags != "" {
			tags = strings.Split(e.Tags, ",")
		}
		b.Logs = append(b.Logs, ddLog(t, msg, sev, e.Hostname, e.Service, e.Source, tags))
	}
	rep.Accept(b)
	return b, rep, nil
}

type ddEvent struct {
	Title     string   `json:"msg_title"`
	Text      string   `json:"msg_text"`
	Timestamp int64    `json:"timestamp"`
	Alert     string   `json:"alert_type"`
	Host      string   `json:"host"`
	Tags      []string `json:"tags"`
	Source    string   `json:"source_type_name"`
	// The API's names for the same (POST /api/v1/events).
	APITitle string `json:"title"`
	APIText  string `json:"text"`
	APIDate  int64  `json:"date_happened"`
}

func (e ddEvent) line(now time.Time) (model.LogLine, bool) {
	title, text, at := e.Title, e.Text, e.Timestamp
	if title == "" {
		title = e.APITitle
	}
	if text == "" {
		text = e.APIText
	}
	if at <= 0 {
		at = e.APIDate
	}
	if at <= 0 {
		at = now.Unix()
	}
	body := strings.TrimSpace(title)
	if text = strings.TrimSpace(text); text != "" && text != body {
		body = strings.TrimSpace(body + "\n" + text)
	}
	sev := "info"
	switch e.Alert {
	case "error":
		sev = "error"
	case "warning":
		sev = "warn"
	}
	src := e.Source
	if src == "" {
		src = "datadog_event"
	}
	return ddLog(at*1e9, body, sev, e.Host, "", src, e.Tags), body != ""
}

// DecodeDatadogEvents reads events, as log lines, from the agent's /intake/
// (which also carries host details and process lists: those are not kept)
// or from the API's /api/v1/events.
func DecodeDatadogEvents(body []byte, now time.Time) (Batch, PushReport, error) {
	var in struct {
		Events map[string][]ddEvent `json:"events"`
		ddEvent
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return Batch{}, PushReport{}, fmt.Errorf("the body is not Datadog JSON")
	}
	var b Batch
	var rep PushReport
	add := func(e ddEvent) {
		if l, ok := e.line(now); ok {
			b.Logs = append(b.Logs, l)
		} else {
			rep.Reject(len(b.Logs)+rep.Rejected+1, "an event needs a title or a text", "")
		}
	}
	sources := make([]string, 0, len(in.Events))
	for s := range in.Events {
		sources = append(sources, s)
	}
	slices.Sort(sources)
	for _, s := range sources {
		for _, e := range in.Events[s] {
			if e.Source == "" && s != "api" {
				e.Source = s
			}
			add(e)
		}
	}
	if in.APITitle != "" || in.APIText != "" {
		add(in.ddEvent)
	}
	rep.Accept(b)
	return b, rep, nil
}

// DecodeDatadogSample reads pasted JSON, telling the kinds apart by their
// fields: series, service checks, logs or events.
func DecodeDatadogSample(conv *DeltaConverter, body []byte, now time.Time) (Batch, PushReport, error) {
	first := map[string]json.RawMessage{}
	if ddOne(body) {
		_ = json.Unmarshal(body, &first)
	} else {
		var list []map[string]json.RawMessage
		if json.Unmarshal(body, &list) == nil && len(list) > 0 {
			first = list[0]
		}
	}
	has := func(k string) bool { _, ok := first[k]; return ok }
	switch {
	case has("series"):
		return DecodeDatadogSeriesJSON(conv, body)
	case has("check"):
		return DecodeDatadogChecks(body, now)
	case has("message"):
		return DecodeDatadogLogs(body, now)
	case has("events"), has("title"):
		return DecodeDatadogEvents(body, now)
	}
	return Batch{}, PushReport{}, errors.New("paste Datadog JSON: series, service checks, logs or events")
}
