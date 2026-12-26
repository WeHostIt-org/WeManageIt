package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// fakeHosts keeps what the agents of some Servers would have in memory,
// and holds every delivery to the agent's own rules. Core also delivers by
// itself, after a change and on its timer, so a test reads and changes the
// fields through the methods, which take mu.
type fakeHosts struct {
	mu      sync.Mutex
	folders map[string]map[string][]agentprotocol.SecretFile // server, folder
	offline map[string]bool
	syncs   int
	last    agentprotocol.SecretFiles // Without files: what was said last.
	told    []string
}

func (h *fakeHosts) deliver(_ context.Context, server, action string, in agentprotocol.SecretFiles) (out agentprotocol.SecretFilesState, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.offline[server] {
		return out, errors.New("Server is offline or revoked")
	}
	if h.folders[server] == nil {
		h.folders[server] = map[string][]agentprotocol.SecretFile{}
	}
	if action != "remove" {
		h.last = agentprotocol.SecretFiles{KeepHours: in.KeepHours, DropOnStop: in.DropOnStop, Drop: in.Drop, Ends: in.Ends}
	}
	switch action {
	case "sync":
		if err = in.Check(); err != nil {
			return out, err
		}
		h.syncs++
		h.folders[server][in.Name] = in.Files
	case "remove":
		delete(h.folders[server], in.Name)
	}
	out.Dir = "/run/wemanageit-files"
	for name, files := range h.folders[server] {
		out.Folders = append(out.Folders, agentprotocol.SecretFolder{Name: name, Digest: agentprotocol.Digest(files)})
	}
	return out, nil
}

func (h *fakeHosts) read(server, folder, path string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, f := range h.folders[server][folder] {
		if f.Path == path {
			return string(f.Content)
		}
	}
	return "(none)"
}

// lastSaid is what a Server was told last, without files.
func (h *fakeHosts) lastSaid() agentprotocol.SecretFiles {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

// counts are the folders delivered so far and the containers told.
func (h *fakeHosts) counts() (syncs, told int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.syncs, len(h.told)
}

// kept is how many folders the servers have together.
func (h *fakeHosts) kept(servers ...string) (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range servers {
		n += len(h.folders[id])
	}
	return n
}

func (h *fakeHosts) setOffline(server string, offline bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.offline[server] = offline
}

type filesTest struct {
	*secretsFixture
	hosts *fakeHosts
}

func newFilesTest(t *testing.T, name string) *filesTest {
	hosts := &fakeHosts{folders: map[string]map[string][]agentprotocol.SecretFile{}, offline: map[string]bool{}}
	return &filesTest{newSecretsFixture(t, name, func(app *App) {
		app.Secrets.Deliver = hosts.deliver
		app.Secrets.Reload = func(_ context.Context, _ string, x secrets.FileReload) error {
			hosts.mu.Lock()
			defer hosts.mu.Unlock()
			hosts.told = append(hosts.told, x.Container+" "+x.Signal)
			return nil
		}
	}), hosts}
}

func (f *filesTest) tree(method, path string, in map[string]any, want int) (out secrets.TreeDetail) {
	f.t.Helper()
	body := f.call(f.admin, method, "/api/config-trees"+path, in, want)
	f.clean(method+" "+path, body)
	if want < 300 {
		f.decode(body, &out)
	}
	return out
}

func (f *filesTest) sync() map[string]secrets.FileAssignment {
	f.t.Helper()
	body := f.call(f.admin, "POST", "/api/config-deliveries/sync", map[string]any{}, 200)
	f.clean("sync", body)
	var list []secrets.FileAssignment
	f.decode(body, &list)
	out := map[string]secrets.FileAssignment{}
	for _, a := range list {
		if a.EndedAt == nil {
			out[a.Folder] = a
		}
	}
	return out
}

func (f *filesTest) assign(in map[string]any, want int) (out secrets.FileAssignment) {
	f.t.Helper()
	in["reason"] = "The shop needs it"
	body := f.call(f.admin, "POST", "/api/config-assignments", in, want)
	if want < 300 {
		f.decode(body, &out)
	}
	return out
}

func text(path, content string) map[string]any {
	return map[string]any{"path": path, "mode": "0440", "content": content}
}

// TestSecretsConfigFiles: a tree takes its parent's files over, templates
// are filled in at delivery only, a missing reference writes nothing, and a
// Server that is no longer assigned loses the files.
func TestSecretsConfigFiles(t *testing.T) {
	f := newFilesTest(t, "secretsfiles")
	const value, key = "Vq7dTz4m$1Rk9wXc2pLh6s", "tR5nCb8yKe3uZg6x"
	f.secret("APP_DB_PASSWORD", value)
	f.planted = append(f.planted, key)
	app := f.tree("POST", "", map[string]any{"name": "app", "values": map[string]string{"HOST": "db.example.com", "DSN": "postgres://app:${secret:APP_DB_PASSWORD}@db.example.com/app"},
		"files": []any{text("app.conf", "host=${value:HOST}\npassword=${secret:APP_DB_PASSWORD}\nkeep=$${secret:LITERAL} ${OTHER}\n"), text("old.conf", "old"), text("dsn", "${value:DSN}")}}, 201)
	prod := f.tree("POST", "", map[string]any{"name": "prod", "parentId": app.ID, "values": map[string]string{"HOST": "db.prod.example.com"},
		"files": []any{map[string]any{"path": "old.conf", "hidden": true}, map[string]any{"path": "tls/key.pem", "sensitive": true, "content": key}}}, 201)
	if prod.Path != "app/prod" || len(prod.Effective) != 3 || prod.Inherited["HOST"] != "db.example.com" || prod.Problem != "" {
		t.Fatalf("%+v", prod)
	}
	for _, x := range prod.Effective {
		if x.Path == "tls/key.pem" && (x.Content != "" || !x.Sensitive) || x.Path == "app.conf" && x.From != "app" {
			t.Fatalf("%+v", x)
		}
	}
	// What can never be delivered is refused when it is saved.
	for name, file := range map[string]map[string]any{
		"traversal": text("a/../../b", "x"), "absolute": text("/etc/passwd", "x"), "secret in the open": text("k", "aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYzzzzzzKEY0"),
		"open brace": text("k", "${secret:X"), "bad name": text("k", "${secret:a b}"), "mode": {"path": "k", "mode": "4755", "content": "x"}, "large": text("k", strings.Repeat("x", 129<<10)),
	} {
		t.Log(name)
		f.tree("POST", "", map[string]any{"name": "bad", "files": []any{file}}, 400)
	}
	f.assign(map[string]any{"treeId": prod.ID, "folder": "../up", "targetKind": "server", "targetRef": f.env}, 400)
	f.assign(map[string]any{"treeId": prod.ID, "folder": "shop", "targetKind": "server", "targetRef": platform.ID()}, 400)
	f.assign(map[string]any{"treeId": prod.ID, "folder": "shop", "targetKind": "server", "targetRef": f.env, "uid": 1000, "gid": 1000,
		"reload": []any{map[string]any{"container": "web", "signal": "HUP"}}}, 201)
	f.assign(map[string]any{"treeId": app.ID, "folder": "shop", "targetKind": "server", "targetRef": f.env}, 409)
	a := f.sync()["shop"]
	if len(a.Deliveries) != 1 || a.Deliveries[0].State != "delivered" || a.Deliveries[0].Path != "/run/wemanageit-files/shop" || !strings.Contains(a.Deliveries[0].Versions, "app/prod 1") {
		t.Fatalf("%+v", a)
	}
	if got := f.hosts.read(f.env, "shop", "app.conf"); got != "host=db.prod.example.com\npassword="+value+"\nkeep=${secret:LITERAL} ${OTHER}\n" {
		t.Fatalf("%d bytes are not what was expected", len(got))
	}
	if f.hosts.read(f.env, "shop", "dsn") != "postgres://app:"+value+"@db.example.com/app" || f.hosts.read(f.env, "shop", "tls/key.pem") != key || f.hosts.read(f.env, "shop", "old.conf") != "(none)" {
		t.Fatal("inheritance, override or hiding is wrong")
	}
	before, _ := f.hosts.counts()
	f.sync()
	if syncs, told := f.hosts.counts(); syncs != before || told != 1 {
		t.Fatalf("unchanged files were delivered again, or web was told %d times", told)
	}
	// A reference that cannot be resolved changes nothing on the Server.
	app = f.tree("PUT", "/"+app.ID, map[string]any{"name": "app", "version": app.Version, "values": app.Values, "note": "A new one",
		"files": []any{text("app.conf", "password=${secret:NOT_THERE}"), text("dsn", "changed")}}, 200)
	if app.Problem != "The secret NOT_THERE does not exist" {
		t.Fatal(app.Problem)
	}
	if d := f.sync()["shop"].Deliveries[0]; d.State != "failed" || !strings.Contains(d.Message, "NOT_THERE") || f.hosts.read(f.env, "shop", "dsn") == "changed" {
		t.Fatalf("%+v", d)
	}
	f.tree("PUT", "/"+app.ID, map[string]any{"name": "app", "version": 1, "files": []any{}}, 409)
	// Compare, checkpoint and restore.
	f.tree("POST", "/"+app.ID+"/checkpoints", map[string]any{"name": "Known good", "number": 1}, 201)
	var changes []secrets.TreeChange
	f.decode(f.call(f.admin, "GET", "/api/config-trees/"+app.ID+"/compare?from=1&to=2", nil, 200), &changes)
	if len(changes) != 3 || changes[0].What != "changed" || changes[2].What != "removed" {
		t.Fatalf("%+v", changes)
	}
	app = f.tree("POST", "/"+app.ID+"/restore", map[string]any{"checkpoint": "Known good"}, 200)
	if app.Version != 3 || len(app.Versions) != 3 || len(app.Checkpoints) != 1 {
		t.Fatalf("%+v", app)
	}
	if d := f.sync()["shop"].Deliveries[0]; d.State != "delivered" {
		t.Fatalf("%+v", d)
	}
	// A changed secret reaches the Server; a sensitive file is kept without
	// being read and never compared in the open.
	const next = "Hn8vBs3jWe5yQa7tUk2m"
	f.planted = append(f.planted, next)
	f.exec(`UPDATE stack_values SET value=$1 WHERE name='APP_DB_PASSWORD'`, f.vault.Seal(next))
	prod = f.tree("PUT", "/"+prod.ID, map[string]any{"name": "prod", "version": prod.Version, "values": prod.Values, "files": []any{map[string]any{"path": "tls/key.pem", "sensitive": true, "keep": true, "mode": "0400"}}}, 200)
	f.sync()
	if f.hosts.read(f.env, "shop", "dsn") != "postgres://app:"+next+"@db.example.com/app" || f.hosts.read(f.env, "shop", "tls/key.pem") != key || f.hosts.read(f.env, "shop", "old.conf") != "old" {
		t.Fatal("the change did not arrive")
	}
	f.tree("PUT", "/"+prod.ID, map[string]any{"name": "prod", "version": prod.Version, "files": []any{map[string]any{"path": "tls/key.pem", "keep": true}}}, 400)
	f.tree("PUT", "/"+prod.ID, map[string]any{"name": "prod", "version": prod.Version, "files": []any{map[string]any{"path": "tls/key.pem", "sensitive": true, "content": "other"}}}, 200)
	body := f.call(f.admin, "GET", "/api/config-trees/"+prod.ID+"/compare?from=2&to=3", nil, 200)
	f.clean("compare", body)
	if !strings.Contains(string(body), `"masked":true`) || strings.Contains(string(body), `"other"`) {
		t.Fatal(string(body))
	}
	// The agent knows how long the files may stay.
	// Files that are marked sensitive or hold a secret go with a stopped
	// agent, unless somebody turned that off.
	if x := f.hosts.lastSaid(); x.KeepHours != 24 || x.DropOnStop || len(x.Ends) != 0 || !slices.Contains(x.Drop["shop"], "tls/key.pem") || !slices.Contains(x.Drop["shop"], "dsn") || slices.Contains(x.Drop["shop"], "old.conf") {
		t.Fatalf("%+v", x)
	}
	f.setting("filesDropSensitive", false)
	f.sync()
	if x := f.hosts.lastSaid(); len(x.Drop) != 0 {
		t.Fatalf("%+v", x)
	}
	f.setting("filesDropOnStop", true)
	f.exec(`UPDATE config_assignments SET ends_at=now()+interval '2 hours' WHERE folder='shop'`)
	f.sync()
	if x := f.hosts.lastSaid(); !x.DropOnStop || time.Until(x.Ends["shop"]) < time.Hour {
		t.Fatalf("%+v", x)
	}
	// Drift is put right and shown.
	f.hosts.mu.Lock()
	f.hosts.folders[f.env]["shop"][0].Content = []byte("edited by hand")
	f.hosts.mu.Unlock()
	f.sync()
	f.hosts.mu.Lock()
	f.hosts.folders[f.env]["shop"][0].Content = []byte("edited by hand")
	f.hosts.mu.Unlock()
	if d := f.sync()["shop"].Deliveries[0]; d.DriftAt == nil || d.State != "delivered" || strings.Contains(f.hosts.read(f.env, "shop", "app.conf"), "by hand") {
		t.Fatalf("%+v", d)
	}
	// The usage map knows, so the secret cannot be deleted by mistake.
	if err := f.app.Secrets.Scan(f.ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM secret_usages WHERE kind='config_file' AND server_id::text=$1`, f.env); n == 0 {
		t.Fatal("the usage map does not know the files")
	}
	// Archiving waits for the assignment; ending that takes the files away.
	f.tree("POST", "/"+prod.ID+"/archive", map[string]any{}, 409)
	// Offline: said plainly, and removed at the next contact.
	f.hosts.setOffline(f.env, true)
	if d := f.sync()["shop"].Deliveries[0]; d.State != "offline" {
		t.Fatalf("%+v", d)
	}
	f.call(f.admin, "POST", "/api/config-assignments/"+a.ID+"/end", map[string]any{}, 200)
	f.sync()
	f.hosts.setOffline(f.env, false)
	f.sync()
	if f.hosts.kept(f.env) != 0 {
		t.Fatal("the files are still there")
	}
	f.tree("POST", "/"+prod.ID+"/archive", map[string]any{}, 200)
	if n := f.count(`SELECT count(*) FROM config_versions WHERE tree_id::text=$1`, prod.ID); n != 3 {
		t.Fatal("archiving lost versions")
	}
	// An AI client reads names, not texts and values, unless that was
	// allowed.
	mux := http.NewServeMux()
	f.app.Secrets.Register(mux)
	var u platform.User
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='infra-admin'`).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		t.Fatal(err)
	}
	quiet := f.tree("POST", "", map[string]any{"name": "quiet", "files": []any{text("a.conf", "listen=canary-text")}, "values": map[string]string{"HOST": "canary-value"}}, 201)
	f.tree("PUT", "/"+quiet.ID, map[string]any{"name": "quiet", "version": 1, "files": []any{text("a.conf", "listen=canary-more")}, "values": map[string]string{"HOST": "canary-other"}}, 200)
	reads := func(ai bool) (out string) {
		t.Helper()
		ctx := platform.WithUser(f.ctx, u)
		if ai {
			ctx = platform.WithAIPrincipal(ctx, platform.AIPrincipal{})
		}
		for _, p := range []string{"", "/" + quiet.ID, "/" + quiet.ID + "/compare?from=1&to=2"} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/api/config-trees"+p, nil))
			if w.Code != 200 {
				t.Fatalf("%s: %d", p, w.Code)
			}
			out += w.Body.String()
		}
		return out
	}
	if got := reads(true); strings.Contains(got, "canary") || !strings.Contains(got, "a.conf") || !strings.Contains(got, "HOST") {
		t.Fatal("an AI client reads config files")
	}
	if !strings.Contains(reads(false), "canary-text") {
		t.Fatal("an administrator does not")
	}
	f.call(f.admin, "PUT", "/api/secrets/settings", func() any {
		var s secrets.SettingsView
		f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
		s.AIFiles = true
		return s.Settings
	}(), 400)
	f.exec(`UPDATE settings SET value=jsonb_set(value,'{aiFiles}','true') WHERE key='secrets'`)
	if !strings.Contains(reads(true), "canary-text") {
		t.Fatal("the setting does nothing")
	}
	// Only administrators, in their own right.
	for _, role := range []string{"viewer", "operator"} {
		c := f.user("files-"+role, role)
		for _, x := range [][2]string{{"GET", "/api/config-trees"}, {"POST", "/api/config-trees"}, {"GET", "/api/config-trees/" + app.ID}, {"PUT", "/api/config-trees/" + app.ID}, {"POST", "/api/config-trees/" + app.ID + "/archive"},
			{"POST", "/api/config-trees/" + app.ID + "/checkpoints"}, {"POST", "/api/config-trees/" + app.ID + "/restore"}, {"GET", "/api/config-trees/" + app.ID + "/compare?from=1&to=2"}, {"GET", "/api/config-assignments"},
			{"POST", "/api/config-assignments"}, {"POST", "/api/config-assignments/" + a.ID + "/release"}, {"POST", "/api/config-assignments/" + a.ID + "/end"}, {"POST", "/api/config-deliveries/sync"}} {
			f.call(c, x[0], x[1], map[string]any{}, 403)
		}
	}
	f.sweep()
}

// TestSecretsConfigFilesProduction: a production assignment gets a change
// only when another administrator agreed, a rollback included.
func TestSecretsConfigFilesProduction(t *testing.T) {
	f := newFilesTest(t, "secretsfilesprod")
	tree := f.tree("POST", "", map[string]any{"name": "app", "files": []any{text("a", "one")}}, 201)
	a := f.assign(map[string]any{"treeId": tree.ID, "folder": "app", "targetKind": "server", "targetRef": f.env, "production": true}, 201)
	if d := f.sync()["app"].Deliveries[0]; d.State != "failed" || !strings.Contains(d.Message, "first release") || f.hosts.kept(f.env) != 0 {
		t.Fatalf("%+v", d)
	}
	release := func(version, want int) {
		t.Helper()
		f.call(f.admin, "POST", "/api/config-assignments/"+a.ID+"/release", map[string]any{"reason": "Tested in staging", "versions": map[string]int{tree.ID: version}}, want)
	}
	release(2, 400)
	release(1, 202)
	release(1, 409)
	f.approve(f.admin, "approve", 403)
	f.sync()
	if f.hosts.read(f.env, "app", "a") != "(none)" {
		t.Fatal("delivered before it was approved")
	}
	f.approve(f.other, "approve", 200)
	f.sync()
	if f.hosts.read(f.env, "app", "a") != "one" {
		t.Fatal("not delivered after the approval")
	}
	f.tree("PUT", "/"+tree.ID, map[string]any{"name": "app", "version": 1, "files": []any{text("a", "two")}}, 200)
	if x := f.sync()["app"]; len(x.Unreleased) != 1 || x.Unreleased[0].Released != 1 || x.Unreleased[0].Latest != 2 || f.hosts.read(f.env, "app", "a") != "one" {
		t.Fatalf("%+v", x)
	}
	release(2, 202)
	f.approve(f.other, "reject", 200)
	f.sync()
	if f.hosts.read(f.env, "app", "a") != "one" {
		t.Fatal("delivered although it was refused")
	}
	release(2, 202)
	f.approve(f.other, "approve", 200)
	f.sync()
	// Going back is a release too.
	f.tree("POST", "/"+tree.ID+"/restore", map[string]any{"number": 1}, 200)
	f.sync()
	if f.hosts.read(f.env, "app", "a") != "two" {
		t.Fatal("a restore went around the approval")
	}
	release(3, 202)
	f.approve(f.other, "approve", 200)
	f.sync()
	if f.hosts.read(f.env, "app", "a") != "one" {
		t.Fatal("not rolled back")
	}
	// Turning the second administrator off needs one.
	var s secrets.SettingsView
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	in := map[string]any{}
	raw, _ := json.Marshal(s.Settings)
	_ = json.Unmarshal(raw, &in)
	in["filesApprover"], in["reason"] = false, "One person on call"
	f.call(f.admin, "PUT", "/api/secrets/settings", in, 202)
	release(2, 202)
	f.sweep()
}

// TestSecretsConfigFilesGroup: a limited onboarding key puts new Servers
// into a host group, which gets the files; the tag taken off, a Stack
// removed or the end reached takes them away.
func TestSecretsConfigFilesGroup(t *testing.T) {
	f := newFilesTest(t, "secretsfilesgroup")
	tree := f.tree("POST", "", map[string]any{"name": "app", "files": []any{text("a", "one")}}, 201)
	var k struct{ ID, Key string }
	f.decode(f.call(f.admin, "POST", "/api/agent-keys", map[string]any{"name": "Web servers", "days": 1, "maxUses": 1, "tags": []string{"web"}, "autoApprove": true}, 201), &k)
	enroll := func(name string, want int) (id agentprotocol.Identity) {
		t.Helper()
		csr, _ := newCSRKey(t)
		body := f.call(f.admin, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: k.Key, Name: name, CSR: csr}, want)
		if want < 300 {
			f.decode(body, &id)
		}
		return id
	}
	one := enroll("web-1", 201)
	enroll("web-2", 401) // Used up.
	f.exec(`UPDATE agent_keys SET max_uses=5,expires_at=now()-interval '1 minute'`)
	enroll("web-3", 401) // Too late.
	f.exec(`UPDATE agent_keys SET expires_at=now()+interval '1 hour'`)
	f.assign(map[string]any{"treeId": tree.ID, "folder": "group", "targetKind": "host_group", "targetRef": "web"}, 201)
	f.stack("shop", nil)
	f.assign(map[string]any{"treeId": tree.ID, "folder": "stack", "targetKind": "stack", "targetRef": f.env + "/shop"}, 201)
	f.sync()
	if f.hosts.read(one.ID, "group", "a") != "one" || f.hosts.read(f.env, "group", "a") != "(none)" || f.hosts.read(f.env, "stack", "a") != "one" {
		t.Fatal("the group or the Stack did not get exactly its files")
	}
	// What joins later gets files that are not production at once.
	four := enroll("web-4", 201)
	if f.sync(); f.hosts.read(four.ID, "group", "a") != "one" {
		t.Fatal("a new Server of the group did not get its files")
	}
	f.exec(`UPDATE environments SET tags='{}' WHERE id::text IN ($1,$2)`, one.ID, four.ID)
	f.exec(`DELETE FROM stacks WHERE name='shop'`)
	f.sync()
	if f.hosts.kept(one.ID, four.ID, f.env) != 0 {
		t.Fatal("access ended and the files stayed")
	}
	f.exec(`UPDATE environments SET tags='{web}' WHERE id::text=$1`, one.ID)
	f.sync()
	f.exec(`UPDATE config_assignments SET ends_at=now()-interval '1 minute' WHERE folder='group'`)
	f.sync()
	if f.hosts.kept(one.ID) != 0 {
		t.Fatal("the end was reached and the files stayed")
	}
	// A tenant's Server is out of reach, even with the same tag.
	if n := f.count(`SELECT count(*) FROM config_deliveries`); n != 0 {
		t.Fatal(fmt.Sprint(n, " deliveries are left"))
	}
}

// TestSecretsTargets: a tag put on a Server brings it into a host group,
// and more people can do that than may decide who gets a secret. Production
// files, secrets that need a second administrator and grants wait there.
func TestSecretsTargets(t *testing.T) {
	f := newFilesTest(t, "secretstargets")
	f.exec(`UPDATE environments SET tags='{edge}' WHERE id::text=$1`, f.env)
	server := func(name string) (id string) {
		t.Helper()
		id = platform.ID()
		f.exec(`INSERT INTO environments(id,name,endpoint,tags,kind) VALUES($1,$2,$3,'{}','docker')`, id, name, "agent://"+id)
		return id
	}
	two, three := server("edge-2"), server("edge-3")
	tag := func(id, tags string) {
		t.Helper()
		f.exec(`UPDATE environments SET tags=$2 WHERE id::text=$1`, id, tags)
	}
	approve := func(c *http.Client, kind, id string, want int, targets ...string) {
		t.Helper()
		f.call(c, "POST", "/api/secret-targets", secrets.TargetsInput{Kind: kind, ID: id, Targets: targets, Reason: "A new edge Server"}, want)
	}

	tree := f.tree("POST", "", map[string]any{"name": "app", "files": []any{text("a", "one")}}, 201)
	a := f.assign(map[string]any{"treeId": tree.ID, "folder": "app", "targetKind": "host_group", "targetRef": "edge", "production": true}, 201)
	f.call(f.admin, "POST", "/api/config-assignments/"+a.ID+"/release", map[string]any{"reason": "Tested in staging", "versions": map[string]int{tree.ID: 1}}, 202)
	f.approve(f.other, "approve", 200)
	tag(two, "{Edge}")
	x := f.sync()["app"]
	if f.hosts.read(f.env, "app", "a") != "one" || f.hosts.read(two, "app", "a") != "(none)" || len(x.Pending) != 1 || x.Pending[0].Target != "server:"+two || x.Pending[0].Name != "edge-2" {
		t.Fatalf("a tag alone delivers production files: %+v", x.Pending)
	}
	operator := f.user("tagger", "operator")
	approve(operator, "files", a.ID, 403, "server:"+two)
	approve(f.admin, "files", a.ID, 409, "server:"+three)
	approve(f.admin, "files", platform.ID(), 404, "server:"+two)
	approve(f.admin, "files", a.ID, 202, "server:"+two)
	f.approve(f.admin, "approve", 403)
	if f.sync(); f.hosts.read(two, "app", "a") != "(none)" {
		t.Fatal("delivered before the second administrator agreed")
	}
	f.approve(f.other, "approve", 200)
	if x = f.sync()["app"]; f.hosts.read(two, "app", "a") != "one" || len(x.Pending) != 0 {
		t.Fatalf("not delivered after the approval: %+v", x)
	}
	if f.count(`SELECT count(*) FROM audit WHERE action='secret.target.approve' AND outcome='success' AND details::text LIKE '%edge-2%'`) != 1 {
		t.Fatal("the approval is not audited")
	}
	// What left waits again when it comes back.
	tag(two, "{}")
	if f.sync(); f.hosts.read(two, "app", "a") != "(none)" {
		t.Fatal("the files stayed on a Server that left")
	}
	tag(two, "{edge}")
	if x = f.sync()["app"]; f.hosts.read(two, "app", "a") != "(none)" || len(x.Pending) != 1 {
		t.Fatal("a Server that came back was not asked about")
	}

	// The same for files that are not production, once a secret in them
	// needs a second administrator.
	live := f.production(f.secret("LIVE_TOKEN", "Kt6yHb3qVx9mDs5rJw8n"))
	f.setting("productionApprover", true)
	secret := f.tree("POST", "", map[string]any{"name": "plain", "files": []any{text("a", "two")}}, 201)
	b := f.assign(map[string]any{"treeId": secret.ID, "folder": "plain", "targetKind": "host_group", "targetRef": "edge"}, 201)
	with := map[string]any{"name": "plain", "version": 1, "files": []any{text("a", "${secret:LIVE_TOKEN}")}}
	f.refused(f.admin, "PUT", "/api/config-trees/"+secret.ID, with, 409, "agree to LIVE_TOKEN")
	f.approve(f.other, "approve", 200)
	// It was approved for the Servers there were.
	tag(three, "{edge}")
	f.refused(f.admin, "PUT", "/api/config-trees/"+secret.ID, with, 409, "agree to LIVE_TOKEN")
	tag(three, "{}")
	f.call(f.admin, "PUT", "/api/config-trees/"+secret.ID, with, 200)
	tag(three, "{edge}")
	if x = f.sync()["plain"]; f.hosts.read(two, "plain", "a") != "Kt6yHb3qVx9mDs5rJw8n" || f.hosts.read(three, "plain", "a") != "(none)" || len(x.Pending) != 1 {
		t.Fatalf("a tag alone delivers a secret: %+v", x.Pending)
	}
	approve(f.admin, "files", b.ID, 202, "server:"+three)
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)

	// Grants: the tag or the project does not extend them either.
	f.exec(`UPDATE settings SET value=jsonb_set(value,'{productionApprover}','false') WHERE key='secrets'`)
	bob, bobID := f.user("bob", "operator"), f.id("bob")
	may := func(server string) bool {
		return len(sharedvalues.NotGranted(f.ctx, f.app.Auth.DB, bobID, "bind", []string{"LIVE_TOKEN"}, sharedvalues.Place{Server: server})) == 0
	}
	tag(three, "{}")
	project := platform.ID()
	f.exec(`INSERT INTO inventory_projects(id,name) VALUES($1,'Shop')`, project)
	join := func(server string) {
		t.Helper()
		asset := platform.ID()
		f.exec(`INSERT INTO inventory_assets(id,key,kind,source,name,fingerprint,perm_kind,perm_id) VALUES($1,$2,'server','test','x','','server',$3)`, asset, "test:"+server, server)
		f.exec(`INSERT INTO inventory_attributes(asset_id,project_id) VALUES($1,$2)`, asset, project)
	}
	join(f.env)
	grant := func(kind, ref string) (g secrets.Access) {
		t.Helper()
		f.decode(f.call(f.admin, "POST", "/api/secrets/"+live.ID+"/access", secrets.AccessInput{PrincipalKind: "user", PrincipalID: bobID, Rights: []string{"bind"}, AppliesKind: kind, AppliesRef: ref}, 201), &g)
		return g
	}
	for kind, ref := range map[string]string{"host_group": "edge", "project": project} {
		g := grant(kind, ref)
		if !may(f.env) || may(three) || len(g.Pending) != 0 {
			t.Fatalf("%s: a new grant does not count for what is there: %+v", kind, g)
		}
		if kind == "project" {
			join(three)
		} else {
			tag(three, "{edge}")
		}
		if may(three) {
			t.Fatalf("%s: a grant reaches a Server that joined by itself", kind)
		}
		var list []secrets.Access
		f.decode(f.call(f.admin, "GET", "/api/secrets/"+live.ID+"/access", nil, 200), &list)
		if len(list[0].Pending) != 1 || list[0].Pending[0].Name != "edge-3" {
			t.Fatalf("%s: %+v", kind, list[0])
		}
		approve(bob, "grant", g.ID, 403, "server:"+three)
		approve(f.admin, "grant", g.ID, 200, "server:"+three)
		if !may(three) {
			t.Fatalf("%s: the approval does not count", kind)
		}
		f.call(f.admin, "DELETE", "/api/secret-access/"+g.ID, nil, 200)
		tag(three, "{}")
	}
	f.sweep()
}
