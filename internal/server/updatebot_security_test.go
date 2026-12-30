package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/updatebot"
	"wemanageit/internal/platform"
	"wemanageit/internal/supplytest"
	"wemanageit/internal/tenancy"
)

// TestUpdateBotClosedToTenants: update proposals work with the platform's
// accounts and engines, so none of their routes opens inside a tenant.
// (TestTenancyIdentity asks them as a tenant's owner.)
func TestUpdateBotClosedToTenants(t *testing.T) {
	for _, r := range tenancy.OpenRoutes() {
		if strings.Contains(r, "/api/update-bot") {
			t.Errorf("%s is open inside tenants", r)
		}
	}
}

// TestUpdateBotSecurity tries what an update proposal must withstand, with
// simulated Git and registry servers: a request pointed elsewhere, content
// swapped behind a tag, rules, ignored images, windows and freezes that
// change before it is applied, a provider that asks to be left alone, a
// rollback over a later change, claims Core forgot, the audit of what the
// bot does by itself, and targets of tenants.
func TestUpdateBotSecurity(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	d := supplytest.Digest
	registry := supplytest.NewRegistry(t)
	registry.Push("team/web", "1.2.0", d("1"))
	registry.Push("team/web", "1.4.0", d("2"))
	web := registry.Host + "/team/web"
	compose := func(tag string) string { return "services:\n  web:\n    image: " + web + ":" + tag + "\n" }
	git := supplytest.NewGit(t, map[string]string{"shop/compose.yaml": compose("1.2.0")})
	git.Pipeline = "success"
	engine := newBotEngine(t)
	engine.containers["shop-web-1"] = &botContainer{web + ":1.2.0", "shop", "web"}
	engine.containers["proxy"] = &botContainer{image: web + ":1.2.0"}
	// A tenant's container on a Server that tenants share.
	engine.containers["t7-shop"] = &botContainer{image: web + ":1.2.0"}

	core := newInstance(t, ctx, raw, "", "updatebotsec", 45)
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
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "owner", "password": "owner-password", "setupToken": "setup"}, 200)
	read := func(path string, v any) {
		t.Helper()
		if err := json.Unmarshal(call(admin, "GET", path, nil, 200), v); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			read("/api/jobs/"+job, &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("the execution did not finish")
		return "", ""
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	number := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Scans run when a test asks, not when the clock says so.
	quiet := func() { exec(`UPDATE updatebot_sources SET next_scan=now()+interval '1 day'`) }
	scan := func(source string) {
		t.Helper()
		if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/sources/"+source+"/scan", nil, 202))); state != "succeeded" {
			t.Fatalf("scan %s:\n%s", state, out)
		}
		quiet()
	}
	tick := func() {
		t.Helper()
		exec(`UPDATE updatebot_proposals SET refresh_at=NULL,auto_at=NULL`)
		bot.Tick(ctx)
	}
	open := func(source string) []updatebot.Proposal {
		t.Helper()
		var list []updatebot.Proposal
		read("/api/update-bot/proposals?state=open&source="+source, &list)
		return list
	}
	only := func(source string) updatebot.Proposal {
		t.Helper()
		list := open(source)
		if len(list) != 1 {
			t.Fatalf("%d open proposals: %+v", len(list), list)
		}
		return list[0]
	}
	proposal := func(id string) (p updatebot.Proposal) {
		t.Helper()
		read("/api/update-bot/proposals/"+id, &p)
		return p
	}
	apply := func(id string, want int) string {
		t.Helper()
		return string(call(admin, "POST", "/api/update-bot/proposals/"+id+"/apply", nil, want))
	}
	health := func(seconds int) {
		t.Helper()
		var u struct{ Settings struct{ Version int } }
		read("/api/image-updates", &u)
		call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": false, "intervalMinutes": 1440, "healthSeconds": seconds, "version": u.Settings.Version}, 200)
	}
	health(1)
	environment := func(name string) string {
		return idOf(call(admin, "POST", "/api/environments", map[string]any{"name": name, "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": engine.ca, "certificate": engine.ca, "key": engine.key}}, 200))
	}
	env := environment("production")
	call(admin, "POST", "/api/registries", map[string]any{"name": "Fixture", "provider": "custom", "address": registry.Host, "username": supplytest.RegistryUser, "secret": supplytest.RegistrySecret, "ca": registry.CA}, 200)
	account := idOf(call(admin, "POST", "/api/git/accounts", map[string]any{"name": "fixture", "address": strings.TrimSuffix(git.URL, "/team/infra.git"), "username": supplytest.Username, "token": supplytest.Token, "ca": git.CA}, 200))
	repository := func(name string) string {
		return idOf(call(admin, "POST", "/api/git/repositories", map[string]any{"name": name, "url": git.URL, "provider": "gitlab", "accountId": account, "branch": "main", "composePath": "shop/compose.yaml"}, 200))
	}
	infra := repository("infra")
	stack := idOf(call(admin, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "shop", "definition": compose("1.2.0")}, 200))
	auto := updatebot.DefaultPolicy()
	auto.Auto, auto.AutoReach = true, "minor"
	add := func(kind, target string, p updatebot.Policy, want int) (updatebot.Source, string) {
		t.Helper()
		var s updatebot.Source
		b := call(admin, "POST", "/api/update-bot/sources", map[string]any{"name": kind, "kind": kind, "targetId": target, "enabled": true, "intervalMinutes": 1440, "policy": p}, want)
		_ = json.Unmarshal(b, &s)
		quiet()
		return s, string(b)
	}
	rules := func(list ...map[string]any) {
		t.Helper()
		if list == nil {
			list = []map[string]any{}
		}
		call(admin, "PUT", "/api/update-bot/rules", map[string]any{"rules": list}, 200)
	}
	audited := func(action, outcome string) int {
		t.Helper()
		return number(`SELECT count(*) FROM audit WHERE actor='update-bot' AND action=$1 AND outcome=$2 AND details->'policy' IS NOT NULL AND details->>'allowedBy'='owner' AND details->>'source'<>''`, action, outcome)
	}

	// --- A request pointed elsewhere ----------------------------------------
	repo, _ := add("repository", infra, auto, 200)
	git.Commit("production", map[string]string{"other.txt": "x"})
	scan(repo.ID)
	p := only(repo.ID)
	if p.Updates[0].Digest != d("2") || p.Updates[0].To != web+":1.4.0" || audited("update-bot.push", "success") != 1 {
		t.Fatalf("proposal %+v", p)
	}
	retarget := func(number int, base string) { git.Set(func() { git.Requests[number-1].Base = base }) }
	retarget(1, "production")
	production := git.Head("production")
	apply(p.ID, 409)
	tick()
	if p = proposal(p.ID); p.State != updatebot.Open || !strings.Contains(p.Tampered, "production") || git.Head("production") != production {
		t.Fatalf("a retargeted request %+v", p)
	}
	if number(`SELECT count(*) FROM alerts WHERE resource_id=$1 AND title LIKE '%was changed%'`, p.ID) == 0 || audited("update-bot.request.changed", "refused") != 1 {
		t.Fatal("nobody was told about the changed request")
	}
	// Pointing it back does not make it the bot's again.
	retarget(1, "main")
	tick()
	apply(p.ID, 409)
	if proposal(p.ID).Tampered == "" || strings.Contains(git.File("main", "shop/compose.yaml"), "1.4.0") {
		t.Fatal("a changed request was merged after all")
	}
	git.Set(func() { git.Requests[0].State = "closed" })
	tick()

	// --- Other content behind the tag -----------------------------------------
	registry.Push("team/web", "1.5.0", d("3"))
	scan(repo.ID)
	p = only(repo.ID)
	registry.Push("team/web", "1.5.0", d("9"))
	tick()
	if got := proposal(p.ID); got.State != updatebot.Open || !strings.Contains(got.Message, "other content") {
		t.Fatalf("merged swapped content: %+v", got)
	}
	apply(p.ID, 409)
	// The file says the same again, so within one second the commit would
	// be the same one.
	time.Sleep(1100 * time.Millisecond)
	scan(repo.ID)
	if got := only(repo.ID); got.ID != p.ID || got.Updates[0].Digest != d("9") || got.Commit == p.Commit {
		t.Fatalf("not proposed again: %+v", got)
	}

	// --- Rules, ignored images and freezes since -------------------------------
	rules(map[string]any{"image": web, "reach": "none", "enabled": true})
	if number(`SELECT count(*) FROM updatebot_sources WHERE next_scan<=now()`) != 1 {
		t.Fatal("a changed rule does not scan again")
	}
	quiet()
	tick()
	if got := proposal(p.ID); got.State != updatebot.Open || !strings.Contains(got.Message, "left as it is") {
		t.Fatalf("applied against a rule: %+v", got)
	}
	rules()
	quiet()
	ignore := idOf(call(admin, "POST", "/api/update-bot/ignores", map[string]any{"image": web, "reason": "Waits for the vendor"}, 200))
	if number(`SELECT count(*) FROM updatebot_sources WHERE next_scan<=now()`) != 1 {
		t.Fatal("an ignored image does not scan again")
	}
	quiet()
	tick()
	if got := proposal(p.ID); got.State != updatebot.Open || !strings.Contains(got.Message, "Waits for the vendor") {
		t.Fatalf("applied an ignored image: %+v", got)
	}
	call(admin, "DELETE", "/api/update-bot/ignores/"+ignore, nil, 200)
	quiet()

	// --- A provider that asks to be left alone ----------------------------------
	git.Set(func() { git.Limit, git.Asked = 2, 0 })
	tick()
	bot.Tick(ctx)
	bot.Tick(ctx)
	git.Set(func() {
		if git.Asked != 1 {
			t.Errorf("asked a provider that is over its limit %d times", git.Asked)
		}
		git.Limit = 0
	})
	if n := number(`SELECT count(*) FROM updatebot_proposals WHERE id::text=$1 AND refresh_failures>0 AND refresh_at>now()`, p.ID); n != 1 {
		t.Fatal("a failed read is not put off")
	}
	time.Sleep(2500 * time.Millisecond)

	// --- Applied by itself, and audited ------------------------------------------
	tick()
	if p = proposal(p.ID); p.State != updatebot.Applied || !p.Automatic || !strings.Contains(git.File("main", "shop/compose.yaml"), "1.5.0") {
		t.Fatalf("not merged: %+v", p)
	}
	if audited("update-bot.merge.automatic", "success") != 1 || number(`SELECT count(*) FROM audit WHERE action='update-bot.push' AND details->>'commit'=$1`, p.Commit) != 1 {
		t.Fatal("what the bot did by itself is not in the audit log")
	}
	if number(`SELECT count(*) FROM change_events WHERE resource=$1 AND origin='automation' AND decision='allowed'`, "update-proposal:"+p.ID) != 1 {
		t.Fatal("the merge is not in the change ledger")
	}

	// --- Claims Core forgot --------------------------------------------------------
	registry.Push("team/web", "1.6.0", d("4"))
	scan(repo.ID)
	p = only(repo.ID)
	claim := func(id string, ago string) {
		exec(`UPDATE updatebot_proposals SET state='applying',job_id=NULL,updated_at=now()-$2::interval WHERE id::text=$1`, id, ago)
	}
	exec(`UPDATE updatebot_sources SET policy=jsonb_set(policy,'{auto}','false')`)
	claim(p.ID, "1 minute")
	bot.Tick(ctx)
	if got := proposal(p.ID); got.State != updatebot.Applying {
		t.Fatalf("a claim of a minute ago was taken: %+v", got)
	}
	claim(p.ID, "10 minutes")
	bot.Tick(ctx)
	if got := proposal(p.ID); got.State != updatebot.Open || !strings.Contains(got.Message, "interrupted") {
		t.Fatalf("a forgotten claim stays: %+v", got)
	}
	claim(p.ID, "10 minutes")
	git.MergeByHand(p.Number)
	bot.Tick(ctx)
	if got := proposal(p.ID); got.State != updatebot.Applied {
		t.Fatalf("a merge Core forgot: %+v", got)
	}

	// --- A Stack: the reviewed content, freezes and rollbacks --------------------------
	saved, _ := add("stack", stack, updatebot.DefaultPolicy(), 200)
	scan(saved.ID)
	p = only(saved.ID)
	now := time.Now().UTC()
	freeze := idOf(call(admin, "POST", "/api/changes/freezes", map[string]any{"title": "Quarter close", "mode": "block", "scope": map[string]any{"everything": true}, "override": map[string]any{"allowed": true, "maxMinutes": 60},
		"schedule": map[string]any{"strategy": "single", "active": true, "starts": now.Add(-time.Hour), "ends": now.Add(time.Hour)}}, 201))
	if b := apply(p.ID, 423); !strings.Contains(b, "Quarter close") || !strings.Contains(b, `"canOverride"`) {
		t.Fatalf("a manual update during a freeze: %s", b)
	}
	if proposal(p.ID).State != updatebot.Open {
		t.Fatal("a refused update stays claimed")
	}
	call(admin, "POST", "/api/changes/overrides", map[string]any{"freezeIds": []string{freeze}, "reason": "Security fix", "minutes": 30, "scope": map[string]any{"everything": true}}, 201)
	registry.Push("team/web", "1.6.0", d("8")) // Swapped after the review.
	if state, out := wait(idOf([]byte(apply(p.ID, 202)))); state != "succeeded" {
		t.Fatalf("apply %s:\n%s", state, out)
	}
	engine.mu.Lock()
	pulled := slices.Clone(engine.pulled)
	engine.mu.Unlock()
	if !slices.Equal(pulled, []string{web + "@" + d("4")}) || engine.image("shop-web-1") != web+":1.6.0" {
		t.Fatalf("pulled %v, runs %s", pulled, engine.image("shop-web-1"))
	}
	if number(`SELECT count(*) FROM change_events WHERE kind='updatebot.apply' AND decision='overridden' AND override_id IS NOT NULL`) != 1 {
		t.Fatal("the override is not recorded with the update")
	}
	call(admin, "POST", "/api/changes/freezes/"+freeze+"/archive", nil, 200)
	engine.run("shop-web-1", web+":1.9.9")
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/rollback", nil, 202))); state != "failed" || !strings.Contains(out, "does not run") {
		t.Fatalf("rolled back over a later change: %s\n%s", state, out)
	}
	if engine.image("shop-web-1") != web+":1.9.9" || proposal(p.ID).State != updatebot.Applied {
		t.Fatal("a refused rollback changed something")
	}

	// --- A Server: no health check, windows, tenants' containers ---------------------
	server, _ := add("server", env, auto, 200)
	health(0)
	scan(server.ID)
	p = only(server.ID) // Not the tenant's container.
	if p.Updates[0].Path != "proxy" {
		t.Fatalf("server proposal %+v", p)
	}
	tick()
	if got := proposal(p.ID); got.State != updatebot.Open || !strings.Contains(got.Message, "health check is off") {
		t.Fatalf("applied by itself without a health check: %+v", got)
	}
	health(1)
	// What allowed it is asked again when its turn comes.
	exec(`UPDATE updatebot_proposals SET state='applying',automatic=true WHERE id::text=$1`, p.ID)
	exec(`UPDATE updatebot_sources SET policy=jsonb_set(policy,'{applyWindow}',$2) WHERE id::text=$1`, server.ID,
		`{"days":[`+string(rune('0'+int(now.AddDate(0, 0, 3).Weekday())))+`],"start":"00:00","end":"00:00","timezone":"UTC"}`)
	owner := platform.User{Username: "owner", Role: "admin"}
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='owner'`).Scan(&owner.ID); err != nil {
		t.Fatal(err)
	}
	late, err := core.app.Jobs.Enqueue(ctx, owner, "updatebot.apply", "test:late", "late", map[string]any{"proposalId": p.ID, "environmentId": env, "actor": "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if state, out := wait(late.ID); state != "failed" || !strings.Contains(out, "Waits for the time") || proposal(p.ID).State != updatebot.Open || engine.image("proxy") != web+":1.2.0" {
		t.Fatalf("applied outside its window: %s\n%s", state, out)
	}
	exec(`UPDATE updatebot_sources SET policy=jsonb_set(policy,'{applyWindow,days}','[]') WHERE id::text=$1`, server.ID)
	tick()
	// The audit entry follows the state, so wait for both.
	for deadline := time.Now().Add(2 * time.Minute); (proposal(p.ID).State == updatebot.Applying || audited("update-bot.apply.automatic", "success") == 0) && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
	}
	if got := proposal(p.ID); got.State != updatebot.Applied || engine.image("proxy") != web+":1.6.0" || engine.image("t7-shop") != web+":1.2.0" || audited("update-bot.apply.automatic", "success") != 1 {
		t.Fatalf("the container's update: %+v", got)
	}
	engine.run("proxy", web+":1.9.9")
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/proposals/"+p.ID+"/rollback", nil, 202))); state != "failed" || !strings.Contains(out, "does not run") || engine.image("proxy") != web+":1.9.9" {
		t.Fatalf("rolled a later container back: %s\n%s", state, out)
	}

	// --- Targets of tenants -------------------------------------------------------------
	var alpha int64
	if err := db.QueryRow(ctx, `INSERT INTO tenants(slug,name) VALUES('alpha','Alpha') RETURNING id`).Scan(&alpha); err != nil {
		t.Fatal(err)
	}
	theirServer, theirRepository := environment("theirs"), repository("theirs")
	exec(`UPDATE environments SET tenant_id=$1 WHERE id::text=$2`, alpha, theirServer)
	exec(`UPDATE git_repositories SET tenant_id=$1 WHERE id::text=$2`, alpha, theirRepository)
	for kind, id := range map[string]string{"server": theirServer, "repository": theirRepository} {
		if _, b := add(kind, id, updatebot.DefaultPolicy(), 400); !strings.Contains(b, "belongs to a tenant") {
			t.Errorf("a tenant's %s was taken as a source: %s", kind, b)
		}
	}
	// One that became a tenant's later is left alone from then on.
	exec(`UPDATE git_repositories SET tenant_id=$1 WHERE id::text=$2`, alpha, infra)
	if state, out := wait(idOf(call(admin, "POST", "/api/update-bot/sources/"+repo.ID+"/scan", nil, 202))); state != "failed" || !strings.Contains(out, "belongs to a tenant") {
		t.Fatalf("scanned a tenant's repository: %s\n%s", state, out)
	}
}
