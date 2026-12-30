package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// startEngine is a simulated Docker whose containers start and stop.
type startEngine struct {
	mu         sync.Mutex
	containers map[string]map[string]any
	stopped    []string
	events     chan string
}

func (e *startEngine) run(id, image, imageID string, at time.Time, labels map[string]string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.containers[id] = map[string]any{"Id": id, "Name": "/" + id, "Image": imageID, "Config": map[string]any{"Image": image, "Labels": labels}, "State": map[string]any{"Running": true, "StartedAt": at}}
}

func (e *startEngine) start(id, image, imageID string, labels map[string]string) {
	e.run(id, image, imageID, time.Now(), labels)
	e.events <- id
}

func (e *startEngine) has(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Contains(e.stopped, id)
}

func (e *startEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch parts := strings.Split(r.URL.Path, "/"); {
	case r.URL.Path == "/events":
		w.(http.Flusher).Flush()
		for {
			select {
			case id := <-e.events:
				fmt.Fprintf(w, `{"Type":"container","Action":"start","Actor":{"ID":%q}}`+"\n", id)
				w.(http.Flusher).Flush()
			case <-r.Context().Done():
				return
			}
		}
	case r.URL.Path == "/containers/create":
		w.WriteHeader(201)
		_, _ = io.WriteString(w, `{"Id":"`+r.URL.Query().Get("name")+`"}`)
	case r.URL.Path == "/containers/json":
		e.mu.Lock()
		defer e.mu.Unlock()
		list := []map[string]any{}
		for id := range e.containers {
			list = append(list, map[string]any{"Id": id})
		}
		_ = json.NewEncoder(w).Encode(list)
	case parts[1] == "images":
		_ = json.NewEncoder(w).Encode(map[string]any{"RepoDigests": []string{"registry.example.com/team/web@sha256:" + strings.Repeat("d", 64)}})
	case parts[len(parts)-1] == "stop":
		e.mu.Lock()
		defer e.mu.Unlock()
		e.stopped = append(e.stopped, parts[2])
		w.WriteHeader(204)
	default:
		e.mu.Lock()
		defer e.mu.Unlock()
		_ = json.NewEncoder(w).Encode(e.containers[parts[2]])
	}
}

// TestImageRules covers the supply chain rules on the agent: what it asks
// Core, what it stops, what it does while Core is away, and what it looks
// at after it was away itself.
func TestImageRules(t *testing.T) {
	dir := t.TempDir()
	engine := &startEngine{containers: map[string]map[string]any{}, events: make(chan string, 20)}
	socket := filepath.Join(dir, "docker.sock")
	if err := os.Mkdir(filepath.Join(dir, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip(err)
	}
	server := httptest.NewUnstartedServer(engine)
	server.Listener = l
	server.Start()
	defer server.Close()
	defer server.CloseClientConnections()
	good, bad, asked := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "sha256:"+strings.Repeat("c", 64)

	var mu sync.Mutex
	away := false
	var told []agentprotocol.ImageStart
	boot := func() (*Client, func()) {
		c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket})
		if err != nil {
			t.Fatal(err)
		}
		c.images.retry = 5 * time.Millisecond
		c.images.post = func(_ context.Context, in agentprotocol.ImageStarts) (agentprotocol.ImageVerdicts, int, error) {
			mu.Lock()
			defer mu.Unlock()
			if away {
				return agentprotocol.ImageVerdicts{}, 0, errors.New("away")
			}
			var out agentprotocol.ImageVerdicts
			for _, s := range in.Starts {
				told = append(told, s)
				out.Verdicts = append(out.Verdicts, agentprotocol.ImageVerdict{Accepted: s.ImageID != bad})
			}
			return out, 200, nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); c.images.run(ctx) }()
		return c, func() { cancel(); <-done }
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				mu.Lock()
				defer mu.Unlock()
				t.Fatalf("%s: stopped %v, told %+v", what, engine.stopped, told)
			}
		}
	}
	heard := func(id string, ok func(agentprotocol.ImageStart) bool) bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(told, func(s agentprotocol.ImageStart) bool { return s.Container == id && ok(s) })
	}
	anyhow := func(agentprotocol.ImageStart) bool { return true }
	rules := func(c *Client, revision, mode string) {
		t.Helper()
		body, _ := json.Marshal(agentprotocol.ImageRules{Revision: revision, Mode: mode, Other: "allow", Accepted: []string{good}, Rules: []agentprotocol.ImageRule{{Name: "Signed", Images: []string{"registry.example.com/team/*"}, Mode: "block"}}})
		var out strings.Builder
		if err := c.imageRules(agentprotocol.Task{Body: body}, &out); err != nil || !strings.Contains(out.String(), revision) {
			t.Fatalf("%v %s", err, out.String())
		}
	}

	web := "registry.example.com/team/web:1"
	c, stop := boot()
	// What runs already when the rules arrive is no start.
	engine.run("before", web, bad, time.Now().Add(-time.Hour), nil)
	rules(c, "one", agentprotocol.ImageStartsStop)
	engine.start("good", web, good, nil)
	engine.start("other", "docker.io/library/nginx:1", bad, nil) // pulled from the team's registry too
	engine.start("asked", web, asked, nil)
	engine.start("bad", web, bad, nil)
	engine.start("task", web, bad, map[string]string{"com.docker.swarm.task.id": "x"})
	engine.start("own", web, bad, map[string]string{"com.docker.compose.project": "wemanageit"})
	until("Core refuses", func() bool {
		return engine.has("bad") && engine.has("other") && heard("task", anyhow) && heard("own", anyhow) && heard("asked", anyhow)
	})
	if engine.has("good") || engine.has("asked") || engine.has("task") || engine.has("own") || engine.has("before") || heard("good", anyhow) || heard("before", anyhow) {
		t.Fatalf("stopped %v, told %+v", engine.stopped, told)
	}
	// Core hears that it was stopped.
	until("the stop is told", func() bool {
		c.images.keepUp(t.Context())
		return heard("bad", func(s agentprotocol.ImageStart) bool { return s.Stopped && !s.Decided })
	})
	// A container made through the agent starts once without a question.
	if err := c.dockerJSON(t.Context(), "POST", "/containers/create?name=made", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	engine.start("made", web, bad, nil)
	engine.start("after", web, bad, nil)
	until("the next one", func() bool { return engine.has("after") })
	if engine.has("made") || heard("made", anyhow) {
		t.Fatal("a container made for Core was judged at its first start")
	}
	engine.start("made", web, bad, nil)
	until("its second start", func() bool { return engine.has("made") })

	// Core is away: the kept rules decide, also after a restart of the agent,
	// about what started in between.
	mu.Lock()
	away = true
	mu.Unlock()
	stop()
	engine.run("reboot", web, bad, time.Now(), nil)
	engine.run("again", web, good, time.Now(), nil)
	c, stop = boot()
	until("without Core", func() bool { return engine.has("reboot") })
	if engine.has("again") || engine.has("before") {
		t.Fatalf("stopped %v", engine.stopped)
	}
	stop()
	mu.Lock()
	away = false
	mu.Unlock()
	c, stop = boot()
	until("Core hears later", func() bool {
		c.images.keepUp(t.Context())
		return heard("reboot", func(s agentprotocol.ImageStart) bool { return s.Stopped && s.Decided })
	})
	until("nothing is left", func() bool {
		c.images.keepUp(t.Context())
		c.images.mu.Lock()
		defer c.images.mu.Unlock()
		return len(c.images.kept.Pending) == 0
	})

	// Warnings are told once and stop nothing; switched off, nothing is looked at.
	rules(c, "two", agentprotocol.ImageStartsWarn)
	engine.start("warned", web, bad, nil)
	until("a warning", func() bool { return heard("warned", anyhow) })
	rules(c, "three", agentprotocol.ImageStartsAllow)
	until("off", func() bool { return !c.images.on() })
	stop()
	if engine.has("warned") {
		t.Fatal("a warning stopped a container")
	}
}

// TestImageRulesConcern covers which rule has a say about an image.
func TestImageRulesConcern(t *testing.T) {
	r := agentprotocol.ImageRules{Mode: agentprotocol.ImageStartsStop, Other: "warn", Accepted: []string{"ok"}, Rules: []agentprotocol.ImageRule{
		{Name: "Seen", Images: []string{"ghcr.io/*"}, Mode: "warn"}, {Name: "Team", Images: []string{"ghcr.io/team/*"}, Mode: "block"}}}
	for _, c := range []struct {
		id       string
		names    []string
		concerns bool
		block    bool
		rule     string
	}{
		{"ok", []string{"ghcr.io/team/a"}, false, false, ""},
		{"x", []string{"ghcr.io/other/a"}, true, false, "Seen"},
		{"x", []string{"ghcr.io/team/a"}, true, true, "Team"},
		{"x", []string{"docker.io/library/nginx"}, true, false, ""},
	} {
		if concerns, block, rule := r.Concerns(c.id, c.names); concerns != c.concerns || block != c.block || rule != c.rule {
			t.Errorf("%+v: %v %v %q", c, concerns, block, rule)
		}
	}
	r.Mode = agentprotocol.ImageStartsAllow
	if concerns, _, _ := r.Concerns("x", []string{"ghcr.io/team/a"}); concerns {
		t.Error("switched off")
	}
}
