package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// TestRepositoryMove merges a duplicate repository record (the same remote,
// written another way) into the kept one: the preview names what moves, the
// move keeps the deployed commit, redeploys nothing, is audited per item and
// offers the emptied repository for removal without removing it.
func TestRepositoryMove(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "repomove_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{29}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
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
	call("POST", "/api/auth/setup", map[string]string{"username": "move-admin", "password": "repo-move-long-password", "setupToken": "setup"}, 200)
	var env, acct, kept, dup struct{ ID string }
	json.Unmarshal(call("POST", "/api/environments", map[string]any{"name": "edge", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200), &env)
	json.Unmarshal(call("POST", "/api/git/accounts", map[string]any{"name": "work", "address": "https://git.example.org/team", "username": "reader", "token": "t"}, 200), &acct)
	json.Unmarshal(call("POST", "/api/git/repositories", map[string]any{"name": "compose", "url": "https://git.example.org/team/compose.git", "provider": "gitlab", "accountId": acct.ID, "branch": "main", "composePath": "compose.yaml"}, 200), &kept)
	json.Unmarshal(call("POST", "/api/git/repositories", map[string]any{"name": "compose-imported", "url": "https://git.example.org/team/compose/", "provider": "gitlab", "branch": "main", "composePath": "compose.yaml"}, 200), &dup)

	var listed []gitmodule.Repo
	json.Unmarshal(call("GET", "/api/git/repositories", nil, 200), &listed)
	if len(listed) != 2 || listed[0].Remote != "git.example.org/team/compose" || listed[0].Remote != listed[1].Remote {
		t.Fatalf("remotes %+v", listed)
	}

	// A Git Stack deployed from the duplicate at a commit, and a Checkout.
	stack, checkout := platform.ID(), platform.ID()
	deployed := strings.Repeat("a", 40)
	config, _ := json.Marshal(map[string]any{"source": "git", "files": []any{}, "hostFiles": []any{}, "bindings": map[string]any{}, "arguments": map[string]any{},
		"ignoredServices": []any{}, "git": map[string]any{"repositoryId": dup.ID, "branch": "production", "commit": "", "runDirectory": "apps/blog", "filePaths": []string{"compose.yaml"}}})
	if _, err = db.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,configuration,repository_id,git_commit,version) VALUES($1,$2,'blog',$3,$4,$5,$6,3)`,
		stack, env.ID, vault.Seal(""), vault.Seal(string(config)), dup.ID, deployed); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO checkouts(id,name,repository_id,environment_id,owner_id) SELECT $1,'blog-files',$2,$3,id FROM users LIMIT 1`, checkout, dup.ID, env.ID); err != nil {
		t.Fatal(err)
	}

	call("POST", "/api/git/repository-moves", map[string]any{"target": kept.ID}, 400)
	call("POST", "/api/git/repository-moves", map[string]any{"target": dup.ID, "from": dup.ID}, 400)
	var plan gitmodule.MovePlan
	json.Unmarshal(call("POST", "/api/git/repository-moves", map[string]any{"target": kept.ID, "from": dup.ID}, 200), &plan)
	if plan.Applied || len(plan.Items) != 2 {
		t.Fatalf("preview %+v", plan)
	}
	byKind := map[string]gitmodule.MoveItem{}
	for _, it := range plan.Items {
		byKind[it.Kind] = it
	}
	if s := byKind["stack"]; s.State != "ready" || !s.SameRemote || !s.KeepsCommit || s.NeedsDeploy || s.Branch != "production" || s.RunDirectory != "apps/blog" || s.FromName != "compose-imported" {
		t.Fatalf("stack preview %+v", s)
	}
	if c := byKind["checkout"]; c.State != "ready" || !c.SameRemote {
		t.Fatalf("checkout preview %+v", c)
	}
	var repoOf string
	db.QueryRow(ctx, `SELECT repository_id::text FROM stacks WHERE id=$1`, stack).Scan(&repoOf)
	if repoOf != dup.ID {
		t.Fatal("the preview moved the Stack")
	}

	json.Unmarshal(call("POST", "/api/git/repository-moves", map[string]any{"target": kept.ID, "from": dup.ID, "apply": true}, 200), &plan)
	for _, it := range plan.Items {
		if it.State != "moved" {
			t.Fatalf("not moved %+v", it)
		}
	}
	if len(plan.Unused) != 1 || plan.Unused[0].ID != dup.ID {
		t.Fatalf("unused %+v", plan.Unused)
	}
	var version int
	var commit, checkoutRepo string
	db.QueryRow(ctx, `SELECT repository_id::text,version,git_commit FROM stacks WHERE id=$1`, stack).Scan(&repoOf, &version, &commit)
	db.QueryRow(ctx, `SELECT repository_id::text FROM checkouts WHERE id=$1`, checkout).Scan(&checkoutRepo)
	if repoOf != kept.ID || checkoutRepo != kept.ID || version != 4 || commit != deployed {
		t.Fatalf("after the move: stack %s v%d commit %q, checkout %s", repoOf, version, commit, checkoutRepo)
	}
	var stored string
	db.QueryRow(ctx, `SELECT configuration FROM stacks WHERE id=$1`, stack).Scan(&stored)
	opened, _ := vault.Open(stored)
	if !strings.Contains(opened, `"repositoryId":"`+kept.ID+`"`) || !strings.Contains(opened, `"branch":"production"`) {
		t.Fatalf("configuration %s", opened)
	}
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='git.repository.move' AND outcome='from compose-imported to compose'`).Scan(&audited)
	if audited != 2 {
		t.Fatalf("%d move audit entries", audited)
	}
	var jobs int
	db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind LIKE 'compose.%'`).Scan(&jobs)
	if jobs != 0 {
		t.Fatalf("the move queued %d Compose jobs", jobs)
	}
	// The emptied duplicate stays until removed with the usual confirmation.
	call("GET", "/api/git/repositories/"+dup.ID+"/usages", nil, 200)
	call("DELETE", "/api/git/repositories/"+dup.ID, nil, 200)
	// Moving the Stack by itself again is refused as already there.
	json.Unmarshal(call("POST", "/api/git/repository-moves", map[string]any{"target": kept.ID, "stacks": []string{stack}}, 200), &plan)
	if len(plan.Items) != 1 || plan.Items[0].State != "blocked" {
		t.Fatalf("second move %+v", plan.Items)
	}
}
