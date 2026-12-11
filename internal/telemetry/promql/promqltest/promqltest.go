// Package promqltest runs PromQL conformance cases written in Prometheus'
// promqltest format (load, clear, eval, eval_ordered, eval_fail) against
// WeManageIt's PromQL engine, and reports each case as passed, failed (a
// wrong answer) or refused (the engine names the feature it does not
// support). The format is the one Prometheus' own test files use, so files
// written for Prometheus can be dropped into testdata/ and run as they are.
package promqltest

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Outcome is how a case ended.
type Outcome string

const (
	Pass    Outcome = "pass"
	Fail    Outcome = "fail"
	Refused Outcome = "refused"
)

// Case is one eval block and its outcome.
type Case struct {
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Expr     string   `json:"expr"`
	Kind     string   `json:"kind"` // instant, range
	Outcome  Outcome  `json:"outcome"`
	Detail   string   `json:"detail,omitempty"`
	Features []string `json:"features"`
}

// memory is the loaded series.
type memory []model.Series

func (m memory) Select(_ context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error) {
	var out []model.Series
	for _, s := range m {
		if !promql.MatchLabels(ms, s.Labels) {
			continue
		}
		var pts []model.Sample
		for _, p := range s.Samples {
			if p.T >= mint && p.T <= maxt {
				pts = append(pts, p)
			}
		}
		if len(pts) > 0 {
			out = append(out, model.Series{Labels: s.Labels.Copy(), Samples: pts})
		}
	}
	return out, nil
}

// expected is one expected series (or a scalar when scalar is set).
type expected struct {
	labels model.Labels
	vals   []*float64 // nil entries are missing points (_)
	scalar bool
}

type evalCmd struct {
	line             int
	expr             string
	kind             string
	at               time.Duration
	start, end, step time.Duration
	fail, ordered    bool
	want             []expected
	wantErr          string
}

var (
	evalInstant = regexp.MustCompile(`^eval(_fail|_ordered|_warn|_info)?\s+instant\s+at\s+(\S+)\s+(.+)$`)
	evalRange   = regexp.MustCompile(`^eval(_fail|_warn|_info)?\s+range\s+from\s+(\S+)\s+to\s+(\S+)\s+step\s+(\S+)\s+(.+)$`)
	loadCmd     = regexp.MustCompile(`^load\s+(\S+)\s*$`)
)

// Run parses and runs one file's cases.
func Run(file, text string) ([]Case, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var data memory
	var out []Case
	en := &promql.Engine{}
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		ln := strings.TrimSpace(raw)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		switch {
		case ln == "clear":
			data = nil
		case loadCmd.MatchString(ln):
			step, err := parseDur(loadCmd.FindStringSubmatch(ln)[1])
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %v", file, i+1, err)
			}
			for i+1 < len(lines) && isIndented(lines[i+1]) {
				i++
				s, err := parseSeries(strings.TrimSpace(lines[i]), step)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %v", file, i+1, err)
				}
				data = append(data, s)
			}
		case strings.HasPrefix(ln, "eval"):
			cmd, err := parseEval(ln, i+1)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %v", file, i+1, err)
			}
			for i+1 < len(lines) && isIndented(lines[i+1]) {
				i++
				body := strings.TrimSpace(lines[i])
				if strings.HasPrefix(body, "#") {
					continue
				}
				if strings.HasPrefix(body, "expect fail") {
					cmd.fail = true
					continue
				}
				if strings.HasPrefix(body, "expect ") {
					continue // warn and info expectations are not checked
				}
				e, err := parseExpected(body, cmd.kind == "range")
				if err != nil {
					return nil, fmt.Errorf("%s:%d: %v", file, i+1, err)
				}
				cmd.want = append(cmd.want, e)
			}
			c := Case{File: file, Line: cmd.line, Expr: cmd.expr, Kind: cmd.kind, Features: Features(cmd.expr)}
			c.Outcome, c.Detail = runEval(en, data, cmd)
			out = append(out, c)
		default:
			return nil, fmt.Errorf("%s:%d: unknown command %q", file, i+1, ln)
		}
	}
	return out, nil
}

func isIndented(s string) bool {
	return len(s) > 0 && (s[0] == ' ' || s[0] == '\t') && strings.TrimSpace(s) != ""
}

func parseDur(s string) (time.Duration, error) {
	if s == "0" {
		return 0, nil
	}
	neg := strings.HasPrefix(s, "-")
	d, err := promql.ParseDuration(strings.TrimPrefix(s, "-"))
	if neg {
		d = -d
	}
	return d, err
}

func parseEval(ln string, line int) (*evalCmd, error) {
	if m := evalInstant.FindStringSubmatch(ln); m != nil {
		at, err := parseDur(m[2])
		if err != nil {
			return nil, err
		}
		return &evalCmd{line: line, kind: "instant", at: at, expr: m[3], fail: m[1] == "_fail", ordered: m[1] == "_ordered"}, nil
	}
	if m := evalRange.FindStringSubmatch(ln); m != nil {
		var d [3]time.Duration
		for k := 0; k < 3; k++ {
			v, err := parseDur(m[2+k])
			if err != nil {
				return nil, err
			}
			d[k] = v
		}
		return &evalCmd{line: line, kind: "range", start: d[0], end: d[1], step: d[2], expr: m[5], fail: m[1] == "_fail"}, nil
	}
	return nil, fmt.Errorf("cannot read %q", ln)
}

// parseLabels reads `name{a="b", c="d"}` or `{a="b"}` and returns the rest.
func parseLabels(s string) (model.Labels, string, error) {
	m := map[string]string{}
	i := 0
	for i < len(s) && (isNameChar(s[i]) || s[i] == ':') {
		i++
	}
	if i > 0 {
		m[model.MetricName] = s[:i]
	}
	if i < len(s) && s[i] == '{' {
		i++
		for {
			for i < len(s) && (s[i] == ' ' || s[i] == ',') {
				i++
			}
			if i >= len(s) {
				return nil, "", fmt.Errorf("unclosed label set in %q", s)
			}
			if s[i] == '}' {
				i++
				break
			}
			ns := i
			for i < len(s) && isNameChar(s[i]) {
				i++
			}
			name := s[ns:i]
			for i < len(s) && s[i] == ' ' {
				i++
			}
			if i >= len(s) || s[i] != '=' {
				return nil, "", fmt.Errorf("expected = after %q", name)
			}
			i++
			for i < len(s) && s[i] == ' ' {
				i++
			}
			if i >= len(s) || s[i] != '"' {
				return nil, "", fmt.Errorf("expected a quoted value for %q", name)
			}
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return nil, "", fmt.Errorf("unterminated value for %q", name)
			}
			v, err := strconv.Unquote(s[i : j+1])
			if err != nil {
				return nil, "", err
			}
			m[name] = v
			i = j + 1
		}
	}
	return model.FromMap(m), strings.TrimSpace(s[i:]), nil
}

func isNameChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// parseSeries reads one load line.
func parseSeries(s string, step time.Duration) (model.Series, error) {
	ls, rest, err := parseLabels(s)
	if err != nil {
		return model.Series{}, err
	}
	vals, err := parseValues(rest)
	if err != nil {
		return model.Series{}, err
	}
	out := model.Series{Labels: ls}
	for i, v := range vals {
		if v == nil {
			continue
		}
		out.Samples = append(out.Samples, model.Sample{T: int64(i) * step.Milliseconds(), V: *v})
	}
	return out, nil
}

var expandRe = regexp.MustCompile(`^(_|stale|[-+]?[^-+x]+?)(?:([-+])([^x]+))?x(\d+)$`)

// parseValues reads `1 2 _ stale 0+10x5 1x3 _x2`.
func parseValues(s string) ([]*float64, error) {
	var out []*float64
	for _, tok := range strings.Fields(s) {
		if m := expandRe.FindStringSubmatch(tok); m != nil {
			n, _ := strconv.Atoi(m[4])
			if m[1] == "_" {
				for k := 0; k < n; k++ {
					out = append(out, nil)
				}
				continue
			}
			if m[1] == "stale" {
				for k := 0; k < n; k++ {
					v := model.StaleNaN
					out = append(out, &v)
				}
				continue
			}
			start, err := parseNumber(m[1])
			if err != nil {
				return nil, err
			}
			inc := 0.0
			if m[3] != "" {
				if inc, err = parseNumber(m[3]); err != nil {
					return nil, err
				}
				if m[2] == "-" {
					inc = -inc
				}
			}
			for k := 0; k <= n; k++ {
				v := start + float64(k)*inc
				out = append(out, &v)
			}
			continue
		}
		switch tok {
		case "_":
			out = append(out, nil)
			continue
		case "stale":
			v := model.StaleNaN
			out = append(out, &v)
			continue
		}
		v, err := parseNumber(tok)
		if err != nil {
			return nil, err
		}
		out = append(out, &v)
	}
	return out, nil
}

func parseNumber(s string) (float64, error) {
	switch strings.ToLower(s) {
	case "nan":
		return math.NaN(), nil
	case "inf", "+inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	}
	return strconv.ParseFloat(s, 64)
}

func parseExpected(s string, rng bool) (expected, error) {
	if s != "" && (s[0] == '-' || s[0] == '+' || s[0] >= '0' && s[0] <= '9' || strings.HasPrefix(strings.ToLower(s), "nan") || strings.HasPrefix(strings.ToLower(s), "inf")) {
		vals, err := parseValues(s)
		if err != nil {
			return expected{}, err
		}
		return expected{vals: vals, scalar: true}, nil
	}
	ls, rest, err := parseLabels(s)
	if err != nil {
		return expected{}, err
	}
	vals, err := parseValues(rest)
	if err != nil {
		return expected{}, err
	}
	if !rng && len(vals) != 1 {
		return expected{}, fmt.Errorf("an instant result needs one value, got %q", rest)
	}
	return expected{labels: ls, vals: vals}, nil
}

// refusal reports whether err names an unsupported feature.
func refusal(err error) bool {
	return err != nil && strings.Contains(err.Error(), "not supported")
}

func runEval(en *promql.Engine, data memory, cmd *evalCmd) (Outcome, string) {
	expr, err := promql.Parse(cmd.expr)
	if err != nil {
		if cmd.fail && !refusal(err) {
			return Pass, ""
		}
		if refusal(err) {
			return Refused, err.Error()
		}
		return Fail, "parse error: " + err.Error()
	}
	ctx := context.Background()
	var res *promql.Result
	var start int64
	var stepMs int64
	if cmd.kind == "instant" {
		start = cmd.at.Milliseconds()
		res, err = en.Instant(ctx, data, expr, start)
	} else {
		start, stepMs = cmd.start.Milliseconds(), cmd.step.Milliseconds()
		res, err = en.Range(ctx, data, expr, start, cmd.end.Milliseconds(), cmd.step)
	}
	if err != nil {
		if cmd.fail {
			return Pass, ""
		}
		if refusal(err) {
			return Refused, err.Error()
		}
		return Fail, "error: " + err.Error()
	}
	if cmd.fail {
		return Fail, "expected an error, got a result"
	}
	if d := compare(res, cmd, start, stepMs); d != "" {
		return Fail, d
	}
	return Pass, ""
}

func near(a, b float64) bool {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.IsNaN(a) && math.IsNaN(b)
	}
	if math.IsInf(a, 0) || math.IsInf(b, 0) {
		return a == b
	}
	if a == b {
		return true
	}
	d := math.Abs(a - b)
	return d <= 1e-9 || d <= 1e-6*math.Max(math.Abs(a), math.Abs(b))
}

func fmtVal(v *float64) string {
	if v == nil {
		return "_"
	}
	return strconv.FormatFloat(*v, 'g', -1, 64)
}

func compare(res *promql.Result, cmd *evalCmd, start, stepMs int64) string {
	if res.Type == promql.TypeScalar {
		if len(cmd.want) != 1 || !cmd.want[0].scalar {
			return "got a scalar, expected series"
		}
		w := cmd.want[0].vals
		if len(w) != len(res.Scalar) {
			return fmt.Sprintf("got %d scalar points, expected %d", len(res.Scalar), len(w))
		}
		for i, p := range res.Scalar {
			if w[i] == nil || !near(p.V, *w[i]) {
				return fmt.Sprintf("scalar: got %v, expected %s", p.V, fmtVal(w[i]))
			}
		}
		return ""
	}
	if len(cmd.want) == 1 && cmd.want[0].scalar {
		return "got series, expected a scalar"
	}
	got := map[string]model.Series{}
	var order []string
	for _, s := range res.Series {
		got[s.Labels.Key()] = s
		order = append(order, s.Labels.Key())
	}
	if len(got) != len(cmd.want) {
		names := make([]string, 0, len(res.Series))
		for _, s := range res.Series {
			names = append(names, s.Labels.String())
		}
		sort.Strings(names)
		return fmt.Sprintf("got %d series %v, expected %d", len(got), names, len(cmd.want))
	}
	for i, w := range cmd.want {
		g, ok := got[w.labels.Key()]
		if !ok {
			return fmt.Sprintf("missing series %s", w.labels)
		}
		if cmd.ordered && order[i] != w.labels.Key() {
			return fmt.Sprintf("series %s is at position %d, expected %d", w.labels, indexOf(order, w.labels.Key())+1, i+1)
		}
		if cmd.kind == "instant" {
			if len(g.Samples) != 1 || !near(g.Samples[0].V, *w.vals[0]) {
				v := math.NaN()
				if len(g.Samples) > 0 {
					v = g.Samples[0].V
				}
				return fmt.Sprintf("%s: got %v, expected %s", w.labels, v, fmtVal(w.vals[0]))
			}
			continue
		}
		at := map[int64]float64{}
		for _, p := range g.Samples {
			at[p.T] = p.V
		}
		for k, v := range w.vals {
			t := start + int64(k)*stepMs
			gv, has := at[t]
			switch {
			case v == nil && has:
				return fmt.Sprintf("%s at %ds: got %v, expected no point", w.labels, t/1000, gv)
			case v != nil && !has:
				return fmt.Sprintf("%s at %ds: no point, expected %s", w.labels, t/1000, fmtVal(v))
			case v != nil && !near(gv, *v):
				return fmt.Sprintf("%s at %ds: got %v, expected %s", w.labels, t/1000, gv, fmtVal(v))
			}
		}
		if len(g.Samples) > len(w.vals) {
			return fmt.Sprintf("%s: got %d points, expected at most %d", w.labels, len(g.Samples), len(w.vals))
		}
	}
	return ""
}

func indexOf(ss []string, s string) int {
	for i, x := range ss {
		if x == s {
			return i
		}
	}
	return -1
}

var callRe = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*(?:\(|(?i:by|without)\s*\()`)

var notFeatures = map[string]bool{"by": true, "without": true, "on": true, "ignoring": true, "group_left": true, "group_right": true,
	"bool": true, "and": true, "or": true, "unless": true, "offset": true, "start": true, "end": true}

// Features names the functions and aggregations an expression uses, or
// the kind of expression it is when it uses none.
func Features(expr string) []string {
	seen := map[string]bool{}
	var out []string
	clean := stripStrings(expr)
	for _, m := range callRe.FindAllStringSubmatch(clean, -1) {
		n := strings.ToLower(m[1])
		if notFeatures[n] || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if strings.Contains(clean, "@") {
		out = append(out, "@ modifier")
	}
	if regexp.MustCompile(`\[[^\]]*:[^\]]*\]`).MatchString(clean) {
		out = append(out, "subqueries")
	}
	if regexp.MustCompile(`\boffset\b`).MatchString(clean) {
		out = append(out, "offset")
	}
	if regexp.MustCompile(`\b(on|ignoring|group_left|group_right)\b`).MatchString(clean) {
		out = append(out, "vector matching")
	}
	if regexp.MustCompile(`\b(and|or|unless)\b`).MatchString(clean) {
		out = append(out, "set operators")
	}
	if len(out) == 0 {
		if regexp.MustCompile(`[-+*/%^<>=!]|\batan2\b`).MatchString(clean) {
			out = append(out, "operators")
		} else {
			out = append(out, "selectors and literals")
		}
	}
	return out
}

func stripStrings(s string) string {
	var b strings.Builder
	in := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case in != 0:
			if c == '\\' {
				i++
				continue
			}
			if c == in {
				in = 0
				b.WriteString(`""`)
			}
		case c == '"' || c == '\'' || c == '`':
			in = c
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
