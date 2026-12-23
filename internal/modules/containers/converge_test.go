package containers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/environments"
)

// Declarative deployments create a missing container and replace an existing one by exact name.
func TestConvergeCreatesOrReplacesByName(t *testing.T) {
	for _, existing := range []bool{false, true} {
		old := exampleInspection(t)
		var mu sync.Mutex
		var calls []string
		var created map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, r.Method+" "+r.URL.Path)
			switch {
			case r.URL.Path == "/containers/json":
				var filters map[string][]string
				_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters)
				if filters["name"][0] != "^/service$" {
					t.Errorf("name filter %v", filters)
				}
				list := []map[string]any{{"Id": strings.Repeat("c", 64), "Names": []string{"/service-other"}}}
				if existing {
					list = append(list, map[string]any{"Id": old.ID, "Names": []string{"/service"}})
				}
				_ = json.NewEncoder(w).Encode(list)
			case r.URL.Path == "/containers/"+old.ID+"/json":
				_ = json.NewEncoder(w).Encode(old)
			case strings.HasPrefix(r.URL.Path, "/containers/create"):
				_ = json.NewDecoder(r.Body).Decode(&created)
				_, _ = w.Write([]byte(`{"Id":"` + strings.Repeat("b", 64) + `"}`))
			default:
				w.WriteHeader(204)
			}
		}))
		in := CreateInput{Name: "service", Image: "nginx:declared", Restart: "unless-stopped", Network: "appnet", Start: true}
		if existing {
			in, _ = inputFromInspection(old)
			in.Image = "nginx:declared"
		}
		config, err := BuildConfig(in)
		if err != nil {
			t.Fatal(err)
		}
		err = converge(context.Background(), &Engine{HTTP: srv.Client(), Base: srv.URL}, containerExecution{Input: in, Config: config}, io.Discard)
		srv.Close()
		if err != nil {
			t.Fatal(existing, err)
		}
		if created["Image"] != "nginx:declared" {
			t.Fatalf("existing=%v: declared image not used: %v", existing, created["Image"])
		}
		joined := strings.Join(calls, ",")
		renamed := strings.Contains(joined, "/containers/"+old.ID+"/rename")
		if existing != renamed {
			t.Fatalf("existing=%v: unexpected calls %s", existing, joined)
		}
		if existing && created["User"] != "1000" {
			t.Fatal("replacement dropped settings the declaration does not manage")
		}
	}
}

// A container a Resource Sync deploys passes the same gates as any other.
func TestConvergeGates(t *testing.T) {
	held := errors.New("held back")
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("asked Docker for %s", r.URL.Path) }))
	defer srv.Close()
	env := environments.Environment{ID: "env-1", Endpoint: srv.URL}
	in := CreateInput{Name: "service", Image: "nginx:declared", Restart: "no"}
	gate := &Module{Gate: func(_ context.Context, e environments.Environment, name, image string, _ io.Writer) error {
		if e.ID != "env-1" || name != "service" || image != "nginx:declared" {
			t.Errorf("asked about %s %s %s", e.ID, name, image)
		}
		return held
	}}
	rules := &Module{Rules: func(_ context.Context, _ environments.Environment, name string, config map[string]any, _ io.Writer) error {
		if name != "service" || config["Image"] != "nginx:declared" {
			t.Errorf("asked about %s %v", name, config)
		}
		return held
	}}
	for name, m := range map[string]*Module{"gate": gate, "rules": rules} {
		if err := m.Converge(context.Background(), env, nil, in, io.Discard); !errors.Is(err, held) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
