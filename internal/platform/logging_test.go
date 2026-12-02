package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// keepLogging restores the default loggers after a test that replaces them.
func keepLogging(t *testing.T) {
	old, flags, prefix := slog.Default(), log.Flags(), log.Prefix()
	t.Cleanup(func() {
		slog.SetDefault(old)
		log.SetOutput(os.Stderr)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	})
}

func TestParseLogOptions(t *testing.T) {
	for _, c := range []struct {
		level, format string
		want          LogOptions
		bad           bool
	}{
		{"", "", LogOptions{Level: slog.LevelInfo}, false},
		{"DEBUG", "json", LogOptions{Level: slog.LevelDebug, JSON: true}, false},
		{"warning", "Text", LogOptions{Level: slog.LevelWarn}, false},
		{"error", "", LogOptions{Level: slog.LevelError}, false},
		{"verbose", "", LogOptions{}, true},
		{"info", "xml", LogOptions{}, true},
	} {
		got, err := ParseLogOptions(c.level, c.format)
		if (err != nil) != c.bad || (!c.bad && got != c.want) {
			t.Errorf("%q %q: %+v %v", c.level, c.format, got, err)
		}
	}
}

// recordingHandler keeps the records it is given.
type recordingHandler struct{ records *[]slog.Record }

func (h recordingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h recordingHandler) Handle(_ context.Context, r slog.Record) error {
	*h.records = append(*h.records, r)
	return nil
}
func (h recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h recordingHandler) WithGroup(string) slog.Handler      { return h }

func TestSetupLogging(t *testing.T) {
	keepLogging(t)
	var out bytes.Buffer
	var extra []slog.Record
	SetupLogging(LogOptions{Level: slog.LevelInfo, JSON: true}, &out, recordingHandler{&extra})
	slog.Debug("not written")
	slog.Warn("Structured", "user_id", "u1", "password", "hunter2", "Authorization", "Bearer x", "session_cookie", "c")
	log.Printf("Backup notification x: could not send")
	log.Printf("Plain line")

	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		lines = append(lines, m)
	}
	if len(lines) != 3 {
		t.Fatalf("%d lines: %s", len(lines), out.String())
	}
	if lines[0]["level"] != "WARN" || lines[0]["user_id"] != "u1" || lines[0]["password"] != "[redacted]" || lines[0]["Authorization"] != "[redacted]" || lines[0]["session_cookie"] != "[redacted]" {
		t.Errorf("structured line: %v", lines[0])
	}
	if lines[1]["level"] != "ERROR" || lines[1]["msg"] != "Backup notification x: could not send" {
		t.Errorf("log package line keeps its guessed level: %v", lines[1])
	}
	if lines[2]["level"] != "INFO" || lines[2]["msg"] != "Plain line" {
		t.Errorf("plain line: %v", lines[2])
	}
	if strings.Contains(out.String(), "hunter2") || strings.Contains(out.String(), "Bearer x") {
		t.Error("a secret was written")
	}
	// Extra handlers get the same lines, redacted, and nothing below the level.
	if len(extra) != 3 {
		t.Fatalf("extra handler got %d records", len(extra))
	}
	extra[0].Attrs(func(a slog.Attr) bool {
		if a.Key == "password" && a.Value.String() != "[redacted]" {
			t.Errorf("extra handler saw the password")
		}
		return true
	})
}

func TestSetupLoggingText(t *testing.T) {
	keepLogging(t)
	var out bytes.Buffer
	SetupLogging(LogOptions{Level: slog.LevelWarn}, &out)
	slog.Info("hidden")
	log.Print("WARNING: something")
	if got := out.String(); strings.Contains(got, "hidden") || !strings.Contains(got, "level=WARN") || !strings.Contains(got, `msg="WARNING: something"`) {
		t.Errorf("text output %q", got)
	}
}

func TestCleanLogText(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                         "plain",
		"line1\nline2\r\n  at x":        "line1 | line2 |   at x",
		"forged\nlevel=ERROR msg=pwned": "forged | level=ERROR msg=pwned",
		"tab\there\x00\x1b[31m":         "tab here[31m",
		"bidi‮evil next":                "bidievil | next",
		"bad\xffutf8":                   "bad�utf8",
	} {
		if got := CleanLogText(in, 100); got != want {
			t.Errorf("CleanLogText(%q) = %q, want %q", in, got, want)
		}
	}
	if got := CleanLogText(strings.Repeat("é", 10), 5); got != "éé" {
		t.Errorf("cut on a character boundary: %q", got)
	}
}
