package firewall

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/applog"
	"wemanageit/internal/telemetry/model"
)

// TestEverySourceIsStored: the database accepts every event source.
func TestEverySourceIsStored(t *testing.T) {
	f := newFixture(t)
	for _, s := range Sources {
		if n, err := f.m.Ingest(f.ctx, s, []Event{{At: f.now, Action: "block", SrcIP: "203.0.113.1"}}); err != nil || n != 1 {
			t.Errorf("%s: %d %v", s, n, err)
		}
	}
}

// TestLogInputs adds an input, reads lines as they arrive, and keeps only
// what it was asked for.
func TestLogInputs(t *testing.T) {
	f := newFixture(t)
	in := LogInputWrite{Name: "Office", Template: "fortigate", Labels: map[string]string{"service_name": "syslog", "sender": "192.0.2.1"}, Enabled: true}
	if code, _ := f.call("operator", "POST", "/api/firewall/log-inputs", in); code != 403 {
		t.Fatalf("operator %d", code)
	}
	for name, bad := range map[string]func(*LogInputWrite){
		"no name": func(i *LogInputWrite) { i.Name = " " }, "no template": func(i *LogInputWrite) { i.Template = "x" }, "no labels": func(i *LogInputWrite) { i.Labels = nil },
		"no source": func(i *LogInputWrite) { i.Mapping = &applog.Mapping{Action: []string{"a"}} },
	} {
		b := in
		bad(&b)
		if code, _ := f.call("admin", "POST", "/api/firewall/log-inputs", b); code != 400 {
			t.Errorf("%s answered %d", name, code)
		}
	}
	code, body := f.call("admin", "POST", "/api/firewall/log-inputs", in)
	var saved LogInput
	json.Unmarshal(body, &saved)
	if code != 201 || saved.Revision != 1 || len(saved.Mapping.Source) == 0 {
		t.Fatalf("add %d %s", code, body)
	}
	f.m.loadLogInputs(f.ctx)
	line := func(at time.Time, sender, text string) model.LogLine {
		return model.LogLine{T: at.UnixNano(), Labels: model.FromMap(map[string]string{"service_name": "syslog", "sender": sender}), Body: text}
	}
	deny := `type="traffic" srcip=203.0.113.7 dstip=192.0.2.10 dstport=22 proto=6 action="deny" policyid=7`
	lines := []model.LogLine{
		line(f.now, "192.0.2.1", deny),
		line(f.now.Add(-60*24*time.Hour), "192.0.2.1", deny), // its clock is wrong
		line(f.now, "192.0.2.1", `type="traffic" srcip=203.0.113.8 action="accept"`),
		line(f.now, "192.0.2.1", `type="event" action="login" srcip=192.0.2.4`),
		line(f.now, "192.0.2.9", deny), // another device
	}
	f.m.WatchLogs(lines)
	if n := f.m.drainLogs(f.ctx); n != 4 {
		t.Fatalf("took %d lines", n)
	}
	// A sender that retries sends the same line twice: one event.
	f.m.WatchLogs(lines[:1])
	f.m.drainLogs(f.ctx)
	_, body = f.call("admin", "GET", "/api/firewall/events?source=appliance", nil)
	var events []Event
	json.Unmarshal(body, &events)
	if len(events) != 2 || events[0].SrcIP != "203.0.113.7" || events[0].Port != 22 || events[0].Rule != "Office: 7" || f.now.Sub(events[1].At) > time.Minute {
		t.Fatalf("events %s", body)
	}
	// Events of no Server are for administrators.
	f.m.CanRead = func(context.Context, string, string, string) bool { return true }
	if _, body = f.call("viewer", "GET", "/api/firewall/events?source=appliance", nil); strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("viewer %s", body)
	}
	var v LogInputsView
	_, body = f.call("admin", "GET", "/api/firewall/log-inputs", nil)
	json.Unmarshal(body, &v)
	if len(v.Inputs) != 1 || v.Inputs[0].Lines != 5 || v.Inputs[0].Events != 3 || v.Inputs[0].Unread != 1 || v.Inputs[0].LastEventAt == nil || len(v.Templates) != len(applog.Templates) || !v.SourceOn || v.Observe {
		t.Fatalf("list %s", body)
	}
	// Tied to a Server and keeping allowed traffic; a stale change is
	// refused.
	path := "/api/firewall/log-inputs/" + saved.ID
	in.EnvironmentID, in.Allowed, in.Revision = f.env, true, 1
	if code, _ = f.call("admin", "PUT", path, in); code != 200 {
		t.Fatalf("change %d", code)
	}
	if code, _ = f.call("admin", "PUT", path, in); code != 409 {
		t.Fatalf("stale %d", code)
	}
	f.m.loadLogInputs(f.ctx)
	f.m.WatchLogs([]model.LogLine{line(f.now, "192.0.2.1", `srcip=203.0.113.8 action="accept"`)})
	f.m.drainLogs(f.ctx)
	if _, body = f.call("viewer", "GET", "/api/firewall/events?source=appliance", nil); !strings.Contains(string(body), `"allow"`) || strings.Contains(string(body), "203.0.113.7") {
		t.Fatalf("viewer of the Server %s", body)
	}
	// Turned off, nothing is read.
	in.Enabled, in.Revision = false, 2
	f.call("admin", "PUT", path, in)
	f.m.loadLogInputs(f.ctx)
	f.m.WatchLogs(lines)
	if n := f.m.drainLogs(f.ctx); n != 0 {
		t.Fatalf("read %d while off", n)
	}
	if code, _ = f.call("admin", "DELETE", path, nil); code != 204 {
		t.Fatalf("remove %d", code)
	}
}

// TestLogPreview says how lines read, and why not.
func TestLogPreview(t *testing.T) {
	f := newFixture(t)
	preview := func(in LogPreviewInput) (int, []LogPreviewLine) {
		code, body := f.call("admin", "POST", "/api/firewall/log-inputs/preview", in)
		var out []LogPreviewLine
		json.Unmarshal(body, &out)
		return code, out
	}
	code, out := preview(LogPreviewInput{Template: "json", Lines: []string{`{"src_ip":"203.0.113.7","action":"drop"}`, "plain", `{"action":"drop"}`, `{"src_ip":"203.0.113.7"}`, `{"src_ip":"203.0.113.7","action":"odd"}`}})
	if code != 200 || len(out) != 5 || !out[0].Read || out[0].Record.Action != "block" || out[0].Fields["src_ip"] == "" {
		t.Fatalf("%d %+v", code, out)
	}
	for i, want := range []string{"", "not written this way", "source fields", "action fields", `"odd"`} {
		if !strings.Contains(out[i].Why, want) || (i > 0) == out[i].Read {
			t.Errorf("line %d: %+v", i, out[i])
		}
	}
	if code, _ = preview(LogPreviewInput{Template: "json", Labels: map[string]string{"a": "b"}}); code != 409 {
		t.Fatalf("without Observe %d", code)
	}
	f.m.RecentLogs = func(_ context.Context, labels map[string]string, limit int) ([]string, error) {
		if labels["a"] != "b" || limit != previewLines {
			t.Errorf("asked %v %d", labels, limit)
		}
		return []string{`{"src_ip":"203.0.113.7","action":"drop"}`}, nil
	}
	if code, out = preview(LogPreviewInput{Template: "json", Labels: map[string]string{"a": "b"}}); code != 200 || len(out) != 1 || !out[0].Read {
		t.Fatalf("recent %d %+v", code, out)
	}
	if code, _ = preview(LogPreviewInput{Template: "json"}); code != 400 {
		t.Fatalf("no labels %d", code)
	}
}

// TestLogInputsNeverBlock: a flood is dropped and counted, not waited for.
func TestLogInputsNeverBlock(t *testing.T) {
	f := newFixture(t)
	f.call("admin", "POST", "/api/firewall/log-inputs", LogInputWrite{Name: "x", Template: "json", Labels: map[string]string{"a": "b"}, Enabled: true})
	f.m.loadLogInputs(f.ctx)
	flood := make([]model.LogLine, logQueue+500)
	for i := range flood {
		flood[i] = model.LogLine{T: int64(i), Labels: model.FromMap(map[string]string{"a": "b"}), Body: "x"}
	}
	f.m.WatchLogs(flood)
	for f.m.drainLogs(f.ctx) == logBatch {
	}
	list, err := f.m.logInputs(f.ctx)
	if err != nil || list[0].Lost != 500 || list[0].Lines != logQueue+500 || list[0].Unread != logQueue {
		t.Fatalf("%+v %v", list, err)
	}
}
