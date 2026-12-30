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
	"slices"
	"strings"
	"testing"
	"time"

	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/platform"
)

// TestRepositoryUsagesCoverEveryForeignKey compares the foreign keys the
// whole application creates to git_repositories and git_accounts with the
// tables the usages queries read. A new table that blocks a delete must be
// added to the usages query, or deleting a repository fails without naming
// what uses it.
func TestRepositoryUsagesCoverEveryForeignKey(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "gitusages_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{14}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	repository, account := gitmodule.UsageColumns()
	for target, covered := range map[string][]string{"git_repositories": repository, "git_accounts": account} {
		rows, err := db.Query(ctx, `SELECT kcu.table_name||'.'||kcu.column_name,rc.delete_rule
 FROM information_schema.referential_constraints rc
 JOIN information_schema.key_column_usage kcu ON kcu.constraint_schema=rc.constraint_schema AND kcu.constraint_name=rc.constraint_name
 JOIN information_schema.constraint_column_usage ccu ON ccu.constraint_schema=rc.unique_constraint_schema AND ccu.constraint_name=rc.unique_constraint_name
 WHERE rc.constraint_schema=$1 AND ccu.table_name=$2`, schema, target)
		if err != nil {
			t.Fatal(err)
		}
		blocking := 0
		for rows.Next() {
			var column, rule string
			if err = rows.Scan(&column, &rule); err != nil {
				t.Fatal(err)
			}
			// Cascading and nulling references never block a delete.
			if rule == "CASCADE" || rule == "SET NULL" || rule == "SET DEFAULT" {
				continue
			}
			blocking++
			if !slices.Contains(covered, column) {
				t.Errorf("%s references %s (ON DELETE %s) but the usages query does not list it: add it to the usage sources in internal/modules/git/usages.go", column, target, rule)
			}
		}
		rows.Close()
		if blocking < len(covered) {
			t.Errorf("%s: %d blocking references found, %d covered; a source table may have been renamed", target, blocking, len(covered))
		}
	}

	// The endpoints over the full application: a Git Stack and a Checkout
	// keep the repository, and it keeps its account.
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
	call("POST", "/api/auth/setup", map[string]string{"username": "git-admin", "password": "git-usages-long-password", "setupToken": "setup"}, 200)
	var env, acct, repo struct{ ID string }
	json.Unmarshal(call("POST", "/api/environments", map[string]any{"name": "edge", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200), &env)
	json.Unmarshal(call("POST", "/api/git/accounts", map[string]any{"name": "work", "address": "https://git.example.org/team", "username": "reader", "token": "t"}, 200), &acct)
	json.Unmarshal(call("POST", "/api/git/repositories", map[string]any{"name": "compose-files", "url": "https://git.example.org/team/compose.git", "provider": "gitlab", "accountId": acct.ID, "branch": "main", "composePath": "compose.yaml"}, 200), &repo)
	stack, checkout := platform.ID(), platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition,repository_id) VALUES($1,$2,'blog','',$3)`, stack, env.ID, repo.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO checkouts(id,name,repository_id,environment_id,owner_id) SELECT $1,'blog-files',$2,$3,id FROM users LIMIT 1`, checkout, repo.ID, env.ID); err != nil {
		t.Fatal(err)
	}
	var used gitmodule.Usages
	json.Unmarshal(call("GET", "/api/git/repositories/"+repo.ID+"/usages", nil, 200), &used)
	if len(used.Items) != 2 || used.Items[0].Kind != "stack" || used.Items[1].Kind != "checkout" || used.Items[1].Route != "#Checkouts" {
		t.Fatalf("usages %+v", used)
	}
	var blocked struct {
		Error  string
		Usages gitmodule.Usages
	}
	json.Unmarshal(call("DELETE", "/api/git/repositories/"+repo.ID, nil, 409), &blocked)
	if blocked.Error != "Repository is used by 1 Stack and 1 Checkout. Remove or reassign them first." || len(blocked.Usages.Items) != 2 {
		t.Fatalf("blocked %+v", blocked)
	}
	json.Unmarshal(call("GET", "/api/git/accounts/"+acct.ID+"/usages", nil, 200), &used)
	if len(used.Items) != 1 || used.Items[0].ID != repo.ID {
		t.Fatalf("account usages %+v", used)
	}
	call("DELETE", "/api/git/accounts/"+acct.ID, nil, 409)
	if _, err = db.Exec(ctx, `DELETE FROM checkouts WHERE id=$1; `, checkout); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `DELETE FROM stacks WHERE id=$1`, stack); err != nil {
		t.Fatal(err)
	}
	call("DELETE", "/api/git/repositories/"+repo.ID, nil, 200)
	call("DELETE", "/api/git/accounts/"+acct.ID, nil, 200)
}
