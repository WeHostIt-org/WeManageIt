package graphite

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

func TestRenderAndFind(t *testing.T) {
	var form url.Values
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/graphite/render":
			b, _ := io.ReadAll(r.Body)
			form, _ = url.ParseQuery(string(b))
			_, _ = io.WriteString(w, `[{"target":"servers.web1.cpu","tags":{"name":"servers.web1.cpu","dc":"eu"},"datapoints":[[1.5,1790852400],[null,1790852460],[3,1790852520]]},
				{"target":"servers.web2.cpu","tags":{},"datapoints":[]}]`)
		case "/graphite/metrics/find":
			if r.URL.Query().Get("query") == "servers.*" {
				_, _ = io.WriteString(w, `[{"text":"web2","id":"servers.web2","leaf":0},{"text":"web1","id":"servers.web1","leaf":0}]`)
				return
			}
			_, _ = io.WriteString(w, `[{"text":"servers","id":"servers","leaf":0}]`)
		case "/graphite/tags/autoComplete/values":
			_, _ = io.WriteString(w, `["eu","us"]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	src := sourcetest.Open(t, sourcetest.Config("graphite", srv.URL+"/graphite", nil, map[string]string{"token": "g-secret"}))
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"target": "servers.*.cpu", "targetFull": "sumSeries(servers.*.cpu)"})))
	if err != nil {
		t.Fatal(err)
	}
	if form.Get("target") != "sumSeries(servers.*.cpu)" || form.Get("from") != "1790852400" || form.Get("until") != "1790856000" || form.Get("format") != "json" || form.Get("maxDataPoints") != "100" {
		t.Fatalf("render form %v", form)
	}
	if auth != "Bearer g-secret" {
		t.Fatalf("auth %q", auth)
	}
	if len(frames) != 2 {
		t.Fatalf("frames %d", len(frames))
	}
	f := frames[0]
	if f.Name != "servers.web1.cpu" || f.Len() != 3 || f.Fields[0].Values[0] != int64(1790852400000) || f.Fields[1].Values[1] != nil || f.Fields[1].Values[2] != 3.0 {
		t.Fatalf("frame %+v", f.Fields)
	}
	if f.Fields[1].Labels["dc"] != "eu" || f.Fields[1].Labels["name"] != "" {
		t.Fatalf("labels %v", f.Fields[1].Labels)
	}
	nodes, err := src.Metadata(ctx, sources.MetaRequest{What: "find", Search: "servers.*"})
	if err != nil || strings.Join(nodes, ",") != "web1,web2" {
		t.Fatalf("find %v %v", nodes, err)
	}
	nodes, err = src.Metadata(ctx, sources.MetaRequest{What: "find", Search: "servers.*", Params: map[string]string{"full": "true"}})
	if err != nil || strings.Join(nodes, ",") != "servers.web1,servers.web2" {
		t.Fatalf("find full %v %v", nodes, err)
	}
	vals, err := src.Metadata(ctx, sources.MetaRequest{What: "values", Label: "dc"})
	if err != nil || strings.Join(vals, ",") != "eu,us" {
		t.Fatalf("values %v %v", vals, err)
	}
}

func TestErrorsAndGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad target, basic g-secret", 400)
	}))
	defer srv.Close()
	src := sourcetest.Open(t, sourcetest.Config("graphite", srv.URL, map[string]any{"basicAuthUser": "u"}, map[string]string{"basicAuthPassword": "g-secret"}))
	_, err := src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"target": "nope("})))
	if err == nil || strings.Contains(err.Error(), "g-secret") || !strings.Contains(err.Error(), "400") {
		t.Fatalf("error %v", err)
	}
	if _, err := src.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"target": "a\nb"}))); err == nil {
		t.Fatal("a two-line target was sent")
	}
	sourcetest.RefusesPrivate(t, sourcetest.Config("graphite", "", nil, nil), func(ctx context.Context, s sources.Source) error {
		_, err := s.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"target": "a.b"})))
		return err
	})
}
