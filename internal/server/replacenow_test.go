package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/containers"
)

// fakeDocker keeps containers by name and answers the Docker API calls a
// create or replacement makes, recording them.
type fakeDocker struct {
	mu        sync.Mutex
	byName    map[string]*fakeContainer
	calls     []string
	failStart string
	next      int
}

type fakeContainer struct {
	ID, Name, Image string
	Env             []string
	Running         bool
	Restart         string
}

var dockerVersion = regexp.MustCompile(`^/v1\.\d+`)

func (d *fakeDocker) find(ref string) *fakeContainer {
	if c := d.byName[ref]; c != nil {
		return c
	}
	for _, c := range d.byName {
		if c.ID == ref {
			return c
		}
	}
	return nil
}

func (d *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := dockerVersion.ReplaceAllString(r.URL.Path, "")
	d.calls = append(d.calls, r.Method+" "+p)
	missing := func() { w.WriteHeader(404); fmt.Fprint(w, `{"message":"No such container"}`) }
	parts := strings.Split(strings.TrimPrefix(p, "/containers/"), "/")
	switch {
	case p == "/version":
		json.NewEncoder(w).Encode(map[string]string{"ApiVersion": "1.45"})
	case p == "/images/create":
		fmt.Fprint(w, `{"status":"Pulled"}`)
	case p == "/containers/create":
		var body struct {
			Image string
			Env   []string
		}
		json.NewDecoder(r.Body).Decode(&body)
		d.next++
		c := &fakeContainer{ID: fmt.Sprintf("%064d", d.next), Name: r.URL.Query().Get("name"), Image: body.Image, Env: body.Env, Restart: "unless-stopped"}
		d.byName[c.Name] = c
		json.NewEncoder(w).Encode(map[string]string{"Id": c.ID})
	case len(parts) == 2 && parts[1] == "json":
		c := d.find(parts[0])
		if c == nil {
			missing()
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Id": c.ID, "Name": "/" + c.Name, "Image": c.Image, "Config": map[string]any{"Image": c.Image, "Env": c.Env},
			"HostConfig": map[string]any{"RestartPolicy": map[string]any{"Name": c.Restart}}, "State": map[string]any{"Running": c.Running}, "Mounts": []any{}})
	case len(parts) == 2 && r.Method == "POST":
		c := d.find(parts[0])
		if c == nil {
			missing()
			return
		}
		switch parts[1] {
		case "start":
			if c.Image == d.failStart {
				w.WriteHeader(500)
				fmt.Fprint(w, `{"message":"exec format error"}`)
				return
			}
			c.Running = true
		case "stop":
			c.Running = false
		case "rename":
			delete(d.byName, c.Name)
			c.Name = r.URL.Query().Get("name")
			d.byName[c.Name] = c
		case "update":
			var body struct{ RestartPolicy struct{ Name string } }
			json.NewDecoder(r.Body).Decode(&body)
			c.Restart = body.RestartPolicy.Name
		}
		w.WriteHeader(204)
	case len(parts) == 1 && r.Method == "DELETE":
		c := d.find(parts[0])
		if c == nil {
			missing()
			return
		}
		if r.URL.Query().Get("force") != "false" || r.URL.Query().Get("v") != "false" {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"message":"unsafe removal"}`)
			return
		}
		delete(d.byName, c.Name)
		w.WriteHeader(204)
	default:
		w.WriteHeader(204)
	}
}

// TestReplaceNow deploys a container through a real agent, as plugins do: created when
// absent, replaced with the original kept as a stopped backup, the backup
// removed without force, and the original restored when the replacement
// does not start. Bound secrets reach the container but not the output.
func TestReplaceNow(t *testing.T) {
	f := newBackupFixture(t)
	d := &fakeDocker{byName: map[string]*fakeContainer{}}
	f.mu.Lock()
	f.docker = d.ServeHTTP
	f.mu.Unlock()
	f.call("PUT", "/api/stack-values/CONNECTOR_SECRET", map[string]any{"value": "s3cret-connector-value", "secret": true}, 200)
	spec := containers.CreateInput{Name: "connector", Image: "fosrl/newt:1.16.0", Start: true, Pull: true, Restart: "unless-stopped",
		Env: []string{"NEWT_ID=one"}, Bindings: map[string]string{"NEWT_SECRET": "CONNECTOR_SECRET"}, Labels: map[string]string{}, Ports: []containers.Port{}, Mounts: []containers.Mount{}, Command: []string{}}
	ctx := context.Background()
	var out bytes.Buffer
	// Plugins deploy containers through their host functions.
	deploy := func(ctx context.Context, server string, in containers.CreateInput, out io.Writer) (string, error) {
		raw, _ := json.Marshal(in)
		return f.app.Plugins.Host.DeployContainer(ctx, server, raw, out)
	}
	backup, err := deploy(ctx, f.server, spec, &out)
	d.mu.Lock()
	first := d.byName["connector"]
	d.mu.Unlock()
	if err != nil || backup != "" || first == nil || !first.Running || !strings.Contains(strings.Join(first.Env, ","), "NEWT_SECRET=s3cret-connector-value") || strings.Contains(out.String(), "s3cret-connector-value") {
		t.Fatalf("create: %v %q %+v\n%s", err, backup, first, out.String())
	}

	// Replacing keeps the original stopped, with no restart, as backup.
	spec.Image = "fosrl/newt:1.17.0"
	out.Reset()
	backup, err = deploy(ctx, f.server, spec, &out)
	d.mu.Lock()
	current, kept := d.byName["connector"], d.byName[backup]
	d.mu.Unlock()
	if err != nil || !strings.HasPrefix(backup, "wmi-backup-") || current == nil || current.Image != "fosrl/newt:1.17.0" || !current.Running ||
		kept == nil || kept.ID != first.ID || kept.Running || kept.Restart != "no" {
		t.Fatalf("replace: %v %q %+v %+v\n%s", err, backup, current, kept, out.String())
	}
	if err = f.app.Plugins.Host.RemoveContainer(ctx, f.server, backup); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	_, still := d.byName[backup]
	d.mu.Unlock()
	if still {
		t.Fatal("backup not removed")
	}

	// A replacement that does not start leaves the original running.
	d.mu.Lock()
	d.failStart = "fosrl/newt:9.9.9"
	d.mu.Unlock()
	spec.Image = "fosrl/newt:9.9.9"
	out.Reset()
	if backup, err = deploy(ctx, f.server, spec, &out); err == nil || backup != "" {
		t.Fatalf("failed start accepted: %q\n%s", backup, out.String())
	}
	d.mu.Lock()
	restored := d.byName["connector"]
	names := len(d.byName)
	d.mu.Unlock()
	if restored == nil || restored.Image != "fosrl/newt:1.17.0" || !restored.Running || restored.Restart != "unless-stopped" || names != 1 || !strings.Contains(out.String(), "Recovery completed") {
		t.Fatalf("recovery: %+v (%d containers)\n%s", restored, names, out.String())
	}
}
