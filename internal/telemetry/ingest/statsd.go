package ingest

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// StatsD, DogStatsD and Graphite plaintext arrive at the Alloy Gateway
// add-on, never at Core: Core renders the gateway's mapping file from
// listener templates and uses the same rules here to show, for a sample
// line, what will be stored. The gateway's StatsD and Graphite receivers
// read the mapping format below (glob matches, $1 for the first *).

// Template maps dotted names that match a glob to a metric name and labels:
// servers.*.cpu.* with name cpu and labels server=$1, core=$2 turns
// servers.web1.cpu.0 into cpu{server="web1", core="0"}.
type Template struct {
	Match  string            `json:"match"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
}

var globPart = regexp.MustCompile(`^[A-Za-z0-9_\-*:]+$`)

// CheckTemplates validates listener templates.
func CheckTemplates(ts []Template) error {
	if len(ts) > 200 {
		return errors.New("templates: at most 200")
	}
	for _, t := range ts {
		parts := strings.Split(t.Match, ".")
		for _, p := range parts {
			if !globPart.MatchString(p) {
				return fmt.Errorf("templates: %q is not a dotted pattern of names and *", t.Match)
			}
		}
		stars := strings.Count(t.Match, "*")
		check := func(s string) error {
			for _, m := range regexp.MustCompile(`\$\{?(\d+)`).FindAllStringSubmatch(s, -1) {
				n, _ := strconv.Atoi(m[1])
				if n < 1 || n > stars {
					return fmt.Errorf("templates: %s in %q has no matching *", "$"+m[1], t.Match)
				}
			}
			return nil
		}
		if t.Name == "" {
			return fmt.Errorf("templates: %q needs a metric name", t.Match)
		}
		if err := check(t.Name); err != nil {
			return err
		}
		if !validTemplateName(t.Name) {
			return fmt.Errorf("templates: %q is not a valid metric name", t.Name)
		}
		for k, v := range t.Labels {
			if !validLabelName(k) || strings.HasPrefix(k, "__") || k == "wmi_environment" || k == "wmi_tenant" || k == "wmi_source" || k == "wmi_agent" {
				return fmt.Errorf("templates: %q is not a label you can set", k)
			}
			if err := check(v); err != nil {
				return err
			}
		}
	}
	return nil
}

func validTemplateName(s string) bool {
	return sanitizeMetricName(regexp.MustCompile(`\$\{?\d+\}?`).ReplaceAllString(s, "x")) == regexp.MustCompile(`\$\{?\d+\}?`).ReplaceAllString(s, "x")
}

// matchTemplate applies the first matching template.
func matchTemplate(ts []Template, name string) (string, map[string]string, bool) {
	parts := strings.Split(name, ".")
	for _, t := range ts {
		glob := strings.Split(t.Match, ".")
		if len(glob) != len(parts) {
			continue
		}
		var caps []string
		ok := true
		for i, g := range glob {
			switch {
			case g == "*":
				caps = append(caps, parts[i])
			case strings.Contains(g, "*"):
				re := regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(g), `\*`, `([^.]*)`) + "$")
				m := re.FindStringSubmatch(parts[i])
				if m == nil {
					ok = false
				} else {
					caps = append(caps, m[1:]...)
				}
			case g != parts[i]:
				ok = false
			}
			if !ok {
				break
			}
		}
		if !ok {
			continue
		}
		expand := func(s string) string {
			for i := len(caps); i >= 1; i-- {
				s = strings.ReplaceAll(s, "${"+strconv.Itoa(i)+"}", caps[i-1])
				s = strings.ReplaceAll(s, "$"+strconv.Itoa(i), caps[i-1])
			}
			return s
		}
		labels := map[string]string{}
		for k, v := range t.Labels {
			labels[k] = expand(v)
		}
		return sanitizeMetricName(expand(t.Name)), labels, true
	}
	return sanitizeMetricName(name), map[string]string{}, false
}

// MappedLine is what one sample line becomes.
type MappedLine struct {
	Line     int               `json:"line"`
	Input    string            `json:"input"`
	Metric   string            `json:"metric"`
	Labels   map[string]string `json:"labels"`
	Type     string            `json:"type"`
	Value    float64           `json:"value"`
	Template string            `json:"template,omitempty"`
	// Stored lists the series the gateway writes for it (timers and
	// histograms write _count, _sum and quantiles).
	Stored []string `json:"stored"`
}

// PreviewStatsD maps StatsD or DogStatsD lines (name:value|type[|@rate][|#tag:value,…]).
func PreviewStatsD(body string, ts []Template, quantiles []float64) ([]MappedLine, PushReport) {
	var rep PushReport
	var out []MappedLine
	for i, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Split(line, "|")
		colon := strings.LastIndexByte(fields[0], ':')
		if len(fields) < 2 || colon <= 0 {
			rep.Reject(i+1, "expected name:value|type", line)
			continue
		}
		name, raw := fields[0][:colon], fields[0][colon+1:]
		v, err := strconv.ParseFloat(strings.TrimPrefix(raw, "+"), 64)
		if fields[1] == "s" && raw != "" {
			// A set's value is any text; one line is one different value.
			v, err = 1, nil
		}
		if err != nil {
			rep.Reject(i+1, "invalid value", line)
			continue
		}
		var typ string
		switch fields[1] {
		case "c":
			typ = "counter"
		case "g":
			typ = "gauge"
		case "ms", "h", "d":
			typ = "timer"
		case "s":
			typ = "set"
		default:
			rep.Reject(i+1, "unknown type "+strconv.Quote(fields[1]), line)
			continue
		}
		metric, labels, matched := matchTemplate(ts, name)
		for _, f := range fields[2:] {
			if strings.HasPrefix(f, "#") {
				for _, tag := range strings.Split(f[1:], ",") {
					k, val, _ := strings.Cut(tag, ":")
					if l := sanitizeLabel(k); l != "" && val != "" && !slices.Contains([]string{"wmi_environment", "wmi_tenant", "wmi_source", "wmi_agent"}, l) {
						labels[l] = val
					}
				}
			}
		}
		ml := MappedLine{Line: i + 1, Input: line, Metric: metric, Labels: labels, Type: typ, Value: v}
		if matched {
			ml.Template = templateFor(ts, name)
		}
		switch typ {
		case "timer":
			ml.Stored = []string{metric + "_count", metric + "_sum"}
			for _, q := range quantiles {
				ml.Stored = append(ml.Stored, metric+`{quantile="`+strconv.FormatFloat(q, 'g', -1, 64)+`"}`)
			}
		default:
			ml.Stored = []string{metric}
		}
		out = append(out, ml)
		rep.Accepted++
	}
	return out, rep
}

// PreviewGraphite maps Graphite plaintext lines (path value [timestamp]).
func PreviewGraphite(body string, ts []Template) ([]MappedLine, PushReport) {
	var rep PushReport
	var out []MappedLine
	for i, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || len(f) > 3 {
			rep.Reject(i+1, "expected path value [timestamp]", line)
			continue
		}
		v, err := strconv.ParseFloat(f[1], 64)
		if err != nil {
			rep.Reject(i+1, "invalid value", line)
			continue
		}
		if len(f) == 3 {
			if _, err := strconv.ParseFloat(f[2], 64); err != nil {
				rep.Reject(i+1, "invalid timestamp", line)
				continue
			}
		}
		// Graphite tags: path;tag=value;…
		path, tags, _ := strings.Cut(f[0], ";")
		metric, labels, matched := matchTemplate(ts, path)
		for _, t := range strings.Split(tags, ";") {
			if k, val, ok := strings.Cut(t, "="); ok {
				if l := sanitizeLabel(k); l != "" && val != "" && !slices.Contains([]string{"wmi_environment", "wmi_tenant", "wmi_source", "wmi_agent"}, l) {
					labels[l] = val
				}
			}
		}
		ml := MappedLine{Line: i + 1, Input: line, Metric: metric, Labels: labels, Type: "gauge", Value: v, Stored: []string{metric}}
		if matched {
			ml.Template = templateFor(ts, path)
		}
		out = append(out, ml)
		rep.Accepted++
	}
	return out, rep
}

func templateFor(ts []Template, name string) string {
	for _, t := range ts {
		if _, _, ok := matchTemplate([]Template{t}, name); ok {
			return t.Match
		}
	}
	return ""
}

// DefaultQuantiles are the timer percentiles a StatsD listener keeps.
var DefaultQuantiles = []float64{0.5, 0.9, 0.99}

// MappingYAML renders templates as the gateway receivers' mapping file.
// Timers keep the given quantiles (StatsD only).
func MappingYAML(ts []Template, quantiles []float64, timers bool) string {
	var b strings.Builder
	q := strconv.Quote
	if timers {
		b.WriteString("defaults:\n  observer_type: summary\n  summary_options:\n    quantiles:\n")
		for _, x := range quantiles {
			fmt.Fprintf(&b, "      - quantile: %s\n        error: 0.01\n", strconv.FormatFloat(x, 'g', -1, 64))
		}
	}
	if len(ts) == 0 {
		b.WriteString("mappings: []\n")
		return b.String()
	}
	b.WriteString("mappings:\n")
	for _, t := range ts {
		fmt.Fprintf(&b, "  - match: %s\n    name: %s\n", q(t.Match), q(t.Name))
		if len(t.Labels) > 0 {
			b.WriteString("    labels:\n")
			keys := make([]string, 0, len(t.Labels))
			for k := range t.Labels {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "      %s: %s\n", k, q(t.Labels[k]))
			}
		}
	}
	return b.String()
}
