package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// TestReviews covers the read-only reviews shown before a create or bulk
// action: what each lists, who may ask, that a request the action would
// refuse is refused, and that nothing is written, started or sent and no
// secret comes back.
func TestReviews(t *testing.T) {
	engine := newFakeEngine()
	engine.Extra = func(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
		switch {
		case path == "/containers/json":
			io.WriteString(w, `[{"Id":"`+strings.Repeat("a", 64)+`","Names":["/web"],"State":"running","Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8080,"Type":"tcp"}]}]`)
		case strings.HasPrefix(path, "/images/nginx:1"):
			io.WriteString(w, `{"Id":"sha256:1"}`)
		case strings.HasPrefix(path, "/images/"):
			w.WriteHeader(404)
			io.WriteString(w, `{"message":"no such image"}`)
		case path == "/volumes/data":
			io.WriteString(w, `{"Name":"data"}`)
		case strings.HasPrefix(path, "/volumes/"), strings.HasPrefix(path, "/networks/missing"):
			w.WriteHeader(404)
			io.WriteString(w, `{"message":"not found"}`)
		case strings.HasPrefix(path, "/networks/"):
			io.WriteString(w, `{"Name":"apps"}`)
		default:
			return false
		}
		return true
	}
	f := newInfraFixture(t, "reviews", engine)
	viewer, operator := f.user("rv-viewer", "viewer"), f.user("rv-operator", "operator")

	counts := func(tables ...string) string {
		t.Helper()
		out := []string{}
		for _, table := range tables {
			var n int
			if err := f.app.Jobs.DB.QueryRow(f.ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(table, "=", n))
		}
		return strings.Join(out, " ")
	}
	ask := func(c *http.Client, method, path string, body any, want int) (platform.Review, string) {
		t.Helper()
		b := f.call(c, method, path, body, want)
		var v platform.Review
		if want == 200 {
			if err := json.Unmarshal(b, &v); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), ":null") && !strings.Contains(string(b), `"at":null`) {
				t.Errorf("%s answers null lists: %s", path, b)
			}
		}
		return v, string(b)
	}
	checkOf := func(v platform.Review, label string) platform.ReviewCheck {
		t.Helper()
		for _, c := range v.Prerequisites {
			if c.Label == label {
				return c
			}
		}
		t.Fatalf("no check %q in %+v", label, v.Prerequisites)
		return platform.ReviewCheck{}
	}
	change := func(v platform.Review, name string) platform.ReviewChange {
		t.Helper()
		for _, c := range v.Changes {
			if c.Name == name {
				return c
			}
		}
		t.Fatalf("no change %q in %+v", name, v.Changes)
		return platform.ReviewChange{}
	}

	t.Run("containers", func(t *testing.T) {
		path := "/api/environments/" + f.env + "/containers/review"
		before, writes := counts("jobs"), len(engine.seen("POST "))+len(engine.seen("DELETE "))
		body := map[string]any{"name": "shop", "image": "nginx:1", "restart": "always", "network": "apps", "start": true, "env": []string{"TOKEN=hunter2"},
			"ports":  []map[string]any{{"host": 9090, "container": 80, "protocol": "tcp", "bind": "0.0.0.0"}},
			"mounts": []map[string]any{{"type": "volume", "source": "data", "target": "/data"}, {"type": "volume", "source": "fresh", "target": "/new"}}}
		v, raw := ask(f.admin, "POST", path, body, 200)
		if v.Blocked || v.Action != "Create Container" || change(v, "shop").Effect != "create" || change(v, "fresh").Effect != "create" || change(v, "data").Effect != "change" {
			t.Fatalf("%s", raw)
		}
		if strings.Contains(raw, "hunter2") || !strings.Contains(raw, "TOKEN") {
			t.Errorf("environment values must stay out: %s", raw)
		}
		// Problems the engine shows block it.
		body["name"], body["image"], body["network"] = "web", "redis:7", "missing"
		body["ports"] = []map[string]any{{"host": 8080, "container": 80, "protocol": "tcp", "bind": "127.0.0.1"}}
		v, raw = ask(f.admin, "POST", path, body, 200)
		if !v.Blocked {
			t.Fatalf("not blocked: %s", raw)
		}
		for _, label := range []string{"Name is free", "Host ports are free", "Image available", "Network exists"} {
			if checkOf(v, label).State != "unmet" {
				t.Errorf("%s: %+v", label, checkOf(v, label))
			}
		}
		// Combinations no engine runs are refused here and on create.
		body = map[string]any{"name": "shop", "image": "nginx:1", "restart": "no", "network": "none",
			"ports": []map[string]any{{"host": 9090, "container": 80, "protocol": "tcp", "bind": "0.0.0.0"}}}
		ask(f.admin, "POST", path, body, 400)
		f.call(f.admin, "POST", strings.TrimSuffix(path, "/review"), body, 400)
		body["network"] = ""
		body["ports"] = []map[string]any{{"host": 9090, "container": 80, "protocol": "tcp", "bind": "0.0.0.0"}, {"host": 9090, "container": 81, "protocol": "tcp", "bind": "127.0.0.1"}}
		ask(f.admin, "POST", path, body, 400)
		ask(operator, "POST", path, body, 403)
		if after := counts("jobs"); after != before {
			t.Errorf("wrote: %s, then %s", before, after)
		}
		if n := len(engine.seen("POST ")) + len(engine.seen("DELETE ")); n != writes {
			t.Errorf("the engine was changed: %v", engine.seen("POST "))
		}
	})

	t.Run("replacement", func(t *testing.T) {
		id := strings.Repeat("c", 64)
		engine.mu.Lock()
		engine.containers[id] = map[string]any{"Id": id, "Name": "/api", "Config": map[string]any{"Image": "nginx:1", "Labels": map[string]any{}, "Env": []string{}},
			"HostConfig": map[string]any{"NetworkMode": "bridge", "RestartPolicy": map[string]any{"Name": "no"}},
			"State":      map[string]any{"Running": true}, "Mounts": []any{}, "NetworkSettings": map[string]any{"Networks": map[string]any{}}}
		engine.mu.Unlock()
		base := "/api/environments/" + f.env + "/containers/" + id
		var d struct {
			Input    map[string]any
			Revision string
		}
		f.decode(f.call(f.admin, "GET", base+"/definition", nil, 200), &d)
		d.Input["image"] = "redis:7"
		d.Input["pull"], d.Input["start"], d.Input["revision"] = true, true, d.Revision
		v, raw := ask(f.admin, "POST", base+"/replace/review", d.Input, 200)
		if change(v, "api").Effect != "replace" || !strings.Contains(raw, "stops while it is replaced") || v.Blocked {
			t.Fatalf("%s", raw)
		}
		d.Input["revision"] = "old"
		ask(f.admin, "POST", base+"/replace/review", d.Input, 409)
	})

	t.Run("monitors", func(t *testing.T) {
		add := func(body map[string]any) string {
			var v struct{ ID string }
			f.decode(f.call(f.admin, "POST", "/api/alerters", body, 200), &v)
			return v.ID
		}
		mail := add(map[string]any{"name": "Ops mail", "kind": "email", "enabled": true, "minLevel": "warning", "destination": map[string]any{"host": "smtp.example.org", "port": 587, "security": "starttls", "from": "a@example.org", "to": []string{"b@example.org"}}})
		topic := add(map[string]any{"name": "Topic", "kind": "ntfy", "enabled": true, "minLevel": "warning", "destination": map[string]any{"url": "https://ntfy.example.org/secret-topic"}})
		before := counts("uptime_monitors", "uptime_state", "alerts", "alert_deliveries")
		body := map[string]any{"name": "Shop", "type": "http", "alerters": []string{mail, topic}, "vantage": map[string]any{"where": "core", "agents": []string{}},
			"spec": map[string]any{"url": "https://user:pw123456@shop.example.org/health?key=hunter2", "auth": map[string]any{"method": "bearer", "token": "tok-123456"}}}
		v, raw := ask(f.admin, "POST", "/api/uptime/monitors/review", body, 200)
		for _, secret := range []string{"hunter2", "tok-123456", "pw123456", "secret-topic", "b@example.org"} {
			if strings.Contains(raw, secret) {
				t.Errorf("%s came back: %s", secret, raw)
			}
		}
		reach := map[string]string{}
		for _, n := range v.Notifies {
			reach[n.Name] = n.Reach
		}
		if len(reach) != 2 || reach["Ops mail"] != "private" || reach["Topic"] != "public" || checkOf(v, "Notifications").State != "warning" {
			t.Errorf("recipients %+v", v.Notifies)
		}
		names := []string{}
		for _, a := range v.Access {
			names = append(names, a.Label+":"+a.Value)
		}
		if got := strings.Join(names, ","); !strings.Contains(got, "Credential:Token") || !strings.Contains(got, "Credential:Account in the address") {
			t.Errorf("credentials %s", got)
		}
		if v.Runs == "" || change(v, "Shop").Effect != "create" {
			t.Errorf("%s", raw)
		}
		ask(f.admin, "POST", "/api/uptime/monitors/review", map[string]any{"name": "x", "type": "http", "spec": map[string]any{"url": "ftp://x"}}, 400)
		ask(viewer, "POST", "/api/uptime/monitors/review", body, 403)
		if after := counts("uptime_monitors", "uptime_state", "alerts", "alert_deliveries"); after != before {
			t.Errorf("wrote: %s, then %s", before, after)
		}
	})

	t.Run("environments", func(t *testing.T) {
		before := counts("environments", "agent_keys")
		tls := map[string]string{"ca": f.ca, "certificate": f.ca, "key": f.key}
		v, raw := ask(f.admin, "POST", "/api/environments/review", map[string]any{"name": "second", "endpoint": f.engine.URL, "tags": []string{}, "tls": tls}, 200)
		if checkOf(v, "The endpoint answers").State != "met" || checkOf(v, "Address is not connected yet").State != "warning" || v.Blocked || strings.Contains(raw, "PRIVATE KEY") {
			t.Errorf("%s", raw)
		}
		v, raw = ask(f.admin, "POST", "/api/environments/review", map[string]any{"name": "engine", "endpoint": "https://127.0.0.1:1", "tags": []string{}, "tls": tls}, 200)
		if !v.Blocked || checkOf(v, "Name is free").State != "unmet" || checkOf(v, "The endpoint answers").State != "warning" {
			t.Errorf("%s", raw)
		}
		ask(f.admin, "POST", "/api/environments/review", map[string]any{"name": "x", "endpoint": "https://e.example.org"}, 400)
		ask(operator, "POST", "/api/environments/review", map[string]any{"name": "x", "endpoint": "https://e.example.org", "tls": tls}, 403)
		install := map[string]any{"name": "new-host", "core": "https://core.example.org", "method": "systemd", "backups": true, "builds": true, "hours": 2}
		v, raw = ask(f.admin, "POST", "/api/agents/install/review", install, 200)
		if change(v, "Backups").Kind != "Capability" || checkOf(v, "Image Builds").State != "warning" || v.Approval == nil || v.Approval.State != "required" || !strings.Contains(raw, "within 2 hours") {
			t.Errorf("%s", raw)
		}
		install["autoApprove"], install["dockerRestricted"] = true, false
		if v, _ = ask(f.admin, "POST", "/api/agents/install/review", install, 200); v.Approval.State != "none" || checkOf(v, "Docker restrictions").State != "warning" {
			t.Errorf("%+v", v)
		}
		install["method"], install["terminal"] = "docker", true
		ask(f.admin, "POST", "/api/agents/install/review", install, 400)
		ask(operator, "POST", "/api/agents/install/review", install, 403)
		if after := counts("environments", "agent_keys"); after != before {
			t.Errorf("wrote: %s, then %s", before, after)
		}
	})

	t.Run("backup policies", func(t *testing.T) {
		env := platform.ID()
		db := f.app.Jobs.DB
		if _, err := db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint,kind) VALUES($1,'files','agent://files','docker')`, env); err != nil {
			t.Fatal(err)
		}
		actions := []string{}
		checkState := "ok"
		old := f.app.Policies.Agent
		defer func() { f.app.Policies.Agent = old }()
		f.app.Policies.Agent = func(_ context.Context, id, action string, spec agentprotocol.Backup, out io.Writer) error {
			actions = append(actions, action)
			switch action {
			case "resolve":
				return json.NewEncoder(out).Encode([]agentprotocol.BackupItem{{Source: "app", Kind: "path", Target: "/srv/app", Protected: true}, {Source: "app", Kind: "path", Target: "/srv/gone", Reason: "it does not exist"}})
			case "check":
				list := []agentprotocol.BackupCheck{}
				for _, d := range spec.Destinations {
					list = append(list, agentprotocol.BackupCheck{ID: d.ID, Name: d.Name, State: checkState})
				}
				return json.NewEncoder(out).Encode(list)
			}
			t.Errorf("the agent was asked to %s", action)
			return nil
		}
		var repo struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/backup-repositories", map[string]any{"name": "offsite", "url": "rest:https://backup.example.org/r", "password": "repo-password-1"}, 200), &repo)
		before := counts("backup_policies", "procedures", "schedules", "jobs")
		body := map[string]any{"name": "Nightly", "environmentId": env, "enabled": true, "schedule": "0 2 * * *", "timezone": "UTC", "env": map[string]string{"DB_PASSWORD": "hunter2"},
			"sources": []map[string]any{{"name": "app", "kind": "path", "paths": []string{"/srv/app", "/srv/gone"}}}, "retention": map[string]any{"daily": 7, "prune": true},
			"destinations": []map[string]any{{"repositoryId": repo.ID}}}
		v, raw := ask(f.admin, "POST", "/api/backup-policies/review", body, 200)
		if v.Blocked || change(v, "/srv/app").Effect != "change" || change(v, "/srv/gone").Effect != "skip" || checkOf(v, "Sources can be read").State != "warning" ||
			!strings.Contains(raw, "7 daily") || !strings.Contains(raw, "deletes their data") {
			t.Errorf("%s", raw)
		}
		if strings.Contains(raw, "hunter2") || strings.Contains(raw, "repo-password-1") || !strings.Contains(raw, "DB_PASSWORD") {
			t.Errorf("secrets: %s", raw)
		}
		checkState = "wrong-password"
		if v, raw = ask(f.admin, "POST", "/api/backup-policies/review", body, 200); !v.Blocked {
			t.Errorf("%s", raw)
		}
		var state string
		_ = db.QueryRow(f.ctx, `SELECT COALESCE(check_state,'') FROM backup_repositories WHERE id::text=$1`, repo.ID).Scan(&state)
		if state == "wrong-password" {
			t.Error("the review recorded the repository's test")
		}
		body["destinations"] = []map[string]any{}
		ask(f.admin, "POST", "/api/backup-policies/review", body, 400)
		ask(operator, "POST", "/api/backup-policies/review", body, 403)
		if after := counts("backup_policies", "procedures", "schedules", "jobs"); after != before {
			t.Errorf("wrote: %s, then %s", before, after)
		}
	})

	t.Run("compliance", func(t *testing.T) {
		db := f.app.Jobs.DB
		env := platform.ID()
		if _, err := db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint,kind) VALUES($1,'web-1','agent://web-1','docker')`, env); err != nil {
			t.Fatal(err)
		}
		finding := func(check, severity, key string) string {
			id := platform.ID()
			if _, err := db.Exec(f.ctx, `INSERT INTO compliance_findings(id,check_id,asset,environment_id,source,severity,state,title,key) VALUES($1,$2,$3,$4,'builtin',$5,'open',$6,$7)`,
				id, check, "server:"+env, env, severity, "Title of "+check, key); err != nil {
				t.Fatal(err)
			}
			return id
		}
		low, high := finding("linux.ssh.ciphers", "low", ""), finding("linux.audit.auditd", "critical", "")
		tables := []string{"compliance_plans", "compliance_waivers", "compliance_assignments", "compliance_scans", "approvals", "jobs"}
		states := func() string {
			var s string
			_ = db.QueryRow(f.ctx, `SELECT string_agg(state||':'||COALESCE(waiver_id::text,''),',' ORDER BY id) FROM compliance_findings`).Scan(&s)
			return s + " " + counts(tables...)
		}
		before := states()
		v, raw := ask(operator, "POST", "/api/compliance/plans/review", map[string]any{"findings": []string{low, high}}, 200)
		if v.Total != 2 || change(v, "web-1").Kind != "Server" || v.Approval.State != "required" {
			t.Errorf("%s", raw)
		}
		ask(viewer, "POST", "/api/compliance/plans/review", map[string]any{"findings": []string{low}}, 403)
		ask(operator, "POST", "/api/compliance/plans/review", map[string]any{"findings": []string{platform.ID()}}, 404)

		until := time.Now().Add(20 * 24 * time.Hour)
		waiver := map[string]any{"findings": []string{low}, "reason": "Old clients", "kind": "accept", "expiresAt": until, "scope": map[string]any{}}
		if v, raw = ask(operator, "POST", "/api/compliance/waivers/review", waiver, 200); v.Total != 1 || v.Changes[0].Where != "web-1" || v.Approval.State != "none" {
			t.Errorf("%s", raw)
		}
		waiver["findings"] = []string{low, high}
		if v, raw = ask(operator, "POST", "/api/compliance/waivers/review", waiver, 200); v.Total != 2 || v.Approval.State != "required" || len(v.Notifies) != 1 {
			t.Errorf("%s", raw)
		}
		waiver["reason"] = ""
		ask(operator, "POST", "/api/compliance/waivers/review", waiver, 400)

		assignment := map[string]any{"benchmarkId": "linux-l1", "schedule": "daily", "selector": map[string]any{}, "params": map[string]any{}}
		if v, raw = ask(f.admin, "POST", "/api/compliance/assignments/review", assignment, 200); change(v, "web-1").Effect != "scan" || !strings.Contains(raw, "including ones added later") {
			t.Errorf("%s", raw)
		}
		ask(operator, "POST", "/api/compliance/assignments/review", assignment, 403)
		if after := states(); after != before {
			t.Errorf("wrote: %s, then %s", before, after)
		}

		// Decisions on what exists: a pending waiver, an assignment, a plan.
		waiver["reason"] = "Old clients"
		var wv, as, plan struct{ ID string }
		f.decode(f.call(operator, "POST", "/api/compliance/waivers", waiver, 201), &wv)
		f.decode(f.call(f.admin, "POST", "/api/compliance/assignments", assignment, 201), &as)
		f.decode(f.call(operator, "POST", "/api/compliance/plans", map[string]any{"findings": []string{low, high}}, 201), &plan)
		before = states()
		if v, raw = ask(f.admin, "GET", "/api/compliance/waivers/"+wv.ID+"/review?action=approve", nil, 200); v.Total != 2 || v.Blocked {
			t.Errorf("%s", raw)
		}
		if v, raw = ask(f.admin, "GET", "/api/compliance/waivers/"+wv.ID+"/review?action=reject", nil, 200); v.Total != 0 || v.Blocked {
			t.Errorf("%s", raw)
		}
		ask(operator, "GET", "/api/compliance/waivers/"+wv.ID+"/review?action=approve", nil, 403)
		ask(f.admin, "GET", "/api/compliance/waivers/"+wv.ID+"/review?action=drop", nil, 400)
		if v, raw = ask(operator, "POST", "/api/compliance/scans/review", map[string]any{"assignmentId": as.ID}, 200); change(v, "web-1").Effect != "scan" || v.Runs == "" {
			t.Errorf("%s", raw)
		}
		if v, raw = ask(operator, "GET", "/api/compliance/plans/"+plan.ID+"/review?action=approval", nil, 200); v.Blocked || checkOf(v, "Dry run").State != "warning" || len(v.Notifies) != 1 {
			t.Errorf("%s", raw)
		}
		if v, raw = ask(f.admin, "GET", "/api/compliance/plans/"+plan.ID+"/review?action=run", nil, 200); !v.Blocked || checkOf(v, "Plan is approved").State != "unmet" {
			t.Errorf("%s", raw)
		}
		ask(operator, "GET", "/api/compliance/plans/"+plan.ID+"/review?action=run", nil, 403)
		if after := states(); after != before {
			t.Errorf("wrote: %s, then %s", before, after)
		}
		// Approved, the waiver covers what its review said; revoking opens
		// the same findings again.
		f.call(f.admin, "POST", "/api/compliance/waivers/"+wv.ID+"/decision", map[string]any{"approve": true}, 200)
		if v, raw = ask(f.admin, "GET", "/api/compliance/waivers/"+wv.ID+"/review?action=revoke", nil, 200); v.Total != 2 || v.Blocked {
			t.Errorf("%s", raw)
		}
	})
}
