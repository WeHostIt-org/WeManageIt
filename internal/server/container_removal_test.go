package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestContainerRemoval covers removing standalone containers: the Settings
// switch, administrators only, the scope rule for Stack and Compose
// containers, stop and remove with anonymous volumes, and the audit entry.
func TestContainerRemoval(t *testing.T) {
	engine := newFakeEngine()
	standalone, running, stacked, composed, komodo := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64)
	add := func(id, name string, up bool, labels map[string]any) {
		engine.containers[id] = map[string]any{"Id": id, "Name": "/" + name, "Config": map[string]any{"Image": "nginx:alpine", "Labels": labels, "StopTimeout": 2}, "HostConfig": map[string]any{}, "State": map[string]any{"Running": up}, "Mounts": []any{map[string]any{"Type": "volume", "Name": "data", "Destination": "/data"}}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}}
	}
	add(standalone, "old-tool", false, map[string]any{})
	add(running, "scratch", true, map[string]any{})
	add(stacked, "blog-web-1", true, map[string]any{"com.docker.compose.project": "blog"})
	add(composed, "shop-web-1", false, map[string]any{"com.docker.compose.project": "shop"})
	// Still labelled by Komodo and not a Stack: managed here, with a warning.
	add(komodo, "pangolin-web-1", false, map[string]any{"com.docker.compose.project": "pangolin", "com.docker.compose.project.working_dir": "/etc/komodo/stacks/pangolin"})
	engine.Extra = func(w http.ResponseWriter, r *http.Request, path string, _ []byte) bool {
		if r.Method == "DELETE" && strings.HasPrefix(path, "/containers/") {
			delete(engine.containers, strings.TrimPrefix(path, "/containers/"))
			w.WriteHeader(204)
			return true
		}
		return false
	}
	f := newInfraFixture(t, "removal", engine)
	base := "/api/environments/" + f.env + "/containers/"
	f.call(f.admin, "POST", "/api/stacks", map[string]string{"name": "blog", "environmentId": f.env, "definition": "services:\n  web:\n    image: nginx:alpine\n"}, 200)

	// Off in Settings: refused, though the preview says why.
	f.call(f.admin, "POST", base+standalone+"/remove", nil, 403)
	var preview struct {
		Name, Image, Server string
		Allowed, Running    bool
		ManagedBy           *struct{ Kind, Reason string }
		Volumes             []struct{ Name string }
	}
	f.decode(f.call(f.admin, "GET", base+running+"/removal", nil, 200), &preview)
	if preview.Allowed || !preview.Running || preview.Name != "scratch" || preview.Image != "nginx:alpine" || preview.Server != "engine" || preview.ManagedBy != nil || len(preview.Volumes) != 1 {
		t.Fatalf("preview: %+v", preview)
	}
	f.call(f.admin, "PUT", "/api/settings", map[string]any{"instanceName": "Removal", "refreshSeconds": 15, "allowContainerRemoval": true}, 200)

	operator := f.user("removal-operator", "operator")
	f.call(operator, "POST", base+standalone+"/remove", nil, 403)
	f.call(operator, "GET", base+standalone+"/removal", nil, 403)

	// Lists say which containers are managed elsewhere.
	var rows []struct {
		ID        string `json:"Id"`
		ManagedBy *struct{ Kind, Reason string }
		Origin    *struct{ Tool, Project, Warning string }
	}
	f.decode(f.call(f.admin, "GET", "/api/environments/"+f.env+"/containers", nil, 200), &rows)
	managed, origins := map[string]string{}, map[string]string{}
	for _, row := range rows {
		if row.ManagedBy != nil {
			managed[row.ID] = row.ManagedBy.Kind
		}
		if row.Origin != nil {
			origins[row.ID] = row.Origin.Tool + "/" + row.Origin.Project
		}
	}
	if len(managed) != 2 || managed[stacked] != "stack" || managed[composed] != "compose" {
		t.Fatalf("managers: %v", managed)
	}
	if len(origins) != 1 || origins[komodo] != "Komodo/pangolin" {
		t.Fatalf("origins: %v", origins)
	}
	var imported struct {
		ManagedBy *struct{ Kind string }
		Origin    *struct{ Tool, Warning string }
	}
	f.decode(f.call(f.admin, "GET", base+komodo+"/removal", nil, 200), &imported)
	if imported.ManagedBy != nil || imported.Origin == nil || !strings.Contains(imported.Origin.Warning, "Komodo may still manage") {
		t.Fatalf("imported preview: %+v", imported)
	}

	// Scope: Stack and Compose containers are refused on the server.
	if body := string(f.call(f.admin, "POST", base+stacked+"/remove?force=true", nil, 409)); !strings.Contains(body, "Managed by Stack blog; remove it from the Stack") {
		t.Fatalf("stack refusal: %s", body)
	}
	f.call(f.admin, "POST", base+composed+"/remove", nil, 409)
	f.call(f.admin, "POST", base+standalone+"/remove?volumes=yes", nil, 400)
	// A running container needs Stop and Remove.
	f.call(f.admin, "POST", base+running+"/remove", nil, 409)

	f.call(f.admin, "POST", base+standalone+"/remove", nil, 200)
	f.call(f.admin, "POST", base+running+"/remove?force=true&volumes=true", nil, 200)
	f.call(f.admin, "POST", base+komodo+"/remove", nil, 200)
	deletes := engine.seen("DELETE")
	if len(deletes) != 3 || !strings.Contains(deletes[0], standalone+"?force=false&v=false") || !strings.Contains(deletes[1], running+"?force=true&v=true") {
		t.Fatalf("deletes: %v", deletes)
	}
	if kills := engine.seen("POST /containers/" + running + "/kill"); len(kills) != 1 || !strings.Contains(kills[0], "signal=SIGTERM") {
		t.Fatalf("graceful stop: %v", kills)
	}
	if _, ok := engine.containers[stacked]; !ok {
		t.Fatal("Stack container removed")
	}
	f.call(f.admin, "GET", base+running+"/removal", nil, 502)

	rowsOf := func(outcome string) []map[string]any {
		r, err := f.app.Audit.DB.Query(f.ctx, `SELECT resource, details FROM audit WHERE action='container.remove' AND outcome=$1 ORDER BY id`, outcome)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		out := []map[string]any{}
		for r.Next() {
			var resource string
			var details []byte
			if err := r.Scan(&resource, &details); err != nil {
				t.Fatal(err)
			}
			d := map[string]any{"resource": resource}
			json.Unmarshal(details, &d)
			out = append(out, d)
		}
		return out
	}
	ok := rowsOf("success")
	if len(ok) != 3 || ok[2]["origin"] != "Komodo" || ok[0]["force"] != false || ok[0]["volumes"] != false || ok[1]["resource"] != running || ok[1]["force"] != true || ok[1]["volumes"] != true || ok[1]["stoppedGracefully"] != true || ok[1]["name"] != "scratch" {
		t.Fatalf("audit: %v", ok)
	}
	if refused := rowsOf("refused"); len(refused) != 3 || !strings.Contains(refused[0]["managedBy"].(string), "Stack blog") {
		t.Fatalf("refusals: %v", refused)
	}
}
