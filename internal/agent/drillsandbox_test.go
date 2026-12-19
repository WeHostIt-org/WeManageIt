package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// sandboxDocker is a Docker engine in memory, for the drill sandbox: a
// real engine is not part of the tests, so Docker's own handling of an
// internal network is not verified here.
type sandboxDocker struct {
	mu         sync.Mutex
	images     map[string]bool
	networks   map[string]map[string]any
	containers map[string]map[string]any
	bodies     map[string]map[string]any
	requests   []string
}

func newSandboxDocker() *sandboxDocker {
	return &sandboxDocker{images: map[string]bool{"alpine:3.20": true}, networks: map[string]map[string]any{}, containers: map[string]map[string]any{}, bodies: map[string]map[string]any{}}
}

func (f *sandboxDocker) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
	answer := func(status int, v any) (*http.Response, error) {
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
	}
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	p := r.URL.Path
	switch {
	case r.Method == "GET" && strings.HasPrefix(p, "/images/"):
		if f.images[strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json")] {
			return answer(200, map[string]any{})
		}
	case r.Method == "GET" && strings.HasPrefix(p, "/networks/"):
		if n, ok := f.networks[strings.TrimPrefix(p, "/networks/")]; ok {
			return answer(200, n)
		}
	case r.Method == "POST" && p == "/networks/create":
		name := body["Name"].(string)
		f.networks[name] = map[string]any{"Name": name, "Internal": body["Internal"], "Labels": body["Labels"]}
		return answer(201, map[string]any{"Id": name})
	case r.Method == "DELETE" && strings.HasPrefix(p, "/networks/"):
		delete(f.networks, strings.TrimPrefix(p, "/networks/"))
		return answer(204, nil)
	case r.Method == "GET" && strings.HasSuffix(p, "/json") && strings.HasPrefix(p, "/containers/"):
		if c, ok := f.containers[strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/json")]; ok {
			return answer(200, c)
		}
	case r.Method == "POST" && p == "/containers/create":
		name := r.URL.Query().Get("name")
		host := body["HostConfig"].(map[string]any)
		f.bodies[name] = body
		f.containers[name] = map[string]any{"State": map[string]any{"Running": false}, "Config": map[string]any{"Labels": body["Labels"]},
			"NetworkSettings": map[string]any{"Networks": map[string]any{host["NetworkMode"].(string): map[string]any{}}}}
		return answer(201, map[string]any{"Id": name})
	case r.Method == "POST" && strings.HasSuffix(p, "/start"):
		name := strings.TrimSuffix(strings.TrimPrefix(p, "/containers/"), "/start")
		f.containers[name]["State"] = map[string]any{"Running": true}
		return answer(204, nil)
	case r.Method == "DELETE" && strings.HasPrefix(p, "/containers/"):
		delete(f.containers, strings.TrimPrefix(p, "/containers/"))
		return answer(204, nil)
	}
	return answer(404, map[string]string{"message": "no such object"})
}

func TestDrillSandbox(t *testing.T) {
	const run = "0a1b2c3d-0000-4000-8000-000000000001"
	f := newSandboxDocker()
	c := &Client{docker: &http.Client{Transport: f}}
	call := func(in agentprotocol.DrillSandboxRequest) agentprotocol.DrillSandboxResult {
		b, _ := json.Marshal(in)
		return c.drillSandbox(context.Background(), agentprotocol.Task{Kind: agentprotocol.DrillSandboxTask, Body: b})
	}
	// An image that is not on the host is refused, never pulled.
	if res := call(agentprotocol.DrillSandboxRequest{Op: "create", Run: run, Image: "debian:12"}); res.State != "error" || !strings.Contains(res.Message, "never pulls") {
		t.Fatalf("missing image: %+v", res)
	}
	for _, r := range f.requests {
		if strings.Contains(r, "/images/create") {
			t.Fatalf("pulled: %v", f.requests)
		}
	}
	res := call(agentprotocol.DrillSandboxRequest{Op: "create", Run: run, Image: "alpine:3.20"})
	if !res.Isolated() || res.Name != "wmi-drill-0a1b2c3d0000" {
		t.Fatalf("create: %+v", res)
	}
	// The container is locked down: read-only, no capabilities, no host
	// paths, on the internal network alone.
	if b := f.bodies[res.Name]; b["User"] != "65534:65534" || fmt.Sprint(b["Entrypoint"]) != "[]" {
		t.Fatalf("runs as %v with entrypoint %v", b["User"], b["Entrypoint"])
	}
	for _, bad := range []string{"../etc", "alpine/../x", "a//b", "-alpine", "alpine..x:1", "registry.example.com:5000/alpine"} {
		if agentprotocol.DrillImage.MatchString(bad) {
			t.Errorf("image %q accepted", bad)
		}
	}
	for _, good := range []string{"alpine:3.20", "library/alpine", "example/drill-sandbox:v1.2", "alpine@sha256:" + strings.Repeat("a", 64)} {
		if !agentprotocol.DrillImage.MatchString(good) {
			t.Errorf("image %q refused", good)
		}
	}
	host := f.bodies[res.Name]["HostConfig"].(map[string]any)
	if host["ReadonlyRootfs"] != true || host["NetworkMode"] != res.Name || host["Binds"] != nil || host["Privileged"] != nil {
		t.Fatalf("host config: %+v", host)
	}
	if f.networks[res.Name]["Internal"] != true {
		t.Fatal("the network is not internal")
	}
	// Creating again is the same sandbox.
	if res := call(agentprotocol.DrillSandboxRequest{Op: "create", Run: run, Image: "alpine:3.20"}); !res.Isolated() {
		t.Fatalf("create again: %+v", res)
	}
	// Another drill's name, or a sandbox without the drill's label, is
	// never touched.
	other := "0a1b2c3d-0000-4000-8000-000000000002"
	if res := call(agentprotocol.DrillSandboxRequest{Op: "remove", Run: other}); res.State != "error" || len(f.containers) != 1 {
		t.Fatalf("removed another drill's sandbox: %+v", res)
	}
	if res := call(agentprotocol.DrillSandboxRequest{Op: "remove", Run: run}); !res.Gone || len(f.containers)+len(f.networks) != 0 {
		t.Fatalf("remove: %+v", res)
	}
	if res := call(agentprotocol.DrillSandboxRequest{Op: "create", Run: "not-a-run", Image: "alpine:3.20"}); res.State != "error" {
		t.Fatalf("a bad run: %+v", res)
	}
	if (&Client{}).drillSandbox(context.Background(), agentprotocol.Task{Body: []byte(`{"op":"inspect","run":"` + run + `"}`)}).State != "unavailable" {
		t.Fatal("no Docker answered as available")
	}
}
