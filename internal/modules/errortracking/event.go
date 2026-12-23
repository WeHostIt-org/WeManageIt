package errortracking

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// This file reads events as client libraries send them. The format is the
// public one they document; libraries differ in the details (a list or an
// object with values, a time as text or a number), so an event is read from
// plain JSON, taking what is there and leaving out what is not understood.

// Limits of one event. What is beyond them is cut, not refused.
const (
	maxEvent      = 1 << 20
	maxText       = 2000
	maxFrames     = 100
	maxExceptions = 10
	maxCrumbs     = 100
	maxKeys       = 50
	maxDepth      = 4
)

// Frame is one call of a stack trace.
type Frame struct {
	Function string `json:"function"`
	Module   string `json:"module,omitempty"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column,omitempty"`
	// InApp marks the application's own code.
	InApp   bool              `json:"inApp"`
	Before  []string          `json:"before,omitempty"`
	Code    string            `json:"code,omitempty"`
	After   []string          `json:"after,omitempty"`
	Vars    map[string]string `json:"vars,omitempty"`
	Mapped  bool              `json:"mapped,omitempty"`
	address string
}

// Exception is one error of an event; the last caused the event, those
// before it caused the next.
type Exception struct {
	Type    string  `json:"type"`
	Value   string  `json:"value"`
	Module  string  `json:"module,omitempty"`
	Handled *bool   `json:"handled,omitempty"`
	Frames  []Frame `json:"frames"`
}

// Crumb is something that happened before the error.
type Crumb struct {
	At       *time.Time        `json:"at,omitempty"`
	Category string            `json:"category"`
	Level    string            `json:"level,omitempty"`
	Message  string            `json:"message"`
	Data     map[string]string `json:"data,omitempty"`
}

// Request is the web request an error happened in.
type Request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Data    string            `json:"data,omitempty"`
}

// Event is an error as it is kept.
type Event struct {
	ID          string            `json:"id"`
	At          time.Time         `json:"at"`
	Platform    string            `json:"platform"`
	Level       string            `json:"level"`
	Environment string            `json:"environment"`
	Release     string            `json:"release"`
	Logger      string            `json:"logger,omitempty"`
	Transaction string            `json:"transaction,omitempty"`
	Server      string            `json:"server,omitempty"`
	Library     string            `json:"library,omitempty"`
	Message     string            `json:"message,omitempty"`
	Exceptions  []Exception       `json:"exceptions"`
	Crumbs      []Crumb           `json:"crumbs"`
	Request     *Request          `json:"request,omitempty"`
	User        map[string]string `json:"user,omitempty"`
	Tags        map[string]string `json:"tags"`
	Contexts    map[string]string `json:"contexts,omitempty"`
	Extra       map[string]string `json:"extra,omitempty"`
	TraceID     string            `json:"traceId,omitempty"`

	fingerprint []string
	template    string            // the message before its values went in
	person      string            // who it happened to, only ever hashed
	debugIDs    map[string]string // file -> debug ID of its source map
}

type object = map[string]any

func obj(v any) object { o, _ := v.(object); return o }

// values reads a list, or the values of an object that wraps one.
func values(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	if o := obj(v); o != nil {
		if l, ok := o["values"].([]any); ok {
			return l
		}
		if o["values"] == nil && len(o) > 0 {
			return []any{o}
		}
	}
	return nil
}

// clip keeps at most n characters of a text, without control characters
// other than newlines and tabs.
func clip(s string, n int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if strings.IndexFunc(s, hidden) >= 0 {
		s = strings.Map(func(r rune) rune {
			if hidden(r) {
				return -1
			}
			return r
		}, s)
	}
	if len(s) <= n {
		return s
	}
	i := 0
	for at := range s {
		if i == n {
			return s[:at] + "…"
		}
		i++
	}
	return s
}

// hidden are characters that could disguise a text, such as those that
// reverse its direction.
func hidden(r rune) bool {
	return (unicode.IsControl(r) && r != '\n' && r != '\t') || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

func line(s string, n int) string { return clip(strings.Join(strings.Fields(s), " "), n) }

func text(v any, n int) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return clip(x, n)
	case json.Number:
		return clip(x.String(), n)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return clip(string(b), n)
}

func number(v any) int {
	f := decimal(v)
	if f < 0 || f > math.MaxInt32 {
		return 0
	}
	return int(f)
}

func decimal(v any) float64 {
	s := ""
	switch x := v.(type) {
	case json.Number:
		s = x.String()
	case string:
		s = x
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

func moment(v any) (time.Time, bool) {
	if s, ok := v.(string); ok {
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC(), true
			}
		}
	}
	if f := decimal(v); f > 0 && f < 1e11 {
		sec, part := math.Modf(f)
		return time.Unix(int64(sec), int64(part*1e9)).UTC(), true
	}
	return time.Time{}, false
}

// flat turns an object, or a list of pairs, into names and texts. Nested
// values become names with dots, so rules about names reach them.
func flat(v any, limit int) map[string]string {
	out := map[string]string{}
	var add func(name string, v any, depth int)
	add = func(name string, v any, depth int) {
		if len(out) >= limit {
			return
		}
		switch x := v.(type) {
		case object:
			if depth < maxDepth {
				for _, k := range keys(x) {
					add(strings.TrimPrefix(name+"."+line(k, 100), "."), x[k], depth+1)
				}
				return
			}
			v = "…"
		case []any:
			if depth < maxDepth {
				for i, e := range x {
					if i == 20 {
						break
					}
					add(name+"."+strconv.Itoa(i), e, depth+1)
				}
				return
			}
			v = "…"
		}
		if name != "" {
			out[name] = text(v, maxText)
		}
	}
	if pairs, ok := v.([]any); ok {
		for _, p := range pairs {
			if pair, ok := p.([]any); ok && len(pair) == 2 {
				add(line(text(pair[0], 100), 100), pair[1], 1)
			}
		}
		return out
	}
	add("", v, 0)
	return out
}

func keys(o object) []string {
	out := make([]string, 0, len(o))
	for k := range o {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	hex32  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	levels = map[string]string{"fatal": "fatal", "critical": "fatal", "error": "error", "warning": "warning", "warn": "warning", "info": "info", "log": "info", "debug": "debug"}
)

var errEvent = errors.New("the event is not valid JSON")

// parseEvent reads an event a client library sent.
func parseEvent(raw []byte, now time.Time) (*Event, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var in object
	if err := d.Decode(&in); err != nil || in == nil {
		return nil, errEvent
	}
	e := &Event{
		ID:       strings.ToLower(strings.ReplaceAll(text(in["event_id"], 40), "-", "")),
		Platform: line(text(in["platform"], 40), 40), Level: levels[strings.ToLower(text(in["level"], 20))],
		Environment: line(text(in["environment"], 64), 64), Release: line(text(in["release"], 200), 200),
		Logger: line(text(in["logger"], 200), 200), Transaction: line(text(in["transaction"], 300), 300), Server: line(text(in["server_name"], 200), 200),
		Tags: flat(in["tags"], maxKeys), Extra: flat(in["extra"], maxKeys), Exceptions: []Exception{}, Crumbs: []Crumb{}, debugIDs: map[string]string{},
	}
	if !hex32.MatchString(e.ID) {
		e.ID = ""
	}
	if e.Level == "" {
		e.Level = "error"
	}
	if e.Environment == "" {
		e.Environment = "production"
	}
	// A clock that is far off would hide the event or keep it for ever.
	var ok bool
	if e.At, ok = moment(in["timestamp"]); !ok || e.At.After(now.Add(time.Minute)) || e.At.Before(now.Add(-24*time.Hour)) {
		e.At = now.UTC()
	}
	if sdk := obj(in["sdk"]); sdk != nil {
		e.Library = line(text(sdk["name"], 80)+" "+text(sdk["version"], 40), 120)
	}
	if log := obj(in["logentry"]); log != nil {
		e.template = text(log["message"], maxText)
		if e.Message = text(log["formatted"], maxText); e.Message == "" {
			e.Message = e.template
		}
	}
	if m, isText := in["message"].(string); isText && e.Message == "" {
		e.Message = clip(m, maxText)
	} else if m := obj(in["message"]); m != nil && e.Message == "" {
		e.Message = text(m["formatted"], maxText)
	}
	list := values(in["exception"])
	if len(list) > maxExceptions {
		list = list[len(list)-maxExceptions:]
	}
	for _, v := range list {
		o := obj(v)
		if o == nil {
			continue
		}
		x := Exception{Type: line(text(o["type"], 200), 200), Value: text(o["value"], maxText), Module: line(text(o["module"], 200), 200), Frames: frames(o["stacktrace"])}
		if h, ok := obj(o["mechanism"])["handled"].(bool); ok {
			x.Handled = &h
		}
		e.Exceptions = append(e.Exceptions, x)
	}
	// A message may carry a stack trace of its own, in its thread.
	if len(e.Exceptions) == 0 {
		traces := []any{in["stacktrace"]}
		for _, t := range values(in["threads"]) {
			if o := obj(t); o["crashed"] == true || o["current"] == true {
				traces = append(traces, o["stacktrace"])
			}
		}
		for _, t := range traces {
			if f := frames(t); len(f) > 0 {
				e.Exceptions = append(e.Exceptions, Exception{Value: e.Message, Frames: f})
				break
			}
		}
	}
	crumbs := values(in["breadcrumbs"])
	if len(crumbs) > maxCrumbs {
		crumbs = crumbs[len(crumbs)-maxCrumbs:]
	}
	for _, v := range crumbs {
		o := obj(v)
		if o == nil {
			continue
		}
		c := Crumb{Category: line(text(o["category"], 80), 80), Level: levels[strings.ToLower(text(o["level"], 20))], Message: text(o["message"], 500), Data: flat(o["data"], 10)}
		if c.Category == "" {
			c.Category = line(text(o["type"], 80), 80)
		}
		if at, ok := moment(o["timestamp"]); ok {
			c.At = &at
		}
		e.Crumbs = append(e.Crumbs, c)
	}
	if o := obj(in["request"]); o != nil {
		e.Request = &Request{Method: line(text(o["method"], 10), 10), URL: text(o["url"], maxText), Headers: flat(o["headers"], maxKeys), Data: text(o["data"], maxText)}
		if q := text(o["query_string"], maxText); q != "" && !strings.Contains(e.Request.URL, "?") && obj(o["query_string"]) == nil && !strings.HasPrefix(q, "[") {
			e.Request.URL = clip(e.Request.URL+"?"+strings.TrimPrefix(q, "?"), maxText)
		}
	}
	if o := obj(in["user"]); o != nil {
		e.User = flat(o, 20)
		for _, k := range []string{"id", "email", "username", "ip_address"} {
			if v := e.User[k]; v != "" && v != "{{auto}}" {
				e.person = k + ":" + v
				break
			}
		}
	}
	contexts := obj(in["contexts"])
	if t := strings.ToLower(text(obj(contexts["trace"])["trace_id"], 40)); hex32.MatchString(t) {
		e.TraceID = t
	}
	shown := object{}
	for _, k := range keys(contexts) {
		if k != "trace" {
			shown[k] = contexts[k]
		}
	}
	e.Contexts = flat(shown, 80)
	for i, v := range values(in["fingerprint"]) {
		if i == 10 {
			break
		}
		if s := text(v, 200); s != "" {
			e.fingerprint = append(e.fingerprint, s)
		}
	}
	images, _ := obj(in["debug_meta"])["images"].([]any)
	for i, v := range images {
		if o := obj(v); i < 200 && o["type"] == "sourcemap" {
			if id := debugID(text(o["debug_id"], 40)); id != "" {
				e.debugIDs[text(o["code_file"], maxText)] = id
			}
		}
	}
	if len(e.Exceptions) == 0 && strings.TrimSpace(e.Message) == "" {
		return nil, errors.New("the event has neither an exception nor a message")
	}
	return e, nil
}

// debugID is a source map's ID in one spelling, or empty.
func debugID(s string) string {
	s = strings.ToLower(strings.ReplaceAll(s, "-", ""))
	if _, err := hex.DecodeString(s); err != nil || len(s) != 32 {
		return ""
	}
	return s
}

// frames reads a stack trace: the oldest call first. Of a very long one the
// middle is left out.
func frames(v any) []Frame {
	list, _ := obj(v)["frames"].([]any)
	if len(list) > maxFrames {
		list = append(append([]any{}, list[:maxFrames/4]...), list[len(list)-maxFrames*3/4:]...)
	}
	out := []Frame{}
	for _, v := range list {
		o := obj(v)
		if o == nil {
			continue
		}
		f := Frame{Function: line(text(o["function"], 300), 300), Module: line(text(o["module"], 300), 300), File: line(text(o["filename"], 500), 500),
			Line: number(o["lineno"]), Column: number(o["colno"]), Code: text(o["context_line"], 300), Before: source(o["pre_context"]), After: source(o["post_context"]),
			Vars: flat(o["vars"], 20), address: line(text(o["abs_path"], 1000), 1000)}
		if f.File == "" {
			f.File = clip(f.address, 500)
		}
		if f.address == "" {
			f.address = f.File
		}
		if f.File == "" {
			f.File = line(text(o["package"], 300), 300)
		}
		// Code is the application's unless the library says otherwise.
		in, said := o["in_app"].(bool)
		f.InApp = in || !said
		out = append(out, f)
	}
	return out
}

func source(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	for i, l := range list {
		if i == 10 {
			break
		}
		out = append(out, text(l, 300))
	}
	return out
}

// envelopeItem is one part of an envelope.
type envelopeItem struct {
	kind string
	body []byte
}

// parseEnvelope reads an envelope: a line of JSON, then for each item a
// line of JSON and its payload, of the length it gives or up to the end of
// the line.
func parseEnvelope(b []byte) (id string, items []envelopeItem, err error) {
	cut := func() []byte {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			l := b
			b = nil
			return l
		}
		l := b[:i]
		b = b[i+1:]
		return l
	}
	var head struct {
		ID string `json:"event_id"`
	}
	if json.Unmarshal(cut(), &head) != nil {
		return "", nil, errors.New("the envelope's header is not valid JSON")
	}
	for len(b) > 0 {
		l := bytes.TrimSpace(cut())
		if len(l) == 0 {
			continue
		}
		var h struct {
			Type   string `json:"type"`
			Length *int   `json:"length"`
		}
		if json.Unmarshal(l, &h) != nil || h.Type == "" {
			return head.ID, items, errors.New("an item's header is not valid JSON")
		}
		var body []byte
		if h.Length == nil {
			body = cut()
		} else {
			if *h.Length < 0 || *h.Length > len(b) {
				return head.ID, items, errors.New("an item is shorter than its length")
			}
			body, b = b[:*h.Length], b[*h.Length:]
			if len(b) > 0 && b[0] == '\n' {
				b = b[1:]
			}
		}
		if len(items) == 100 {
			return head.ID, items, errors.New("the envelope has too many items")
		}
		items = append(items, envelopeItem{h.Type, body})
	}
	return head.ID, items, nil
}
