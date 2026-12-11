package googlesheets

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const sheetID = "1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms"

func TestRangeAsTable(t *testing.T) {
	var reads atomic.Int32
	var key, path string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("X-Goog-Api-Key")
		if r.URL.Query().Get("key") != "" {
			t.Error("the API key travelled in the address")
		}
		switch {
		case r.URL.Path == "/v4/spreadsheets/"+sheetID:
			_, _ = io.WriteString(w, `{"sheets":[{"properties":{"title":"Sales Q4"}},{"properties":{"title":"Other"}}]}`)
		case strings.HasPrefix(r.URL.Path, "/v4/spreadsheets/"+sheetID+"/values/"):
			reads.Add(1)
			path = r.URL.Path
			_, _ = io.WriteString(w, `{"values":[["Day","Region","Amount","Paid",""],
				["2026-10-01 11:10:00","EU",120.5,true],["2026-10-01 11:20:00","US",80,false,"x"],["2026-09-01 00:00:00","EU","",true]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := sheetsURL
	sheetsURL = srv.URL
	defer func() { sheetsURL = old }()
	cfg := sourcetest.Config("googlesheets", "", map[string]any{"defaultSpreadsheet": "https://docs.google.com/spreadsheets/d/" + sheetID + "/edit#gid=0"}, map[string]string{"apiKey": "AIza-secret"})
	src, err := sources.Open(cfg, sources.Deps{HTTP: func(guard.Options) *http.Client { return srv.Client() }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if key != "AIza-secret" {
		t.Fatalf("key %q", key)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"useTimeFilter": true})))
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v4/spreadsheets/"+sheetID+"/values/'Sales Q4'" {
		t.Fatalf("range path %q", path)
	}
	f := frames[0]
	if f.Len() != 2 {
		t.Fatalf("time filter kept %d rows", f.Len())
	}
	types := map[string]model.FieldType{"Day": model.FieldTime, "Region": model.FieldString, "Amount": model.FieldNumber, "Paid": model.FieldBoolean, "Field 5": model.FieldString}
	for name, want := range types {
		if fd := sourcetest.Field(t, f, name); fd.Type != want {
			t.Errorf("%s: %s, want %s", name, fd.Type, want)
		}
	}
	if v := sourcetest.Field(t, f, "Day").Values[0]; v != time.Date(2026, 10, 1, 11, 10, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("day %v", v)
	}
	// A second query within the cache time reads nothing.
	if _, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{}))); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 1 {
		t.Fatalf("read %d times", reads.Load())
	}
	sheets, err := src.Metadata(ctx, sources.MetaRequest{What: "sheets"})
	if err != nil || strings.Join(sheets, ",") != "Sales Q4,Other" {
		t.Fatalf("sheets %v %v", sheets, err)
	}
	if _, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"spreadsheet": "../../etc"}))); err == nil {
		t.Fatal("a bad spreadsheet ID was accepted")
	}
}

func TestAuthChoicesAndGuard(t *testing.T) {
	if _, err := New(sourcetest.Config("googlesheets", "", map[string]any{"authenticationType": "gce"}, nil), sources.Deps{}); err == nil {
		t.Fatal("gce accepted")
	}
	if _, err := New(sourcetest.Config("googlesheets", "", map[string]any{"authenticationType": "jwt"}, nil), sources.Deps{}); err == nil {
		t.Fatal("jwt without a key accepted")
	}
	src, _ := New(sourcetest.Config("googlesheets", "", nil, map[string]string{"apiKey": "k-123"}), sources.Deps{})
	if err := src.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "default spreadsheet") {
		t.Fatalf("health %v", err)
	}
	// The default deps go through the guard.
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer srv.Close()
	old := sheetsURL
	sheetsURL = srv.URL
	defer func() { sheetsURL = old }()
	cfg := sourcetest.Config("googlesheets", "", map[string]any{"defaultSpreadsheet": sheetID}, map[string]string{"apiKey": "k-123"})
	cfg.AllowPrivate = false
	s, _ := New(cfg, sources.Deps{})
	if err := s.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "private network") || hit.Load() {
		t.Fatalf("want a private network refusal, got %v (reached %v)", err, hit.Load())
	}
}
