package containers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
)

// LogOptions select and search container logs.
type LogOptions struct {
	// Tail is the number of most recent lines read from Docker (1–10000).
	Tail int
	// Since and Until limit the time range; zero means no limit.
	Since, Until time.Time
	// Timestamps keeps Docker's RFC 3339 timestamp at the start of each line.
	Timestamps bool
	// Stream is stdout, stderr or both.
	Stream string
	// Search keeps only matching lines: a substring, or a regular
	// expression when Regex is set.
	Search     string
	Regex      bool
	IgnoreCase bool
	// Invert keeps the lines that do not match.
	Invert bool
}

// Logs is a log excerpt and how it was filtered.
type Logs struct {
	Logs string `json:"logs"`
	// Lines is the number of lines read; Matched the number returned.
	Lines   int  `json:"lines"`
	Matched int  `json:"matched"`
	Limited bool `json:"limited"`
}

// ParseLogOptions reads tail, since, until, timestamps, stream, q, regex,
// ignoreCase and invert query parameters. since and until accept a duration
// before now (15m, 2h, 7d) or an RFC 3339 time.
func ParseLogOptions(q url.Values) (LogOptions, error) {
	o := LogOptions{Tail: 500, Timestamps: q.Get("timestamps") != "false", Stream: "both", Search: q.Get("q"), Regex: q.Get("regex") == "true", IgnoreCase: q.Get("ignoreCase") == "true", Invert: q.Get("invert") == "true"}
	if v := q.Get("tail"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 10000 {
			return o, errors.New("tail must be from 1 to 10000 lines")
		}
		o.Tail = n
	}
	for name, target := range map[string]*time.Time{"since": &o.Since, "until": &o.Until} {
		v := q.Get(name)
		if v == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			*target = t
			continue
		}
		days, isDays := strings.CutSuffix(v, "d")
		var d time.Duration
		var err error
		if isDays {
			var n int
			n, err = strconv.Atoi(days)
			d = time.Duration(n) * 24 * time.Hour
		} else {
			d, err = time.ParseDuration(v)
		}
		if err != nil || d <= 0 || d > 366*24*time.Hour {
			return o, errors.New(name + " must be a duration such as 15m, 2h or 7d, or an RFC 3339 time")
		}
		*target = time.Now().Add(-d)
	}
	switch q.Get("stream") {
	case "", "both":
	case "stdout", "stderr":
		o.Stream = q.Get("stream")
	default:
		return o, errors.New("stream must be stdout, stderr or both")
	}
	if len(o.Search) > 500 {
		return o, errors.New("Search for at most 500 characters")
	}
	if _, err := o.matcher(); err != nil {
		return o, err
	}
	return o, nil
}

func (o LogOptions) matcher() (func(string) bool, error) {
	if o.Search == "" {
		return func(string) bool { return true }, nil
	}
	pattern := o.Search
	if !o.Regex {
		pattern = regexp.QuoteMeta(pattern)
	}
	if o.IgnoreCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, errors.New("Invalid regular expression: " + strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return func(line string) bool { return re.MatchString(line) != o.Invert }, nil
}

// Query is Docker's logs query for these options.
func (o LogOptions) Query() string { return o.query() }

// query is Docker's logs query for these options. Docker always adds
// timestamps here so merged service logs can be ordered.
func (o LogOptions) query() string {
	q := url.Values{"tail": {strconv.Itoa(o.Tail)}, "timestamps": {"true"}, "stdout": {strconv.FormatBool(o.Stream != "stderr")}, "stderr": {strconv.FormatBool(o.Stream != "stdout")}}
	if !o.Since.IsZero() {
		q.Set("since", strconv.FormatInt(o.Since.Unix(), 10))
	}
	if !o.Until.IsZero() {
		q.Set("until", strconv.FormatInt(o.Until.Unix(), 10))
	}
	return q.Encode()
}

// LogLine is one timestamped line of a container's log.
type LogLine struct {
	At     string
	Prefix string
	Text   string
}

// ReadLogs reads a container's recent log lines with Docker's timestamps.
func ReadLogs(ctx context.Context, e *Engine, id string, o LogOptions) ([]LogLine, error) {
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/logs?"+o.query(), nil)
	if err != nil {
		return nil, err
	}
	text := strings.TrimRight(DecodeLogs(b), "\n")
	if text == "" {
		return []LogLine{}, nil
	}
	raw := strings.Split(text, "\n")
	out := make([]LogLine, 0, len(raw))
	for _, line := range raw {
		at, rest, ok := strings.Cut(strings.TrimSuffix(line, "\r"), " ")
		if !ok || len(at) < 20 || at[4] != '-' {
			at, rest = "", strings.TrimSuffix(line, "\r")
		}
		out = append(out, LogLine{At: at, Text: rest})
	}
	return out, nil
}

// FormatLogs filters lines and renders them. Lines from several containers
// are merged in time order.
func FormatLogs(lines []LogLine, o LogOptions, limited bool) Logs {
	match, _ := o.matcher()
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At < lines[j].At })
	var b strings.Builder
	result := Logs{Lines: len(lines), Limited: limited}
	for _, l := range lines {
		text := l.Text
		if l.Prefix != "" {
			text = l.Prefix + " | " + text
		}
		if !match(text) {
			continue
		}
		result.Matched++
		if o.Timestamps && l.At != "" {
			b.WriteString(l.At)
			b.WriteByte(' ')
		}
		b.WriteString(text)
		b.WriteByte('\n')
	}
	result.Logs = b.String()
	return result
}

func (m *Module) logs(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r) {
		return
	}
	if _, ok := settings.Require(w, r, m.DB, func(g settings.General) string { return g.LogsRole }, "Logs"); !ok {
		return
	}
	o, err := ParseLogOptions(r.URL.Query())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	lines, err := ReadLogs(r.Context(), e, r.PathValue("container"), o)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, FormatLogs(lines, o, len(lines) >= o.Tail))
}

// Masked replaces the value in KEY=value environment entries.
const Masked = "••••••"

func (m *Module) inspect(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r) {
		return
	}
	g, ok := settings.Require(w, r, m.DB, func(g settings.General) string { return g.InspectRole }, "Inspections")
	if !ok {
		return
	}
	reveal := r.URL.Query().Get("reveal") == "true"
	if reveal && (g.MaskEnvironment || platform.CurrentUser(r).Role != "admin") {
		platform.Error(w, 403, "Only administrators may reveal environment values, and only when Settings allow it")
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/"+r.PathValue("container")+"/json", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var data map[string]any
	if json.Unmarshal(b, &data) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	action := "container.inspect"
	if reveal {
		action = "container.inspect.reveal"
	} else {
		MaskEnvironment(data)
	}
	platform.Audit(m.DB, r, action, r.PathValue("container"), "success")
	w.Header().Set("X-WMI-Environment", map[bool]string{true: "revealed", false: "masked"}[reveal])
	platform.JSON(w, 200, data)
}

// MaskEnvironment hides environment values in a container inspection,
// keeping the names.
func MaskEnvironment(data map[string]any) {
	config, _ := data["Config"].(map[string]any)
	if config == nil {
		return
	}
	if env, ok := config["Env"].([]any); ok {
		for i, v := range env {
			if s, ok := v.(string); ok {
				if key, _, found := strings.Cut(s, "="); found {
					env[i] = key + "=" + Masked
				}
			}
		}
	}
}

// Processes is a container's process list, as docker top shows it.
type Processes struct {
	Titles    []string   `json:"titles"`
	Processes [][]string `json:"processes"`
}

// processes lists a running container's processes (docker top), for
// operators and above, or people with the processes permission.
func (m *Module) processes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") || !validID(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/"+r.PathValue("container")+"/top", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var top struct {
		Titles    []string   `json:"Titles"`
		Processes [][]string `json:"Processes"`
	}
	if json.Unmarshal(b, &top) != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	out := Processes{Titles: top.Titles, Processes: top.Processes}
	if out.Titles == nil {
		out.Titles = []string{}
	}
	if out.Processes == nil {
		out.Processes = [][]string{}
	}
	platform.JSON(w, 200, out)
}
