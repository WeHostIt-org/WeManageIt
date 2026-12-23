package server

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/updatebot"
	"wemanageit/internal/supplytest"
)

// botEngine is a simulated engine: containers by name with the image they
// run. A deployment changes them through the captured executions.
type botEngine struct {
	*httptest.Server
	mu         sync.Mutex
	containers map[string]*botContainer
	// sick are images that turn their container unhealthy.
	sick    []string
	tagged  []string
	pulled  []string
	removed []string
	ca, key string
}

type botContainer struct{ image, project, service string }

func (e *botEngine) id(image string) string {
	return "sha256:" + fmt.Sprintf("%064x", len(image)*7919+int(image[len(image)-1]))
}

func (e *botEngine) run(name, image string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c := e.containers[name]; c != nil {
		c.image = image
	}
}

func (e *botEngine) image(name string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.containers[name].image
}

func (e *botEngine) spoil(image string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sick = append(e.sick, image)
}

func newBotEngine(t *testing.T) *botEngine {
	e := &botEngine{containers: map[string]*botContainer{}}
	labels := func(c *botContainer) map[string]string {
		if c.project == "" {
			return map[string]string{}
		}
		return map[string]string{"com.docker.compose.project": c.project, "com.docker.compose.service": c.service}
	}
	e.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		path := strings.TrimPrefix(r.URL.Path, "/v1.47")
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch {
		case path == "/version":
			write(map[string]string{"ApiVersion": "1.47"})
			return
		case path == "/containers/json":
			list := []any{}
			for name, c := range e.containers {
				list = append(list, map[string]any{"Id": strings.TrimPrefix(e.id(name+"!"), "sha256:"), "Names": []string{"/" + name}, "Image": c.image, "ImageID": e.id(c.image), "State": "running", "Labels": labels(c)})
			}
			write(list)
			return
		case path == "/images/create":
			e.pulled = append(e.pulled, r.URL.Query().Get("fromImage"))
			write(map[string]string{"status": "Pulled"})
			return
		case strings.HasPrefix(path, "/images/") && strings.HasSuffix(path, "/tag"):
			e.tagged = append(e.tagged, r.URL.Query().Get("repo")+":"+r.URL.Query().Get("tag"))
			w.WriteHeader(201)
			return
		case strings.HasPrefix(path, "/containers/") && r.Method == "DELETE":
			e.removed = append(e.removed, strings.TrimPrefix(path, "/containers/"))
			w.WriteHeader(204)
			return
		case strings.HasPrefix(path, "/containers/") && strings.HasSuffix(path, "/json"):
			name := strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/json")
			for n, c := range e.containers {
				if n != name && strings.TrimPrefix(e.id(n+"!"), "sha256:") != name {
					continue
				}
				state := map[string]any{"Running": true, "Health": map[string]string{"Status": "healthy"}}
				if slices.Contains(e.sick, c.image) {
					state["Health"] = map[string]string{"Status": "unhealthy"}
				}
				write(map[string]any{"Id": strings.TrimPrefix(e.id(n+"!"), "sha256:"), "Name": "/" + n, "Image": e.id(c.image), "Config": map[string]any{"Image": c.image, "Labels": labels(c)},
					"HostConfig": map[string]any{"NetworkMode": "bridge", "RestartPolicy": map[string]string{"Name": "always"}}, "State": state, "Mounts": []any{}, "NetworkSettings": map[string]any{"Networks": map[string]any{"bridge": map[string]any{}}}})
				return
			}
		}
		w.WriteHeader(404)
		write(map[string]string{"message": "not found"})
	}))
	t.Cleanup(e.Close)
	cert := e.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	e.ca = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	e.key = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	return e
}

// TestUpdateBot covers update proposals from a Git repository, a saved
// Stack and a Server's containers, with simulated Git and registry servers:
// one request per group kept in place, automatic merges held by checks and
// freezes, reverts, applied updates that roll back, roles, and that no
// credential leaves its store.
func TestUpdateBot(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	d := supplytest.Digest
	registry := supplytest.NewRegistry(t)
	registry.Push("team/web", "1.2.0", d("1"))
	registry.Push("team/web", "1.4.0", d("2"))
	registry.Push("team/db", "16.1.0", d("3"))
	registry.Source("team/web", "https://git.example.com/team/web")
	web, dbImage := registry.Host+"/team/web", registry.Host+"/team/db"
	compose := func(web, db string) string {
		return "# kept as it is\nservices:\n  web:\n    image: " + web + " # the shop\n  db:\n    image: " + db + "\n"
	}
	git := supplytest.NewGit(t, map[string]string{"shop/compose.yaml": compose(web+":1.2.0@"+d("1"), dbImage+":16.1.0"), "README.md": "web:1.2.0\n"})
	engine := newBotEngine(t)
	engine.containers["site-web-1"] = &botContainer{web + ":1.2.0@" + d("1"), "site", "web"}
	engine.containers["shop-web-1"] = &botContainer{web + ":1.2.0", "shop", "web"}
	engine.containers["shop-db-1"] = &botContainer{dbImage + ":16.1.0", "shop", "db"}
	engine.containers["proxy"] = &botContainer{image: web + ":1.2.0"}

	core := newInstance(t, ctx, raw, "", "updatebot", 44)
	call, db, bot := core.call, core.db, core.app.UpdateBot
	images := regexp.MustCompile(`(?m)^  (\w+):\n    image: (\S+)`)
	core.app.Jobs.Handle("compose.deploy", func(_ context.Context, raw json.RawMessage, _ io.Writer) error {
		var in struct{ Name, Definition string }
		_ = json.Unmarshal(raw, &in)
		for _, m := range images.FindAllStringSubmatch(in.Definition, -1) {
			engine.run(in.Name+"-"+m[1]+"-1", m[2])
		}
		return nil
	})
	core.app.Jobs.Handle("container.replace", func(_ context.Context, raw json.RawMessage, _ io.Writer) error {
		var in struct {
			Input  struct{ Name string }
			Config struct{ Image string }
		}
		_ = json.Unmarshal(raw, &in)
		engine.run(in.Input.Name, in.Config.Image)
		return nil
	})

	bot.Patience = 10 * time.Minute
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "owner", "password": "owner-password", "setupToken": "setup"}, 200)
	for _, role := range []string{"operator", "viewer"} {
		call(admin, "POST", "/api/users", map[string]string{"username": role, "password": role + "-password", "role": role}, 201)
	}
	operator, viewer := core.login(t, "operator"), core.login(t, "viewer")
	read := func(path string, v any) []byte {
		t.Helper()
		b := call(admin, "GET", path, nil, 200)
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
		return b
	}
	wait := func(job string) (string, string) {
		t.Helper()
		var j struct{ State, Output string }
		// The test's own deadline is the only limit: a busy machine takes long.
		for ; ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
			read("/api/jobs/"+job, &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatalf("the execution did not finish: %s\n%s", j.State, j.Output)
		return "", ""
	}
	scan := func(source string) string {
		t.Helper()
		state, out := wait(idOf(call(admin, "POST", "/api/update-bot/sources/"+source+"/scan", nil, 202)))
		if state != "succeeded" {
			t.Fatalf("scan %s:\n%s", state, out)
		}
		return out
	}
	proposals := func(source, state string) []updatebot.Proposal {
		t.Helper()
		var list []updatebot.Proposal
		read("/api/update-bot/proposals?source="+source+"&state="+state, &list)
		return list
	}
	only := func(source string) updatebot.Proposal {
		t.Helper()
		list := proposals(source, "open")
		if len(list) != 1 {
			t.Fatalf("%d open proposals: %+v", len(list), list)
		}
		return list[0]
	}
	proposal := func(id string) updatebot.Proposal {
		t.Helper()
		var p updatebot.Proposal
		read("/api/update-bot/proposals/"+id, &p)
		return p
	}

	env := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "production", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": engine.ca, "certificate": engine.ca, "key": engine.key}}, 200))
	call(admin, "POST", "/api/registries", map[string]any{"name": "Fixture", "provider": "custom", "address": registry.Host, "username": supplytest.RegistryUser, "secret": supplytest.RegistrySecret, "ca": registry.CA}, 200)
	account := idOf(call(admin, "POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": strings.TrimSuffix(git.URL, "/team/infra.git"), "username": supplytest.Username, "token": supplytest.Token, "ca": git.CA}, 200))
	repository := idOf(call(admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": git.URL, "provider": "gitlab", "accountId": account, "branch": "main", "composePath": "shop/compose.yaml", "environmentId": env, "project": "site"}, 200))
	stack := idOf(call(admin, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "shop", "definition": compose(web+":1.2.0", dbImage+":16.1.0")}, 200))
	var updates struct{ Settings struct{ Version int } }
	read("/api/image-updates", &updates)
	call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": false, "intervalMinutes": 1440, "healthSeconds": 2, "version": updates.Settings.Version}, 200)

	// Roles: viewers see nothing, operators read, administrators change.
	for _, p := range []string{"", "/sources", "/images", "/rules", "/ignores", "/proposals", "/events"} {
		call(viewer, "GET", "/api/update-bot"+p, nil, 403)
		call(operator, "GET", "/api/update-bot"+p, nil, 200)
	}
	for _, x := range [][2]string{{"PUT", "/settings"}, {"POST", "/sources"}, {"PUT", "/sources/x"}, {"DELETE", "/sources/x"}, {"POST", "/sources/x/scan"}, {"PUT", "/rules"}, {"POST", "/ignores"}, {"DELETE", "/ignores/x"},
		{"POST", "/proposals/x/apply"}, {"POST", "/proposals/x/close"}, {"POST", "/proposals/x/rollback"}} {
		call(operator, x[0], "/api/update-bot"+x[1], map[string]any{}, 403)
		call(&http.Client{}, x[0], "/api/update-bot"+x[1], map[string]any{}, 401)
	}

	policy := updatebot.DefaultPolicy()
	policy.Labels, policy.Reviewers = []string{"updates"}, []string{"dana"}
	source := func(kind, target string, p updatebot.Policy, want int) updatebot.Source {
		t.Helper()
		var s updatebot.Source
		_ = json.Unmarshal(call(admin, "POST", "/api/update-bot/sources", map[string]any{"name": kind, "kind": kind, "targetId": target, "enabled": true, "intervalMinutes": 1440, "policy": p}, want), &s)
		return s
	}
	save := func(s updatebot.Source, change func(*updatebot.Policy)) updatebot.Source {
		t.Helper()
		change(&s.Policy)
		call(admin, "PUT", "/api/update-bot/sources/"+s.ID, map[string]any{"name": s.Name, "kind": s.Kind, "targetId": s.TargetID, "environmentId": s.EnvironmentID, "branch": s.Branch, "enabled": true, "intervalMinutes": 1440, "policy": s.Policy, "version": s.Version}, 200)
		var list []updatebot.Source
		read("/api/update-bot/sources", &list)
		return list[slices.IndexFunc(list, func(x updatebot.Source) bool { return x.ID == s.ID })]
	}

	// --- A Git repository ---------------------------------------------------
	repo := source("repository", repository, policy, 200)
	source("repository", repository, policy, 409)
	source("repository", stack, policy, 400)
	scan(repo.ID)
	p := only(repo.ID)
	if p.Title != "Update web to 1.4.0" || p.Change != "minor" || p.Number != 1 || p.Commit != git.Head(p.Branch) || len(p.Evidence.Affected) != 1 || p.Evidence.Affected[0].Name != "site" {
		t.Fatalf("proposal %+v", p)
	}
	if p.Evidence.Findings[0].Source != "https://git.example.com/team/web" || p.Evidence.Findings[0].Before != nil {
		t.Fatalf("evidence %+v", p.Evidence)
	}
	// Only the image changed, digest and all; comments and order stay.
	if got, want := git.File(p.Branch, "shop/compose.yaml"), strings.TrimSpace(compose(web+":1.4.0@"+d("2"), dbImage+":16.1.0")); strings.TrimSpace(got) != want {
		t.Fatalf("branch file:\n%s\nwant:\n%s", got, want)
	}
	git.Set(func() {
		r := git.Requests[0]
		if r.Labels != "updates" || len(r.Reviewers) != 1 || !strings.Contains(r.Description, "Known vulnerabilities now: Not scanned") || !strings.Contains(r.Description, "Going Back") {
			t.Errorf("request %+v", r)
		}
	})
	if git.File("main", "shop/compose.yaml") == git.File(p.Branch, "shop/compose.yaml") {
		t.Fatal("the bot changed main")
	}
	// The same request follows the next version.
	scan(repo.ID)
	registry.Push("team/web", "1.5.0", d("4"))
	scan(repo.ID)
	if next := only(repo.ID); next.ID != p.ID || next.Number != 1 || next.Title != "Update web to 1.5.0" {
		t.Fatalf("updated proposal %+v", next)
	}
	git.Set(func() {
		if len(git.Requests) != 1 {
			t.Errorf("%d requests", len(git.Requests))
		}
	})

	// Automatic merges wait for the checks, then for the change calendar.
	repo = save(repo, func(p *updatebot.Policy) { p.Auto, p.AutoReach = true, "minor" })
	// due makes the next round read the requests again.
	due := func() {
		t.Helper()
		if _, err := db.Exec(ctx, `UPDATE updatebot_proposals SET refresh_at=NULL,auto_at=NULL`); err != nil {
			t.Fatal(err)
		}
	}
	message := func(want string) {
		t.Helper()
		due()
		bot.Tick(ctx)
		if got := only(repo.ID); got.State != updatebot.Open || !strings.Contains(got.Message, want) {
			t.Fatalf("%s %q lacks %q", got.State, got.Message, want)
		}
	}
	message("has no checks")
	git.Set(func() { git.Pipeline = "failed" })
	message("checks failed")
	call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 409)
	git.Set(func() { git.Pipeline = "success" })
	now := time.Now().UTC()
	freeze := idOf(call(admin, "POST", "/api/changes/freezes", map[string]any{"title": "Quarter close", "mode": "block", "scope": map[string]any{"everything": true},
		"schedule": map[string]any{"strategy": "single", "active": true, "starts": now.Add(-time.Hour), "ends": now.Add(time.Hour)}}, 201))
	message("Quarter close")
	call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 423)
	call(admin, "POST", "/api/changes/freezes/"+freeze+"/archive", nil, 200)
	repo = save(repo, func(p *updatebot.Policy) { p.AutoReach = "patch" })
	message("bigger than this source applies")
	repo = save(repo, func(p *updatebot.Policy) {
		p.AutoReach = "minor"
		p.ApplyWindow = updatebot.Window{Days: []int{int(now.AddDate(0, 0, 3).Weekday())}, Start: "00:00", End: "00:00", Timezone: "UTC"}
	})
	bot.Tick(ctx)
	if only(repo.ID).State != updatebot.Open {
		t.Fatal("merged outside its window")
	}
	repo = save(repo, func(p *updatebot.Policy) { p.ApplyWindow.Days = nil })
	due()
	bot.Tick(ctx)
	if p = only(repo.ID); p.State != updatebot.Watching || !p.Automatic || !strings.Contains(git.File("main", "shop/compose.yaml"), "1.5.0@"+d("4")) {
		t.Fatalf("after the automatic merge %+v", p)
	}
	// The deployment turns unhealthy: a revert waits for review.
	engine.run("site-web-1", web+":1.5.0@"+d("4"))
	engine.spoil(web + ":1.5.0@" + d("4"))
	bot.Tick(ctx)
	if p = proposal(p.ID); p.State != updatebot.Broken || !strings.Contains(p.Message, "site/site-web-1") {
		t.Fatalf("after an unhealthy deployment %s %s", p.State, p.Message)
	}
	if !strings.Contains(p.Message, "A revert waits for review") {
		t.Fatalf("no revert: %s", p.Message)
	}
	back := only(repo.ID)
	if !back.Revert || back.Number != 2 || !strings.Contains(git.File(back.Branch, "shop/compose.yaml"), "1.2.0@"+d("1")) {
		t.Fatalf("revert %+v", back)
	}
	bot.Tick(ctx)
	if only(repo.ID).State != updatebot.Open {
		t.Fatal("a revert merged by itself")
	}
	engine.run("site-web-1", web+":1.2.0@"+d("1"))
	call(admin, "POST", "/api/update-bot/proposals/"+back.ID+"/apply", nil, 200)
	bot.Now = func() time.Time { return time.Now().Add(20 * time.Minute) }
	bot.Tick(ctx)
	if back = proposal(back.ID); back.State != updatebot.Applied {
		t.Fatalf("the revert %s %s", back.State, back.Message)
	}
	bot.Now = nil
	// What failed is not proposed again; the next version is, and a person's
	// commit on its branch is never written over.
	repo = save(repo, func(p *updatebot.Policy) { p.Auto = false })
	if out := scan(repo.ID); !strings.Contains(out, "not proposed again") || len(proposals(repo.ID, "open")) != 0 {
		t.Fatalf("proposed a failed version again:\n%s", out)
	}
	registry.Push("team/web", "1.6.0", d("5"))
	scan(repo.ID)
	p = only(repo.ID)
	theirs := git.Commit(p.Branch, map[string]string{"notes.txt": "mine"})
	registry.Push("team/web", "1.7.0", d("6"))
	scan(repo.ID)
	if p = only(repo.ID); !p.Edited || git.Head(p.Branch) != theirs {
		t.Fatalf("wrote over a person's commit: %+v", p)
	}
	call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 409)
	git.Set(func() { git.Requests[len(git.Requests)-1].State = "closed" })
	due()
	bot.Tick(ctx)
	if p = proposal(p.ID); p.State != updatebot.Closed {
		t.Fatalf("closed at the provider, but %s", p.State)
	}

	// --- A saved Stack ------------------------------------------------------
	call(admin, "PUT", "/api/update-bot/rules", map[string]any{"rules": []map[string]any{{"image": registry.Host + "/team/web", "allow": `1\.[24]\.0`, "enabled": true}}}, 200)
	saved := source("stack", stack, updatebot.DefaultPolicy(), 200)
	scan(saved.ID)
	p = only(saved.ID)
	if p.Updates[0].To != web+":1.4.0" || p.Branch != "" {
		t.Fatalf("stack proposal %+v", p)
	}
	if engine.image("shop-web-1") != web+":1.2.0" {
		t.Fatal("a proposal changed the Stack")
	}
	definition := func() string {
		f, err := bot.Stack(ctx, stack)
		if err != nil {
			t.Fatal(err)
		}
		return f.Definition
	}
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 202))); state != "succeeded" {
		t.Fatalf("apply %s:\n%s", state, out)
	}
	if p = proposal(p.ID); p.State != updatebot.Applied || engine.image("shop-web-1") != web+":1.4.0" || !strings.Contains(definition(), "/team/web:1.4.0 # the shop") {
		t.Fatalf("applied %+v runs %s:\n%s", p, engine.image("shop-web-1"), definition())
	}
	// Rolled back by hand.
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/rollback", nil, 202))); state != "succeeded" {
		t.Fatalf("rollback %s:\n%s", state, out)
	}
	if p = proposal(p.ID); p.State != updatebot.RolledBack || engine.image("shop-web-1") != web+":1.2.0" || !strings.Contains(definition(), "/team/web:1.2.0 # the shop") || !slices.Contains(engine.tagged, web+":1.2.0") {
		t.Fatalf("rolled back %+v runs %s", p, engine.image("shop-web-1"))
	}
	// An unhealthy version rolls back by itself.
	call(admin, "PUT", "/api/update-bot/rules", map[string]any{"rules": []map[string]any{{"image": registry.Host + "/team/web", "allow": `1\.[26]\.0`, "enabled": true}}}, 200)
	engine.spoil(web + ":1.6.0")
	scan(saved.ID)
	p = only(saved.ID)
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 202))); state != "failed" || !strings.Contains(out, "unhealthy") {
		t.Fatalf("unhealthy apply %s:\n%s", state, out)
	}
	if p = proposal(p.ID); p.State != updatebot.RolledBack || engine.image("shop-web-1") != web+":1.2.0" || !strings.Contains(definition(), "/team/web:1.2.0") {
		t.Fatalf("automatic rollback %+v runs %s", p, engine.image("shop-web-1"))
	}
	// The backup gate can be required of a source.
	registry.Push("team/web", "1.8.0", d("7"))
	call(admin, "PUT", "/api/update-bot/rules", map[string]any{"rules": []map[string]any{{"image": registry.Host + "/team/web", "allow": `1\.[28]\.0`, "enabled": true}}}, 200)
	gate := bot.BackupGate
	bot.BackupGate = func(context.Context, string, string, string) (bool, bool, string, error) {
		return false, false, "No backup in the last day", nil
	}
	saved = save(saved, func(p *updatebot.Policy) { p.RequireBackup = true })
	scan(saved.ID)
	p = only(saved.ID)
	if b := call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 409); !strings.Contains(string(b), "No backup in the last day") {
		t.Fatal(string(b))
	}
	bot.BackupGate = gate
	// A Stack of a tenant is its tenant's to update.
	var tenantID int64
	if err := db.QueryRow(ctx, `INSERT INTO tenants(slug,name) VALUES('alpha','Alpha') RETURNING id`).Scan(&tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `UPDATE stacks SET tenant_id=$1 WHERE id::text=$2`, tenantID, stack); err != nil {
		t.Fatal(err)
	}
	if f, err := bot.Stack(ctx, stack); err != nil || f.Definition != "" || !strings.Contains(f.Refusal, "tenant") {
		t.Fatalf("a tenant's Stack was read: %+v %v", f, err)
	}
	if state, _ := wait(idOf(call(admin, "POST", "/api/update-bot/sources/"+saved.ID+"/scan", nil, 202))); state != "failed" {
		t.Fatal("scanned a tenant's Stack")
	}

	// --- A Server's containers ------------------------------------------------
	server := source("server", env, updatebot.DefaultPolicy(), 200)
	scan(server.ID)
	p = only(server.ID)
	if p.Updates[0].Path != "proxy" || p.Updates[0].To != web+":1.8.0" {
		t.Fatalf("server proposal %+v", p)
	}
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/apply", nil, 202))); state != "succeeded" {
		t.Fatalf("container apply %s:\n%s", state, out)
	}
	engine.mu.Lock()
	removed := strings.Join(engine.removed, " ")
	engine.mu.Unlock()
	if engine.image("proxy") != web+":1.8.0" || !strings.Contains(removed, "wmi-backup-") {
		t.Fatalf("proxy runs %s, removed %s", engine.image("proxy"), removed)
	}
	// A registry that is down leaves proposals alone.
	registry.Push("team/web", "1.9.0", d("8"))
	call(admin, "PUT", "/api/update-bot/rules", map[string]any{"rules": []any{}}, 200)
	scan(server.ID)
	p = only(server.ID)
	tags := bot.Tags
	bot.Tags = func(context.Context, string, string) ([]string, error) {
		return nil, errors.New("registry unavailable")
	}
	scan(server.ID)
	bot.Tags = tags
	if again := only(server.ID); again.ID != p.ID || again.State != updatebot.Open {
		t.Fatalf("a failed lookup changed %+v", again)
	}
	// Closed ones are not proposed again; ignored images are not proposed.
	call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/close", nil, 200)
	scan(server.ID)
	if n := len(proposals(server.ID, "open")); n != 0 {
		t.Fatalf("%d proposals after closing", n)
	}
	call(admin, "POST", "/api/update-bot/ignores", map[string]any{"image": registry.Host + "/team/web", "days": 30}, 400)
	ignore := idOf(call(admin, "POST", "/api/update-bot/ignores", map[string]any{"image": registry.Host + "/team/web", "reason": "Waits for the vendor", "days": 30}, 200))
	scan(server.ID)
	var found []updatebot.Image
	read("/api/update-bot/images?source="+server.ID, &found)
	if len(found) != 1 || found[0].State != updatebot.Ignored || found[0].Message != "Waits for the vendor" {
		t.Fatalf("images %+v", found)
	}
	call(admin, "DELETE", "/api/update-bot/ignores/"+ignore, nil, 200)

	var o updatebot.Overview
	read("/api/update-bot", &o)
	if o.Sources != 3 || o.HoursToUpdate == nil || o.Applied < 1 || o.Failed != 1 {
		t.Fatalf("overview %+v", o)
	}

	// Credentials: nowhere in what the bot wrote, sent or answered.
	dump := strings.Builder{}
	rows, err := db.Query(ctx, `SELECT to_jsonb(p)::text FROM updatebot_proposals p UNION ALL SELECT to_jsonb(v)::text FROM updatebot_events v UNION ALL SELECT to_jsonb(s)::text FROM updatebot_sources s
 UNION ALL SELECT to_jsonb(i)::text FROM updatebot_images i UNION ALL SELECT to_jsonb(a)::text FROM audit a UNION ALL SELECT to_jsonb(l)::text FROM alerts l UNION ALL SELECT to_jsonb(j)::text FROM jobs j WHERE j.kind LIKE 'updatebot.%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		dump.WriteString(line + "\n")
	}
	rows.Close()
	git.Set(func() { dump.WriteString(strings.Join(git.Bodies, "\n")) })
	dump.WriteString(git.Log("main") + strings.Join(registry.Paths, "\n"))
	for _, secret := range []string{supplytest.Token, supplytest.RegistrySecret} {
		if strings.Contains(dump.String(), secret) {
			t.Fatal("a credential left its store")
		}
	}
	if !strings.Contains(dump.String(), "update-bot.apply") || !strings.Contains(dump.String(), "update_proposal") {
		t.Fatal("the audit log or the alert is missing")
	}
	call(admin, "DELETE", "/api/update-bot/sources/"+server.ID, nil, 200)
}
