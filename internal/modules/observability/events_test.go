package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestEventFilterJobs(t *testing.T) {
	const env = "6f1c2b0e-0000-4000-8000-000000000001"
	deploy := map[string]any{"kind": "compose.deploy", "resource": "compose:agent://" + env + ":shop", "label": "shop · web-1"}
	other := map[string]any{"kind": "compose.deploy", "resource": "compose:agent://" + env + "0:shop", "label": "shop · web-10"}
	replace := map[string]any{"kind": "container.replace", "resource": "containers:agent://" + env, "label": "redis · web-1"}
	pkgs := map[string]any{"kind": "host.packages", "resource": "host:" + env, "label": "Package updates · web-1"}
	server := eventFilter{Environment: env, endpoint: "agent://" + env, envName: "web-1"}
	for _, c := range []struct {
		name string
		f    eventFilter
		job  map[string]any
		want bool
	}{
		{"no filter", eventFilter{}, other, true},
		{"server's stack deploy", server, deploy, true},
		{"longer endpoint is another server", server, other, false},
		{"server by ID in resource", server, pkgs, true},
		{"stack", eventFilter{Environment: env, Stack: "shop", endpoint: server.endpoint, envName: "web-1"}, deploy, true},
		{"stack, other container job", eventFilter{Environment: env, Stack: "shop", endpoint: server.endpoint, envName: "web-1"}, replace, false},
		{"container", eventFilter{Environment: env, Container: "redis", endpoint: server.endpoint, envName: "web-1"}, replace, true},
		{"container widens to its stack", eventFilter{Environment: env, Stack: "shop", Container: "shop-web-1", endpoint: server.endpoint, envName: "web-1"}, deploy, true},
		{"stack without server", eventFilter{Stack: "shop"}, deploy, true},
		{"unknown server", eventFilter{Environment: env, endpoint: "\x00none", envName: "\x00none"}, deploy, true}, // ID in resource
		{"unknown server, no ID", eventFilter{Environment: "x", endpoint: "\x00none", envName: "\x00none"}, deploy, false},
	} {
		if got := c.f.jobMatches(c.job); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if !deployKind("compose.deploy") || !deployKind("container.replace") || deployKind("compose.validate") || deployKind("host.packages") {
		t.Error("deploy kinds are wrong")
	}
}

func TestEventFilterAlerts(t *testing.T) {
	a := map[string]any{"environmentId": "e1", "resourceKind": "stack", "resourceName": "shop"}
	if !(eventFilter{Environment: "e1"}).alertMatches(a) || (eventFilter{Environment: "e2"}).alertMatches(a) {
		t.Error("environment filter is wrong")
	}
	if !(eventFilter{Stack: "shop"}).alertMatches(a) || (eventFilter{Container: "shop"}).alertMatches(a) {
		t.Error("object filter is wrong")
	}
}

func TestJobsInPagesAndNarrows(t *testing.T) {
	var asked []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("before") == "" {
			_, _ = w.Write([]byte(`{"items":[{"kind":"compose.deploy"}],"nextCursor":7}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"kind":"compose.stop"}],"nextCursor":0}`))
	})
	s := eventsSource{m: &Module{API: api}, r: httptest.NewRequest("GET", "/api/observe/query", nil)}
	now := time.Now()
	f := eventFilter{Environment: "e", Stack: "shop", endpoint: "agent://e"}
	list, err := s.jobsIn(context.Background(), now.Add(-time.Hour), now, f.jobResource("deploys"))
	if err != nil || len(list) != 2 || len(asked) != 2 {
		t.Fatalf("list %v, err %v, asked %v", list, err, asked)
	}
	if q, _ := url.ParseQuery(asked[1]); q.Get("resource") != "compose:agent://e:shop" || q.Get("before") != "7" || q.Get("from") == "" {
		t.Errorf("second page asked %q", asked[1])
	}
	if (eventFilter{Stack: "shop"}).jobResource("deploys") != "" || f.jobResource("jobs") != "" {
		t.Error("only a Stack's deploys narrow by resource")
	}
	forbidden := eventsSource{m: &Module{API: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) })}, r: s.r}
	if list, err := forbidden.jobsIn(context.Background(), now, now, ""); err != nil || list != nil {
		t.Errorf("forbidden: %v %v", list, err)
	}
}

func TestEventFilterDecodes(t *testing.T) {
	var q struct {
		Type string `json:"type"`
		eventFilter
	}
	if err := json.Unmarshal([]byte(`{"type":"deploys","environment":"e","stack":"s","container":"c"}`), &q); err != nil {
		t.Fatal(err)
	}
	if q.Type != "deploys" || q.Environment != "e" || q.Stack != "s" || q.Container != "c" {
		t.Errorf("decoded %+v", q)
	}
}
