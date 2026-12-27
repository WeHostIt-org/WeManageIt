package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/platform"
)

// TestSecretsCommits: the scan of commits is off until it is turned on,
// reads only new commits, tells the place and never the value, and what
// somebody marked stays marked.
func TestSecretsCommits(t *testing.T) {
	f := newSecretsFixture(t, "secretscommits")
	const first, second, third = "Vq7dTz4mRk9wXc2pLh6s", "Hn8vBs3jWe5yQa7tUk2m", "Zb5kWs8tGn3vQy6mHd2r"
	f.planted = append(f.planted, first, second, third)
	repo, other := platform.ID(), platform.ID()
	type commit struct{ id, path, body string }
	history := map[string][]commit{repo: {{"c1", "prod/.env", "A=1\nDB_PASSWORD=" + first + "\n"}, {"c1", "testdata/x.env", "TOKEN=" + third + "\n"}}, other: {}}
	reads := []string{}
	var broken error
	f.app.Secrets.Commits = secrets.CommitSource{
		Repositories: func(context.Context) ([]secrets.CommitRepo, error) {
			out := []secrets.CommitRepo{}
			for id := range history {
				out = append(out, secrets.CommitRepo{ID: id, Name: map[string]string{repo: "infra", other: "website"}[id], Branch: "main"})
			}
			return out, nil
		},
		Read: func(_ context.Context, id, since string, limit int, visit func(secrets.CommitText)) (secrets.CommitRead, error) {
			reads = append(reads, id+" "+since)
			if broken != nil {
				return secrets.CommitRead{}, broken
			}
			out := secrets.CommitRead{Head: since}
			seen := since == ""
			for _, c := range history[id] {
				if seen || out.Head != since && c.id == out.Head {
					lines := []int{}
					for i := range strings.Count(c.body, "\n") {
						lines = append(lines, 10+i)
					}
					visit(secrets.CommitText{Commit: c.id, URL: "https://git.example.com/infra/-/commit/" + c.id, Path: c.path, At: time.Now(), Body: c.body, Lines: lines})
					out.Head, out.Commits = c.id, out.Commits+1
				}
				if c.id == since {
					seen = true
				}
			}
			return out, nil
		},
	}
	settings := func() (s map[string]any) {
		t.Helper()
		f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
		delete(s, "pending")
		return s
	}
	set := func(change func(m map[string]any)) {
		t.Helper()
		s := settings()
		change(s)
		f.call(f.admin, "PUT", "/api/secrets/settings", s, 200)
	}
	scan := func() (out secrets.CommitScan) {
		t.Helper()
		if err := f.app.Secrets.ScanCommits(f.ctx); err != nil {
			t.Fatal(err)
		}
		body := f.call(f.admin, "GET", "/api/secret-commits", nil, 200)
		f.clean("commits", body)
		f.decode(body, &out)
		return out
	}
	// pushed is what CommitPushed notes. That one also wakes the loop of the
	// leading Core, which would read alongside this test.
	pushed := func() { f.exec(`UPDATE secret_commit_scans SET wanted=true WHERE repository_id=$1`, repo) }
	due := func() { f.exec(`UPDATE secret_commit_scans SET checked_at=now()-interval '1 day'`) }
	open := func() int {
		return f.count(`SELECT count(*) FROM alerts WHERE type=$1 AND resolved_at IS NULL`, alerts.SecretCommitted)
	}
	if out := scan(); out.Enabled || len(reads) != 0 || len(out.Items) != 0 {
		t.Fatalf("it scans while it is off: %+v %v", out, reads)
	}
	f.call(f.admin, "POST", "/api/secret-commits/scan", map[string]any{}, 409)
	s := settings()
	for k, v := range map[string]any{"commitMinutes": 0, "commitLimit": 1001, "commitExclude": strings.Repeat("a\n", 101)} {
		old := s[k]
		s[k] = v
		if body := f.call(f.admin, "PUT", "/api/secrets/settings", s, 400); strings.Contains(string(body), "Invalid request body") {
			t.Errorf("%s: %s", k, body)
		}
		s[k] = old
	}
	set(func(m map[string]any) { m["commitScan"], m["commitExclude"] = true, "testdata/" })
	out := scan()
	if len(out.Items) != 1 || len(out.Repositories) != 2 {
		t.Fatalf("%+v", out)
	}
	x := out.Items[0]
	if x.Repository != "infra" || x.Path != "prod/.env" || x.Line != 11 || x.Commit != "c1" || x.Status != "open" || x.Kind != "password" || !strings.HasSuffix(x.URL, "/c1") {
		t.Fatalf("%+v", x)
	}
	if open() != 1 {
		t.Fatal("no alert")
	}
	// Nothing is due; then only what is new is read.
	reads = nil
	if scan(); len(reads) != 0 {
		t.Fatalf("read again at once: %v", reads)
	}
	history[repo] = append(history[repo], commit{"c2", "main.go", "const apiKey = \"" + second + "\"\n"}, commit{"c2", "prod/.env", "DB_PASSWORD=" + first + "\n"})
	pushed()
	if out = scan(); len(reads) != 1 || reads[0] != repo+" c1" || len(out.Items) != 2 {
		t.Fatalf("after a push: %v %+v", reads, out.Items)
	}
	// Another Core reads this repository: it is left for that one.
	// The scan above let go of its lock by closing the connection, which
	// PostgreSQL may notice a moment later.
	var lock *pgx.Conn
	waitFor(t, func() bool {
		var err error
		if lock, err = platform.LockConn(f.ctx, f.app.Auth.DB, secrets.CommitLock(repo), false); err != nil {
			t.Fatalf("take the lock: %v", err)
		}
		return lock != nil
	})
	reads = nil
	pushed()
	if scan(); len(reads) != 0 {
		t.Fatalf("two Cores read a repository at once: %v", reads)
	}
	if _, err := lock.Exec(f.ctx, `SELECT pg_advisory_unlock_all()`); err != nil {
		t.Fatal(err)
	}
	_ = lock.Close(f.ctx)
	if scan(); len(reads) != 1 {
		t.Fatalf("the push was forgotten: %v", reads)
	}
	// One whose lock cannot be taken does not hold up the others, and is
	// read later.
	for _, stuck := range []string{repo, other} {
		due()
		f.app.Secrets.LockRepository = func(ctx context.Context, key string) (*pgx.Conn, error) {
			if key == secrets.CommitLock(stuck) {
				return nil, errors.New("too many connections")
			}
			return platform.LockConn(ctx, f.app.Auth.DB, key, false)
		}
		reads = nil
		if scan(); len(reads) != 1 || strings.HasPrefix(reads[0], stuck) {
			t.Fatalf("with one lock out of reach: %v", reads)
		}
		f.app.Secrets.LockRepository, reads = nil, nil
		if scan(); len(reads) != 1 || !strings.HasPrefix(reads[0], stuck) {
			t.Fatalf("it is not read later: %v", reads)
		}
	}
	mark := func(id, status, note string, want int) {
		t.Helper()
		f.clean("mark", f.call(f.admin, "POST", "/api/secret-commits/"+id+"/status", map[string]any{"status": status, "note": note}, want))
	}
	mark(x.ID, "gone", "", 400)
	mark(x.ID, "accepted", "", 400)
	mark(platform.ID(), "rotated", "", 404)
	mark(x.ID, "rotated", "Changed. password="+first, 200)
	for _, i := range out.Items {
		if i.ID != x.ID {
			mark(i.ID, "false_positive", "", 200)
		}
	}
	if open() != 0 {
		t.Fatal("the alert stays open")
	}
	if f.count(`SELECT count(*) FROM audit WHERE action='secret.commit.status' AND resource='infra' AND details->'after'->>'path'='prod/.env'`) != 1 {
		t.Error("the audit trail does not tell the repository from the path")
	}
	// Reading everything again keeps the marks.
	f.exec(`UPDATE secret_commit_scans SET head='',wanted=true`)
	if out = scan(); len(out.Items) != 2 || slices.ContainsFunc(out.Items, func(x secrets.CommitFinding) bool { return x.Status == "open" }) || open() != 0 {
		t.Fatalf("a mark was lost: %+v", out.Items)
	}
	// A repository that does not answer says why and starts there again.
	broken = errors.New("Git operation failed")
	due()
	if out = scan(); out.Repositories[0].Error != "Git operation failed" || out.Repositories[0].Head != "c2" {
		t.Fatalf("%+v", out.Repositories)
	}
	broken = nil
	// One that is left out is not read.
	f.call(f.admin, "PUT", "/api/secret-commits/repositories/"+repo, map[string]any{"excluded": true}, 200)
	f.call(f.admin, "PUT", "/api/secret-commits/repositories/x", map[string]any{"excluded": true}, 404)
	f.call(f.admin, "POST", "/api/secret-commits/scan", map[string]any{"repositoryId": repo}, 404)
	due()
	reads = nil
	if scan(); slices.ContainsFunc(reads, func(r string) bool { return strings.HasPrefix(r, repo) }) {
		t.Fatalf("a repository that is left out was read: %v", reads)
	}
	// One that is gone takes its findings along.
	delete(history, repo)
	due()
	if out = scan(); len(out.Items) != 0 || len(out.Repositories) != 1 {
		t.Fatalf("%+v", out)
	}
	for _, role := range []string{"viewer", "operator"} {
		c := f.user("commits-"+role, role)
		f.call(c, "GET", "/api/secret-commits", nil, 403)
		f.call(c, "POST", "/api/secret-commits/scan", map[string]any{}, 403)
		f.call(c, "PUT", "/api/secret-commits/repositories/"+repo, map[string]any{"excluded": true}, 403)
		f.call(c, "POST", "/api/secret-commits/"+x.ID+"/status", map[string]any{"status": "open"}, 403)
	}
	for _, action := range []string{"secret.commit.status", "secret.commit.repository"} {
		if f.count(`SELECT count(*) FROM audit WHERE action=$1`, action) == 0 {
			t.Errorf("no record of %s", action)
		}
	}
	// A push is read by the loop, without waiting for its next round.
	f.exec(`UPDATE secret_commit_scans SET checked_at=now(),wanted=false`)
	f.app.Secrets.CommitPushed(f.ctx, other)
	waitFor(t, func() bool {
		return f.count(`SELECT count(*) FROM secret_commit_scans WHERE repository_id=$1 AND wanted`, other) == 0
	})
	f.sweep()
}

// TestSecretsInLogs: what the scan of logs recognised is listed with the
// secret's name for administrators, until it is old or the value changed.
func TestSecretsInLogs(t *testing.T) {
	f := newSecretsFixture(t, "secretsinlogs")
	id := f.secret("LOGGED_TOKEN", "Jw6tRz9bVn3xKq8mHs4pYd2c").ID
	f.secret("SHORT_TOKEN", "Kx7!pQ2w")
	known, err := f.app.Secrets.KnownValues(f.ctx)
	if err != nil || len(known) == 0 {
		t.Fatalf("%d known values, %v", len(known), err)
	}
	for _, k := range known {
		if len(k.Value) < 16 {
			t.Error("a short value may be guessed through a log")
		}
	}
	note := func(at time.Time) {
		t.Helper()
		if err := f.app.Secrets.NoteLogged(f.ctx, []secrets.Logged{{ID: id, Server: f.env, Origin: "container api", At: at}, {ID: platform.ID(), At: at}}); err != nil {
			t.Fatal(err)
		}
	}
	list := func() (out secrets.Exposures) {
		body := f.call(f.admin, "GET", "/api/secret-exposures", nil, 200)
		f.clean("exposures", body)
		f.decode(body, &out)
		out.Items = slices.DeleteFunc(out.Items, func(x secrets.Exposure) bool { return x.Kind != "log" })
		return out
	}
	now := time.Now()
	note(now)
	note(now.Add(-time.Hour))
	got := list().Items
	if len(got) != 1 || got[0].SecretName != "LOGGED_TOKEN" || got[0].Place != "container api" || got[0].SeenAt.Before(now.Add(-time.Minute)) {
		t.Fatalf("%+v", got)
	}
	// The search of files does not take it away.
	if err := f.app.Secrets.Search(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(list().Items) != 1 {
		t.Fatal("the search removed it")
	}
	if err := f.app.Secrets.DropLogged(f.ctx, 1); err != nil || len(list().Items) != 1 {
		t.Fatalf("a new one was dropped (%v)", err)
	}
	f.exec(`UPDATE secret_exposures SET seen_at=now()-interval '2 days' WHERE kind='log'`)
	if err := f.app.Secrets.DropLogged(f.ctx, 1); err != nil || len(list().Items) != 0 {
		t.Fatalf("an old one stays (%v)", err)
	}
	// One of the value before the last change says nothing about this one.
	note(now)
	f.exec(`UPDATE secret_inventory SET changed_at=now()+interval '1 minute'`)
	if err := f.app.Secrets.DropLogged(f.ctx, 30); err != nil || len(list().Items) != 0 {
		t.Fatalf("one of an old value stays (%v)", err)
	}
	f.sweep()
}
