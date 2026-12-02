package platform

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Core's own log goes through log/slog. WMI_LOG_LEVEL (debug, info, warn
// or error; default info) chooses the least severe line written, and
// WMI_LOG_FORMAT (text or json; default text) how lines look. Lines from
// the log package go through the same handler, at the level GuessLevel
// reads from their words, for libraries that write plain log lines; Core's
// own code logs through slog.

// LogOptions are the level and format of Core's own log.
type LogOptions struct {
	Level slog.Level
	JSON  bool
}

// LogOptionsFromEnv reads WMI_LOG_LEVEL and WMI_LOG_FORMAT.
func LogOptionsFromEnv() (LogOptions, error) {
	return ParseLogOptions(os.Getenv("WMI_LOG_LEVEL"), os.Getenv("WMI_LOG_FORMAT"))
}

// ParseLogOptions reads a level and a format as WMI_LOG_LEVEL and
// WMI_LOG_FORMAT give them; empty values are the defaults.
func ParseLogOptions(level, format string) (LogOptions, error) {
	var o LogOptions
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		o.Level = slog.LevelDebug
	case "", "info":
		o.Level = slog.LevelInfo
	case "warn", "warning":
		o.Level = slog.LevelWarn
	case "error":
		o.Level = slog.LevelError
	default:
		return o, fmt.Errorf("WMI_LOG_LEVEL must be debug, info, warn or error, not %q", level)
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "text":
	case "json":
		o.JSON = true
	default:
		return o, fmt.Errorf("WMI_LOG_FORMAT must be text or json, not %q", format)
	}
	return o, nil
}

// SetupLogging makes a handler writing to out the default slog logger,
// with extra handlers (such as the service logs) receiving the same lines
// at or above the same level, and sends the log package's lines through
// it. It returns the logger.
func SetupLogging(o LogOptions, out io.Writer, extra ...slog.Handler) *slog.Logger {
	h := NewLogHandler(o, out, extra...)
	logger := slog.New(h)
	slog.SetDefault(logger)
	// slog.SetDefault sends the log package to the handler at INFO; the
	// bridge gives each line the level its words suggest instead.
	log.SetFlags(0)
	log.SetPrefix("")
	log.SetOutput(&logBridge{h: h})
	return logger
}

// NewLogHandler is the handler SetupLogging installs: text or JSON to out,
// fanned out to extra, every one of them filtered at o.Level, with
// sensitive attributes redacted.
func NewLogHandler(o LogOptions, out io.Writer, extra ...slog.Handler) slog.Handler {
	opts := &slog.HandlerOptions{Level: o.Level, ReplaceAttr: redactAttr}
	var base slog.Handler
	if o.JSON {
		base = slog.NewJSONHandler(out, opts)
	} else {
		base = slog.NewTextHandler(out, opts)
	}
	if len(extra) == 0 {
		return base
	}
	handlers := []slog.Handler{base}
	for _, h := range extra {
		handlers = append(handlers, &levelFilter{min: o.Level, next: h})
	}
	return slog.NewMultiHandler(handlers...)
}

// sensitiveKeys are words that, in an attribute's key, mean its value must
// never be written.
var sensitiveKeys = []string{"password", "passwd", "secret", "token", "authorization", "cookie", "apikey", "api_key", "credential", "private_key"}

// SensitiveLogKey reports whether an attribute named key is redacted.
func SensitiveLogKey(key string) bool {
	k := strings.ToLower(key)
	for _, s := range sensitiveKeys {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() != slog.KindGroup && SensitiveLogKey(a.Key) {
		return slog.String(a.Key, "[redacted]")
	}
	return a
}

// redactDeep is redactAttr through groups, for handlers without
// ReplaceAttr.
func redactDeep(a slog.Attr) slog.Attr {
	if a.Value.Kind() != slog.KindGroup {
		return redactAttr(nil, a)
	}
	group := a.Value.Group()
	clean := make([]any, len(group))
	for i, g := range group {
		clean[i] = redactDeep(g)
	}
	return slog.Group(a.Key, clean...)
}

// levelFilter passes on records at or above min.
type levelFilter struct {
	min  slog.Level
	next slog.Handler
}

func (f *levelFilter) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= f.min && f.next.Enabled(ctx, l)
}
func (f *levelFilter) Handle(ctx context.Context, r slog.Record) error {
	// Extra handlers have no ReplaceAttr of their own: redact here.
	clean := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactDeep(a))
		return true
	})
	return f.next.Handle(ctx, clean)
}
func (f *levelFilter) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = redactDeep(a)
	}
	return &levelFilter{min: f.min, next: f.next.WithAttrs(clean)}
}
func (f *levelFilter) WithGroup(name string) slog.Handler {
	return &levelFilter{min: f.min, next: f.next.WithGroup(name)}
}

// logBridge turns the log package's lines into records.
type logBridge struct{ h slog.Handler }

func (b *logBridge) Write(p []byte) (int, error) {
	msg := strings.TrimRight(string(p), "\r\n")
	if msg == "" {
		return len(p), nil
	}
	level := GuessLevel(msg)
	ctx := context.Background()
	if b.h.Enabled(ctx, level) {
		_ = b.h.Handle(ctx, slog.NewRecord(time.Now(), level, msg, 0))
	}
	return len(p), nil
}

// GuessLevel guesses a plain log line's level from its words.
func GuessLevel(message string) slog.Level {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "panic") || strings.Contains(lower, "fatal"):
		return slog.LevelError
	case strings.Contains(lower, "failed") || strings.Contains(lower, "error") || strings.Contains(lower, "could not"):
		return slog.LevelError
	case strings.Contains(lower, "warn") || strings.Contains(lower, "retry"):
		return slog.LevelWarn
	}
	return slog.LevelInfo
}

// CleanLogText makes untrusted text safe for one log line: line breaks
// become " | ", other control and invisible formatting characters
// (including Unicode line separators and bidirectional overrides) are
// dropped, invalid UTF-8 is replaced, and the result is cut to at most max
// bytes on a character boundary.
func CleanLogText(s string, max int) string {
	s = strings.ToValidUTF8(s, "�")
	var b strings.Builder
	for _, c := range s {
		switch {
		case c == '\n' || c == ' ' || c == ' ':
			b.WriteString(" | ")
		case c == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(c) || unicode.Is(unicode.Cf, c):
		default:
			if b.Len()+utf8.RuneLen(c) > max {
				return b.String()
			}
			b.WriteRune(c)
		}
		if b.Len() >= max {
			return truncate(b.String(), max)
		}
	}
	return b.String()
}

// truncate cuts s to at most max bytes on a character boundary.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// LevelName is a level as the service logs store it: debug, info, warn or
// error.
func LevelName(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "error"
	case l >= slog.LevelWarn:
		return "warn"
	case l >= slog.LevelInfo:
		return "info"
	}
	return "debug"
}
