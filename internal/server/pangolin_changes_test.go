package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
)

// secondAdmin signs in another administrator and returns a caller for it.
func (f *backupFixture) secondAdmin(name string) func(method, path string, body any, want int) []byte {
	f.t.Helper()
	f.call("POST", "/api/users", map[string]string{"username": name, "password": name + "-long-password", "role": "admin"}, 201)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Transport: f.admin.Transport}
	call := func(method, path string, body any, want int) []byte {
		f.t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			f.t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			f.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	call("POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-long-password"}, 200)
	return call
}

// TestPangolinChanges runs reviewed Pangolin changes: a target switch that
// waits for the new target to report healthy before taking the old one out
// (and restores it when unknown or unhealthy), access changes run from a
// Procedure, a second approver, maintenance windows, stateful warnings and
// rollback from the recorded state.
func TestPangolinChanges(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolintest.New()
	defer p.Close()
	p.Lock()
	p.Sites = []*pangolintest.Site{{SiteID: 1, NiceID: "home", Name: "Home", Type: "newt", Online: true, Org: "acme"}}
	p.RoleList = []*pangolintest.Role{{RoleID: 2, Name: "Member", Org: "acme"}}
	shopDomain := "shop.example.com"
	p.Resources = []*pangolintest.Resource{{ResourceID: 1, NiceID: "shop", Name: "Shop", Mode: "http", FullDomain: &shopDomain, SSO: true, Enabled: true, Org: "acme", Roles: []int{2}}}
	p.Targets = []*pangolintest.Target{{TargetID: 10, ResourceID: 1, SiteID: 1, IP: "old", Port: 80, Mode: "http", Enabled: true, HealthStatus: "healthy"}}
	p.Healthy["new"] = true
	p.Unhealthy["broken"] = true
	p.Unlock()
	f.app.Pangolin.Poll = 100 * time.Millisecond
	conn := newPangolinConnection(f, p, "Edge", "org-key", nil)
	approver := f.secondAdmin("change-approver")

	save := func(body map[string]any, want int) pangolin.Change {
		body["connectionId"] = conn
		var ch pangolin.Change
		json.Unmarshal(f.call("POST", "/api/pangolin/changes", body, want), &ch)
		return ch
	}
	approve := func(ch pangolin.Change) {
		f.call("POST", "/api/pangolin/changes/"+ch.ID+"/decision", map[string]any{"approve": true, "version": ch.Version}, 403)
		approver("POST", "/api/pangolin/changes/"+ch.ID+"/decision", map[string]any{"approve": true, "version": ch.Version}, 200)
	}
	targets := func() map[string]bool {
		p.Lock()
		defer p.Unlock()
		out := map[string]bool{}
		for _, tg := range p.Targets {
			out[tg.IP] = tg.Enabled
		}
		return out
	}
	for _, bad := range []map[string]any{
		{"name": "", "kind": "switch", "resourceId": 1, "spec": map[string]any{"enable": []int{10}}},
		{"name": "x", "kind": "switch", "resourceId": 1, "spec": map[string]any{}},
		{"name": "x", "kind": "switch", "resourceId": 1, "spec": map[string]any{"enable": []int{10}, "disable": []int{10}}},
		{"name": "x", "kind": "switch", "resourceId": 1, "spec": map[string]any{"enable": []int{10}, "sso": false}},
		{"name": "x", "kind": "access", "resourceId": 1, "spec": map[string]any{}},
		{"name": "x", "kind": "access", "resourceId": 1, "spec": map[string]any{"sso": false, "stateful": true}},
		{"name": "x", "kind": "access", "resourceId": 1, "spec": map[string]any{"sso": false, "requireWindow": true}},
		{"name": "x", "kind": "move", "resourceId": 1, "spec": map[string]any{"sso": false}},
	} {
		save(bad, 400)
	}

	// A switch: the new target must report healthy before the old one goes.
	sw := save(map[string]any{"name": "Shop to new", "kind": "switch", "resourceId": 1,
		"spec": map[string]any{"add": map[string]any{"siteId": 1, "ip": "new", "port": 80, "method": "http", "healthPath": "/health"}, "disable": []int{10}, "readySeconds": 5}}, 200)
	if state, out := f.waitJob(f.call("POST", "/api/pangolin/changes/"+sw.ID+"/run", nil, 202)); state != "failed" || !strings.Contains(out, "is pending; another administrator must approve it") {
		t.Fatalf("unapproved %s: %s", state, out)
	}
	approve(sw)
	state, out := f.waitJob(f.call("POST", "/api/pangolin/changes/"+sw.ID+"/run", nil, 202))
	if got := targets(); state != "succeeded" || !got["new"] || got["old"] || !strings.Contains(out, "Approved by change-approver") || !strings.Contains(out, "report healthy") {
		t.Fatalf("switch %s %v: %s", state, got, out)
	}
	var ch pangolin.Change
	var list []pangolin.Change
	json.Unmarshal(f.call("GET", "/api/pangolin/changes", nil, 200), &list)
	for _, c := range list {
		if c.ID == sw.ID {
			ch = c
		}
	}
	// The refused run changed nothing and left no run record.
	if len(ch.Runs) != 1 || ch.Runs[0].State != "succeeded" || !ch.Runs[0].Prior.Enabled[10] || len(ch.Runs[0].Prior.Added) != 1 {
		t.Fatalf("runs %+v", ch.Runs)
	}
	// Rolling back removes the added target and brings the old one back.
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/changes/"+sw.ID+"/rollback", nil, 202)); state != "succeeded" {
		t.Fatalf("rollback %s: %s", state, out)
	}
	if got := targets(); len(got) != 1 || !got["old"] {
		t.Fatalf("after rollback %v", got)
	}
	f.call("POST", "/api/pangolin/changes/"+sw.ID+"/rollback", nil, 409)

	// Unhealthy or unknown new targets never take traffic.
	for ip, want := range map[string]string{"broken": "unhealthy", "silent": "unknown"} {
		bad := save(map[string]any{"name": "Shop to " + ip, "kind": "switch", "resourceId": 1,
			"spec": map[string]any{"add": map[string]any{"siteId": 1, "ip": ip, "port": 80}, "disable": []int{10}, "readySeconds": 5}}, 200)
		approve(bad)
		state, out = f.waitJob(f.call("POST", "/api/pangolin/changes/"+bad.ID+"/run", nil, 202))
		if got := targets(); state != "failed" || !strings.Contains(out, want) || !strings.Contains(out, "traffic was not switched") || len(got) != 1 || !got["old"] {
			t.Fatalf("%s: %s %v\n%s", ip, state, got, out)
		}
	}

	// An access change, run from a Procedure, then rolled back.
	access := save(map[string]any{"name": "Open shop", "kind": "access", "resourceId": 1, "spec": map[string]any{"sso": false, "roleIds": []int{}}}, 200)
	approve(access)
	var proc struct {
		ID      string
		Version int
	}
	json.Unmarshal(f.call("POST", "/api/procedures", map[string]any{"name": "Pangolin maintenance", "description": "", "stages": []map[string]any{{"name": "Access", "steps": []map[string]any{{"action": "pangolin.change", "targets": []string{access.ID}, "tags": []string{}}}}}}, 200), &proc)
	if proc.Version == 0 {
		proc.Version = 1
	}
	if state, out = f.waitJob(f.call("POST", "/api/procedures/"+proc.ID+"/run", map[string]int{"version": proc.Version}, 202)); state != "succeeded" {
		t.Fatalf("procedure %s: %s", state, out)
	}
	p.Lock()
	sso, roles := p.Resources[0].SSO, len(p.Resources[0].Roles)
	p.Unlock()
	if sso || roles != 0 {
		t.Fatalf("access not changed: sso %v roles %d", sso, roles)
	}
	f.waitJob(f.call("POST", "/api/pangolin/changes/"+access.ID+"/rollback", nil, 202))
	p.Lock()
	sso, roles = p.Resources[0].SSO, len(p.Resources[0].Roles)
	p.Unlock()
	if !sso || roles != 1 {
		t.Fatalf("access not restored: sso %v roles %d", sso, roles)
	}

	// Outside its maintenance windows a change does nothing.
	windowed := save(map[string]any{"name": "Night switch", "kind": "access", "resourceId": 1, "spec": map[string]any{"blockAccess": true, "requireWindow": true,
		"windows": []map[string]any{{"name": "Night", "days": []int{0, 1, 2, 3, 4, 5, 6}, "start": "02:00", "end": "03:00", "timezone": "UTC"}}}}, 200)
	approve(windowed)
	f.app.Pangolin.Now = func() time.Time { return time.Date(2026, 10, 12, 14, 0, 0, 0, time.UTC) }
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/changes/"+windowed.ID+"/run", nil, 202)); state != "failed" || !strings.Contains(out, "Outside the change's maintenance windows (next window 2026-10-13T02:00:00Z)") {
		t.Fatalf("window %s: %s", state, out)
	}
	f.app.Pangolin.Now = func() time.Time { return time.Date(2026, 10, 12, 2, 30, 0, 0, time.UTC) }
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/changes/"+windowed.ID+"/run", nil, 202)); state != "succeeded" {
		t.Fatalf("in window %s: %s", state, out)
	}
	f.app.Pangolin.Now = nil

	// A stateful workload's switch says a probe is not proof its data is
	// safe; editing a change needs a new approval.
	stateful := save(map[string]any{"name": "DB failover", "kind": "switch", "resourceId": 1,
		"spec": map[string]any{"add": map[string]any{"siteId": 1, "ip": "new", "port": 80}, "readySeconds": 5, "stateful": true, "acknowledgeStateful": true}}, 200)
	approve(stateful)
	stateful.Spec.ReadySeconds = 10
	var edited pangolin.Change
	json.Unmarshal(f.call("PUT", "/api/pangolin/changes/"+stateful.ID, map[string]any{"connectionId": conn, "name": stateful.Name, "kind": "switch", "resourceId": 1, "spec": stateful.Spec, "version": stateful.Version}, 200), &edited)
	if edited.Approval != "pending" {
		t.Fatalf("edit kept approval %s", edited.Approval)
	}
	approve(edited)
	if state, out = f.waitJob(f.call("POST", "/api/pangolin/changes/"+stateful.ID+"/run", nil, 202)); state != "succeeded" || !strings.Contains(out, "a healthy probe does not show its data is consistent") {
		t.Fatalf("stateful %s: %s", state, out)
	}
	// Procedures list changes as targets.
	var available []struct{ ID, Kind string }
	json.Unmarshal(f.call("GET", "/api/procedures/targets", nil, 200), &available)
	found := false
	for _, a := range available {
		found = found || (a.ID == sw.ID && a.Kind == "pangolin-change")
	}
	if !found {
		t.Fatalf("procedure targets %+v", available)
	}
}
