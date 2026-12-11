package ingest

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// The Elasticsearch bulk API (POST /_bulk), as log shippers send it:
// NDJSON pairs of an action line ({"index":{…}} or {"create":{…}}) and a
// document. Each document becomes a log line: its message (message, log,
// msg or event.original) is the body, @timestamp the time, the target index
// the "index" label, level (log.level, level, severity) the level, and its
// other scalar fields attributes. update and delete actions are refused.

// BulkResult is one action's outcome, in the order sent.
type BulkResult struct {
	Action string
	Status int
	Reason string
}

// bodyFields are where documents keep their message, in order.
var bodyFields = []string{"message", "log", "msg", "event.original"}

var levelFields = []string{"log.level", "level", "severity", "loglevel"}

// DecodeBulk decodes a bulk body into log lines.
func DecodeBulk(body []byte, defaultIndex string, now time.Time) (Batch, PushReport, []BulkResult) {
	var rep PushReport
	var b Batch
	var results []BulkResult
	// Lines are read one at a time rather than split up front, so a body
	// of empty lines costs nothing. i is the line number less one.
	rest, i := body, -1
	next := func() ([]byte, bool) {
		if len(rest) == 0 {
			return nil, false
		}
		i++
		line := rest
		if j := bytes.IndexByte(rest, '\n'); j >= 0 {
			line, rest = rest[:j], rest[j+1:]
		} else {
			rest = nil
		}
		return line, true
	}
	for {
		line, ok := next()
		if !ok {
			break
		}
		raw := bytes.TrimSpace(line)
		if len(raw) == 0 {
			continue
		}
		var action map[string]map[string]any
		if err := json.Unmarshal(raw, &action); err != nil || len(action) != 1 {
			rep.Reject(i+1, "expected an action line such as {\"index\":{}}", string(raw))
			results = append(results, BulkResult{Action: "index", Status: 400, Reason: "invalid action"})
			continue
		}
		var verb string
		var meta map[string]any
		for k, v := range action {
			verb, meta = k, v
		}
		if verb == "delete" {
			rep.Reject(i+1, "delete is not supported", "")
			results = append(results, BulkResult{Action: verb, Status: 400, Reason: "delete is not supported"})
			continue
		}
		// Every other action has a document on the next line.
		docLine, ok := next()
		if !ok {
			rep.Reject(i+1, "an action needs a document", "")
			results = append(results, BulkResult{Action: verb, Status: 400, Reason: "missing document"})
			break
		}
		if verb != "index" && verb != "create" {
			rep.Reject(i, verb+" is not supported", "")
			results = append(results, BulkResult{Action: verb, Status: 400, Reason: verb + " is not supported"})
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(docLine))
		dec.UseNumber()
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			rep.Reject(i+1, "the document is not a JSON object", string(docLine))
			results = append(results, BulkResult{Action: verb, Status: 400, Reason: "invalid document"})
			continue
		}
		flat := map[string]string{}
		flatten("", doc, flat)
		index, _ := meta["_index"].(string)
		if index == "" {
			index = defaultIndex
		}
		l := model.LogLine{T: now.UnixNano()}
		for _, f := range bodyFields {
			if v := flat[f]; v != "" {
				l.Body = v
				delete(flat, f)
				break
			}
		}
		if l.Body == "" {
			// No message field: keep the whole document as the line.
			l.Body = strings.TrimSpace(string(docLine))
		}
		if ts := flat["@timestamp"]; ts != "" {
			if t, ok := parseTime(ts, "auto"); ok {
				l.T = t.UnixNano()
			}
			delete(flat, "@timestamp")
		}
		for _, f := range levelFields {
			if v := flat[f]; v != "" {
				l.Severity = normalLevel(v)
				delete(flat, f)
				break
			}
		}
		if l.Severity == "" {
			l.Severity = DetectLevel(l.Body)
		}
		labels := map[string]string{}
		if index != "" {
			labels["index"] = index
		}
		for _, f := range []string{"host.name", "service.name", "kubernetes.namespace_name", "container.name"} {
			if v := flat[f]; v != "" {
				labels[sanitizeLabel(f)] = v
			}
		}
		l.Labels = model.FromMap(labels)
		if len(flat) > 0 {
			l.Attrs = flat
		}
		b.Logs = append(b.Logs, l)
		results = append(results, BulkResult{Action: verb, Status: 201})
	}
	rep.Accepted += len(b.Logs)
	return b, rep, results
}

// flatten turns nested objects into dotted keys, keeping scalars and at
// most 64 fields.
func flatten(prefix string, v any, out map[string]string) {
	if len(out) >= 64 {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		for k, c := range x {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flatten(key, c, out)
		}
	case []any:
		b, _ := json.Marshal(x)
		out[prefix] = clip(string(b))
	case nil:
	default:
		out[prefix] = text(x)
	}
}
