package swarm

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/containers"
)

type recordingTransport struct{ seen []string }

func (t *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.seen = append(t.seen, r.URL.Host+" "+r.Method+" "+r.URL.Path)
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Request: r}, nil
}

// TestEngineProxy checks that the loopback proxy only serves requests
// under its random prefix and forwards them to the agent, prefix removed.
func TestEngineProxy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := &recordingTransport{}
	host, stop, err := engineProxy(ctx, tr, "agent-7")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	base := "http://" + strings.TrimPrefix(host, "tcp://")
	prefix := base[strings.LastIndex(base, "/"):]
	if len(prefix) != 33 {
		t.Fatalf("prefix %q", prefix)
	}
	root := strings.TrimSuffix(base, prefix)
	for _, path := range []string{"/v1.47/services", "/_ping", prefix + "x/v1.47/services"} {
		res, err := http.Get(root + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
	}
	res, err := http.Post(base+"/v1.47/services/create", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || len(tr.seen) != 1 || tr.seen[0] != "agent-7 POST /v1.47/services/create" {
		t.Fatalf("%d %v", res.StatusCode, tr.seen)
	}
	stop()
	if _, err := http.Get(base + "/_ping"); err == nil {
		t.Fatal("proxy still serving after stop")
	}
}

// TestConvertContainer checks how a container definition becomes a
// service, and that what cannot carry over is listed.
func TestConvertContainer(t *testing.T) {
	in := containers.CreateInput{Name: "api", Image: "shop/api:2", Env: []string{"A=1"}, Command: []string{"serve", "--port", "80"}, Restart: "on-failure:4", Network: "backend",
		Labels: map[string]string{"team": "shop", "com.docker.compose.project": "x"},
		Ports:  []containers.Port{{Host: 8080, Container: 80, Protocol: "tcp"}, {Host: 9090, Container: 90, Bind: "127.0.0.1"}},
		Mounts: []containers.Mount{{Type: "volume", Source: "data", Target: "/data"}, {Type: "bind", Source: "/srv/x", Target: "/x", ReadOnly: true}},
		Args:   []string{"--memory", "512m", "--cpus", "1.5", "--workdir", "/app", "--user", "1000", "--privileged"},
		Build:  "",
	}
	svc, skipped := convert(in)
	if svc.Name != "api" || svc.Image != "shop/api:2" || strings.Join(svc.Args, " ") != "serve --port 80" || svc.Restart.Condition != "on-failure" || svc.Restart.MaxAttempts != 4 ||
		svc.Networks[0].Target != "backend" || svc.ContainerLabels["team"] != "shop" || svc.ContainerLabels["com.docker.compose.project"] != "" ||
		svc.Ports[0].Published != 8080 || svc.Ports[1].Protocol != "tcp" || svc.Mounts[1].Type != "bind" || !svc.Mounts[1].ReadOnly ||
		svc.Resources.MemoryLimit != 512<<20 || svc.Resources.CPULimit != 1.5 || svc.Workdir != "/app" || svc.User != "1000" {
		t.Fatalf("converted %+v", svc)
	}
	joined := strings.Join(skipped, "\n")
	for _, want := range []string{"127.0.0.1", "/srv/x must exist", "--privileged"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("skipped lacks %q: %s", want, joined)
		}
	}
	if err := svc.validate(); err != nil {
		t.Fatal(err)
	}
}
