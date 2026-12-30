package hosts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestHostManagement(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "hosts_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	agentID, directID := platform.ID(), platform.ID()
	for id, endpoint := range map[string]string{agentID: "agent://" + agentID, directID: "unix:///var/run/docker.sock"} {
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,$2,$3)`, id, "env-"+id, endpoint); err != nil {
			t.Fatal(err)
		}
	}
	noEngine := false
	env := &environments.Module{DB: db, Vault: vault, AgentTransport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if noEngine {
			return reply(502, `{"message":"dial unix /var/run/docker.sock: no such file or directory"}`), nil
		}
		switch strings.TrimPrefix(r.URL.Path, "/v1.47") {
		case "/version":
			return reply(200, `{"ApiVersion":"1.47","Version":"27.3.1","Platform":{"Name":"Docker Engine - Community"},"Components":[{"Name":"Engine"}]}`), nil
		case "/info":
			return reply(200, `{"Name":"node-1","OperatingSystem":"Ubuntu 24.04 LTS","OSType":"linux","KernelVersion":"6.8.0-45-generic","Architecture":"x86_64","NCPU":8,"MemTotal":33554432000,"ServerVersion":"27.3.1","Driver":"overlay2","DriverStatus":[["Backing Filesystem","extfs"]],"LoggingDriver":"json-file","CgroupDriver":"systemd","CgroupVersion":"2","DockerRootDir":"/var/lib/docker","DefaultRuntime":"runc","Runtimes":{"runc":{},"io.containerd.runc.v2":{}},"Plugins":{"Volume":["local"],"Network":["bridge","host","overlay"],"Log":["json-file","syslog"]}}`), nil
		case "/plugins":
			return reply(200, `[{"Name":"vieux/sshfs:latest","Enabled":true,"Config":{"Interface":{"Types":["docker.volumedriver/1.0"]}}}]`), nil
		}
		return reply(404, `{"message":"not found"}`), nil
	})}
	var calls []string
	agentReply := func(action, path string) (*http.Response, error) {
		switch {
		case action == "list" && path == "/etc":
			return reply(200, `{"path":"/etc","entries":[{"name":"hostname","type":"file","size":7}],"truncated":false}`), nil
		case action == "read" && path == "/etc/shadow":
			return reply(403, `{"message":"The agent cannot read this path"}`), nil
		case action == "read":
			return reply(200, `{"path":"/etc/hostname","name":"hostname","size":7,"content":"bm9kZS0xCg=="}`), nil
		case action == "devices":
			return reply(500, `{"message":"boom"}`), nil
		case action == "disks":
			return nil, errors.New("Unknown agent operation")
		}
		return reply(404, `{"message":"Path not found"}`), nil
	}
	env.AgentHost = func(_ context.Context, id, action, path string) (*http.Response, error) {
		if id != agentID {
			t.Errorf("wrong agent %s", id)
		}
		calls = append(calls, action+" "+path)
		return agentReply(action, path)
	}
	m, err := New(ctx, db, env)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, env); err != nil {
		t.Fatal("migration must be repeatable", err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	call := func(role, method, path, body string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r = r.WithContext(platform.WithUser(ctx, platform.User{Username: role + "-user", Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %s: %d %s", method, path, role, w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	base := "/api/environments/" + agentID + "/host"

	// Engine details are visible to every role; host access starts disabled.
	details := call("viewer", "GET", base, "", 200)
	plugins := details["plugins"].(map[string]any)
	management := details["management"].(map[string]any)
	if details["hostname"] != "node-1" || details["kernel"] != "6.8.0-45-generic" || details["cpus"].(float64) != 8 || details["engine"] != "Docker Engine - Community" || details["storageDriver"] != "overlay2" || details["loggingDriver"] != "json-file" || details["rootDir"] != "/var/lib/docker" || len(plugins["network"].([]any)) != 3 || len(plugins["managed"].([]any)) != 1 || management["enabled"] != false || management["available"] != true {
		t.Fatalf("unexpected details: %v", details)
	}
	if runtimes := details["runtimes"].([]any); len(runtimes) != 2 || runtimes[0] != "io.containerd.runc.v2" {
		t.Fatalf("runtimes must be sorted: %v", runtimes)
	}
	// A Server without a container engine still shows its host settings.
	noEngine = true
	details = call("admin", "GET", base, "", 200)
	if reason, _ := details["engineError"].(string); !strings.Contains(reason, "docker.sock") || details["management"].(map[string]any)["available"] != true || details["runtimes"] == nil {
		t.Fatalf("details without an engine: %v", details)
	}
	noEngine = false
	call("admin", "GET", base+"/files?path=/etc", "", 403)
	call("operator", "PUT", base+"/settings", `{"enabled":true}`, 403)
	call("admin", "PUT", "/api/environments/"+directID+"/host/settings", `{"enabled":true}`, 400)
	call("admin", "PUT", "/api/environments/"+directID+"/host/settings", `{"enabled":false}`, 200)
	call("admin", "PUT", base+"/settings", `{"enabled":true,"extra":1}`, 400)
	call("admin", "PUT", base+"/settings", `{"enabled":true}`, 200)
	if call("viewer", "GET", base, "", 200)["management"].(map[string]any)["enabled"] != true {
		t.Fatal("setting not persisted")
	}

	// Enabled host features remain administrator-only.
	for _, role := range []string{"viewer", "operator"} {
		call(role, "GET", base+"/files?path=/etc", "", 403)
		call(role, "GET", base+"/files/content?path=/etc/hostname", "", 403)
		call(role, "GET", base+"/devices", "", 403)
	}
	if len(calls) != 0 {
		t.Fatalf("unauthorized requests reached the agent: %v", calls)
	}
	listing := call("admin", "GET", base+"/files?path=/etc/./", "", 200)
	if listing["path"] != "/etc" || len(listing["entries"].([]any)) != 1 {
		t.Fatalf("unexpected listing: %v", listing)
	}
	call("admin", "GET", base+"/files?path=etc", "", 400)
	call("admin", "GET", base+"/files?path=/missing", "", 404)
	if call("admin", "GET", base+"/files/content?path=/etc/hostname", "", 200)["content"] != "bm9kZS0xCg==" {
		t.Fatal("file content not returned")
	}
	if call("admin", "GET", base+"/files/content?path=/etc/shadow", "", 403)["error"] != "The agent cannot read this path" {
		t.Fatal("agent errors must be passed through")
	}
	call("admin", "GET", base+"/devices", "", 502)
	if call("admin", "GET", base+"/disks", "", 502)["error"] != "Upgrade this server's agent to use host management" {
		t.Fatal("older agents need an upgrade message")
	}
	call("admin", "GET", "/api/environments/"+directID+"/host/disks", "", 400)
	want := []string{"list /etc", "list /missing", "read /etc/hostname", "read /etc/shadow", "devices ", "disks "}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("unexpected agent calls: %v", calls)
	}

	// Disabling applies to the next request.
	call("admin", "PUT", base+"/settings", `{"enabled":false}`, 200)
	call("admin", "GET", base+"/files?path=/etc", "", 403)
	if len(calls) != len(want) {
		t.Fatal("disabled host management reached the agent")
	}
	rows, err := db.Query(ctx, `SELECT action,resource,outcome FROM audit ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var audit []string
	for rows.Next() {
		var action, resource, outcome string
		if err = rows.Scan(&action, &resource, &outcome); err != nil {
			t.Fatal(err)
		}
		audit = append(audit, action+" "+strings.TrimPrefix(strings.TrimPrefix(resource, agentID), directID)+" "+outcome)
	}
	wantAudit := []string{"host.disable  success", "host.enable  success", "host.download :/etc/hostname success", "host.download :/etc/shadow failed", "host.disable  success"}
	if strings.Join(audit, ",") != strings.Join(wantAudit, ",") {
		t.Fatalf("unexpected audit: %v", audit)
	}
	if _, err = db.Exec(ctx, `DELETE FROM environments WHERE id=$1`, agentID); err != nil {
		t.Fatal("host settings must not block forgetting an environment", err)
	}
}
