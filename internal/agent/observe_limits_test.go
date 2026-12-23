package agent

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestContainerLimitMetrics(t *testing.T) {
	inspects, events := 0, []string{}
	oom := ""
	c := &Client{docker: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		answer := func(code int, body string) (*http.Response, error) {
			return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		switch {
		case r.URL.Path == "/events":
			events = append(events, r.URL.Query().Get("since")+"-"+r.URL.Query().Get("until"))
			return answer(200, oom)
		case strings.HasSuffix(r.URL.Path, "/web/json"):
			inspects++
			return answer(200, `{"RestartCount":3,"HostConfig":{"Memory":268435456,"NanoCpus":500000000}}`)
		case strings.HasSuffix(r.URL.Path, "/old/json"):
			return answer(200, `{"HostConfig":{"CpuQuota":150000,"CpuPeriod":50000}}`)
		}
		return answer(404, `{"message":"no such container"}`)
	})}}
	web, old := listedContainer{ID: "web", Names: []string{"/web"}}, listedContainer{ID: "old", Names: []string{"/old"}}
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	read := func(lc listedContainer) map[string]float64 {
		f, ok := c.containerFacts(ctx, lc.ID, now)
		if !ok {
			return nil
		}
		out := map[string]float64{}
		for _, m := range c.limitMetrics(lc, f) {
			if m.labels["name"] != lc.name() {
				t.Fatalf("%v", m.labels)
			}
			out[m.labels["__name__"]] = m.value
		}
		return out
	}
	// Before the engine answered about events, nothing claims there were none.
	if got := read(web); got["container_spec_memory_limit_bytes"] != 268435456 || got["container_spec_cpu_quota"] != 50_000 ||
		got["container_spec_cpu_period"] != 100_000 || got["wmi_container_restarts_total"] != 3 {
		t.Fatalf("%v", got)
	} else if _, ok := got["container_oom_events_total"]; ok {
		t.Fatalf("%v", got)
	}
	if got := read(old); got["container_spec_cpu_quota"] != 300_000 || got["container_spec_memory_limit_bytes"] != 0 {
		t.Fatalf("%v", got)
	}
	if _, ok := c.containerFacts(ctx, "gone", now); ok {
		t.Fatal("an unknown container has limits")
	}
	c.readOOM(ctx, []listedContainer{web, old}, now)
	if got, ok := read(web)["container_oom_events_total"]; !ok || got != 0 {
		t.Fatal("no zero count")
	}
	// Limits and events are read again only after a while.
	now = now.Add(time.Minute)
	c.readOOM(ctx, []listedContainer{web}, now)
	read(web)
	if inspects != 1 || len(events) != 1 {
		t.Fatalf("%d inspects, %v", inspects, events)
	}
	now = now.Add(5 * time.Minute)
	oom = `{"Action":"oom","time":1800000100,"Actor":{"ID":"web"}}
{"Action":"oom","time":1800000200,"Actor":{"ID":"web"}}
{"Action":"oom","time":1800000360,"Actor":{"ID":"web"}}`
	c.readOOM(ctx, []listedContainer{web}, now)
	if got := read(web)["container_oom_events_total"]; got != 2 || inspects != 2 {
		t.Fatalf("%v out-of-memory events, %d inspects", got, inspects)
	}
	if events[1] != "1800000000-1800000360" {
		t.Fatal(events)
	}
	if _, ok := c.containers.facts["old"]; ok {
		t.Fatal("a container that stopped is kept")
	}
	// The event of the last second is counted once, on the next read.
	now = now.Add(5 * time.Minute)
	oom = `{"Action":"oom","time":1800000360,"Actor":{"ID":"web"}}`
	c.readOOM(ctx, []listedContainer{web}, now)
	if got := read(web)["container_oom_events_total"]; got != 3 {
		t.Fatalf("%v", got)
	}
}

func TestThrottleMetrics(t *testing.T) {
	var s containerStats
	lc := listedContainer{ID: "web", Names: []string{"/web"}}
	for _, m := range statsMetrics(lc, s) {
		if strings.Contains(m.labels["__name__"], "cfs") {
			t.Fatal("throttling without a CPU limit")
		}
	}
	s.CPU.Throttling.Periods, s.CPU.Throttling.Throttled = 100, 25
	got := map[string]float64{}
	for _, m := range statsMetrics(lc, s) {
		got[m.labels["__name__"]] = m.value
	}
	if got["container_cpu_cfs_periods_total"] != 100 || got["container_cpu_cfs_throttled_periods_total"] != 25 {
		t.Fatalf("%v", got)
	}
}
