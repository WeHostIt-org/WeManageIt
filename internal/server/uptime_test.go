package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type uptimeMonitor struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Spec      json.RawMessage `json:"spec"`
	Secrets   []string        `json:"secrets"`
	Active    bool            `json:"active"`
	Version   int             `json:"version"`
	PushToken string          `json:"pushToken"`
	Tags      []struct {
		ID, Name, Value string
	} `json:"tags"`
	State struct {
		Status    string   `json:"status"`
		Message   string   `json:"message"`
		LatencyMs *int     `json:"latencyMs"`
		Uptime24h *float64 `json:"uptime24h"`
		Recent    []struct {
			Status    int  `json:"status"`
			Important bool `json:"important"`
		} `json:"recent"`
	} `json:"state"`
}

// TestUptime covers uptime monitors through the API: validation, sealed
// secrets, roles and resource permissions, Kuma's retry rules, push,
// manual and group monitors, maintenance, history and containers on a
// WeManageIt server.
func TestUptime(t *testing.T) {
	engine := newFakeEngine()
	engine.Extra = func(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
		if path != "/containers/json" {
			return false
		}
		io.WriteString(w, `[{"Id":"`+strings.Repeat("a", 64)+`","Names":["/web"],"State":"running","Status":"Up 1 hour (healthy)"},
 {"Id":"`+strings.Repeat("b", 64)+`","Names":["/worker"],"State":"exited","Status":"Exited (1) 3 minutes ago"}]`)
		return true
	}
	f := newInfraFixture(t, "uptime", engine)
	viewer := f.user("up-viewer", "viewer")
	operator := f.user("up-operator", "operator")

	var healthy atomic.Bool
	healthy.Store(true)
	var gotHeader atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader.Store(r.Header.Get("X-Key"))
		if !healthy.Load() {
			http.Error(w, "broken", 503)
			return
		}
		io.WriteString(w, `{"status":"ok"}`)
	}))
	defer target.Close()

	check := func(id string) uptimeMonitor {
		t.Helper()
		if err := f.app.Uptime.CheckOnce(f.ctx, id); err != nil {
			t.Fatal(err)
		}
		var m uptimeMonitor
		f.decode(f.call(f.admin, "GET", "/api/uptime/monitors/"+id, nil, 200), &m)
		return m
	}

	// Validation.
	f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "nope"}, 400)
	f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "http", "spec": map[string]any{"url": "ftp://x"}}, 400)
	f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "http", "intervalSeconds": 5, "spec": map[string]any{"url": target.URL}}, 400)
	f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "http", "spec": map[string]any{"url": target.URL, "acceptedStatusCodes": []string{"abc"}}}, 400)
	f.call(viewer, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "http", "spec": map[string]any{"url": target.URL}}, 403)

	var tag struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/uptime/tags", map[string]any{"name": "prod", "color": "#ff0000"}, 200), &tag)

	// An HTTP monitor with a secret header and one retry.
	var web uptimeMonitor
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "API", "type": "json-query", "maxRetries": 1,
		"spec": map[string]any{"url": target.URL, "headers": map[string]string{"X-Key": "s3cret"}, "jsonQuery": "status", "expectedValue": "ok"},
		"tags": []map[string]string{{"id": tag.ID, "value": "eu"}}}, 200), &web)
	if strings.Contains(string(web.Spec), "s3cret") || len(web.Secrets) != 1 || web.Secrets[0] != "headers" || len(web.Tags) != 1 || web.Tags[0].Value != "eu" {
		t.Fatalf("created %+v spec %s", web, web.Spec)
	}
	if m := check(web.ID); m.State.Status != "up" || gotHeader.Load() != "s3cret" || m.State.LatencyMs == nil || len(m.State.Recent) != 1 {
		t.Fatalf("first check %+v", m.State)
	}
	// Saving without the header keeps it.
	f.decode(f.call(f.admin, "PUT", "/api/uptime/monitors/"+web.ID, map[string]any{"name": "API", "type": "json-query", "maxRetries": 1, "version": web.Version,
		"spec": map[string]any{"url": target.URL, "jsonQuery": "status", "expectedValue": "ok"}, "tags": []map[string]string{{"id": tag.ID, "value": "eu"}}}, 200), &web)
	f.call(f.admin, "PUT", "/api/uptime/monitors/"+web.ID, map[string]any{"name": "API", "type": "json-query", "version": web.Version - 1,
		"spec": map[string]any{"url": target.URL, "jsonQuery": "status", "expectedValue": "ok"}}, 409)
	gotHeader.Store("")
	check(web.ID)
	if gotHeader.Load() != "s3cret" {
		t.Fatal("the stored header was lost on save")
	}

	// One failure is pending, the second down; recovery is up again.
	healthy.Store(false)
	if m := check(web.ID); m.State.Status != "pending" {
		t.Fatalf("after one failure %+v", m.State)
	}
	if m := check(web.ID); m.State.Status != "down" || !strings.Contains(m.State.Message, "503") {
		t.Fatalf("after two failures %+v", m.State)
	}
	healthy.Store(true)
	m := check(web.ID)
	if m.State.Status != "up" {
		t.Fatalf("after recovery %+v", m.State)
	}
	var events []struct{ Status int }
	f.decode(f.call(viewer, "GET", "/api/uptime/monitors/"+web.ID+"/events", nil, 200), &events)
	// Newest first: down→up, pending→down, the first beat.
	if len(events) != 3 || events[0].Status != 1 || events[1].Status != 0 || events[2].Status != 1 {
		t.Fatalf("events %+v", events)
	}
	var hist struct {
		Uptime  *float64
		Buckets []struct{ Up, Down int }
	}
	f.decode(f.call(viewer, "GET", "/api/uptime/monitors/"+web.ID+"/stats?range=1h", nil, 200), &hist)
	if hist.Uptime == nil || *hist.Uptime < 0.79 || *hist.Uptime > 0.81 {
		t.Fatalf("uptime %+v (4 up or pending of 5 checks)", hist)
	}
	f.call(viewer, "GET", "/api/uptime/monitors/"+web.ID+"/stats?range=2h", nil, 400)

	// Viewers read; operators pause and resume; only administrators edit,
	// unless a permission allows it.
	var list []uptimeMonitor
	f.decode(f.call(viewer, "GET", "/api/uptime/monitors?tag="+tag.ID, nil, 200), &list)
	if len(list) != 1 || list[0].ID != web.ID {
		t.Fatalf("by tag %+v", list)
	}
	f.call(viewer, "POST", "/api/uptime/monitors/"+web.ID+"/pause", nil, 403)
	f.call(operator, "POST", "/api/uptime/monitors/"+web.ID+"/pause", nil, 200)
	f.decode(f.call(viewer, "GET", "/api/uptime/monitors/"+web.ID, nil, 200), &m)
	if m.State.Status != "paused" || m.Active {
		t.Fatalf("paused %+v", m)
	}
	f.call(operator, "POST", "/api/uptime/monitors/"+web.ID+"/resume", nil, 200)
	f.call(operator, "DELETE", "/api/uptime/monitors/"+web.ID, nil, 403)

	// Push: Kuma's URL and answers.
	var push uptimeMonitor
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Backup job", "type": "push", "intervalSeconds": 3600}, 200), &push)
	if len(push.PushToken) != 32 {
		t.Fatalf("push token %q", push.PushToken)
	}
	// A new push monitor waits one interval for its first push.
	if m := check(push.ID); m.State.Status != "unknown" {
		t.Fatalf("new push monitor %+v", m.State)
	}
	res, err := http.Get(f.srv.URL + "/api/push/" + push.PushToken + "?status=up&msg=done&ping=42")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b), `"ok":true`) {
		t.Fatalf("push %d %s", res.StatusCode, b)
	}
	res, _ = http.Get(f.srv.URL + "/api/push/wrongtoken123")
	if res.StatusCode != 404 {
		t.Fatalf("unknown push token %d", res.StatusCode)
	}
	res.Body.Close()
	f.decode(f.call(f.admin, "GET", "/api/uptime/monitors/"+push.ID, nil, 200), &push)
	if push.State.Status != "up" || push.State.Message != "done" || push.State.LatencyMs == nil || *push.State.LatencyMs != 42 {
		t.Fatalf("pushed %+v", push.State)
	}
	// Within the interval, the scheduler's check leaves it up.
	if m := check(push.ID); m.State.Status != "up" {
		t.Fatalf("push within interval %+v", m.State)
	}

	// A manual monitor, in a group with a container monitor.
	var group, manual, container, stopped uptimeMonitor
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Shop", "type": "group"}, 200), &group)
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Payments", "type": "manual", "parentId": group.ID}, 200), &manual)
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Web container", "type": "docker", "parentId": group.ID,
		"resource": map[string]any{"environmentId": f.env, "name": "web"}}, 200), &container)
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Worker", "type": "docker",
		"resource": map[string]any{"environmentId": f.env, "name": "worker"}}, 200), &stopped)
	f.call(f.admin, "PUT", "/api/uptime/monitors/"+group.ID, map[string]any{"name": "Shop", "type": "group", "parentId": group.ID, "version": 1}, 400)
	if m := check(container.ID); m.State.Status != "up" || !strings.Contains(m.State.Message, "healthy") {
		t.Fatalf("container %+v", m.State)
	}
	if m := check(stopped.ID); m.State.Status != "down" || !strings.Contains(m.State.Message, "exited") {
		t.Fatalf("stopped container %+v", m.State)
	}
	f.call(viewer, "POST", "/api/uptime/monitors/"+manual.ID+"/status", map[string]string{"status": "down", "message": "Card provider outage"}, 403)
	f.call(operator, "POST", "/api/uptime/monitors/"+manual.ID+"/status", map[string]string{"status": "down", "message": "Card provider outage"}, 200)
	if m := check(group.ID); m.State.Status != "down" || !strings.Contains(m.State.Message, "Payments") {
		t.Fatalf("group %+v", m.State)
	}
	f.call(operator, "POST", "/api/uptime/monitors/"+manual.ID+"/status", map[string]string{"status": "up"}, 200)
	if m := check(group.ID); m.State.Status != "up" {
		t.Fatalf("group after recovery %+v", m.State)
	}

	// A maintenance window silences the container's checks.
	var win struct {
		ID      string
		Version int
	}
	f.decode(f.call(operator, "POST", "/api/uptime/maintenance", map[string]any{"title": "Upgrade", "strategy": "manual", "active": true, "monitorIds": []string{stopped.ID}}, 200), &win)
	if m := check(stopped.ID); m.State.Status != "maintenance" {
		t.Fatalf("in maintenance %+v", m.State)
	}
	var ov struct {
		Counts      map[string]int
		Maintenance []struct{ Title string }
		Attention   []struct{ Name string }
	}
	f.decode(f.call(viewer, "GET", "/api/uptime/overview", nil, 200), &ov)
	if ov.Counts["maintenance"] != 1 || len(ov.Maintenance) != 1 || ov.Counts["total"] != 6 {
		t.Fatalf("overview %+v", ov)
	}
	f.call(operator, "DELETE", "/api/uptime/maintenance/"+win.ID, nil, 200)

	// Deleting a group moves its monitors up a level; bulk delete.
	f.call(f.admin, "DELETE", "/api/uptime/monitors/"+group.ID, nil, 200)
	f.decode(f.call(viewer, "GET", "/api/uptime/monitors?parent="+group.ID, nil, 200), &list)
	if len(list) != 0 {
		t.Fatalf("children kept their deleted parent: %+v", list)
	}
	f.call(f.admin, "POST", "/api/uptime/monitors/bulk", map[string]any{"action": "delete", "ids": []string{manual.ID, container.ID}}, 200)
	f.decode(f.call(viewer, "GET", "/api/uptime/monitors", nil, 200), &list)
	if len(list) != 3 {
		t.Fatalf("after deletes %d monitors", len(list))
	}

	// Saved activity.
	var n int
	if err := f.app.Uptime.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'uptime.%'`).Scan(&n); err != nil || n < 10 {
		t.Fatalf("audit entries %d %v", n, err)
	}
	_ = time.Second
}
