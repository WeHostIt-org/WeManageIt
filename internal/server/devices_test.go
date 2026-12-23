package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/agent"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/remote"
	"wemanageit/internal/platform"
)

// TestDeviceManagement runs device management against the real agent: a
// device is read, a group of it is patched in a run that waits for its
// approval, and an install code ties a new device to its person, who sees
// nothing of others and cannot give it work before it is approved.
func TestDeviceManagement(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0644)
	}
	write("etc/os-release", "ID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n")
	write("var/lib/apt/lists/archive_Packages", "metadata")
	write("proc/uptime", "100000.00 1.00\n")
	os.MkdirAll(filepath.Join(root, "run"), 0755)
	t.Setenv("WMI_PACKAGE_ROOT", root)
	f := newBackupFixture(t, func(c *agent.Config) {
		c.HostRoot, c.OSUpdates = root, true
		c.OSCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
			return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestPackageManagerHelperProcess$", "--", name}, args...)...)
		}
	})
	loop, stop := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.app.Devices.Run(loop, 200*time.Millisecond) }()
	t.Cleanup(func() { stop(); <-done })

	var d struct {
		System, Profile, State string
		CanManage              bool
		Capabilities           *agentprotocol.DeviceCapabilities
	}
	json.Unmarshal(f.call("POST", "/api/devices/"+f.server+"/refresh", nil, 200), &d)
	if d.System != "Ubuntu 24.04.1 LTS" || d.Profile != "server" || d.State != "online" || d.Capabilities == nil || len(d.Capabilities.Commands) != 5 {
		t.Fatalf("device %+v", d)
	}
	// A server's agent without the option says so instead of asking anybody.
	if _, err := f.db.Exec(f.ctx, `UPDATE device_settings SET assist=true`); err != nil {
		t.Fatal(err)
	}
	if msg := string(f.call("POST", "/api/devices/"+f.server+"/assist", map[string]any{"reason": "Help"}, 409)); !strings.Contains(msg, "-remote-assistance") {
		t.Fatal(msg)
	}

	group := idFrom(f.call("POST", "/api/fleets/groups", map[string]any{"name": "Pilot", "purpose": "", "description": "", "environmentIds": []string{f.server}, "matchTags": []string{}, "matchMode": "all", "variables": map[string]string{}}, 200))
	var results struct {
		Counts map[string]int
	}
	json.Unmarshal(f.call("POST", "/api/devices/policies", map[string]any{"name": "Updated", "kind": "security", "groupIds": []string{group}, "spec": map[string]any{"securityUpdates": true}, "enabled": true}, 200), &results)
	if results.Counts["unknown"] != 1 {
		t.Fatalf("a device whose updates nobody checked is %v", results.Counts)
	}
	f.call("PUT", "/api/environments/"+f.server+"/host/settings", map[string]any{"enabled": true}, 200)
	options := map[string]any{"groupIds": []string{group}, "securityOnly": true, "restart": "never"}
	var preview struct {
		Digest   string
		Approval bool
	}
	json.Unmarshal(f.call("POST", "/api/devices/patch-runs/preview", options, 200), &preview)
	run := idFrom(f.call("POST", "/api/devices/patch-runs", map[string]any{"name": "May", "options": options, "digest": preview.Digest}, 200))
	var approval string
	if err := f.db.QueryRow(f.ctx, `SELECT approval_id FROM device_patch_runs WHERE id::text=$1 AND status='approval'`, run).Scan(&approval); err != nil || approval == "" || !preview.Approval {
		t.Fatal("the run does not wait for an approval:", err)
	}
	// Whoever asked cannot approve it.
	f.call("POST", "/api/approvals/"+approval+"/approve", map[string]any{}, 403)
	if _, err := os.Stat(filepath.Join(root, "upgraded")); err == nil {
		t.Fatal("it started without an approval")
	}
	second := f.person("second", "admin")
	f.as(second, "POST", "/api/approvals/"+approval+"/approve", map[string]any{}, 200)
	var progress struct {
		Status, Message string
		Targets         []struct {
			Status, Message string
			Packages        int
		}
	}
	for end := time.Now().Add(4 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		json.Unmarshal(f.call("GET", "/api/devices/patch-runs/"+run, nil, 200), &progress)
		if progress.Status != "active" && progress.Status != "approval" {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the run did not end: %+v", progress)
		}
	}
	upgraded, _ := os.ReadFile(filepath.Join(root, "upgraded"))
	if progress.Status != "succeeded" || progress.Targets[0].Packages != 1 || !strings.Contains(string(upgraded), "openssl") || strings.Contains(string(upgraded), "curl") {
		t.Fatalf("run %+v, upgraded %q", progress, upgraded)
	}

	// Self-service: a person's own workstation, tied to them.
	own := f.person("sam", "operator")
	f.as(own, "POST", "/api/devices/codes", map[string]any{"name": "laptop-07"}, 403)
	if _, err := f.db.Exec(f.ctx, `UPDATE device_settings SET self_service=true`); err != nil {
		t.Fatal(err)
	}
	var code struct{ KeyID, Command string }
	json.Unmarshal(f.as(own, "POST", "/api/devices/codes", map[string]any{"name": "laptop-07", "profile": "server", "terminal": true, "scripts": true, "core": f.srv.URL}, 201), &code)
	if !strings.Contains(code.Command, "--profile workstation") || strings.Contains(code.Command, "--terminal") || strings.Contains(code.Command, "--host-scripts") {
		t.Fatalf("command %s", code.Command)
	}
	_, key, _ := strings.Cut(code.Command, "WMI_ONBOARDING_KEY='")
	key, _, _ = strings.Cut(key, "'")
	csr, _ := newCSRKey(t)
	var identity agentprotocol.Identity
	json.Unmarshal(f.as(f.srv.Client(), "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: key, Name: "laptop-07", CSR: csr}, 201), &identity)
	f.as(f.srv.Client(), "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: key, Name: "laptop-08", CSR: csr}, 401)
	var laptop struct{ Name, User, Profile, State string }
	json.Unmarshal(f.call("GET", "/api/devices/"+identity.ID, nil, 200), &laptop)
	if laptop.User != "sam" || laptop.Profile != "workstation" || laptop.State != "waiting" {
		t.Fatalf("laptop %+v", laptop)
	}
	f.call("POST", "/api/devices/"+identity.ID+"/refresh", nil, 409)
	if list := string(f.as(own, "GET", "/api/devices", nil, 200)); strings.Contains(list, f.server) && !f.app.Auth.Permits(f.ctx, userID(f, "sam"), "server:"+f.server+":read") {
		t.Fatal("sam sees a device they have no access to")
	}
}

func userID(f *backupFixture, name string) (id string) {
	f.t.Helper()
	if err := f.db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// TestDeviceAssistScreen opens an agreed session through the graphical
// gateway: for the person who asked only, reading only, recorded because
// the question said so, watched by nobody, and closed with the session.
func TestDeviceAssistScreen(t *testing.T) {
	f := newIncidentFixture(t)
	db, ctx := f.app.Changes.DB, f.ctx
	defer f.app.Terminals.Shutdown()
	const device, session, password = "6c3e2b1d-5a6b-4c40-8d0e-0f1a2b3c4d5f", "7d3e2b1d-5a6b-4c40-8d0e-0f1a2b3c4d5f", "Scr33n-9a1f"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'laptop-07','agent://'||$1::text,'{}')`, device); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO agents(id,approved) VALUES($1::uuid,true)`, device); err != nil {
		t.Fatal(err)
	}
	asked := make(chan string, 2)
	f.app.Remote.Tunnel = func(_ context.Context, agentID string, port int) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			buf := make([]byte, 9)
			if _, err := io.ReadFull(b, buf); err == nil {
				asked <- agentID + ":" + strconv.Itoa(port)
			}
			io.Copy(io.Discard, b)
		}()
		return a, nil
	}
	values, browser := make(chan map[string]string, 2), make(chan string, 16)
	addr := fakeGuacd(t, values, browser)
	f.app.Remote.Gateways = func(context.Context) ([]remote.Gateway, error) {
		return []remote.Gateway{{Installation: "gw-1", Name: "guacd", Environment: "edge-03", Address: addr, Local: true, Status: "running"}}, nil
	}
	f.call(f.admin, "PUT", "/api/remote/gateway", map[string]any{"installation": "gw-1"}, 200)
	f.call(f.admin, "PUT", "/api/remote/recording-settings", map[string]any{"mode": "on", "retentionDays": 30, "maxSizeMb": 16, "maxHours": 4, "storageGb": 5}, 200)
	if _, err := db.Exec(ctx, `UPDATE device_settings SET assist=true`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO device_assist(id,environment_id,requested_by,requested_by_id,reason,control,recorded,status,person,port,secret,created_at,answered_at,ends_at)
 SELECT $1::uuid,$2::uuid,username,id,'Printer',false,true,'active','sam',5901,$3,now(),now(),now()+interval '20 minutes' FROM users WHERE username='inc-admin'`,
		session, device, f.app.Devices.Vault.SealFor("device-assist", session, password)); err != nil {
		t.Fatal(err)
	}
	launch := map[string]any{"connectionId": "assist:" + session, "environmentId": device, "target": "server", "width": 1280, "height": 720}
	for name, c := range map[string]*http.Client{"operator": f.operator, "viewer": f.viewer} {
		if status, _ := f.try(c, "POST", "/api/terminals", launch); status != 403 && status != 404 {
			t.Fatalf("%s opened the screen: %d", name, status)
		}
	}
	// The device named must be the session's.
	if status, _ := f.try(f.admin, "POST", "/api/terminals", map[string]any{"connectionId": "assist:" + session, "environmentId": f.env, "target": "server"}); status < 400 {
		t.Fatal("it opened for another device")
	}
	body := f.call(f.admin, "POST", "/api/terminals", launch, 201)
	if strings.Contains(string(body), password) {
		t.Fatal("the answer shows the password")
	}
	v := <-values
	if v["password"] != password || v["read-only"] != "true" || v["disable-copy"] != "true" || v["disable-paste"] != "true" {
		v["password"] = "(hidden)"
		t.Fatalf("guacd values %+v", v)
	}
	select {
	case got := <-asked:
		if got != device+":5901" {
			t.Fatal("reached", got)
		}
	case <-time.After(time.Minute):
		t.Fatal("the gateway did not reach the device")
	}
	var term struct {
		ID       string
		Recorded bool
	}
	f.decode(body, &term)
	if !term.Recorded {
		t.Fatal("the person was told it is recorded, and it is not")
	}
	var sessions []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/sessions", nil, 200), &sessions)
	for _, s := range sessions {
		if s["terminalId"] != term.ID {
			continue
		}
		c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.srv.URL, "http")+"/api/remote/sessions/"+s["id"].(string)+"/watch",
			&websocket.DialOptions{HTTPClient: f.admin, HTTPHeader: http.Header{"Origin": {f.srv.URL}}, Subprotocols: []string{"wmi.terminal.v1"}})
		if err == nil {
			c.CloseNow()
		}
		if err == nil || res == nil || res.StatusCode != 403 {
			t.Fatalf("somebody watches the session: %v", err)
		}
	}
	if status, _ := f.try(f.operator, "POST", "/api/devices/assist/"+session+"/end", nil); status != 403 && status != 404 {
		t.Fatalf("the operator ended it: %d", status)
	}
	f.call(f.admin, "POST", "/api/devices/assist/"+session+"/end", nil, 200)
	waitEnded(t, f, term.ID)
	f.call(f.admin, "POST", "/api/terminals", launch, 404)
	var secret string
	if err := db.QueryRow(ctx, `SELECT secret FROM device_assist WHERE id::text=$1`, session).Scan(&secret); err != nil || secret != "" {
		t.Fatal("the password outlives the session:", err)
	}
}

// try is call for an answer that may have one of several statuses.
func (f *incidentFixture) try(c *http.Client, method, path string, body any) (int, []byte) {
	f.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, strings.NewReader(string(b)))
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

// person signs somebody new in.
func (f *backupFixture) person(name, role string) *http.Client {
	f.t.Helper()
	password := platform.ID()
	f.call("POST", "/api/users", map[string]string{"username": name, "password": password, "role": role}, 201)
	c := *f.srv.Client()
	c.Jar, _ = cookiejar.New(nil)
	f.as(&c, "POST", "/api/auth/login", map[string]string{"username": name, "password": password}, 200)
	return &c
}

// as is call for somebody else.
func (f *backupFixture) as(c *http.Client, method, path string, body any, want int) []byte {
	f.t.Helper()
	admin := f.admin
	defer func() { f.admin = admin }()
	f.admin = c
	return f.call(method, path, body, want)
}
