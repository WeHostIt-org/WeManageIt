package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// siteFixture is a small website repository served over HTTPS by git
// http-backend: a Vite-style site with JSON content files.
type siteFixture struct {
	server *httptest.Server
	source string
	git    func(args ...string) string
}

const fixtureGames = `{
  "games": [
    {
      "id": "minecraft-java",
      "name": "Minecraft",
      "tier": "light",
      "image": "/images/games/minecraftjava.png"
    },
    {
      "id": "ark-evolved",
      "name": "ARK: Survival Evolved",
      "tier": "heavy",
      "homePrice": 17.99,
      "image": "/images/games/arkevolved.png"
    }
  ]
}
`

func newSiteFixture(t *testing.T) *siteFixture {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	root := t.TempDir()
	source, bare := filepath.Join(root, "source"), filepath.Join(root, "site.git")
	os.Mkdir(source, 0700)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = source
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	handler := &cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Dir: root, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(root, "empty")}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "site-bot" || p != "site-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	git("init", "-b", "main")
	git("config", "user.name", "Site")
	git("config", "user.email", "site@example.invalid")
	files := map[string]string{
		"package.json":                    `{"name":"site","scripts":{"build":"vite build"},"devDependencies":{"vite":"6.3.5"}}` + "\n",
		"Dockerfile":                      "FROM node:22-alpine AS build\nRUN npm run build\n",
		"src/content/games.json":          fixtureGames,
		"src/content/pages/about.json":    `{"title": "About WeHostIt", "story": ""}` + "\n",
		"public/images/games/arkevolved.png": "png",
	}
	for name, body := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(source, name)), 0700)
		os.WriteFile(filepath.Join(source, name), []byte(body), 0600)
	}
	git("add", ".")
	git("commit", "-m", "initial site")
	git("clone", "--bare", source, bare)
	// Pushes from WeManageIt land in the bare repository.
	cmd := exec.Command(gitBin, "config", "http.receivepack", "true")
	cmd.Dir = bare
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+filepath.Join(root, "empty"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	git("remote", "add", "origin", bare)
	return &siteFixture{server: server, source: source, git: git}
}

// TestWebsites covers the Websites workspace end to end against a real Git
// fixture: connecting a site, validation, membership and access by role.
func TestWebsites(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	fixture := newSiteFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "websites_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	admin, editor, publisher, outsider := client(), client(), client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "site-admin", "password": "site-admin-password", "setupToken": "setup"}, 200)
	users := map[string]string{}
	for name, c := range map[string]*http.Client{"site-editor": editor, "site-publisher": publisher, "site-outsider": outsider} {
		users[name] = id(call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201))
		call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
	}

	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.server.Certificate().Raw}))
	account := id(call(admin, "POST", "/api/git/accounts", map[string]any{"name": "site-fixture", "address": fixture.server.URL, "username": "site-bot", "token": "site-token", "ca": ca}, 200))
	repo := id(call(admin, "POST", "/api/git/repositories", map[string]any{"name": "public-website", "url": fixture.server.URL + "/site.git", "provider": "generic", "accountId": account, "branch": "main"}, 200))
	env := id(call(admin, "POST", "/api/environments", map[string]any{"name": "web-01", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200))

	// Connecting a site validates its fields and references.
	input := map[string]any{"name": "WeHostIt", "domains": []string{"wehostit.org", "WWW.wehostit.org", "wehostit.org"}, "repositoryId": repo, "contentDir": "/src/content/", "assetDirs": []string{"public"},
		"environmentId": env, "container": "public_website", "image": "registry.example.com/wehostit/public_website"}
	for _, bad := range []map[string]any{
		{"name": "", "repositoryId": repo, "contentDir": "src/content"},
		{"name": "Site", "repositoryId": platform.ID(), "contentDir": "src/content"},
		{"name": "Site", "repositoryId": repo, "contentDir": "../outside"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "domains": []string{"not a domain"}},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "container": "web"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "environmentId": env, "image": "registry.example.com/site:latest"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "environmentId": platform.ID()},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "branch": "bad..branch"},
	} {
		call(admin, "POST", "/api/websites/sites", bad, 400)
	}
	call(editor, "POST", "/api/websites/sites", input, 403)
	site := id(call(admin, "POST", "/api/websites/sites", input, 200))
	call(admin, "POST", "/api/websites/sites", input, 409)
	type siteView struct {
		Name, Repository, ContentDir, Environment, Container, Image, Role string
		Domains, AssetDirs                                                []string
		Version                                                           int
	}
	var got siteView
	json.Unmarshal(call(admin, "GET", "/api/websites/sites/"+site, nil, 200), &got)
	if got.Repository != "public-website" || got.ContentDir != "src/content" || got.Environment != "web-01" || got.Role != "admin" || strings.Join(got.Domains, ",") != "wehostit.org,www.wehostit.org" || got.Version != 1 {
		t.Fatalf("site %+v", got)
	}

	// Sites are invisible to people who are not members.
	for _, c := range []*http.Client{editor, publisher, outsider} {
		var list []siteView
		json.Unmarshal(call(c, "GET", "/api/websites/sites", nil, 200), &list)
		if len(list) != 0 {
			t.Fatalf("non-member sees %+v", list)
		}
		call(c, "GET", "/api/websites/sites/"+site, nil, 404)
	}
	call(editor, "PUT", "/api/websites/sites/"+site+"/members", map[string]any{"members": []map[string]string{{"userId": users["site-editor"], "role": "publisher"}}}, 403)
	for _, bad := range []map[string]any{
		{"members": []map[string]string{{"userId": users["site-editor"], "role": "owner"}}},
		{"members": []map[string]string{{"userId": platform.ID(), "role": "editor"}}},
		{"members": []map[string]string{{"userId": users["site-editor"], "role": "editor"}, {"userId": users["site-editor"], "role": "publisher"}}},
	} {
		call(admin, "PUT", "/api/websites/sites/"+site+"/members", bad, 400)
	}
	call(admin, "PUT", "/api/websites/sites/"+site+"/members", map[string]any{"members": []map[string]string{{"userId": users["site-editor"], "role": "editor"}, {"userId": users["site-publisher"], "role": "publisher"}}}, 200)
	for c, role := range map[*http.Client]string{editor: "editor", publisher: "publisher"} {
		var list []siteView
		json.Unmarshal(call(c, "GET", "/api/websites/sites", nil, 200), &list)
		if len(list) != 1 || list[0].Role != role {
			t.Fatalf("member list %+v", list)
		}
		var members []struct{ Username, Role string }
		json.Unmarshal(call(c, "GET", "/api/websites/sites/"+site+"/members", nil, 200), &members)
		if len(members) != 2 || members[0].Username != "site-editor" || members[1].Role != "publisher" {
			t.Fatalf("members %+v", members)
		}
	}
	call(outsider, "GET", "/api/websites/sites/"+site+"/members", nil, 404)

	// Content is read from the branch head with an inferred schema.
	type contentView struct {
		Commit, Branch string
		Files          []struct {
			Path, Label, Error string
			Schema             struct {
				Type   string
				Fields []struct {
					Key, Type, Title string
					Item             struct{ Fields []struct{ Key, Type string } }
				}
			}
			Source string
		}
	}
	var content contentView
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/content", nil, 200), &content)
	if content.Commit != fixture.git("rev-parse", "HEAD") || content.Branch != "main" || len(content.Files) != 2 || content.Files[0].Path != "games.json" || content.Files[1].Path != "pages/about.json" {
		t.Fatalf("content %+v", content)
	}
	gamesFile := content.Files[0]
	if gamesFile.Schema.Fields[0].Type != "list" || gamesFile.Schema.Fields[0].Title != "name" || gamesFile.Source != fixtureGames {
		t.Fatalf("games %+v", gamesFile)
	}
	if item := gamesFile.Schema.Fields[0].Item.Fields; len(item) != 5 || item[3].Type != "image" || item[4].Key != "homePrice" || item[4].Type != "number" {
		t.Fatalf("game fields %+v", item)
	}
	call(outsider, "GET", "/api/websites/sites/"+site+"/content", nil, 404)

	// A shared draft changes only the edited values' bytes.
	type draftView struct {
		BaseCommit, HeadCommit, UpdatedBy string
		Version                           int
		Files                             []struct{ Path, Source string }
		Changes                           []struct {
			Path, Pointer, Op string
			Before, After     json.RawMessage
		}
	}
	var draft draftView
	head := content.Commit
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &draft)
	if draft.Version != 0 || draft.BaseCommit != head || draft.HeadCommit != head || len(draft.Changes) != 0 {
		t.Fatalf("empty draft %+v", draft)
	}
	ops := []map[string]any{
		{"op": "set", "path": "games.json", "pointer": "/games/1/name", "value": "ARK: Survival Evolved (PvE)"},
		{"op": "remove", "path": "games.json", "pointer": "/games/1/homePrice"},
		{"op": "insert", "path": "games.json", "pointer": "/games/-", "value": map[string]string{"id": "valheim", "name": "Valheim"}},
	}
	for _, bad := range [][]map[string]any{
		{{"op": "set", "path": "../secrets.json", "pointer": "/a", "value": 1}},
		{{"op": "set", "path": "missing.json", "pointer": "/a", "value": 1}},
		{{"op": "set", "path": "games.json", "pointer": "/games/9/name", "value": "x"}},
		{{"op": "set", "path": "games.json", "pointer": "/games/0/name"}},
		{{"op": "rename", "path": "games.json", "pointer": "/games"}},
		{{"op": "set", "path": "games.json", "pointer": "/games/0/name", "value": "x", "base": "Not Minecraft"}},
	} {
		call(editor, "PUT", "/api/websites/sites/"+site+"/draft", map[string]any{"version": 0, "baseCommit": head, "operations": bad}, 400)
	}
	call(outsider, "PUT", "/api/websites/sites/"+site+"/draft", map[string]any{"version": 0, "baseCommit": head, "operations": ops}, 404)
	json.Unmarshal(call(editor, "PUT", "/api/websites/sites/"+site+"/draft", map[string]any{"version": 0, "baseCommit": head, "operations": ops}, 200), &draft)
	call(publisher, "PUT", "/api/websites/sites/"+site+"/draft", map[string]any{"version": 0, "baseCommit": head, "operations": ops[:1]}, 409)
	wantGames := `{
  "games": [
    {
      "id": "minecraft-java",
      "name": "Minecraft",
      "tier": "light",
      "image": "/images/games/minecraftjava.png"
    },
    {
      "id": "ark-evolved",
      "name": "ARK: Survival Evolved (PvE)",
      "tier": "heavy",
      "image": "/images/games/arkevolved.png"
    },
    {
      "id": "valheim",
      "name": "Valheim"
    }
  ]
}
`
	if draft.Version != 1 || draft.UpdatedBy != "site-editor" || len(draft.Files) != 1 || draft.Files[0].Source != wantGames || len(draft.Changes) != 3 ||
		string(draft.Changes[0].Before) != `"ARK: Survival Evolved"` || string(draft.Changes[1].Before) != `17.99` || string(draft.Changes[2].After) != `{"id":"valheim","name":"Valheim"}` {
		t.Fatalf("draft %+v", draft)
	}
	call(publisher, "GET", "/api/websites/sites/"+site+"/draft", nil, 200)

	// An unrelated upstream commit lets the draft move to the new head; a
	// change to an edited value does not.
	os.WriteFile(filepath.Join(fixture.source, "src/content/pages/about.json"), []byte(`{"title": "About WeHostIt", "story": "Started by gamers."}`+"\n"), 0600)
	fixture.git("commit", "-am", "Write the story")
	fixture.git("push", "origin", "main")
	upstream := fixture.git("rev-parse", "HEAD")
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &draft)
	if draft.BaseCommit != head || draft.HeadCommit != upstream {
		t.Fatalf("stale draft %+v", draft)
	}
	call(editor, "POST", "/api/websites/sites/"+site+"/draft/rebase", map[string]int{"version": 0}, 409)
	json.Unmarshal(call(editor, "POST", "/api/websites/sites/"+site+"/draft/rebase", map[string]int{"version": 1}, 200), &draft)
	if draft.BaseCommit != upstream || draft.Version != 2 || draft.Files[0].Source != wantGames {
		t.Fatalf("rebased %+v", draft)
	}
	os.WriteFile(filepath.Join(fixture.source, "src/content/games.json"), []byte(strings.Replace(fixtureGames, "ARK: Survival Evolved", "ARK: Evolved", 1)), 0600)
	fixture.git("commit", "-am", "Rename ARK")
	fixture.git("push", "origin", "main")
	if body := string(call(editor, "POST", "/api/websites/sites/"+site+"/draft/rebase", map[string]int{"version": 2}, 409)); !strings.Contains(body, "/games/1/name") {
		t.Fatalf("conflict %s", body)
	}
	call(outsider, "DELETE", "/api/websites/sites/"+site+"/draft", nil, 404)
	call(editor, "DELETE", "/api/websites/sites/"+site+"/draft", nil, 200)
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &draft)
	if draft.Version != 0 || len(draft.Changes) != 0 || draft.BaseCommit != fixture.git("rev-parse", "HEAD") {
		t.Fatalf("discarded %+v", draft)
	}

	// Only administrators change connections, with version checks.
	update := map[string]any{"name": "WeHostIt public site", "repositoryId": repo, "contentDir": "src/content", "environmentId": env, "container": "public_website", "image": "registry.example.com/wehostit/public_website", "version": 1}
	call(publisher, "PUT", "/api/websites/sites/"+site, update, 403)
	call(admin, "PUT", "/api/websites/sites/"+site, update, 200)
	call(admin, "PUT", "/api/websites/sites/"+site, update, 409)
	call(admin, "PUT", "/api/websites/sites/"+platform.ID(), update, 404)
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site, nil, 200), &got)
	if got.Name != "WeHostIt public site" || got.Version != 2 || got.Role != "editor" || len(got.Domains) != 0 {
		t.Fatalf("updated %+v", got)
	}

	// The repository cannot be removed while a site uses it; disconnecting
	// the site leaves the repository in place.
	call(admin, "DELETE", "/api/git/repositories/"+repo, nil, 409)
	call(editor, "DELETE", "/api/websites/sites/"+site, nil, 403)
	call(admin, "DELETE", "/api/websites/sites/"+site, nil, 200)
	call(admin, "DELETE", "/api/websites/sites/"+site, nil, 404)
	call(editor, "GET", "/api/websites/sites/"+site, nil, 404)
	call(admin, "DELETE", "/api/git/repositories/"+repo, nil, 200)
}
