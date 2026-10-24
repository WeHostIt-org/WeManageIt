// Package sourcetest has helpers for the data source kinds' tests.
package sourcetest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
)

// Config returns a configuration for a loopback test server: private
// addresses allowed.
func Config(kind, url string, settings map[string]any, secrets map[string]string) sources.Config {
	if settings == nil {
		settings = map[string]any{}
	}
	if secrets == nil {
		secrets = map[string]string{}
	}
	return sources.Config{UID: "test", Kind: kind, Name: "test", URL: url, Settings: settings, Secrets: secrets, AllowPrivate: true}
}

// Open opens a source of cfg's kind, failing the test on error.
func Open(t *testing.T, cfg sources.Config) sources.Source {
	t.Helper()
	s, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatalf("open %s: %v", cfg.Kind, err)
	}
	return s
}

// Query builds a target from a JSON-encodable value.
func Query(refID string, target any) sources.Query {
	b, err := json.Marshal(target)
	if err != nil {
		panic(err)
	}
	return sources.Query{RefID: refID, Raw: b, MaxDataPoints: 100}
}

// Range is a fixed one-hour range for tests.
func Range() (time.Time, time.Time) {
	to := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	return to.Add(-time.Hour), to
}

// Request builds a request over Range.
func Request(qs ...sources.Query) sources.Request {
	from, to := Range()
	return sources.Request{Queries: qs, From: from, To: to}
}

// RefusesPrivate proves that, without AllowPrivate, the source cannot
// reach the loopback server it is configured with: run must fail with the
// guard's private address error and the server must see no request.
func RefusesPrivate(t *testing.T, cfg sources.Config, run func(ctx context.Context, s sources.Source) error) {
	t.Helper()
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer srv.Close()
	cfg.URL = srv.URL
	cfg.AllowPrivate = false
	s, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	err = run(context.Background(), s)
	if err == nil || !strings.Contains(err.Error(), "private network") {
		t.Fatalf("want a private network refusal, got %v", err)
	}
	if hit {
		t.Fatal("the loopback server was reached")
	}
}

// Field returns a frame's field by name.
func Field(t *testing.T, f model.Frame, name string) model.Field {
	t.Helper()
	for _, fd := range f.Fields {
		if fd.Name == name {
			return fd
		}
	}
	t.Fatalf("frame has no field %q (fields %v)", name, Names(f))
	return model.Field{}
}

// Names lists a frame's field names.
func Names(f model.Frame) []string {
	out := make([]string, len(f.Fields))
	for i, fd := range f.Fields {
		out[i] = fd.Name
	}
	return out
}
