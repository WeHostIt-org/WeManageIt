package swarm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/containers"
)

const checkedDigest = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

// ruled is a module whose rules hold registry.example.com/team images to one
// digest and refuse everything else.
func ruled(asked *[]string) *Module {
	return &Module{
		Enforced: func(context.Context) (bool, error) { return true, nil },
		AdmitImages: func(_ context.Context, _, _, _ string, images []string, _ io.Writer) (map[string]string, error) {
			held := map[string]string{}
			for _, i := range images {
				*asked = append(*asked, i)
				if !strings.HasPrefix(i, "registry.example.com/team/") {
					return nil, errors.New("Blocked by the supply chain rules: " + i)
				}
				held[i] = checkedDigest
			}
			return held, nil
		},
	}
}

// TestServiceAdmission: a service is created and changed only with the
// digest the rules checked, and one that keeps its content is left alone.
func TestServiceAdmission(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = append(sent, r.URL.Path+" "+string(b))
		_, _ = w.Write([]byte(`{"ID":"s1"}`))
	}))
	defer srv.Close()
	asked := []string{}
	m := ruled(&asked)
	c := &Conn{Engine: &containers.Engine{HTTP: srv.Client(), Base: srv.URL}}
	spec := func(image string) map[string]any {
		return map[string]any{"Name": "web", "TaskTemplate": map[string]any{"ContainerSpec": map[string]any{"Image": image}}}
	}
	ctx := context.Background()
	pinned := "registry.example.com/team/web:1@" + checkedDigest
	if _, err := m.update(ctx, c, rawService{ID: "s1", image: "x"}, spec("registry.example.com/team/web:1"), ""); err != nil || len(sent) != 1 || !strings.Contains(sent[0], pinned) {
		t.Fatalf("%v %v", err, sent)
	}
	_, err := m.update(ctx, c, rawService{ID: "s1", image: "x"}, spec("registry.example.com/other:1"), "")
	if err == nil || engineStatus(err) != 409 || len(sent) != 1 {
		t.Fatalf("%v %v", err, sent)
	}
	if err = m.admitImages(ctx, c, spec("registry.example.com/other:1"), ""); err == nil {
		t.Fatal("a new service ran an image the rules refuse")
	}
	// Scaling what runs asks nobody; a tag without a digest could move.
	asked = []string{}
	kept := "registry.example.com/other:1@" + checkedDigest
	if _, err = m.update(ctx, c, rawService{ID: "s1", image: kept}, spec(kept), ""); err != nil || len(asked) != 0 {
		t.Fatalf("%v %v", err, asked)
	}
	if _, err = m.update(ctx, c, rawService{ID: "s1", image: "registry.example.com/other:1"}, spec("registry.example.com/other:1"), ""); err == nil {
		t.Fatal("a tag was pulled again without a check")
	}
	if _, err = m.update(ctx, c, rawService{ID: "s1"}, spec("registry.example.com/other:1"), "&rollback=previous"); err != nil {
		t.Fatalf("a rollback was refused: %v", err)
	}
}

// TestStackAdmission: a stack is deployed from the definition Docker
// resolved, with every checked image pinned.
func TestStackAdmission(t *testing.T) {
	asked := []string{}
	m := ruled(&asked)
	image := "registry.example.com/team/web:1"
	m.Command = func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		if strings.Join(args[:2], " ") != "stack config" {
			t.Errorf("ran %v", args)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperStackConfig")
		// The caller sets the environment, so the image travels as a file.
		return cmd
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "compose.yaml")
	deploy := func() (string, error) {
		if err := os.WriteFile(file, []byte("services: {web: {image: '"+image+"'}}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return m.admitStackImages(context.Background(), &Conn{}, "shop", file, dir, append(os.Environ(), "WMI_HELPER_FILE="+file), &bytes.Buffer{})
	}
	checked, err := deploy()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(checked)
	if err != nil || checked == file || !strings.Contains(string(b), image+"@"+checkedDigest) {
		t.Fatalf("%v %s", err, b)
	}
	image = "docker.io/library/other:1"
	if _, err = deploy(); err == nil {
		t.Fatal("a stack with a refused image was deployed")
	}
}

// TestHelperStackConfig stands in for docker stack config.
func TestHelperStackConfig(*testing.T) {
	file := os.Getenv("WMI_HELPER_FILE")
	if file == "" {
		return
	}
	b, _ := os.ReadFile(file)
	_, _ = os.Stdout.Write(b)
	os.Exit(0)
}
