package server

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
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
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/modules/websites"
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
		"package.json":                       `{"name":"site","scripts":{"build":"vite build"},"devDependencies":{"vite":"6.3.5"}}` + "\n",
		"Dockerfile":                         "FROM node:22-alpine AS build\nRUN npm run build\n",
		"src/content/games.json":             fixtureGames,
		"src/content/pages/about.json":       `{"title": "About Example Shop", "story": ""}` + "\n",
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
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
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
	// Core waits for StartLeader, so the timings are set before the
	// background work that reads them starts.
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{HighAvailability: true})
	if err != nil {
		t.Fatal(err)
	}
	app.Websites.Timings = websites.Timings{ImageWait: time.Second, ImagePoll: 50 * time.Millisecond, HealthWait: time.Second,
		PreviewStartWait: 5 * time.Second, PreviewSweep: 200 * time.Millisecond}
	leaderCtx, stopLeader := context.WithCancel(context.Background())
	defer stopLeader()
	if err = app.StartLeader(leaderCtx); err != nil {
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
	// A registry and Docker engine stand-in: CI has pushed images tagged
	// with 8-character commits when ciPushed is set.
	var deployMu sync.Mutex
	ciPushed, healthy, running := true, true, "registry.example.com/acme/public_website:before"
	var deployed, removed []string
	// The site answers its check address with siteStatus; composed makes
	// the container a Compose service, deployed through its stack.
	siteStatus, composed := 200, false
	var services []string
	siteCheck := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deployMu.Lock()
		defer deployMu.Unlock()
		w.WriteHeader(siteStatus)
	}))
	defer siteCheck.Close()
	app.Websites.Deployer = websites.Deployer{
		RemoteDigest: func(ctx context.Context, env, image string) (string, error) {
			deployMu.Lock()
			defer deployMu.Unlock()
			if _, tag, _ := strings.Cut(image, ":"); ciPushed && len(tag) == 8 {
				return "sha256:" + strings.Repeat("ab", 32), nil
			}
			return "", errors.New("manifest unknown")
		},
		Redeploy: func(ctx context.Context, env, name, image string, out io.Writer) (string, string, error) {
			deployMu.Lock()
			defer deployMu.Unlock()
			deployed = append(deployed, name+"="+image)
			previous := running
			running = image
			return "wmi-backup-" + name, previous, nil
		},
		WaitRunning: func(ctx context.Context, env, name string, timeout time.Duration) error {
			deployMu.Lock()
			defer deployMu.Unlock()
			if !healthy {
				healthy = true // The rollback runs.
				return errors.New(name + " stopped with exit code 1")
			}
			return nil
		},
		Remove: func(ctx context.Context, env, name string) error {
			deployMu.Lock()
			defer deployMu.Unlock()
			removed = append(removed, name)
			return nil
		},
		Compose: func(ctx context.Context, env, name string) (string, string, error) {
			deployMu.Lock()
			defer deployMu.Unlock()
			if composed {
				return "acme", "web", nil
			}
			return "", "", nil
		},
		// The stand-in site is on loopback, which the default guarded check
		// refuses; the test trusts its own client.
		HTTP: siteCheck.Client(),
		RedeployService: func(ctx context.Context, env, project, service, name, image string, out io.Writer) (string, error) {
			deployMu.Lock()
			defer deployMu.Unlock()
			services = append(services, project+"/"+service+"="+image)
			return "sha256:" + strings.Repeat("cd", 32), nil
		},
	}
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
	postStatus := func(c *http.Client, path string, body any) int {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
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
	input := map[string]any{"name": "Example Shop", "domains": []string{"exampleshop.localhost", "WWW.exampleshop.localhost", "exampleshop.localhost"}, "repositoryId": repo, "contentDir": "/src/content/", "assetDirs": []string{"public"},
		"environmentId": env, "container": "public_website", "image": "registry.example.com/acme/public_website", "checkUrl": siteCheck.URL + "/"}
	for _, bad := range []map[string]any{
		{"name": "", "repositoryId": repo, "contentDir": "src/content"},
		{"name": "Site", "repositoryId": platform.ID(), "contentDir": "src/content"},
		{"name": "Site", "repositoryId": repo, "contentDir": "../outside"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "domains": []string{"not a domain"}},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "container": "web"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "environmentId": env, "image": "registry.example.com/site:latest"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "environmentId": platform.ID()},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "branch": "bad..branch"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "checkUrl": "ftp://exampleshop.localhost/"},
		{"name": "Site", "repositoryId": repo, "contentDir": "src/content", "checkUrl": "https://user:pass@exampleshop.localhost/"},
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
	if got.Repository != "public-website" || got.ContentDir != "src/content" || got.Environment != "web-01" || got.Role != "admin" || strings.Join(got.Domains, ",") != "exampleshop.localhost,www.exampleshop.localhost" || got.Version != 1 {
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
	os.WriteFile(filepath.Join(fixture.source, "src/content/pages/about.json"), []byte(`{"title": "About Example Shop", "story": "Started by gamers."}`+"\n"), 0600)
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

	// Review: editors ask, publishers approve or send back, and any edit
	// withdraws an approval.
	type reviewView struct {
		Version                                          int
		ReviewState, RequestedBy, ApprovedBy, ReviewNote string
	}
	var review reviewView
	head = fixture.git("rev-parse", "HEAD")
	save := func(version int, ops []map[string]any) int {
		var d reviewView
		json.Unmarshal(call(editor, "PUT", "/api/websites/sites/"+site+"/draft", map[string]any{"version": version, "baseCommit": head, "operations": ops}, 200), &d)
		return d.Version
	}
	rename := []map[string]any{{"op": "set", "path": "games.json", "pointer": "/games/0/name", "value": "Minecraft: Java Edition"}}
	version := save(0, rename)
	call(editor, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": version, "message": "Rename Minecraft"}, 403)
	call(editor, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "approve"}, 403)
	call(publisher, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "approve"}, 409)
	call(editor, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version + 1, "action": "request"}, 409)
	json.Unmarshal(call(editor, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "request", "note": "New edition name"}, 200), &review)
	if review.ReviewState != "review" || review.RequestedBy != "site-editor" || review.ReviewNote != "New edition name" {
		t.Fatalf("requested %+v", review)
	}
	call(publisher, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "reject"}, 400)
	json.Unmarshal(call(publisher, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "reject", "note": "Use the official name"}, 200), &review)
	if review.ReviewState != "editing" || review.ReviewNote != "Use the official name" {
		t.Fatalf("rejected %+v", review)
	}
	call(editor, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "request"}, 200)
	json.Unmarshal(call(publisher, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "approve"}, 200), &review)
	if review.ReviewState != "approved" || review.ApprovedBy != "site-publisher" {
		t.Fatalf("approved %+v", review)
	}
	rename[0]["value"] = "Minecraft: Java & Bedrock"
	version = save(version, rename)
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &review)
	if review.ReviewState != "editing" || review.ApprovedBy != "" {
		t.Fatalf("edited after approval %+v", review)
	}
	call(editor, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "request"}, 200)
	call(publisher, "POST", "/api/websites/sites/"+site+"/draft/review", map[string]any{"version": version, "action": "approve"}, 200)

	// Publishing commits the draft to the branch as one commit.
	type releaseView struct {
		ID, State, Commit, Message, Author, ApprovedBy, Error, Image, Digest, Log string
		Changes                                                                   []struct{ Path, Pointer string }
	}
	var queued struct{ Release string }
	waitRelease := func(id string) releaseView {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var list []releaseView
			json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/releases", nil, 200), &list)
			for _, rel := range list {
				if rel.ID == id && rel.State != "publishing" && rel.State != "committed" && rel.State != "waiting" && rel.State != "deploying" {
					return rel
				}
			}
		}
		t.Fatalf("release did not finish: %s", call(admin, "GET", "/api/websites/sites/"+site+"/releases", nil, 200))
		return releaseView{}
	}
	call(publisher, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": version, "message": ""}, 400)
	call(publisher, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": version - 1, "message": "Rename Minecraft"}, 409)
	json.Unmarshal(call(publisher, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": version, "message": "Rename Minecraft"}, 202), &queued)
	// A second one is refused: 409 while the first runs, or 404 when a slow
	// machine has finished it by now.
	second := postStatus(publisher, "/api/websites/sites/"+site+"/publish", map[string]any{"version": version, "message": "Again"})
	if second != 409 && second != 404 {
		t.Fatalf("published twice: %d", second)
	}
	rel := waitRelease(queued.Release)
	if rel.State != "live" || rel.Author != "site-publisher" || rel.ApprovedBy != "site-publisher" || len(rel.Changes) != 1 || rel.Changes[0].Pointer != "/games/0/name" {
		t.Fatalf("release %+v", rel)
	}
	fixture.git("pull", "--ff-only", "origin", "main")
	if got := fixture.git("rev-parse", "HEAD"); got != rel.Commit {
		t.Fatalf("branch at %s, release %s", got, rel.Commit)
	}
	if got := fixture.git("log", "-1", "--format=%an|%s"); got != "site-publisher|Rename Minecraft" {
		t.Fatalf("commit %s", got)
	}
	published, _ := os.ReadFile(filepath.Join(fixture.source, "src/content/games.json"))
	if want := strings.Replace(strings.Replace(fixtureGames, "ARK: Survival Evolved", "ARK: Evolved", 1), `"name": "Minecraft"`, `"name": "Minecraft: Java & Bedrock"`, 1); string(published) != want {
		t.Fatalf("published games.json:\n%s", published)
	}
	if fixture.git("diff", "--stat", "HEAD~1", "HEAD") != "src/content/games.json | 2 +-\n 1 file changed, 1 insertion(+), 1 deletion(-)" {
		t.Fatalf("diff %s", fixture.git("diff", "--stat", "HEAD~1", "HEAD"))
	}
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &review)
	if review.Version != 0 {
		t.Fatalf("draft after publish %+v", review)
	}

	// The release waited for CI's image of its commit, replaced the
	// container with it and removed the previous container once it ran.
	image := "registry.example.com/acme/public_website:" + rel.Commit[:8]
	if rel.Image != image || !strings.HasPrefix(rel.Digest, "sha256:") || !strings.Contains(rel.Log, "public_website runs "+image) {
		t.Fatalf("deployed release %+v", rel)
	}
	deployMu.Lock()
	if strings.Join(deployed, ",") != "public_website="+image || strings.Join(removed, ",") != "wmi-backup-public_website" {
		t.Fatalf("deployed %v removed %v", deployed, removed)
	}
	deployMu.Unlock()
	first := rel

	// A new version that does not run is replaced by the one before.
	deployMu.Lock()
	healthy = false
	deployMu.Unlock()
	call(editor, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 403)
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+platform.ID()+"/deploy", nil, 404)
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 202)
	if rel = waitRelease(first.ID); rel.State != "failed" || !strings.Contains(rel.Error, "stopped with exit code 1") || !strings.Contains(rel.Error, "runs again") {
		t.Fatalf("unhealthy release %+v", rel)
	}
	deployMu.Lock()
	if len(deployed) != 3 || deployed[1] != "public_website="+image || deployed[2] != "public_website="+image {
		t.Fatalf("rollback deployed %v", deployed)
	}
	// Without an image for the commit, the release gives up and says why.
	ciPushed = false
	deployMu.Unlock()
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 202)
	if rel = waitRelease(first.ID); rel.State != "failed" || !strings.Contains(rel.Error, "No image for commit "+first.Commit[:8]) {
		t.Fatalf("missing image %+v", rel)
	}
	deployMu.Lock()
	ciPushed = true
	deployMu.Unlock()
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 202)
	if rel = waitRelease(first.ID); rel.State != "live" || !strings.Contains(rel.Log, siteCheck.URL+"/ answered 200") {
		t.Fatalf("redeployed %+v", rel)
	}

	// A container that runs but whose site does not answer is replaced by
	// the version before too.
	deployMu.Lock()
	siteStatus, deployed = 503, nil
	deployMu.Unlock()
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 202)
	if rel = waitRelease(first.ID); rel.State != "failed" || !strings.Contains(rel.Error, "answered 503") || !strings.Contains(rel.Error, "runs again") {
		t.Fatalf("site check %+v", rel)
	}
	deployMu.Lock()
	if len(deployed) != 2 || deployed[0] != "public_website="+image {
		t.Fatalf("site check deployed %v", deployed)
	}

	// A Compose service is deployed through its stack, and goes back to
	// the image ID it ran before when the site does not answer.
	composed, deployed = true, nil
	deployMu.Unlock()
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 202)
	if rel = waitRelease(first.ID); rel.State != "failed" || !strings.Contains(rel.Error, "cdcdcdcdcdcd runs again") {
		t.Fatalf("compose site check %+v", rel)
	}
	deployMu.Lock()
	previousID := "sha256:" + strings.Repeat("cd", 32)
	if len(deployed) != 0 || strings.Join(services, ",") != "acme/web="+image+",acme/web="+previousID {
		t.Fatalf("compose deployed %v %v", deployed, services)
	}
	siteStatus, services = 200, nil
	deployMu.Unlock()
	call(publisher, "POST", "/api/websites/sites/"+site+"/releases/"+first.ID+"/deploy", nil, 202)
	if rel = waitRelease(first.ID); rel.State != "live" || !strings.Contains(rel.Log, "public_website is service web of Compose project acme") {
		t.Fatalf("compose release %+v", rel)
	}
	deployMu.Lock()
	if strings.Join(services, ",") != "acme/web="+image {
		t.Fatalf("compose services %v", services)
	}
	composed = false
	deployMu.Unlock()

	// Images: listed with the content naming them, served inert, and
	// replaced or added through the draft.
	binary := func(c *http.Client, method, path string, body []byte, want int) ([]byte, http.Header) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, bytes.NewReader(body))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "image/png")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data, res.Header
	}
	var assets struct {
		Commit string
		Assets []struct {
			Path, URL  string
			Size       int
			Draft      bool
			References []struct{ File, Pointer string }
		}
	}
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/assets", nil, 200), &assets)
	if len(assets.Assets) != 1 || assets.Assets[0].URL != "/images/games/arkevolved.png" || assets.Assets[0].Size != 3 || len(assets.Assets[0].References) != 1 || assets.Assets[0].References[0].Pointer != "/games/1/image" {
		t.Fatalf("assets %+v", assets)
	}
	ark := "/api/websites/sites/" + site + "/assets/file?path=public/images/games/arkevolved.png"
	body, header := binary(editor, "GET", ark, nil, 200)
	if string(body) != "png" || header.Get("Content-Type") != "image/png" || !strings.Contains(header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("image %q %v", body, header)
	}
	binary(outsider, "GET", ark, nil, 404)
	binary(editor, "GET", "/api/websites/sites/"+site+"/assets/file?path=src/content/games.json", nil, 400)
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 64)...)
	binary(editor, "PUT", ark, []byte("<script>alert(1)</script>"), 400)
	binary(editor, "PUT", "/api/websites/sites/"+site+"/assets/file?path=src/evil.png", png, 400)
	binary(editor, "PUT", "/api/websites/sites/"+site+"/assets/file?path=public/../evil.png", png, 400)
	binary(outsider, "PUT", ark, png, 404)
	binary(editor, "PUT", ark, png, 200)
	valheim := "/api/websites/sites/" + site + "/assets/file?path=public/images/games/valheim.png"
	body, _ = binary(editor, "PUT", valheim, png, 200)
	var withImages struct {
		Version int
		Assets  []struct {
			Path string
			New  bool
			Size int
		}
	}
	json.Unmarshal(body, &withImages)
	if len(withImages.Assets) != 2 || withImages.Assets[0].Path != "public/images/games/arkevolved.png" || withImages.Assets[0].New || !withImages.Assets[1].New || withImages.Assets[1].Size != len(png) {
		t.Fatalf("draft images %+v", withImages)
	}
	if body, _ = binary(editor, "GET", ark+"&draft=1", nil, 200); !bytes.Equal(body, png) {
		t.Fatal("draft image not served")
	}
	binary(editor, "DELETE", valheim, nil, 200)
	binary(editor, "DELETE", valheim, nil, 404)
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &withImages)
	json.Unmarshal(call(publisher, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": withImages.Version, "message": "New ARK artwork"}, 202), &queued)
	if rel = waitRelease(queued.Release); rel.State != "live" || len(rel.Changes) != 1 || rel.Changes[0].Path != "public/images/games/arkevolved.png" {
		t.Fatalf("image release %+v", rel)
	}
	fixture.git("pull", "--ff-only", "origin", "main")
	if got, _ := os.ReadFile(filepath.Join(fixture.source, "public/images/games/arkevolved.png")); !bytes.Equal(got, png) {
		t.Fatalf("published image %q", got)
	}
	if got := fixture.git("diff", "--name-only", "HEAD~1", "HEAD"); got != "public/images/games/arkevolved.png" {
		t.Fatalf("image commit changed %s", got)
	}
	// An image changed on the branch after the draft replaced it is not
	// overwritten.
	binary(editor, "PUT", ark, append(png, 1), 200)
	os.WriteFile(filepath.Join(fixture.source, "public/images/games/arkevolved.png"), append(png, 2), 0600)
	fixture.git("commit", "-am", "Designer's artwork")
	fixture.git("push", "origin", "main")
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &withImages)
	json.Unmarshal(call(publisher, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": withImages.Version, "message": "Older artwork"}, 202), &queued)
	if rel = waitRelease(queued.Release); rel.State != "failed" || !strings.Contains(rel.Error, "image changed on the branch") {
		t.Fatalf("image conflict %+v", rel)
	}
	call(editor, "DELETE", "/api/websites/sites/"+site+"/draft", nil, 200)
	fixture.git("pull", "--ff-only", "origin", "main")

	// Code: administrators change repository files in the same draft.
	call(editor, "GET", "/api/websites/sites/"+site+"/code", nil, 403)
	call(publisher, "GET", "/api/websites/sites/"+site+"/code", nil, 403)
	var tree struct {
		Files []struct {
			Path  string
			Draft bool
		}
	}
	json.Unmarshal(call(admin, "GET", "/api/websites/sites/"+site+"/code", nil, 200), &tree)
	if len(tree.Files) != 4 || tree.Files[0].Path != "Dockerfile" {
		t.Fatalf("tree %+v", tree)
	}
	codeFile := "/api/websites/sites/" + site + "/code/file?path="
	var source struct {
		Live    string
		Exists  bool
		Draft   *string
		Content bool
	}
	json.Unmarshal(call(admin, "GET", codeFile+"Dockerfile", nil, 200), &source)
	if !source.Exists || source.Draft != nil || !strings.HasPrefix(source.Live, "FROM node:22-alpine") || source.Content {
		t.Fatalf("source %+v", source)
	}
	call(admin, "GET", codeFile+"public/images/games/arkevolved.png", nil, 415)
	call(admin, "GET", codeFile+".git/config", nil, 400)
	call(admin, "GET", codeFile+"missing.txt", nil, 404)
	call(editor, "PUT", codeFile+"Dockerfile", map[string]string{"content": "FROM scratch\n"}, 403)
	call(admin, "PUT", codeFile+"public/images/games/new.png", map[string]string{"content": "x"}, 400)
	dockerfile := "FROM node:24-alpine AS build\nRUN npm run build\n"
	var codeDraft struct {
		Version int
		Code    []struct {
			Path string
			New  bool
		}
	}
	json.Unmarshal(call(admin, "PUT", codeFile+"Dockerfile", map[string]string{"content": dockerfile}, 200), &codeDraft)
	json.Unmarshal(call(admin, "PUT", codeFile+"README.md", map[string]string{"content": "# Example Shop\n"}, 200), &codeDraft)
	if len(codeDraft.Code) != 2 || codeDraft.Code[0].Path != "Dockerfile" || codeDraft.Code[0].New || !codeDraft.Code[1].New {
		t.Fatalf("code draft %+v", codeDraft)
	}
	// A content file is changed in the forms or as code, not both.
	json.Unmarshal(call(admin, "PUT", codeFile+"src/content/pages/about.json", map[string]string{"content": "{\"title\": \"About\", \"story\": \"\"}\n"}, 200), &codeDraft)
	call(editor, "PUT", "/api/websites/sites/"+site+"/draft", map[string]any{"version": codeDraft.Version, "baseCommit": fixture.git("rev-parse", "HEAD"), "operations": []map[string]any{{"op": "set", "path": "pages/about.json", "pointer": "/title", "value": "x"}}}, 409)
	call(admin, "DELETE", codeFile+"src/content/pages/about.json", nil, 200)
	call(admin, "DELETE", codeFile+"src/content/pages/about.json", nil, 404)
	json.Unmarshal(call(admin, "GET", codeFile+"Dockerfile", nil, 200), &source)
	if source.Draft == nil || *source.Draft != dockerfile {
		t.Fatalf("draft source %+v", source)
	}
	json.Unmarshal(call(admin, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &codeDraft)
	json.Unmarshal(call(admin, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": codeDraft.Version, "message": "Build on Node 24"}, 202), &queued)
	if rel = waitRelease(queued.Release); rel.State != "live" || len(rel.Changes) != 2 {
		t.Fatalf("code release %+v", rel)
	}
	fixture.git("pull", "--ff-only", "origin", "main")
	if got := fixture.git("diff", "--name-only", "HEAD~1", "HEAD"); got != "Dockerfile\nREADME.md" {
		t.Fatalf("code commit changed %s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(fixture.source, "Dockerfile")); string(got) != dockerfile {
		t.Fatalf("Dockerfile %q", got)
	}
	rel.Commit = fixture.git("rev-parse", "HEAD")

	// A value changed upstream after the draft was made is not
	// overwritten: the release fails and the draft is editable again.
	head = rel.Commit
	version = save(0, []map[string]any{{"op": "set", "path": "games.json", "pointer": "/games/1/name", "value": "ARK"}})
	os.WriteFile(filepath.Join(fixture.source, "src/content/games.json"), []byte(strings.Replace(string(published), "ARK: Evolved", "ARK: Survival Evolved", 1)), 0600)
	fixture.git("commit", "-am", "Restore the ARK name")
	fixture.git("push", "origin", "main")
	json.Unmarshal(call(admin, "POST", "/api/websites/sites/"+site+"/publish", map[string]any{"version": version, "message": "Shorten ARK"}, 202), &queued)
	rel = waitRelease(queued.Release)
	if rel.State != "failed" || rel.Commit != "" || !strings.Contains(rel.Error, "changed since it was edited") || rel.ApprovedBy != "site-admin" {
		t.Fatalf("conflicting release %+v", rel)
	}
	if fixture.git("ls-remote", "origin", "main") != fixture.git("rev-parse", "HEAD")+"\trefs/heads/main" {
		t.Fatal("branch moved after a refused publish")
	}
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &review)
	if review.ReviewState != "editing" || !strings.HasPrefix(review.ReviewNote, "Publishing failed:") || review.Version != version {
		t.Fatalf("draft after failure %+v", review)
	}
	call(outsider, "GET", "/api/websites/sites/"+site+"/releases", nil, 404)

	// Search finds sites for the people who can open them, from the index
	// (rebuilt here: this Core runs no leader loop).
	if err := app.Search.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	websiteHits := func(c *http.Client, q string) []search.Hit {
		t.Helper()
		var found search.SearchResults
		if err := json.Unmarshal(call(c, "GET", "/api/search?q="+q, nil, 200), &found); err != nil {
			t.Fatal(err)
		}
		var hits []search.Hit
		for _, g := range found.Groups {
			for _, h := range g.Hits {
				if h.Type == "website" {
					hits = append(hits, h)
				}
			}
		}
		return hits
	}
	if hits := websiteHits(editor, "exampleshop.LOCALHOST"); len(hits) != 1 || hits[0].ID != site {
		t.Fatalf("search %+v", hits)
	}
	if hits := websiteHits(outsider, "exampleshop"); len(hits) != 0 {
		t.Fatalf("outsider found %+v", hits)
	}
	// An underscore is a character, not LIKE's wildcard (which would match
	// "weh"); w_h is too short and too far from the name for typo matching.
	if hits := websiteHits(admin, "w_h"); len(hits) != 0 {
		t.Fatalf("an underscore matched as a wildcard: %+v", hits)
	}

	// The onboarding report describes the branch head and what needs
	// attention.
	var report struct {
		Commit, Framework, Build, PackageManager, CI, Deployment string
		Dockerfile, CommitTags                                   bool
		BaseImages                                               []string
		ContentFiles, Images                                     int
		Findings                                                 []struct{ Severity, Title, File, Pointer string }
	}
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/report", nil, 200), &report)
	titles := []string{}
	for _, f := range report.Findings {
		titles = append(titles, f.Title+" "+f.File+f.Pointer)
	}
	if report.Commit != fixture.git("rev-parse", "HEAD") || report.Framework != "Vite" || report.Build != "vite build" || report.PackageManager != "npm" || !report.Dockerfile ||
		strings.Join(report.BaseImages, ",") != "node:24-alpine" || report.CI != "" || report.ContentFiles != 2 || report.Images != 1 ||
		report.Deployment != "public_website on web-01 from registry.example.com/acme/public_website:<commit>" ||
		strings.Join(titles, "|") != "No CI pipeline found |Image not found games.json/games/0/image" {
		t.Fatalf("report %+v %v", report, titles)
	}
	call(outsider, "GET", "/api/websites/sites/"+site+"/report", nil, 404)
	call(editor, "GET", "/api/websites/sites/"+site+"/report?refresh=1", nil, 200)

	// Content extraction: Claude proposes content files from the source,
	// within limits, and an administrator adds the proposal to the draft.
	proposal := map[string]any{
		"summary": "Moved the home page text into home.json. The ARK card shows 17.99 while its plans start higher; kept as homePriceOverride.",
		"files": []map[string]string{
			{"path": "src/content/games.json", "content": strings.Replace(fixtureGames, "\"homePrice\"", "\"homePriceOverride\"", 1), "reason": "Name the card price as an override"},
			{"path": "src/content/home.json", "content": "{\n  \"title\": \"Game servers\"\n}\n", "reason": "Home page text"},
			{"path": "src/pages/Home.tsx", "content": "export {}", "reason": "Not sent"},
			{"path": "package.json", "content": "{}", "reason": "Read-only"},
			{"path": "src/content/bad.json", "content": "not json", "reason": "Invalid"},
			{"path": "Dockerfile", "content": "FROM scratch", "reason": "Not sent"},
		},
	}
	var claudeMu sync.Mutex
	claudeStop, claudeRequests := "end_turn", 0
	var claudeBody map[string]any
	claudeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claudeMu.Lock()
		defer claudeMu.Unlock()
		claudeRequests++
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "test-key" || r.Header.Get("anthropic-version") == "" || r.Header.Get("anthropic-beta") != "server-side-fallback-2026-07-01" {
			w.WriteHeader(401)
			w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"bad request headers"}}`))
			return
		}
		claudeBody = nil
		json.NewDecoder(r.Body).Decode(&claudeBody)
		answer, _ := json.Marshal(proposal)
		half := len(answer) / 2
		w.Header().Set("Content-Type", "text/event-stream")
		event := func(kind string, v any) {
			b, _ := json.Marshal(v)
			io.WriteString(w, "event: "+kind+"\ndata: "+string(b)+"\n\n")
		}
		event("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_1", "content": []any{}}})
		event("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "thinking", "thinking": ""}})
		event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": "ignored"}})
		event("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		event("content_block_start", map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "text", "text": ""}})
		event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "text_delta", "text": string(answer[:half])}})
		event("content_block_delta", map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "text_delta", "text": string(answer[half:])}})
		event("content_block_stop", map[string]any{"type": "content_block_stop", "index": 1})
		event("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": claudeStop}})
		event("message_stop", map[string]any{"type": "message_stop"})
	}))
	defer claudeSrv.Close()
	type extractionView struct {
		ID, Commit, State, Summary, Error, AppliedBy string
		Files                                        []struct {
			Path, Content, Reason string
			New                   bool
		}
		Sent, Omitted []string
		Rejected      []struct{ Path, Reason string }
	}
	extractions := "/api/websites/sites/" + site + "/extractions"
	waitExtraction := func(id string) extractionView {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var list []extractionView
			json.Unmarshal(call(admin, "GET", extractions, nil, 200), &list)
			for _, e := range list {
				if e.ID == id && e.State != "running" {
					return e
				}
			}
		}
		t.Fatalf("extraction did not finish: %s", call(admin, "GET", extractions, nil, 200))
		return extractionView{}
	}
	var ai struct {
		Enabled, HasKey bool
		Model, BaseURL  string
	}
	call(editor, "GET", "/api/websites/settings", nil, 403)
	json.Unmarshal(call(admin, "GET", "/api/websites/settings", nil, 200), &ai)
	if ai.Enabled || ai.HasKey || ai.Model != "claude-opus-5-5" || ai.BaseURL != "https://api.anthropic.com" {
		t.Fatalf("default AI settings %+v", ai)
	}
	call(admin, "POST", extractions, nil, 400)
	call(admin, "PUT", "/api/websites/settings", map[string]any{"enabled": true, "baseUrl": "file:///etc", "apiKey": "test-key"}, 400)
	saved := call(admin, "PUT", "/api/websites/settings", map[string]any{"enabled": true, "baseUrl": claudeSrv.URL + "/", "apiKey": "test-key"}, 200)
	json.Unmarshal(saved, &ai)
	if !ai.Enabled || !ai.HasKey || ai.BaseURL != claudeSrv.URL || bytes.Contains(saved, []byte("test-key")) {
		t.Fatalf("saved AI settings %s", saved)
	}
	var sealedKey string
	db.QueryRow(ctx, `SELECT ai_key FROM website_settings`).Scan(&sealedKey)
	if sealedKey == "" || strings.Contains(sealedKey, "test-key") {
		t.Fatal("the API key is not sealed")
	}
	call(editor, "POST", extractions, nil, 403)
	call(outsider, "POST", extractions, nil, 404)
	var started struct{ Extraction string }
	json.Unmarshal(call(admin, "POST", extractions, nil, 202), &started)
	ex := waitExtraction(started.Extraction)
	rejected := []string{}
	for _, r := range ex.Rejected {
		rejected = append(rejected, r.Path)
	}
	if ex.State != "ready" || ex.Commit != fixture.git("rev-parse", "HEAD") || !strings.Contains(ex.Summary, "homePriceOverride") || len(ex.Files) != 2 ||
		ex.Files[0].Path != "src/content/games.json" || ex.Files[0].New || ex.Files[1].Path != "src/content/home.json" || !ex.Files[1].New ||
		strings.Join(rejected, ",") != "src/pages/Home.tsx,package.json,src/content/bad.json,Dockerfile" ||
		strings.Join(ex.Sent, ",") != "README.md,package.json,src/content/games.json,src/content/pages/about.json" || len(ex.Omitted) != 0 {
		t.Fatalf("extraction %+v", ex)
	}
	claudeMu.Lock()
	prompt, _ := json.Marshal(claudeBody)
	messages, _ := claudeBody["messages"].([]any)
	claudeMu.Unlock()
	userText := ""
	if len(messages) == 1 {
		userText, _ = messages[0].(map[string]any)["content"].(string)
	}
	if claudeBody["stream"] != true || claudeBody["model"] != "claude-opus-5-5" || claudeBody["fallbacks"] != "default" || !bytes.Contains(prompt, []byte("json_schema")) ||
		!strings.Contains(userText, `<file path="src/content/games.json">`) || strings.Contains(userText, `<file path="public/`) || !strings.Contains(userText, "public/images/games/arkevolved.png\n") {
		t.Fatalf("Claude request %s", prompt)
	}
	// The draft started before the branch moved, so it cannot take the
	// proposal until it is discarded.
	apply := extractions + "/" + ex.ID + "/apply"
	call(publisher, "POST", apply, nil, 403)
	call(admin, "POST", apply, nil, 409)
	call(editor, "DELETE", "/api/websites/sites/"+site+"/draft", nil, 200)
	json.Unmarshal(call(admin, "POST", apply, nil, 200), &codeDraft)
	if len(codeDraft.Code) != 2 || codeDraft.Code[0].Path != "src/content/games.json" || codeDraft.Code[0].New || !codeDraft.Code[1].New {
		t.Fatalf("draft with the proposal %+v", codeDraft)
	}
	call(admin, "POST", apply, nil, 409)
	json.Unmarshal(call(admin, "GET", codeFile+"src/content/home.json", nil, 200), &source)
	if source.Exists || source.Draft == nil || !strings.Contains(*source.Draft, "Game servers") {
		t.Fatalf("proposed file %+v", source)
	}
	// A proposal cut off by the output limit fails with what to do next.
	claudeMu.Lock()
	claudeStop = "max_tokens"
	claudeMu.Unlock()
	json.Unmarshal(call(admin, "POST", extractions, nil, 202), &started)
	if ex = waitExtraction(started.Extraction); ex.State != "failed" || !strings.Contains(ex.Error, "longer than one answer allows") || len(ex.Files) != 0 {
		t.Fatalf("cut-off extraction %+v", ex)
	}
	// A proposal interrupted by a restart is marked failed.
	if _, err = db.Exec(ctx, `UPDATE website_extractions SET state='running' WHERE id=$1`, ex.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = websites.New(ctx, db, nil); err != nil {
		t.Fatal(err)
	}
	if ex = waitExtraction(ex.ID); ex.State != "failed" || !strings.Contains(ex.Error, "Propose again") {
		t.Fatalf("interrupted extraction %+v", ex)
	}
	if claudeRequests != 2 {
		t.Fatalf("Claude requests %d", claudeRequests)
	}

	// A publish interrupted by a restart is reported, never assumed done.
	if _, err = db.Exec(ctx, `UPDATE website_releases SET state='publishing' WHERE id=$1`, rel.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `UPDATE website_drafts SET review_state='publishing'`); err != nil {
		t.Fatal(err)
	}
	if _, err = websites.New(ctx, db, nil); err != nil {
		t.Fatal(err)
	}
	if rel = waitRelease(rel.ID); rel.State != "failed" || !strings.Contains(rel.Error, "Check the branch history") {
		t.Fatalf("interrupted %+v", rel)
	}
	if _, err = db.Exec(ctx, `UPDATE website_releases SET state='deploying' WHERE id=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	if err = app.Websites.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if rel = waitRelease(first.ID); rel.State != "failed" || !strings.Contains(rel.Error, "Check the site's container") {
		t.Fatalf("interrupted deploy %+v", rel)
	}
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site+"/draft", nil, 200), &review)
	if review.ReviewState != "editing" || !strings.Contains(review.ReviewNote, "interrupted") {
		t.Fatalf("draft after restart %+v", review)
	}

	// Previews: the draft is built on the agent from the site's own source
	// with the draft written over it, run as a container, and served only
	// at its own host below the preview domain.
	type previewView struct {
		ID, Source, Commit, State, Step, Log, Error, URL string
	}
	var previewMu sync.Mutex
	var built map[string]string
	var containersRun, stopped []string
	buildFails := false
	app.Websites.Previewer = websites.Previewer{
		Agent: func(ctx context.Context, id string) (string, error) { return "agent-" + id[:8], nil },
		Build: func(ctx context.Context, agent string, spec, dockerConfig []byte, archive string, out io.Writer) error {
			previewMu.Lock()
			defer previewMu.Unlock()
			if buildFails {
				io.WriteString(out, "Step 3/5 : RUN npm run build\nerror: vite exited with 1\n")
				return errors.New("exit status 1")
			}
			f, err := os.Open(archive)
			if err != nil {
				return err
			}
			defer f.Close()
			built = map[string]string{"spec": string(spec)}
			r := tar.NewReader(f)
			for h, err := r.Next(); err == nil; h, err = r.Next() {
				b, _ := io.ReadAll(r)
				built[h.Name] = string(b)
			}
			return nil
		},
		Start: func(ctx context.Context, env, name, image, preview string, port int) error {
			previewMu.Lock()
			defer previewMu.Unlock()
			containersRun = append(containersRun, name+"="+image)
			return nil
		},
		State: func(ctx context.Context, env, name string) (bool, string, error) { return true, "", nil },
		Remove: func(ctx context.Context, env, name, image string) error {
			previewMu.Lock()
			defer previewMu.Unlock()
			stopped = append(stopped, name)
			return nil
		},
		Relay: func(ctx context.Context, agent, preview, container, method, path string, header http.Header) (*http.Response, error) {
			h := http.Header{"Content-Type": {"text/html"}, "Set-Cookie": {"site=1"}, "Access-Control-Allow-Origin": {"*"}}
			body := "<html>" + container + " " + path + " cookie=" + header.Get("Cookie") + " auth=" + header.Get("Authorization") + "</html>"
			return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
		},
	}
	previews := "/api/websites/sites/" + site + "/previews"
	waitPreview := func(id string) previewView {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var list []previewView
			json.Unmarshal(call(editor, "GET", previews, nil, 200), &list)
			for _, p := range list {
				if p.ID == id && p.State != "building" && p.State != "starting" {
					return p
				}
			}
		}
		t.Fatalf("preview did not finish: %s", call(editor, "GET", previews, nil, 200))
		return previewView{}
	}
	call(editor, "POST", previews, map[string]string{"source": "draft"}, 409)
	call(editor, "PUT", "/api/websites/preview-settings", map[string]any{"domain": "preview.example.test"}, 403)
	coreHost, _ := url.Parse(srv.URL)
	for _, bad := range []map[string]any{{"domain": coreHost.Hostname()}, {"domain": "not a domain"}, {"domain": "preview.example.test", "minutes": 5}} {
		call(admin, "PUT", "/api/websites/preview-settings", bad, 400)
	}
	call(admin, "PUT", "/api/websites/preview-settings", map[string]any{"domain": "Preview.Example.Test.", "minutes": 30}, 200)
	call(outsider, "POST", previews, map[string]string{"source": "draft"}, 404)
	call(editor, "POST", previews, map[string]string{"source": "staging"}, 400)
	var preview previewView
	json.Unmarshal(call(editor, "POST", previews, map[string]string{"source": "draft"}, 202), &preview)
	if preview = waitPreview(preview.ID); preview.State != "ready" || !strings.HasPrefix(preview.URL, "http://p-") || !strings.HasSuffix(preview.URL, ".preview.example.test/") ||
		!strings.Contains(preview.Log, "The site answered 200") {
		t.Fatalf("draft preview %+v", preview)
	}
	previewMu.Lock()
	if !strings.Contains(built["src/content/home.json"], "Game servers") || built["package.json"] == "" || !strings.Contains(built["spec"], `"dockerfile":"Dockerfile"`) || strings.Contains(built["spec"], `"push":true`) ||
		len(containersRun) != 1 || !strings.HasPrefix(containersRun[0], "wmi-preview-") || !strings.Contains(containersRun[0], "=wmi-preview/") {
		t.Fatalf("built %v running %v", built["spec"], containersRun)
	}
	previewMu.Unlock()
	// The same draft reuses its preview.
	var again previewView
	json.Unmarshal(call(editor, "POST", previews, map[string]string{"source": "draft"}, 200), &again)
	if again.ID != preview.ID {
		t.Fatalf("reused %+v", again)
	}
	onHost := func(host, method, path string, want int) (string, http.Header) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, nil)
		req.Host = host
		req.Header.Set("Cookie", "wmi_session=secret")
		req.Header.Set("Authorization", "Bearer secret")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s%s: %d %s", method, host, path, res.StatusCode, b)
		}
		return string(b), res.Header
	}
	previewHost := strings.TrimSuffix(strings.TrimPrefix(preview.URL, "http://"), "/")
	page, header := onHost(previewHost, "GET", "/games?id=ark", 200)
	if !strings.Contains(page, " /games?id=ark cookie= auth=</html>") || header.Get("Set-Cookie") != "" || header.Get("Access-Control-Allow-Origin") != "" ||
		!strings.Contains(header.Get("Content-Security-Policy"), "sandbox allow-scripts") || strings.Contains(header.Get("Content-Security-Policy"), "allow-same-origin") ||
		!strings.Contains(header.Get("Content-Security-Policy"), "frame-ancestors "+srv.URL) || header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("preview answer %s %v", page, header)
	}
	// HTML pages carry the preview bridge, which is served on the preview
	// host itself and posts only to the WeManageIt address that started it.
	if !strings.Contains(page, `<script src="/.well-known/wemanageit-preview/bridge.js" data-wmi-bridge></script>`) {
		t.Fatalf("no bridge in %s", page)
	}
	bridge, bridgeHeader := onHost(previewHost, "GET", "/.well-known/wemanageit-preview/bridge.js", 200)
	if !strings.Contains(bridge, `const PARENT = "`+srv.URL+`";`) || !strings.HasPrefix(bridgeHeader.Get("Content-Type"), "text/javascript") || bridgeHeader.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("bridge %v %.300s", bridgeHeader, bridge)
	}
	// Nothing of WeManageIt answers on a preview host: its API path goes to
	// the site, and other methods are refused.
	if page, _ = onHost(previewHost, "GET", "/api/websites/sites", 200); !strings.Contains(page, "/api/websites/sites cookie=") {
		t.Fatalf("API on the preview host %s", page)
	}
	onHost(previewHost, "POST", "/", 405)
	onHost("p-aaaaaaaaaaaaaaaaaaaaaaaa.preview.example.test", "GET", "/", 404)
	// Other hosts below the preview domain still reach WeManageIt.
	onHost("www.preview.example.test", "GET", "/api/websites/preview-settings", 401)
	// The live commit builds without the draft.
	json.Unmarshal(call(publisher, "POST", previews, map[string]string{"source": "live"}, 202), &preview)
	live := waitPreview(preview.ID)
	previewMu.Lock()
	if live.State != "ready" || live.Source != "live" || len(live.Commit) != 40 || built["src/content/home.json"] != "" {
		t.Fatalf("live preview %+v %v", live, built)
	}
	// A failed build says so, with the build's output.
	buildFails = true
	previewMu.Unlock()
	call(admin, "PUT", codeFile+"src/content/home.json", map[string]string{"content": "{\"title\": \"Changed\"}\n"}, 200)
	json.Unmarshal(call(editor, "POST", previews, map[string]string{"source": "draft"}, 202), &preview)
	if preview = waitPreview(preview.ID); preview.State != "failed" || !strings.Contains(preview.Error, "The build failed: exit status 1") || !strings.Contains(preview.Log, "vite exited with 1") || preview.URL != "" {
		t.Fatalf("failed preview %+v", preview)
	}
	previewMu.Lock()
	buildFails = false
	previewMu.Unlock()
	// Stopping a preview removes its container; its host then answers 404.
	call(outsider, "DELETE", previews+"/"+live.ID, nil, 404)
	call(editor, "DELETE", previews+"/"+live.ID, nil, 200)
	onHost(strings.TrimSuffix(strings.TrimPrefix(live.URL, "http://"), "/"), "GET", "/", 404)
	// Expired previews are removed by the sweep.
	if _, err = db.Exec(ctx, `UPDATE website_previews SET expires_at=now()-interval '1 second' WHERE id=$1`, again.ID); err != nil {
		t.Fatal(err)
	}
	onHost(previewHost, "GET", "/", 404)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		previewMu.Lock()
		n := len(stopped)
		previewMu.Unlock()
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expired preview not removed: %v", stopped)
		}
	}

	// Only administrators change connections, with version checks.
	update := map[string]any{"name": "Example Shop public site", "repositoryId": repo, "contentDir": "src/content", "environmentId": env, "container": "public_website", "image": "registry.example.com/acme/public_website", "version": 1}
	call(publisher, "PUT", "/api/websites/sites/"+site, update, 403)
	call(admin, "PUT", "/api/websites/sites/"+site, update, 200)
	call(admin, "PUT", "/api/websites/sites/"+site, update, 409)
	call(admin, "PUT", "/api/websites/sites/"+platform.ID(), update, 404)
	json.Unmarshal(call(editor, "GET", "/api/websites/sites/"+site, nil, 200), &got)
	if got.Name != "Example Shop public site" || got.Version != 2 || got.Role != "editor" || len(got.Domains) != 0 {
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
