package server

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/observebench"
	"wemanageit/internal/platform"
)

// TestObserveLoad runs the dashboard load measurement of cmd/observebench
// in small: two people watch a 60-panel dashboard over fresh metrics, first
// the same time range and then each their own. Every panel must show data,
// no refresh may be missed and the newest sample must keep up. The figures
// in docs/OBSERVABILITY.md come from the same code at full size; the limits
// here only catch a refresh that no longer fits its interval. The race
// detector makes a load several times slower, so with it they are only
// logged.
func TestObserveLoad(t *testing.T) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "observeload_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err := root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") }()
	u, _ := url.Parse(base)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{2}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()

	measured := 0
	tooSlow := t.Errorf
	if raceEnabled {
		tooSlow = t.Logf
	}
	// A viewer opens the dashboard up to 5 seconds in, and a refresh counts
	// once the next one starts: the phase leaves room for a few of each.
	err = observebench.Run(ctx, observebench.Options{URL: srv.URL, SetupToken: "setup", History: 20 * time.Minute, Settle: 2 * time.Second,
		Phase: 30 * time.Second, Viewers: []int{2}}, func(r observebench.Result) {
		measured++
		slowest, oldest := observebench.Quantile(r.Refresh, 1), observebench.Quantile(r.Age, 1)
		t.Logf("own range %v: loaded %v, refreshed %v, newest sample %v", r.Own, r.First, r.Refresh, r.Age)
		if len(r.First) != 2 || len(r.Refresh) == 0 || len(r.Age) < 4 || oldest <= 0 {
			tooSlow("own range %v: too little was measured", r.Own)
		}
		if r.Missed > 0 || slowest > 4*time.Second {
			tooSlow("own range %v: %d refreshes missed, the slowest took %s", r.Own, r.Missed, slowest)
		}
		if oldest > 10*time.Second {
			tooSlow("own range %v: the newest sample on screen was %s old", r.Own, oldest)
		}
	})
	if raceEnabled && errors.Is(err, observebench.ErrSlow) {
		t.Skip("this machine is too busy to measure with the race detector on")
	}
	if err != nil {
		t.Fatal(err)
	}
	if measured != 2 {
		t.Fatalf("%d measurements", measured)
	}
}
