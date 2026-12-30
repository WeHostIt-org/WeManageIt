package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"wemanageit/internal/modules/environments"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

type fixture struct {
	m       *Module
	mux     *http.ServeMux
	user    platform.User
	trigger Trigger
	secret  string
}

func TestVersionedManagementAndHistoryPagination(t *testing.T) {
	f := setup(t, "github")
	ctx := context.Background()
	for i := 0; i < 51; i++ {
		id := fmt.Sprint(i)
		if err := f.m.record(ctx, f.trigger.ID, id, id, push{Ref: "refs/heads/other"}, "ignored", "Other branch", ""); err != nil {
			t.Fatal(err)
		}
	}
	var page struct {
		Items      []Delivery
		NextCursor int64
	}
	json.Unmarshal(f.request(t, "GET", "/api/webhooks/"+f.trigger.ID+"/deliveries", nil, 200), &page)
	if len(page.Items) != 50 || page.NextCursor == 0 {
		t.Fatal(page)
	}
	var older struct {
		Items      []Delivery
		NextCursor int64
	}
	json.Unmarshal(f.request(t, "GET", fmt.Sprintf("/api/webhooks/%s/deliveries?before=%d", f.trigger.ID, page.NextCursor), nil, 200), &older)
	if len(older.Items) != 1 || older.NextCursor != 0 || older.Items[0].Sequence >= page.NextCursor {
		t.Fatal(older)
	}
	f.request(t, "GET", "/api/webhooks/"+f.trigger.ID+"/deliveries?before=-1", nil, 400)
	f.trigger.Enabled = false
	f.request(t, "PUT", "/api/webhooks/"+f.trigger.ID, f.trigger, 200)
	f.request(t, "PUT", "/api/webhooks/"+f.trigger.ID, f.trigger, 409)
	f.request(t, "DELETE", "/api/webhooks/"+f.trigger.ID, map[string]int{"version": f.trigger.Version}, 409)
	f.request(t, "DELETE", "/api/webhooks/"+f.trigger.ID, map[string]int{"version": f.trigger.Version + 1}, 200)
	var n int
	if err := f.m.DB.QueryRow(ctx, `SELECT count(*) FROM webhook_deliveries`).Scan(&n); err != nil || n != 0 {
		t.Fatal("history not deleted", n, err)
	}
}

func setup(t *testing.T, provider string) fixture {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	schema := "webhook_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); root.Close() })
	// The fixture repository is not reachable; branch ancestry has its own tests.
	verify := verifyCommit
	verifyCommit = func(*Module, context.Context, string, string) error { return nil }
	t.Cleanup(func() { verifyCommit = verify })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{8}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	env := &environments.Module{DB: db, Vault: vault}
	stack := &stacks.Module{DB: db, Vault: vault, Environments: env, Jobs: queue}
	git, err := gitmodule.New(ctx, db, vault, queue, env, stack)
	if err != nil {
		t.Fatal(err)
	}
	prepare := func(ctx context.Context, t Trigger, commit string, u platform.User) (jobs.Prepared, []Guard, error) {
		p, _, e := git.PrepareWebhook(ctx, t.RepositoryID, t.Action, commit, t.TargetID, u)
		return p, nil, e
	}
	m, err := New(ctx, db, vault, queue, git, prepare)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault, queue, git, prepare); err != nil {
		t.Fatal("migration not reentrant", err)
	}
	mux := http.NewServeMux()
	git.Register(mux, mux)
	m.Register(mux, mux)
	queue.Register(mux)
	user := platform.User{ID: platform.ID(), Username: "hooks-admin", Role: "admin"}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'unused','admin')`, user.ID, user.Username); err != nil {
		t.Fatal(err)
	}
	f := fixture{m: m, mux: mux, user: user}
	var repo struct{ ID string }
	json.Unmarshal(f.request(t, "POST", "/api/git/repositories", gitmodule.Repo{Name: "services", URL: "https://git.example.org/team/services.git", Provider: provider, Branch: "main"}, 200), &repo)
	json.Unmarshal(f.request(t, "POST", "/api/webhooks", Trigger{Name: "deploy-main", RepositoryID: repo.ID, Action: "git.sync", Enabled: true}, 200), &f.trigger)
	var secret struct {
		Secret  string
		Version int
	}
	json.Unmarshal(f.request(t, "POST", "/api/webhooks/"+f.trigger.ID+"/secret", map[string]int{"version": f.trigger.Version}, 200), &secret)
	f.secret = secret.Secret
	f.trigger.Version = secret.Version
	return f
}
func (f fixture) request(t *testing.T, method, path string, body any, want int) []byte {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), f.user))
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: %d want %d %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func payload(commit, branch string) []byte {
	b, _ := json.Marshal(map[string]any{"ref": "refs/heads/" + branch, "after": commit, "repository": map[string]string{"clone_url": "https://git.example.org/team/services.git"}, "project": map[string]string{"git_http_url": "https://git.example.org/team/services.git"}})
	return b
}
func (f fixture) push(provider, id, secret string, b []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/hooks/automation/"+f.trigger.ID, bytes.NewReader(b))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(b)
	signature := hex.EncodeToString(mac.Sum(nil))
	switch provider {
	case "github":
		r.Header.Set("X-Github-Event", "push")
		r.Header.Set("X-Github-Delivery", id)
		r.Header.Set("X-Hub-Signature-256", "sha256="+signature)
	case "gitlab":
		r.Header.Set("X-Gitlab-Event", "Push Hook")
		r.Header.Set("X-Gitlab-Event-UUID", id)
		r.Header.Set("X-Gitlab-Token", secret)
	case "gitea":
		r.Header.Set("X-Gitea-Event", "push")
		r.Header.Set("X-Gitea-Delivery", id)
		r.Header.Set("X-Gitea-Signature", signature)
	case "forgejo":
		r.Header.Set("X-Forgejo-Event", "push")
		r.Header.Set("X-Forgejo-Delivery", id)
		r.Header.Set("X-Forgejo-Signature", signature)
	}
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	return w
}
func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("got %d want %d %s", w.Code, want, w.Body.String())
	}
}
func TestProvidersAcceptanceReplayAndBusy(t *testing.T) {
	for _, provider := range []string{"github", "gitlab", "gitea", "forgejo"} {
		t.Run(provider, func(t *testing.T) {
			f := setup(t, provider)
			b := payload(strings.Repeat("a", 40), "main")
			status(t, f.push(provider, "bad", "wrong", b), 404)
			w := f.push(provider, "first", f.secret, b)
			status(t, w, 202)
			var j jobs.Job
			json.Unmarshal(w.Body.Bytes(), &j)
			if j.ID == "" {
				t.Fatal(w.Body.String())
			}
			status(t, f.push(provider, "again", f.secret, b), 200)
			var n int
			f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&n)
			if n != 1 {
				t.Fatal("duplicate queued", n)
			}
			var sealed string
			f.m.DB.QueryRow(context.Background(), `SELECT payload FROM jobs WHERE id=$1`, j.ID).Scan(&sealed)
			clear, err := f.m.Vault.Open(sealed)
			if err != nil || !strings.Contains(clear, strings.Repeat("a", 40)) || strings.Contains(sealed, strings.Repeat("a", 40)) {
				t.Fatal("commit snapshot not encrypted", err)
			}
			second := payload(strings.Repeat("b", 40), "main")
			status(t, f.push(provider, "first", f.secret, second), 409)
			status(t, f.push(provider, "second", f.secret, second), 409)
			f.request(t, "POST", "/api/jobs/"+j.ID+"/cancel", nil, 200)
			status(t, f.push(provider, "second", f.secret, second), 202)
			var history struct{ Items []Delivery }
			json.Unmarshal(f.request(t, "GET", "/api/webhooks/"+f.trigger.ID+"/deliveries", nil, 200), &history)
			if len(history.Items) != 2 || history.Items[0].Outcome != "accepted" {
				t.Fatal(history)
			}
		})
	}
}
func TestFilteringAndSecretLifecycle(t *testing.T) {
	f := setup(t, "github")
	b := payload(strings.Repeat("a", 40), "main")
	for i, b := range [][]byte{payload(strings.Repeat("a", 40), "other"), payload(strings.Repeat("0", 40), "main"), bytes.ReplaceAll(b, []byte("team/services"), []byte("other/services"))} {
		status(t, f.push("github", string(rune('a'+i)), f.secret, b), 202)
	}
	status(t, f.push("github", "short", f.secret, payload("abcd", "main")), 400)
	status(t, f.push("github", "json", f.secret, []byte("{")), 400)
	status(t, f.push("github", "large", f.secret, bytes.Repeat([]byte("x"), 1<<20+1)), 413)
	var n int
	f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&n)
	if n != 0 {
		t.Fatal(n)
	}
	list := f.request(t, "GET", "/api/webhooks", nil, 200)
	if bytes.Contains(list, []byte(f.secret)) {
		t.Fatal("secret leaked")
	}
	var stored string
	f.m.DB.QueryRow(context.Background(), `SELECT secret FROM webhook_triggers WHERE id=$1`, f.trigger.ID).Scan(&stored)
	if stored == f.secret {
		t.Fatal("plaintext secret")
	}
	f.request(t, "POST", "/api/webhooks/"+f.trigger.ID+"/secret", map[string]int{"version": 1}, 409)
	f.request(t, "POST", "/api/webhooks/"+f.trigger.ID+"/secret", map[string]int{"version": f.trigger.Version}, 200)
	status(t, f.push("github", "old", f.secret, b), 404)
	f.user.Role = "viewer"
	f.request(t, "GET", "/api/webhooks", nil, 403)
}
func TestConcurrentDuplicates(t *testing.T) {
	f := setup(t, "github")
	b := payload(strings.Repeat("c", 40), "main")
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- f.push("github", "same", f.secret, b).Code }()
	}
	wg.Wait()
	close(codes)
	accepted := 0
	for code := range codes {
		if code == 202 {
			accepted++
		} else if code != 200 {
			t.Fatal(code)
		}
	}
	if accepted != 1 {
		t.Fatal("accepted", accepted)
	}
}
func TestAcceptanceRechecksMutableState(t *testing.T) {
	for _, change := range []string{"disable", "rotate", "repository", "owner", "target"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t, "github")
			original := f.m.Prepare
			f.m.Prepare = func(ctx context.Context, tr Trigger, commit string, u platform.User) (jobs.Prepared, []Guard, error) {
				p, g, e := original(ctx, tr, commit, u)
				if e != nil {
					return p, g, e
				}
				switch change {
				case "disable":
					_, e = f.m.DB.Exec(ctx, `UPDATE webhook_triggers SET enabled=false,version=version+1 WHERE id=$1`, tr.ID)
				case "rotate":
					_, e = f.m.DB.Exec(ctx, `UPDATE webhook_triggers SET secret='changed',version=version+1 WHERE id=$1`, tr.ID)
				case "repository":
					_, e = f.m.DB.Exec(ctx, `UPDATE git_repositories SET version=version+1 WHERE id=$1`, tr.RepositoryID)
				case "owner":
					_, e = f.m.DB.Exec(ctx, `UPDATE users SET role='viewer' WHERE id=$1`, u.ID)
				case "target":
					g = []Guard{{Table: "stacks", ID: platform.ID(), Version: 1}}
				}
				return p, g, e
			}
			want := 409
			if change == "owner" {
				want = 403
			}
			status(t, f.push("github", "race", f.secret, payload(strings.Repeat("d", 40), "main")), want)
			var n int
			f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&n)
			if n != 0 {
				t.Fatal("race queued", n)
			}
		})
	}
}

func TestChangeWindowDefersDeliveries(t *testing.T) {
	f := setup(t, "github")
	asked := ""
	reason := "Outside the change window"
	f.m.Defer = func(_ context.Context, action, repository, target string) (string, error) {
		asked = action + ":" + repository
		return reason, nil
	}
	commit := strings.Repeat("e", 40)
	body := payload(commit, "main")
	w := f.push("github", "delivery-1", f.secret, body)
	status(t, w, 202)
	if !strings.Contains(w.Body.String(), `"status":"deferred"`) || asked != "git.sync:"+f.trigger.RepositoryID {
		t.Fatalf("deferral: %s asked=%s", w.Body.String(), asked)
	}
	var jobsQueued int
	f.m.DB.QueryRow(context.Background(), `SELECT count(*) FROM jobs`).Scan(&jobsQueued)
	var page struct{ Items []Delivery }
	json.Unmarshal(f.request(t, "GET", "/api/webhooks/"+f.trigger.ID+"/deliveries", nil, 200), &page)
	if jobsQueued != 0 || len(page.Items) != 1 || page.Items[0].Outcome != "deferred" || page.Items[0].Detail != reason {
		t.Fatalf("jobs=%d deliveries=%+v", jobsQueued, page.Items)
	}
	// A redelivery inside the window is accepted normally.
	reason = ""
	status(t, f.push("github", "delivery-1", f.secret, body), 202)
	json.Unmarshal(f.request(t, "GET", "/api/webhooks/"+f.trigger.ID+"/deliveries", nil, 200), &page)
	if len(page.Items) != 1 || page.Items[0].Outcome != "accepted" || page.Items[0].JobID == "" {
		t.Fatalf("redelivery: %+v", page.Items)
	}
}

func TestPushRunsAnAction(t *testing.T) {
	f := setup(t, "github")
	ctx, action := context.Background(), platform.ID()
	if _, err := f.m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS actions(id uuid PRIMARY KEY,version int NOT NULL DEFAULT 1)`); err != nil {
		t.Fatal(err)
	}
	trigger := Trigger{Name: "Run it", RepositoryID: f.trigger.RepositoryID, Action: "action.run", TargetID: action, Enabled: true, Version: f.trigger.Version}
	f.request(t, "PUT", "/api/webhooks/"+f.trigger.ID, trigger, 400)
	if _, err := f.m.DB.Exec(ctx, `INSERT INTO actions(id) VALUES($1)`, action); err != nil {
		t.Fatal(err)
	}
	f.request(t, "PUT", "/api/webhooks/"+f.trigger.ID, trigger, 200)
	var got Push
	var refused error
	version := 1
	f.m.PrepareAction = func(_ context.Context, id string, p Push) (Start, []Guard, error) {
		if got = p; id != action {
			t.Errorf("Action %s", id)
		}
		return func(ctx context.Context, tx pgx.Tx, u platform.User) (string, error) {
			if refused != nil {
				return "", refused
			}
			j, err := f.m.Jobs.EnqueueTx(ctx, tx, u, "git.sync", "action-run:"+platform.ID(), "Action: Test", map[string]string{})
			return j.ID, err
		}, []Guard{{Table: "actions", ID: id, Version: version}}, nil
	}
	// Each push has its own run, also while the one before still waits.
	var j jobs.Job
	for _, c := range []string{"a", "b"} {
		w := f.push("github", c, f.secret, payload(strings.Repeat(c, 40), "main"))
		status(t, w, 202)
		if json.Unmarshal(w.Body.Bytes(), &j); j.ID == "" || j.Label != "Action: Test" || got != (Push{"services", "main", strings.Repeat(c, 40)}) {
			t.Fatalf("%s for %+v", w.Body, got)
		}
	}
	// One that may not run is refused, and says why.
	refused = errors.New("changed by somebody else")
	c := payload(strings.Repeat("c", 40), "main")
	status(t, f.push("github", "c", f.secret, c), 409)
	refused, version = nil, 2
	status(t, f.push("github", "c", f.secret, c), 409)
	var history struct{ Items []Delivery }
	json.Unmarshal(f.request(t, "GET", "/api/webhooks/"+f.trigger.ID+"/deliveries", nil, 200), &history)
	if len(history.Items) != 3 || history.Items[0].Outcome != "blocked" || !strings.Contains(history.Items[0].Detail, "somebody else") {
		t.Fatalf("%+v", history.Items)
	}
}
