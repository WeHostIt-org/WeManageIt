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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/platform"
)

// fakeGitStacks stands in for the git module: one Git Stack whose check
// returns what the test sets.
type fakeGitStacks struct {
	mu    sync.Mutex
	id    string
	check compliance.GitStackCheck
}

func (f *fakeGitStacks) GitStackList(context.Context) ([]compliance.GitStackRef, error) {
	return []compliance.GitStackRef{{ID: f.id, Name: "blog"}}, nil
}

func (f *fakeGitStacks) CheckGitStack(context.Context, string) (compliance.GitStackCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.check, nil
}

// TestGitStackDrift records a Git Stack's drift through Compliance: the
// Stack's drift summary with its categories, items pending in the grace
// period, findings once it has passed, and resolution after a redeploy.
func TestGitStackDrift(t *testing.T) {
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
	schema := "gitdrift_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{19}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	stackID := platform.ID()
	fake := &fakeGitStacks{id: stackID, check: compliance.GitStackCheck{Head: strings.Repeat("b", 40), Deployed: strings.Repeat("a", 40), Compared: strings.Repeat("a", 40),
		Directory: "/etc/komodo/repos/infra", DiskCommit: strings.Repeat("a", 40), DiskSource: "git", Behind: 3, FilesChecked: 12,
		Items: []compliance.DriftItem{
			{Key: "behind", Kind: "behind", Desired: "main at bbbbbbbbbbbb", Actual: "3 commits behind"},
			{Key: "file deploy/compose.yaml", Kind: "changed", Desired: "blob 1 in Git", Actual: "modified on the Server"},
			{Key: "env deploy/.env: DB_PASSWORD", Kind: "changed", Desired: "value from Git", Actual: "value differs on the Server"},
		}}}
	app.Compliance.GitStacks = fake
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 20 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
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
	call("POST", "/api/auth/setup", map[string]string{"username": "drift-admin", "password": "git-drift-long-password", "setupToken": "setup"}, 200)
	check := func() {
		t.Helper()
		var j struct{ ID, State, Output, Error string }
		json.Unmarshal(call("POST", "/api/stacks/"+stackID+"/drift/check", nil, 202), &j)
		for deadline := time.Now().Add(time.Minute); j.State != "failed" && j.State != "succeeded" && time.Now().Before(deadline); {
			time.Sleep(20 * time.Millisecond)
			json.Unmarshal(call("GET", "/api/jobs/"+j.ID, nil, 200), &j)
		}
		if j.State != "succeeded" {
			t.Fatalf("check %s: %s %s", j.State, j.Output, j.Error)
		}
	}
	type summary struct {
		CheckedAt *time.Time
		Behind    int
		Directory string
		Counts    map[string]int
		Items     []struct {
			Key, Category, Detector string
			Pending                 bool
		}
	}
	findings := func() int {
		var page struct {
			Items []struct {
				Check string `json:"checkId"`
				State string
			}
		}
		json.Unmarshal(call("GET", "/api/compliance/findings?asset="+url.QueryEscape("stack:"+stackID), nil, 200), &page)
		n := 0
		for _, f := range page.Items {
			if f.Check == "drift.git-stack" && f.State == "open" {
				n++
			}
		}
		return n
	}

	// Within the grace period: drift shows, no findings yet.
	check()
	var s summary
	json.Unmarshal(call("GET", "/api/stacks/"+stackID+"/drift", nil, 200), &s)
	if s.CheckedAt == nil || s.Behind != 3 || s.Directory != "/etc/komodo/repos/infra" || s.Counts["behind"] != 1 || s.Counts["files"] != 1 || s.Counts["env"] != 1 || len(s.Items) != 3 || !s.Items[0].Pending {
		t.Fatalf("summary %+v", s)
	}
	if n := findings(); n != 0 {
		t.Fatalf("%d findings within the grace period", n)
	}
	var drift []struct{ Detector, Key string }
	json.Unmarshal(call("GET", "/api/compliance/drift?detector=git-stack", nil, 200), &drift)
	if len(drift) != 3 {
		t.Fatalf("drift %+v", drift)
	}

	// Without a grace period, each item is a finding.
	var settings map[string]any
	json.Unmarshal(call("GET", "/api/compliance/settings", nil, 200), &settings)
	settings["gitStacks"] = map[string]any{"graceMinutes": 0, "behindAlertHours": 0}
	call("PUT", "/api/compliance/settings", settings, 200)
	check()
	if n := findings(); n != 3 {
		t.Fatalf("%d findings, want 3", n)
	}

	// Redeployed: the files match, it is current, and the drift resolves.
	fake.mu.Lock()
	fake.check.Items = []compliance.DriftItem{}
	fake.check.Behind = 0
	fake.mu.Unlock()
	check()
	s = summary{}
	json.Unmarshal(call("GET", "/api/stacks/"+stackID+"/drift", nil, 200), &s)
	if len(s.Items) != 0 || len(s.Counts) != 0 {
		t.Fatalf("after redeploy %+v", s)
	}
	if n := findings(); n != 0 {
		t.Fatalf("%d findings after redeploy", n)
	}
}

// TestGitStackDrift's Stack, deployed: a successful compose.deploy of a
// Git Stack checks it for drift at once (Deploy From Git), so its marker
// clears without waiting for the drift interval.
func TestDeployChecksDriftAtOnce(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// A bound for the whole test, Core's start included, which takes
	// minutes under -race on a busy machine; go test's -timeout is the
	// real limit.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "deploydrift_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{23}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	stackID, envID := platform.ID(), platform.ID()
	fake := &fakeGitStacks{id: stackID, check: compliance.GitStackCheck{Head: strings.Repeat("b", 40), Deployed: strings.Repeat("b", 40), Items: []compliance.DriftItem{}}}
	app.Compliance.GitStacks = fake
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 20 * time.Millisecond
	// Core's background work is not started: Compliance's loop queues its
	// periodic drift check of every Git Stack (this one too) once an
	// administrator exists, so a check would show up whatever the deploys
	// did. The deploy's own check goes through the jobs queue's Ended hook
	// and the dispatcher below, which need no leader.
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	b, _ := json.Marshal(map[string]string{"username": "deploy-admin", "password": "deploy-drift-long-password", "setupToken": "setup"})
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/auth/setup", bytes.NewReader(b))
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	res, err := admin.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("setup: %v %v", err, res)
	}
	res.Body.Close()
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-01','agent://'||$1::text,'{}')`, envID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'blog','')`, stackID, envID); err != nil {
		t.Fatal(err)
	}
	jobID := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,finished_at) SELECT $1,'compose.deploy',$2,'blog','deploy-admin',id,'succeeded','',now() FROM users LIMIT 1`,
		jobID, "compose:agent://"+envID+":blog"); err != nil {
		t.Fatal(err)
	}
	checked := func() bool {
		var n int
		_ = db.QueryRow(ctx, `SELECT count(*) FROM compliance_stack_checks WHERE stack_id::text=$1`, stackID).Scan(&n)
		return n > 0
	}
	// A failed deploy, or another kind, checks nothing.
	app.Jobs.Ended(jobID, "compose.deploy", "failed")
	app.Jobs.Ended(jobID, "compose.validate", "succeeded")
	time.Sleep(300 * time.Millisecond)
	if checked() {
		t.Fatal("checked after a failed deploy")
	}
	app.Jobs.Ended(jobID, "compose.deploy", "succeeded")
	for deadline := time.Now().Add(time.Minute); !checked(); {
		if time.Now().After(deadline) {
			t.Fatal("the deploy did not check the Stack for drift")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The check was the deploy's own, for this Stack alone.
	var resources []string
	rows, err := db.Query(ctx, `SELECT resource FROM jobs WHERE kind='compliance.drift'`)
	if err != nil {
		t.Fatal(err)
	}
	if resources, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || len(resources) != 1 || resources[0] != "compliance-drift:"+compliance.StackKey(stackID)+":" {
		t.Fatalf("drift checks queued: %v %v", resources, err)
	}
}
