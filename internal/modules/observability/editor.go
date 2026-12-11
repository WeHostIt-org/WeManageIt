package observability

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/traceql"
)

// The query editors' help: checking a query as it is typed (with the
// error's position), formatting it, and the functions with their help.

// EditorCheckInput is a query to check.
type EditorCheckInput struct {
	Language string `json:"language"` // promql, logql, traceql
	Query    string `json:"query"`
	// Format asks for the query in its standard layout.
	Format bool `json:"format"`
}

// EditorProblem is what is wrong with a query and where (0-based byte
// offsets into the query; End is exclusive).
type EditorProblem struct {
	Message string `json:"message"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
}

// EditorCheck is a check's answer.
type EditorCheck struct {
	Valid     bool           `json:"valid"`
	Problem   *EditorProblem `json:"problem,omitempty"`
	Formatted string         `json:"formatted,omitempty"`
}

// EditorFunction is one function, aggregation, stage or keyword with its
// help.
type EditorFunction struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
	Doc       string `json:"doc"`
	Kind      string `json:"kind"`
}

func (m *Module) registerEditor(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/observe/editor/check", m.editorCheck)
	mux.HandleFunc("GET /api/observe/editor/functions", m.editorFunctions)
}

var atChar = regexp.MustCompile(`\s*\(?at character (\d+)\)?$`)

// varRe finds dashboard variables: $name, ${name}, ${name:fmt}, [[name]].
var varRe = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*(?::[A-Za-z0-9_]+)?\}|\$[A-Za-z_][A-Za-z0-9_]*|\[\[[A-Za-z_][A-Za-z0-9_]*\]\]`)

// withoutVariables replaces variables outside quotes with a stand-in of the
// same length or shorter padded with spaces, so a variable does not read as
// an error and positions stay where they were: a duration inside [ ] or
// after offset, 1 elsewhere.
func withoutVariables(q string) string {
	locs := varRe.FindAllStringIndex(q, -1)
	if len(locs) == 0 {
		return q
	}
	b := []byte(q)
	for _, l := range locs {
		if inQuotes(q, l[0]) {
			continue
		}
		stand := "1"
		before := strings.TrimRight(q[:l[0]], " ")
		if strings.HasSuffix(before, "[") || strings.HasSuffix(before, ":") || strings.HasSuffix(strings.ToLower(before), "offset") {
			stand = "5m"
		}
		n := l[1] - l[0]
		if len(stand) > n {
			stand = stand[:1]
		}
		copy(b[l[0]:l[1]], stand+strings.Repeat(" ", n-len(stand)))
	}
	return string(b)
}

func inQuotes(s string, pos int) bool {
	var q byte
	for i := 0; i < pos; i++ {
		c := s[i]
		switch {
		case q != 0 && c == '\\' && q != '`':
			i++
		case q != 0 && c == q:
			q = 0
		case q == 0 && (c == '"' || c == '\'' || c == '`'):
			q = c
		}
	}
	return q != 0
}

// checkQuery parses a query and returns its problem or its standard form.
func checkQuery(lang, q string) (EditorCheck, bool) {
	text := withoutVariables(q)
	var formatted string
	var err error
	offset := 0
	switch lang {
	case "promql":
		var e promql.Expr
		if e, err = promql.Parse(text); err == nil {
			formatted = e.String()
		}
	case "logql":
		// LogQL reads the query without its leading spaces.
		offset = len(text) - len(strings.TrimLeft(text, " \t\r\n"))
		var e *logql.Query
		if e, err = logql.Parse(text); err == nil && !e.IsMetric() {
			formatted = e.Log.String()
		}
	case "traceql":
		var e *traceql.Query
		if e, err = traceql.Parse(text); err == nil {
			formatted = e.String()
		}
	default:
		return EditorCheck{}, false
	}
	if strings.TrimSpace(q) == "" {
		return EditorCheck{Valid: true}, true
	}
	if err != nil {
		msg := err.Error()
		start := len(q)
		if m := atChar.FindStringSubmatchIndex(msg); m != nil {
			n, _ := strconv.Atoi(msg[m[2]:m[3]])
			start = min(max(n-1+offset, 0), len(q))
			msg = msg[:m[0]]
		}
		end := start
		// Underline the word at the position.
		for end < len(q) && !strings.ContainsRune(" \t\r\n(){}[],|", rune(q[end])) {
			end++
		}
		if end == start {
			if start > 0 && start == len(q) {
				start--
			}
			end = min(start+1, len(q))
		}
		return EditorCheck{Problem: &EditorProblem{Message: msg, Start: start, End: end}}, true
	}
	// A formatted query with variables would show their stand-ins; only
	// queries without variables are formatted.
	if text != q {
		formatted = ""
	}
	return EditorCheck{Valid: true, Formatted: formatted}, true
}

func (m *Module) editorCheck(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in EditorCheckInput
	if !platform.Decode(w, r, &in) {
		return
	}
	res, ok := checkQuery(strings.ToLower(in.Language), in.Query)
	if !ok {
		platform.Error(w, 400, "language must be promql, logql or traceql")
		return
	}
	if !in.Format {
		res.Formatted = ""
	}
	platform.JSON(w, 200, res)
}

func (m *Module) editorFunctions(w http.ResponseWriter, r *http.Request) {
	if !signedIn(w, r) {
		return
	}
	var out []EditorFunction
	switch strings.ToLower(r.URL.Query().Get("language")) {
	case "promql":
		for _, d := range promql.Docs() {
			out = append(out, EditorFunction(d))
		}
	case "logql":
		out = logqlHelp
	case "traceql":
		out = traceqlHelp
	default:
		platform.Error(w, 400, "language must be promql, logql or traceql")
		return
	}
	platform.JSON(w, 200, out)
}

var logqlHelp = []EditorFunction{
	{"json", `| json [label="path", ...]`, "Extracts the JSON fields of each line as labels, or only the ones named (path such as request.path or items[0]).", "parser"},
	{"logfmt", `| logfmt [--strict] [--keep-empty] [label="key", ...]`, "Extracts key=value pairs as labels, or only the ones named.", "parser"},
	{"regexp", `| regexp "(?P<name>re)"`, "Extracts the named groups of a regular expression as labels.", "parser"},
	{"pattern", `| pattern "<ip> - <_> <status>"`, "Extracts labels by position: <name> captures up to the next literal text, <_> skips.", "parser"},
	{"unpack", `| unpack`, "Unpacks JSON lines packed with their labels.", "parser"},
	{"line_format", `| line_format "{{.label}} …"`, "Rewrites each line from a template.", "stage"},
	{"label_format", `| label_format new=old, name="{{.a}}"`, "Renames labels, or sets them from a template.", "stage"},
	{"drop", `| drop label, ...`, "Removes labels.", "stage"},
	{"keep", `| keep label, ...`, "Keeps only the labels named.", "stage"},
	{"decolorize", `| decolorize`, "Removes terminal colour codes from each line.", "stage"},
	{"unwrap", `| unwrap label | unwrap duration(label) | unwrap bytes(label)`, "Uses a label's value as the sample value of a range aggregation.", "stage"},
	{"ip", `|= ip("10.0.0.0/8")   | label = ip("192.168.1.1-192.168.1.9")`, "Matches addresses in a prefix or range, in the line or a label.", "filter"},
	{"|>", `|> "<_> status=500 <_>"`, "Keeps lines matching a pattern, where <_> stands for any text.", "filter"},
	{"!>", `!> "<_> health check <_>"`, "Drops lines matching a pattern.", "filter"},
	{"count_over_time", "count_over_time({…}[range])", "Number of lines of each stream in the range.", "range"},
	{"rate", "rate({…}[range])", "Lines per second of each stream in the range.", "range"},
	{"bytes_over_time", "bytes_over_time({…}[range])", "Bytes of each stream's lines in the range.", "range"},
	{"bytes_rate", "bytes_rate({…}[range])", "Bytes per second of each stream's lines in the range.", "range"},
	{"absent_over_time", "absent_over_time({…}[range])", "1 when the range holds no lines.", "range"},
	{"sum_over_time", "sum_over_time({…} | unwrap label [range])", "Sum of the unwrapped values in the range.", "range"},
	{"avg_over_time", "avg_over_time({…} | unwrap label [range])", "Average of the unwrapped values in the range.", "range"},
	{"min_over_time", "min_over_time({…} | unwrap label [range])", "Smallest unwrapped value in the range.", "range"},
	{"max_over_time", "max_over_time({…} | unwrap label [range])", "Largest unwrapped value in the range.", "range"},
	{"quantile_over_time", "quantile_over_time(φ, {…} | unwrap label [range])", "The φ-quantile of the unwrapped values in the range.", "range"},
	{"first_over_time", "first_over_time({…} | unwrap label [range])", "Oldest unwrapped value in the range.", "range"},
	{"last_over_time", "last_over_time({…} | unwrap label [range])", "Newest unwrapped value in the range.", "range"},
	{"default", `{{ .label | default "none" }}`, "The value, or the fallback when it is empty.", "template"},
	{"replace", `{{ .label | replace "old" "new" }}`, "Replaces every occurrence of old with new.", "template"},
	{"trunc", `{{ .label | trunc 20 }}`, "The first n characters (the last n when negative).", "template"},
	{"title", `{{ .label | title }}`, "Capitalizes each word.", "template"},
	{"printf", `{{ printf "%s=%s" .a .b }}`, "Formats values.", "template"},
	{"date", `{{ __timestamp__ | date "15:04:05" }}`, "Formats a time with a Go layout.", "template"},
	{"regexReplaceAll", `{{ regexReplaceAll "re" .label "$1" }}`, "Replaces matches of a regular expression.", "template"},
}

var traceqlHelp = []EditorFunction{
	{"name", `{ name = "GET /" }`, "The span's name.", "intrinsic"},
	{"status", `{ status = error }`, "ok, error or unset.", "intrinsic"},
	{"duration", `{ duration > 500ms }`, "How long the span took.", "intrinsic"},
	{"kind", `{ kind = server }`, "server, client, producer, consumer, internal or unspecified.", "intrinsic"},
	{"statusMessage", `{ statusMessage =~ "time.*" }`, "The span's status message.", "intrinsic"},
	{"traceDuration", `{ traceDuration > 2s }`, "How long the whole trace took.", "intrinsic"},
	{"rootName", `{ rootName = "GET /" }`, "The name of the trace's root span.", "intrinsic"},
	{"rootServiceName", `{ rootServiceName = "web" }`, "The service of the trace's root span.", "intrinsic"},
	{"span.", `{ span.http.route = "/" }`, "An attribute of the span.", "scope"},
	{"resource.", `{ resource.service.name = "web" }`, "An attribute of the span's resource; resource.wmi_environment is the sending Server.", "scope"},
	{".", `{ .http.status_code >= 500 }`, "An attribute of the span or of its resource.", "scope"},
	{">>", `{ A } >> { B }`, "Spans matching B below a span matching A.", "operator"},
	{">", `{ A } > { B }`, "Spans matching B whose parent matches A.", "operator"},
	{"<<", `{ A } << { B }`, "Spans matching B above a span matching A.", "operator"},
	{"<", `{ A } < { B }`, "Spans matching B that are the parent of a span matching A.", "operator"},
	{"~", `{ A } ~ { B }`, "Spans matching B beside a span matching A (same parent).", "operator"},
	{"count", `| count() > 2`, "Keeps span sets with more than n spans.", "pipeline"},
	{"avg", `| avg(duration) > 1s`, "Average of an attribute over the span set.", "pipeline"},
	{"min", `| min(duration) > 1s`, "Smallest value of an attribute in the span set.", "pipeline"},
	{"max", `| max(duration) > 1s`, "Largest value of an attribute in the span set.", "pipeline"},
	{"sum", `| sum(span.bytes) > 1000`, "Sum of an attribute over the span set.", "pipeline"},
	{"by", `| by(resource.service.name)`, "Splits the span set by an attribute's value.", "pipeline"},
}
