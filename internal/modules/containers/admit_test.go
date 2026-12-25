package containers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestVerifiedContent: a container is started only when it was made from the
// content that was checked, not from whatever its tag names by then.
func TestVerifiedContent(t *testing.T) {
	id, ran := strings.Repeat("a", 64), []string{}
	image := "sha256:checked"
	project := []map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ran = append(ran, r.Method+" "+r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/create"):
			_ = json.NewEncoder(w).Encode(map[string]string{"Id": id})
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_ = json.NewEncoder(w).Encode(project)
		case strings.HasSuffix(r.URL.Path, "/json"):
			_ = json.NewEncoder(w).Encode(map[string]any{"Id": id, "Name": "/web", "Image": image, "HostConfig": map[string]any{}, "Config": map[string]any{"Image": "registry.example.com/web:1"}})
		default:
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	e := &Engine{HTTP: srv.Client(), Base: srv.URL}
	run := func() error {
		ran = []string{}
		return runContainer(context.Background(), e, containerExecution{Input: CreateInput{Name: "web", Start: true}, Config: map[string]any{}, content: "sha256:checked"}, io.Discard)
	}
	if err := run(); err != nil || !strings.HasSuffix(ran[len(ran)-1], "/start") {
		t.Fatalf("%v %v", err, ran)
	}
	image = "sha256:moved"
	if err := run(); !errors.Is(err, ErrOtherContent) || strings.Contains(strings.Join(ran, " "), "/start") || !strings.HasPrefix(ran[len(ran)-1], "DELETE ") {
		t.Fatalf("%v %v", err, ran)
	}
	project = []map[string]any{{"Id": id, "Labels": map[string]string{"com.docker.compose.project": "shop"}}}
	list, err := projectContainers(context.Background(), e, "shop", nil)
	if err != nil || len(list) != 1 || list[0].Reference != "registry.example.com/web:1" || list[0].ImageID != "sha256:moved" {
		t.Fatalf("%v %+v", err, list)
	}
}
