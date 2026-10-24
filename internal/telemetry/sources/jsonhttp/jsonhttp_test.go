package jsonhttp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

func TestJSONColumns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/orders" || r.URL.Query().Get("status") != "open" || r.URL.Query().Get("api_key") != "k-secret" {
			t.Errorf("bad request %s", r.URL)
		}
		if r.Header.Get("X-Team") != "ops" || r.Method != http.MethodPost {
			t.Errorf("bad header or method")
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"limit":2}` || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("bad body %s", b)
		}
		_, _ = w.Write([]byte(`{"data":{"items":[
			{"id":1,"customer":{"name":"Ada"},"total":"12.50","created":"2026-10-01T11:00:00Z","paid":true,"tags":["a"]},
			{"id":2,"customer":{"name":"Bob"},"total":7,"created":1790852436,"paid":"false","tags":[]}]}}`))
	}))
	defer srv.Close()
	cfg := sourcetest.Config("json", srv.URL+"/api", map[string]any{"httpHeaderName1": "X-Team", "queryParamName1": "api_key"},
		map[string]string{"httpHeaderValue1": "ops", "queryParamValue1": "k-secret"})
	s := sourcetest.Open(t, cfg)
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"method": "POST", "url": "v2/orders?status=open", "body": `{"limit":2}`, "root": "data.items[*]",
		"columns": []map[string]string{{"selector": "id", "type": "number"}, {"selector": "customer.name", "name": "Customer", "type": "string"},
			{"selector": "total", "type": "number"}, {"selector": "created", "type": "time"}, {"selector": "paid", "type": "boolean"}, {"selector": "tags[0]", "name": "tag"}},
	})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if strings.Join(sourcetest.Names(f), ",") != "id,Customer,total,created,paid,tag" || f.Len() != 2 {
		t.Fatal(sourcetest.Names(f))
	}
	if f.Fields[1].Values[1] != "Bob" || f.Fields[2].Values[0] != 12.5 || f.Fields[3].Values[0] != int64(1790852400000) || f.Fields[3].Values[1] != int64(1790852436000) {
		t.Fatalf("%+v", f.Fields)
	}
	if f.Fields[4].Values[0] != true || f.Fields[4].Values[1] != false || f.Fields[5].Values[0] != "a" || f.Fields[5].Values[1] != nil {
		t.Fatalf("%+v", f.Fields)
	}
	if strings.Contains(f.Meta.ExecutedQuery, "k-secret") {
		t.Fatal("secret in executed query")
	}
}

func TestHostNeverTemplated(t *testing.T) {
	s := sourcetest.Open(t, sourcetest.Config("json", "https://api.example.com/v1", nil, nil)).(*Source)
	for _, u := range []string{"https://evil.example.com/v1/x", "//evil.example.com/v1/x", "http://api.example.com/v1/x", "../admin", "a/../../admin", "https://user@api.example.com/v1"} {
		if _, err := s.Resolve(Target{URL: u}); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	got, err := s.Resolve(Target{URL: "https://api.example.com/v1/items?x=1"})
	if err != nil || got.String() != "https://api.example.com/v1/items?x=1" {
		t.Fatal(got, err)
	}
}

func TestCSVAndTimeSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("time,host,cpu\n2026-10-01T11:00:00Z,a,1.5\n2026-10-01T11:01:00Z,a,2\n2026-10-01T11:00:00Z,b,3\n"))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("json", srv.URL, nil, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"parser": "csv", "format": "timeseries", "columns": []map[string]string{{"selector": "time", "type": "time"}, {"selector": "host"}, {"selector": "cpu"}}})))
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Meta.Type != "timeseries-multi" || frames[0].Fields[1].Labels["host"] != "a" || frames[0].Fields[1].Values[1] != 2.0 {
		t.Fatalf("%+v", frames)
	}
}

func TestXML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><feed><entry id="1"><title>Disk full</title><sev>3</sev></entry><entry id="2"><title>CPU high</title><sev>2</sev></entry></feed>`))
	}))
	defer srv.Close()
	s := sourcetest.Open(t, sourcetest.Config("json", srv.URL, nil, nil))
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"parser": "xml", "root": "feed.entry"})))
	if err != nil {
		t.Fatal(err)
	}
	f := frames[0]
	if strings.Join(sourcetest.Names(f), ",") != "id,title,sev" || f.Fields[1].Values[1] != "CPU high" || f.Fields[0].Values[0] != "1" {
		t.Fatalf("%v %+v", sourcetest.Names(f), f.Fields)
	}
	frames, _ = s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"parser": "xml", "root": "feed.entry[1]",
		"columns": []map[string]string{{"selector": "sev", "type": "number"}, {"selector": "@id", "name": "id"}}})))
	if frames[0].Len() != 1 || frames[0].Fields[0].Values[0] != 2.0 {
		t.Fatalf("%+v", frames[0])
	}
}

func TestSelect(t *testing.T) {
	v := map[string]any{"a": []any{map[string]any{"b": 1.0}, map[string]any{"b": 2.0}}}
	if got := Select(v, "$.a[*].b"); len(got) != 2 || got[1] != 2.0 {
		t.Fatal(got)
	}
	if got := Select(v, "a[-1].b"); len(got) != 1 || got[0] != 2.0 {
		t.Fatal(got)
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("json", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		return s.Health(ctx)
	})
}
