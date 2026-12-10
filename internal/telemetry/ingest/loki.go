package ingest

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/snappy"

	"wemanageit/internal/telemetry/model"
)

// The Loki push API (POST /loki/api/v1/push), as log shippers send it:
//
//	JSON: {"streams":[{"stream":{"app":"web"},"values":[["<unix ns>","line",{"trace_id":"…"}]]}]}
//	      (older senders: "labels":"{app=\"web\"}" and "entries":[{"ts":"RFC 3339","line":"…"}])
//	protobuf, snappy block-compressed:
//	  PushRequest: streams=1
//	  StreamAdapter: labels=1 (string) entries=2 hash=3
//	  EntryAdapter: timestamp=1 (Timestamp: seconds=1 nanos=2) line=2 structuredMetadata=3
//	  LabelPairAdapter: name=1 value=2
//
// Stream labels become the log stream's labels; structured metadata is kept
// as the line's attributes. Lines without a level label get one detected
// from the text.

// DecodeLokiPush decodes a push body (already gunzipped when it was JSON
// with Content-Encoding: gzip). Streams with invalid labels are rejected
// and reported; the rest are kept.
func DecodeLokiPush(contentType string, body []byte) (Batch, PushReport, error) {
	var rep PushReport
	var b Batch
	if strings.Contains(strings.ToLower(contentType), "json") {
		if err := lokiJSON(body, &b, &rep); err != nil {
			return Batch{}, rep, err
		}
	} else {
		n, err := snappy.DecodedLen(body)
		if err != nil {
			return Batch{}, rep, fmt.Errorf("ingest: loki: snappy: %w", err)
		}
		if n > MaxDecodedBytes {
			return Batch{}, rep, ErrTooLarge
		}
		raw, err := snappy.Decode(nil, body)
		if err != nil {
			return Batch{}, rep, fmt.Errorf("ingest: loki: snappy: %w", err)
		}
		if err := lokiProto(raw, &b, &rep); err != nil {
			return Batch{}, rep, fmt.Errorf("ingest: loki: %w", err)
		}
	}
	rep.Accepted += len(b.Logs)
	return b, rep, nil
}

type lokiStream struct {
	Stream  map[string]string `json:"stream"`
	Values  [][]any           `json:"values"`
	Labels  string            `json:"labels"`
	Entries []struct {
		TS   string `json:"ts"`
		Line string `json:"line"`
	} `json:"entries"`
}

func lokiJSON(body []byte, b *Batch, rep *PushReport) error {
	var req struct {
		Streams []lokiStream `json:"streams"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("ingest: loki: %w", err)
	}
	for i, s := range req.Streams {
		labels := s.Stream
		if labels == nil && s.Labels != "" {
			var err error
			if labels, err = ParseLokiLabels(s.Labels); err != nil {
				rep.Reject(i+1, "stream labels: "+err.Error(), s.Labels)
				continue
			}
		}
		ls, err := lokiLabelSet(labels)
		if err != nil {
			rep.Reject(i+1, err.Error(), "")
			continue
		}
		for _, v := range s.Values {
			if len(v) < 2 {
				rep.Reject(i+1, "a value needs a timestamp and a line", "")
				continue
			}
			ts, _ := v[0].(string)
			line, ok := v[1].(string)
			ns, err := strconv.ParseInt(ts, 10, 64)
			if err != nil || !ok {
				rep.Reject(i+1, "a value is [\"<unix nanoseconds>\", \"<line>\"]", ts)
				continue
			}
			var meta map[string]string
			if len(v) > 2 {
				if m, ok := v[2].(map[string]any); ok {
					meta = map[string]string{}
					for k, x := range m {
						meta[k] = fmt.Sprint(x)
					}
				}
			}
			b.Logs = append(b.Logs, lokiLine(ls, ns, line, meta))
		}
		for _, e := range s.Entries {
			t, err := time.Parse(time.RFC3339Nano, e.TS)
			if err != nil {
				rep.Reject(i+1, "entry timestamp is not RFC 3339", e.TS)
				continue
			}
			b.Logs = append(b.Logs, lokiLine(ls, t.UnixNano(), e.Line, nil))
		}
	}
	return nil
}

func lokiProto(raw []byte, b *Batch, rep *PushReport) error {
	stream := 0
	return pbEach(raw, func(d *pbDec, f, wt int) error {
		if f != 1 {
			return d.skip(wt)
		}
		stream++
		var labelText string
		type entry struct {
			ns   int64
			line string
			meta map[string]string
		}
		var entries []entry
		err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
			switch f {
			case 1:
				s, err := d.str(wt)
				labelText = s
				return err
			case 2:
				var e entry
				err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
					switch f {
					case 1:
						var sec, nanos uint64
						err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
							var err error
							switch f {
							case 1:
								sec, err = d.u64(wt)
							case 2:
								nanos, err = d.u64(wt)
							default:
								err = d.skip(wt)
							}
							return err
						})
						e.ns = int64(sec)*1e9 + int64(nanos)
						return err
					case 2:
						s, err := d.str(wt)
						e.line = s
						return err
					case 3:
						var name, value string
						err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
							var err error
							switch f {
							case 1:
								name, err = d.str(wt)
							case 2:
								value, err = d.str(wt)
							default:
								err = d.skip(wt)
							}
							return err
						})
						if e.meta == nil {
							e.meta = map[string]string{}
						}
						e.meta[name] = value
						return err
					}
					return d.skip(wt)
				})
				entries = append(entries, e)
				return err
			}
			return d.skip(wt)
		})
		if err != nil {
			return err
		}
		labels, err := ParseLokiLabels(labelText)
		if err != nil {
			rep.Reject(stream, "stream labels: "+err.Error(), labelText)
			return nil
		}
		ls, err := lokiLabelSet(labels)
		if err != nil {
			rep.Reject(stream, err.Error(), labelText)
			return nil
		}
		for _, e := range entries {
			b.Logs = append(b.Logs, lokiLine(ls, e.ns, e.line, e.meta))
		}
		return nil
	})
}

func lokiLabelSet(labels map[string]string) (model.Labels, error) {
	if len(labels) == 0 {
		return nil, errors.New("a stream needs at least one label")
	}
	for k := range labels {
		if !validLabelName(k) {
			return nil, fmt.Errorf("label name %q is not valid", k)
		}
	}
	return model.FromMap(labels), nil
}

// levelLabels are the stream labels that already say a line's level.
var levelLabels = []string{"level", "severity", "detected_level", "lvl"}

func lokiLine(ls model.Labels, ns int64, line string, meta map[string]string) model.LogLine {
	l := model.LogLine{T: ns, Labels: ls, Body: line, Attrs: meta}
	for _, n := range levelLabels {
		if v := ls.Get(n); v != "" {
			l.Severity = normalLevel(v)
			break
		}
	}
	if l.Severity == "" {
		l.Severity = DetectLevel(line)
	}
	if meta != nil {
		l.TraceID = meta["trace_id"]
		l.SpanID = meta["span_id"]
	}
	return l
}

// normalLevel maps a level word to trace, debug, info, warn, error or fatal.
func normalLevel(v string) string {
	switch n := model.SeverityNumber(v); {
	case n >= 21:
		return "fatal"
	case n >= 17:
		return "error"
	case n >= 13:
		return "warn"
	case n >= 9:
		return "info"
	case n >= 5:
		return "debug"
	case n >= 1:
		return "trace"
	}
	return ""
}

// DetectLevel finds a line's level: a level= or "level": field first, then
// the first level word in upper case (ERROR, WARN and so on). Lines with
// neither are "unknown".
func DetectLevel(line string) string {
	head := line
	if len(head) > 512 {
		head = head[:512]
	}
	lower := strings.ToLower(head)
	for _, key := range []string{"level=", "lvl=", "severity=", `"level":`, `"lvl":`, `"severity":`, `"level" :`} {
		if i := strings.Index(lower, key); i >= 0 {
			rest := strings.TrimLeft(head[i+len(key):], ` "'`)
			end := strings.IndexAny(rest, ` "',}`)
			if end < 0 {
				end = len(rest)
			}
			if lv := normalLevel(rest[:end]); lv != "" {
				return lv
			}
		}
	}
	for _, w := range []struct{ word, level string }{{"FATAL", "fatal"}, {"PANIC", "fatal"}, {"CRITICAL", "error"}, {"ERROR", "error"}, {"ERR ", "error"},
		{"WARNING", "warn"}, {"WARN", "warn"}, {"INFO", "info"}, {"DEBUG", "debug"}, {"TRACE", "trace"}} {
		if i := strings.Index(head, w.word); i >= 0 && (i == 0 || !isLetter(head[i-1])) {
			return w.level
		}
	}
	return "unknown"
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// ParseLokiLabels parses a stream selector such as {app="web", env="prod"}.
func ParseLokiLabels(s string) (map[string]string, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, errors.New("labels must be written {name=\"value\", …}")
	}
	s = s[1 : len(s)-1]
	out := map[string]string{}
	for {
		s = strings.TrimLeft(s, " ,\t")
		if s == "" {
			return out, nil
		}
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			return nil, errors.New("expected name=\"value\"")
		}
		name := strings.TrimSpace(s[:eq])
		s = strings.TrimSpace(s[eq+1:])
		if !strings.HasPrefix(s, `"`) {
			return nil, errors.New("label values must be quoted")
		}
		// Find the closing quote, honouring escapes.
		end := -1
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' {
				i++
				continue
			}
			if s[i] == '"' {
				end = i
				break
			}
		}
		if end < 0 {
			return nil, errors.New("unterminated label value")
		}
		v, err := strconv.Unquote(s[:end+1])
		if err != nil {
			return nil, errors.New("invalid label value")
		}
		out[name] = v
		s = s[end+1:]
	}
}
