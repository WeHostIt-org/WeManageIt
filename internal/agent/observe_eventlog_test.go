package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

// winEvent is an event as wevtutil qe /f:RenderedXml writes it.
func winEvent(record int64, level int, keywords, message string) string {
	rendering := ""
	if message != "" {
		rendering = "<RenderingInfo Culture='en-US'><Message>" + message + "</Message><Level>Error</Level><Keywords><Keyword>Classic</Keyword></Keywords></RenderingInfo>"
	}
	return fmt.Sprintf("<Event xmlns='http://schemas.microsoft.com/win/2004/08/events/event'><System><Provider Name='Service Control Manager' Guid='{555908d1-a6d7-4695-8e1e-26931d2012f4}' EventSourceName='Service Control Manager'/>"+
		"<EventID Qualifiers='49152'>7031</EventID><Version>0</Version><Level>%d</Level><Task>0</Task><Opcode>0</Opcode><Keywords>%s</Keywords><TimeCreated SystemTime='2026-12-28T17:04:05.1234567Z'/><EventRecordID>%d</EventRecordID>"+
		"<Correlation/><Execution ProcessID='812' ThreadID='4100'/><Channel>System</Channel><Computer>win-01</Computer><Security/></System>"+
		"<EventData><Data Name='param1'>Print Spooler</Data><Data Name='param2'>1</Data></EventData>%s</Event>\r\n", level, keywords, record, rendering)
}

func utf16le(s string) []byte {
	out := []byte{}
	for _, u := range utf16.Encode([]rune(s)) {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func TestParseEvents(t *testing.T) {
	raw := winEvent(41, 2, "0x8080000000000000", "The Print Spooler service terminated unexpectedly.\r\nIt has done this 1 time(s). Müller &amp; Söhne") +
		winEvent(42, 0, "0x8010000000000000", "An account failed to log on.") + winEvent(43, 4, "0x80000000000000", "")
	for name, b := range map[string][]byte{"UTF-8": []byte(raw), "UTF-16": utf16le(raw), "UTF-16 with a mark": append([]byte{0xff, 0xfe}, utf16le(raw)...)} {
		got, err := parseEvents(b)
		if err != nil || len(got) != 3 {
			t.Fatalf("%s: %d events, %v", name, len(got), err)
		}
		e := got[0]
		if e.record != 41 || e.priority != 3 || e.entry.Body != "The Print Spooler service terminated unexpectedly.\nIt has done this 1 time(s). Müller & Söhne" ||
			e.entry.Labels["provider"] != "Service Control Manager" || e.entry.Attrs["event_id"] != "7031" || e.entry.Attrs["computer"] != "win-01" || e.entry.Attrs["pid"] != "812" ||
			e.entry.T != time.Date(2026, 12, 28, 17, 4, 5, 123456700, time.UTC).UnixNano() {
			t.Fatalf("%s: %+v", name, e)
		}
		if got[1].priority != 4 {
			t.Errorf("a failed audit has priority %d", got[1].priority)
		}
		if got[2].priority != 6 || got[2].entry.Body != "Event 7031 param1=Print Spooler param2=1" {
			t.Errorf("without its text: %+v", got[2])
		}
	}
	if got, err := parseEvents([]byte(raw + "<Event><System>")); err == nil || len(got) != 3 {
		t.Errorf("a cut answer: %d events, %v", len(got), err)
	}
	if got, err := parseEvents(nil); err != nil || len(got) != 0 {
		t.Errorf("nothing: %v, %v", got, err)
	}
}

// A channel is read from now on, then what is new, once each, and from the
// start after it was cleared. (WMI-1651)
func TestEventLog(t *testing.T) {
	log := []string{winEvent(7, 4, "0x0", "old")}
	var asked []string
	defer func(f func(context.Context, ...string) ([]byte, error)) { eventTool = f }(eventTool)
	eventTool = func(_ context.Context, args ...string) ([]byte, error) {
		asked = append(asked, strings.Join(args, " "))
		if args[0] != "qe" || args[1] != "System" || !slices.Contains(args, "/uni:true") {
			t.Fatalf("asked %q", args)
		}
		if slices.Contains(args, "/rd:true") {
			if len(log) == 0 {
				return nil, nil
			}
			return utf16le(log[len(log)-1]), nil
		}
		var last int64
		if _, err := fmt.Sscanf(args[2], "/q:*[System[EventRecordID>%d", &last); err != nil {
			t.Fatalf("query %q: %v", args[2], err)
		}
		out := ""
		for _, e := range log {
			if got, _ := parseEvents([]byte(e)); got[0].record > last {
				out += e
			}
		}
		return utf16le(out), nil
	}
	o := &observer{pos: &positions{}, wake: make(chan struct{}, 1), now: time.Now}
	read := func(mode string, check bool) []string {
		t.Helper()
		if _, err := o.eventLog(context.Background(), "System", mode, false, true, check); err != nil {
			t.Fatal(err)
		}
		bodies := []string{}
		if tel, _ := o.buf.take(1 << 20); tel != nil {
			for _, l := range tel.Logs {
				if l.Labels["channel"] != "System" || l.Labels["source"] != "eventlog" {
					t.Fatalf("labels %v", l.Labels)
				}
				bodies = append(bodies, l.Severity+" "+l.Body)
			}
		}
		return bodies
	}
	if got := read("all", false); len(got) != 0 || o.pos.Events["System"] != 7 {
		t.Fatalf("the first round kept %q from %d", got, o.pos.Events["System"])
	}
	log = append(log, winEvent(8, 4, "0x0", "started"), winEvent(9, 2, "0x0", "it broke, password=hunter2222"))
	if got := read("all", false); len(got) != 2 || got[0] != "info started" || !strings.HasPrefix(got[1], "error it broke") || strings.Contains(got[1], "hunter2222") {
		t.Fatalf("new events: %q", got)
	}
	if got := read("all", true); len(got) != 0 {
		t.Fatalf("kept twice: %q", got)
	}
	log = []string{winEvent(1, 3, "0x0", "after clearing")}
	if got := read("errors", false); len(got) != 0 {
		t.Fatalf("before the check: %q", got)
	}
	if got := read("errors", true); !slices.Equal(got, []string{"warn after clearing"}) {
		t.Fatalf("after clearing: %q", got)
	}
	if q := asked[len(asked)-1]; !strings.Contains(q, "/q:*[System[EventRecordID>0 and (Level=1 or Level=2 or Level=3 or band(Keywords,4503599627370496))]]") {
		t.Fatalf("the errors query: %s", q)
	}

	for ch, ok := range map[string]bool{"Security": true, "Microsoft-Windows-TaskScheduler/Operational": true, "/r:other": false, "a\"b": false, "": false} {
		_, err := parseObserveConfig(fmt.Appendf(nil, `{"logs":"all","sources":[{"kind":"eventlog","channels":[%q]}]}`, ch))
		if (err == nil) != ok {
			t.Errorf("channel %q: %v", ch, err)
		}
	}
}
