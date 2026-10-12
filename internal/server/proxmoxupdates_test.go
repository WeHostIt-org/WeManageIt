package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestProxmoxGuestUpdates plans, approves and runs updates of a virtual
// machine through the QEMU guest agent: a snapshot first, the upgrade, a
// restart, health checks and, when the guest is not healthy, a rollback to
// the snapshot with the recovery report.
func TestProxmoxGuestUpdates(t *testing.T) {
	f := newBackupFixture(t)
	f.app.Proxmox.Poll = 50 * time.Millisecond

	var mu sync.Mutex
	status := "running"
	pid := 0
	commands := []string{}
	actions := []string{}
	upgradeExit := 0
	codes := map[int]int{}
	data := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(map[string]any{"data": v}) }
	vm := "/api2/json/nodes/pve1/qemu/100/"
	pve, _ := fakeProxmox(t, "wemanageit@pve!updates=secret", func(w http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		p := r.URL.Path
		if !strings.HasPrefix(p, vm) && !strings.HasPrefix(p, "/api2/json/nodes/pve1/tasks/") {
			return false
		}
		r.ParseForm()
		switch {
		case p == vm+"agent/get-osinfo":
			data(w, map[string]any{"result": map[string]string{"id": "debian", "pretty-name": "Debian GNU/Linux 12"}})
		case p == vm+"agent/exec" && r.Method == "POST":
			command := strings.Join(r.PostForm["command"], " ")
			commands = append(commands, command)
			pid++
			codes[pid] = 0
			if strings.Contains(command, "upgrade") {
				codes[pid] = upgradeExit
			}
			data(w, map[string]int{"pid": pid})
		case p == vm+"agent/exec-status":
			var n int
			fmt.Sscan(r.URL.Query().Get("pid"), &n)
			data(w, map[string]any{"exited": 1, "exitcode": codes[n], "out-data": fmt.Sprintf("ran %d\n", n)})
		case p == vm+"agent/ping":
			if status != "running" {
				http.Error(w, `{"data":null}`, 500)
				return true
			}
			data(w, nil)
		case p == vm+"status/current":
			data(w, map[string]string{"status": status})
		case p == vm+"snapshot" && r.Method == "POST":
			actions = append(actions, "snapshot "+r.PostForm.Get("snapname"))
			data(w, "UPID:pve1:snapshot")
		case p == vm+"status/reboot":
			actions = append(actions, "reboot")
			data(w, "UPID:pve1:reboot")
		case strings.HasSuffix(p, "/rollback"):
			actions = append(actions, "rollback "+strings.TrimSuffix(strings.TrimPrefix(p, vm+"snapshot/"), "/rollback"))
			status = "stopped"
			data(w, "UPID:pve1:rollback")
		case p == vm+"status/start":
			actions = append(actions, "start")
			status = "running"
			data(w, "UPID:pve1:start")
		case strings.HasPrefix(p, "/api2/json/nodes/pve1/tasks/"):
			data(w, map[string]string{"status": "stopped", "exitstatus": "OK"})
		default:
			return false
		}
		return true
	})
	healthCode := 200
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(healthCode)
	}))
	defer health.Close()

	sum := sha256.Sum256(pve.Certificate().Raw)
	id := idFrom(f.call("POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!updates", "tokenSecret": "secret", "fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 100, "method": "guest-agent"}, 409)
	f.call("POST", "/api/proxmox/"+id+"/discover", nil, 200)

	// A second administrator approves.
	f.call("POST", "/api/users", map[string]string{"username": "second-admin", "password": "second-long-password", "role": "admin"}, 201)
	jar, _ := cookiejar.New(nil)
	second := &http.Client{Jar: jar, Transport: f.admin.Transport}
	as := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, out)
		}
		return out
	}
	as(second, "POST", "/api/auth/login", map[string]string{"username": "second-admin", "password": "second-long-password"}, 200)

	var settings struct {
		SecondApprover               bool
		HealthSeconds, RebootMinutes int
		Version                      int
	}
	json.Unmarshal(f.call("GET", "/api/proxmox-updates/settings", nil, 200), &settings)
	if !settings.SecondApprover || settings.HealthSeconds != 120 || settings.RebootMinutes != 10 {
		t.Fatalf("settings %+v", settings)
	}
	f.call("PUT", "/api/proxmox-updates/settings", map[string]any{"secondApprover": true, "windows": []any{}, "healthSeconds": 5, "rebootMinutes": 10, "version": settings.Version}, 400)
	f.call("PUT", "/api/proxmox-updates/settings", map[string]any{"secondApprover": true, "windows": []any{}, "healthSeconds": 10, "rebootMinutes": 10, "version": settings.Version}, 200)

	// Plans: what each method can update.
	f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 101, "method": "guest-agent"}, 400)
	f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 9000, "method": "guest-agent"}, 400)
	f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 101, "method": "agent"}, 400)
	f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 100, "method": "guest-agent", "healthUrl": "ftp://x"}, 400)
	type plan struct {
		ID, Family, Digest, Approval, ApprovedBy string
		Commands                                 []string
		Runs                                     []struct {
			Status, Override string
			Report           struct {
				Approval, Snapshot, Message                        string
				Upgraded, Rebooted, Healthy, RolledBack, Recovered bool
				Health                                             []string
			}
		}
	}
	var p plan
	json.Unmarshal(f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 100, "method": "guest-agent", "healthUrl": health.URL}, 200), &p)
	if p.Family != "debian" || p.Approval != "pending" || !strings.Contains(strings.Join(p.Commands, "\n"), "Guest agent: env DEBIAN_FRONTEND=noninteractive apt-get -y upgrade") ||
		!strings.Contains(strings.Join(p.Commands, "\n"), "On failure: roll back to the snapshot") {
		t.Fatalf("plan %+v", p)
	}
	f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest}, 409)
	f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/decision", map[string]any{"approve": true}, 403)
	as(second, "POST", "/api/proxmox-update-plans/"+p.ID+"/decision", map[string]any{"approve": true, "note": "looks fine"}, 200)
	as(second, "POST", "/api/proxmox-update-plans/"+p.ID+"/decision", map[string]any{"approve": false}, 409)
	f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/run", map[string]any{"digest": "other"}, 409)

	// The run: snapshot, upgrade, a restart the guest asks for, healthy.
	state, output := f.wait(f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest}, 202))
	for _, want := range []string{"Taking snapshot wmi-update-", "$ env DEBIAN_FRONTEND=noninteractive apt-get -y upgrade", "Restarting the guest through Proxmox.", "Healthy: running, guest agent answers, " + health.URL + " answers"} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("run %s lacks %q:\n%s", state, want, output)
		}
	}
	mu.Lock()
	if strings.Join(commands, "|") != "env DEBIAN_FRONTEND=noninteractive apt-get update|env DEBIAN_FRONTEND=noninteractive apt-get -y upgrade|test -e /run/reboot-required" ||
		len(actions) != 2 || !strings.HasPrefix(actions[0], "snapshot wmi-update-") || actions[1] != "reboot" {
		t.Fatalf("commands %v actions %v", commands, actions)
	}
	actions = nil
	healthCode = 500
	mu.Unlock()
	var plans []plan
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/update-plans", nil, 200), &plans)
	r := plans[0].Runs[0]
	if r.Status != "succeeded" || r.Report.Approval != "approved by second-admin" || !strings.HasPrefix(r.Report.Snapshot, "wmi-update-") || !r.Report.Upgraded || !r.Report.Rebooted || !r.Report.Healthy || r.Report.RolledBack {
		t.Fatalf("report %+v", r)
	}

	// Required windows need a reason; a guest that fails its health check
	// is rolled back to the snapshot and started again.
	json.Unmarshal(f.call("GET", "/api/proxmox-updates/settings", nil, 200), &settings)
	start := time.Now().UTC().Add(2 * time.Hour)
	window := map[string]any{"name": "Nightly", "days": []int{0, 1, 2, 3, 4, 5, 6}, "start": start.Format("15:04"), "end": start.Add(time.Hour).Format("15:04"), "timezone": "UTC"}
	f.call("PUT", "/api/proxmox-updates/settings", map[string]any{"secondApprover": false, "windows": []any{window}, "requireWindow": true, "healthSeconds": 10, "rebootMinutes": 10, "version": settings.Version}, 200)
	json.Unmarshal(f.call("POST", "/api/proxmox/"+id+"/update-plans", map[string]any{"vmid": 100, "method": "guest-agent", "reboot": "never", "healthUrl": health.URL}, 200), &p)
	f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/decision", map[string]any{"approve": true}, 200)
	if msg := string(f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest}, 409)); !strings.Contains(msg, "maintenance windows") {
		t.Fatal(msg)
	}
	state, output = f.wait(f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "override": "kernel fix"}, 202))
	for _, want := range []string{"Not healthy after the update: " + health.URL + " answers 500", "Rolling back to wmi-update-", "Rolled back: the guest runs from the snapshot again."} {
		if state != "failed" || !strings.Contains(output, want) {
			t.Fatalf("rollback %s lacks %q:\n%s", state, want, output)
		}
	}
	mu.Lock()
	if len(actions) != 3 || !strings.HasPrefix(actions[0], "snapshot ") || actions[1] != "rollback "+strings.TrimPrefix(actions[0], "snapshot ") || actions[2] != "start" {
		t.Fatalf("rollback actions %v", actions)
	}
	actions = nil
	healthCode = 200
	upgradeExit = 100
	mu.Unlock()
	json.Unmarshal(f.call("GET", "/api/proxmox/"+id+"/update-plans", nil, 200), &plans)
	r = plans[0].Runs[0]
	if r.Status != "rolled-back" || r.Override != "kernel fix" || !r.Report.RolledBack || !r.Report.Recovered || r.Report.Healthy || len(r.Report.Health) != 1 || !strings.Contains(r.Report.Message, "Rolled back to wmi-update-") {
		t.Fatalf("rolled back %+v", r)
	}

	// A failed upgrade is rolled back too.
	state, output = f.wait(f.call("POST", "/api/proxmox-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "override": "retry"}, 202))
	if state != "failed" || !strings.Contains(output, "The upgrade failed: env DEBIAN_FRONTEND=noninteractive apt-get -y upgrade exited with status 100") || !strings.Contains(output, "Rolled back") {
		t.Fatalf("failed upgrade %s:\n%s", state, output)
	}
}
