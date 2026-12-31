package cipipelines

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

const (
	gitlabID = "00000000-0000-0000-0000-0000000000a1"
	githubID = "00000000-0000-0000-0000-0000000000b1"
	giteaID  = "00000000-0000-0000-0000-0000000000c1"
	userID   = "00000000-0000-0000-0000-0000000000d1"
)

// bench is the module on real Git accounts whose servers are one simulated
// server.
type bench struct {
	t      *testing.T
	m      *Module
	db     *pgxpool.Pool
	now    time.Time
	rights []string

	mu      sync.Mutex
	asked   []string
	answers map[string]any // "METHOD path" without the query
}

func newBench(t *testing.T) *bench {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "cipipelines_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	b := &bench{t: t, db: db, now: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), answers: map[string]any{}}
	server := httptest.NewTLSServer(http.HandlerFunc(b.forge))
	t.Cleanup(server.Close)

	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	env := &environments.Module{DB: db, Vault: vault}
	accounts, err := git.New(ctx, db, vault, queue, env, &stacks.Module{DB: db, Vault: vault, Environments: env, Jobs: queue})
	if err != nil {
		t.Fatal(err)
	}
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}))
	for _, a := range [][4]string{{gitlabID, "Our GitLab", "https://gitlab.com", "/lab"}, {githubID, "GitHub", "https://github.com", "/hub"}, {giteaID, "Gitea", server.URL, ""}} {
		c := git.Credential{Token: "token-" + a[1], CA: ca}
		if a[3] != "" {
			c.API = server.URL + a[3]
		}
		raw, _ := json.Marshal(c)
		if _, err = db.Exec(ctx, `INSERT INTO git_accounts(id,name,address,username,secret) VALUES($1,$2,$3,'x',$4)`, a[0], a[1], a[2], vault.Seal(string(raw))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'ana','unused','viewer')`, userID); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the schema is repeatable
		if b.m, err = New(ctx, db, accounts); err != nil {
			t.Fatal(err)
		}
	}
	b.m.now = func() time.Time { return b.now }
	b.m.HasRight = func(_ context.Context, _, right string) bool { return slices.Contains(b.rights, right) }
	b.rights = []string{ReadRight, ManageRight}
	b.fill()
	return b
}

// forge answers as the three servers do.
func (b *bench) forge(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	call := r.Method + " " + r.URL.Path
	b.asked = append(b.asked, strings.TrimSpace(call+" "+strings.TrimSuffix(string(body), "\n")))
	token := r.Header.Get("PRIVATE-TOKEN") + r.Header.Get("Authorization")
	want := ""
	switch {
	case strings.HasPrefix(r.URL.Path, "/lab/"):
		want = "token-Our GitLab"
	case strings.HasPrefix(r.URL.Path, "/hub/"):
		want = "Bearer token-GitHub"
	case strings.HasPrefix(r.URL.Path, "/api/v1/") && r.URL.Path != "/api/v1/version":
		want = "token token-Gitea"
	}
	if token != want {
		b.t.Errorf("%s came with the token %q", call, token)
	}
	switch a := b.answers[call].(type) {
	case nil:
		w.WriteHeader(404)
	case int:
		if a == 302 {
			w.Header().Set("Location", "https://"+r.Host+"/storage/log?signature=1")
		}
		w.WriteHeader(a)
	case string:
		io.WriteString(w, a)
	default:
		json.NewEncoder(w).Encode(a)
	}
}

type obj = map[string]any

func (b *bench) ago(minutes int) string {
	return b.now.Add(-time.Duration(minutes) * time.Minute).Format(time.RFC3339)
}

func (b *bench) set(call string, answer any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.answers[call] = answer
}

func (b *bench) calls(contain string) (out []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.asked {
		if strings.Contains(c, contain) {
			out = append(out, c)
		}
	}
	return
}

func (b *bench) fill() {
	b.set("GET /api/v1/version", obj{"version": "1.25"})
	b.set("GET /lab/projects", []obj{{"id": 7, "path_with_namespace": "team/shop", "web_url": "https://gitlab.com/team/shop", "last_activity_at": b.ago(5)}})
	b.set("GET /hub/user/repos", []obj{
		{"full_name": "team/app", "html_url": "https://github.com/team/app", "pushed_at": b.ago(2)},
		{"full_name": "team/old", "pushed_at": b.ago(9), "archived": true},
		{"full_name": "../../etc", "pushed_at": b.ago(9)},
	})
	b.set("GET /api/v1/user/repos", []obj{{"full_name": "home/lab", "updated_at": b.ago(60)}})
	b.set("GET /lab/projects/7/pipelines", []obj{
		{"id": 91, "ref": "refs/merge-requests/12/head", "status": "running", "created_at": b.ago(12), "updated_at": b.ago(1), "web_url": "https://gitlab.com/p/91"},
		{"id": 90, "ref": "main", "status": "failed", "created_at": b.ago(60), "updated_at": b.ago(30)},
		{"id": 80, "ref": "main", "status": "success", "created_at": b.ago(3 * 1440), "updated_at": b.ago(3*1440 - 20)},
	})
	ana := obj{"username": "ana"}
	commit := obj{"title": "Fix the cart"}
	b.set("GET /lab/projects/7/pipelines/91/jobs", []obj{
		{"id": 5, "name": "deploy", "stage": "deploy", "status": "created", "user": ana, "commit": commit},
		{"id": 4, "name": "unit", "stage": "test", "status": "running", "started_at": b.ago(4), "user": ana, "commit": commit},
		{"id": 2, "name": "lint", "stage": "test", "status": "success", "started_at": b.ago(5), "finished_at": b.ago(4), "user": ana, "commit": commit},
		{"id": 1, "name": "build", "stage": "build", "status": "success", "started_at": b.ago(10), "finished_at": b.ago(5), "user": ana, "commit": commit},
	})
	b.set("GET /lab/projects/7/pipelines/90/jobs", []obj{
		{"id": 13, "name": "build", "stage": "build", "status": "success", "started_at": b.ago(45), "finished_at": b.ago(40)},
		{"id": 12, "name": "test", "stage": "test", "status": "failed", "started_at": b.ago(40), "finished_at": b.ago(30)},
		{"id": 11, "name": "build", "stage": "build", "status": "failed", "started_at": b.ago(50), "finished_at": b.ago(46)},
		{"id": 14, "name": "ship", "stage": "ship", "status": "manual"},
	})
	b.set("GET /hub/repos/team/app/actions/runs", obj{"workflow_runs": []obj{
		{"id": 501, "run_number": 33, "name": "Release", "display_title": "Release 2", "head_branch": "main", "status": "waiting", "conclusion": nil, "created_at": b.ago(8), "updated_at": b.ago(3), "run_started_at": b.ago(8), "actor": obj{"login": "ana"}, "triggering_actor": obj{"login": "bo"}},
		{"id": 500, "run_number": 32, "name": "CI", "display_title": "Add a page", "head_branch": "page", "status": "completed", "conclusion": "failure", "created_at": b.ago(20), "updated_at": b.ago(15), "run_started_at": b.ago(19), "actor": obj{"login": "ana"}},
	}})
	b.set("GET /hub/repos/team/app/actions/runs/501/jobs", obj{"jobs": []obj{{"id": 1, "name": "build", "status": "completed", "conclusion": "success"}, {"id": 2, "name": "deploy", "status": "waiting"}}})
	b.set("GET /hub/repos/team/app/actions/runs/500/jobs", obj{"jobs": []obj{{"id": 3, "name": "test", "status": "completed", "conclusion": "failure", "started_at": b.ago(19), "completed_at": b.ago(15)}}})
	b.set("GET /hub/repos/team/app/actions/runs/501/pending_deployments", []obj{{"environment": obj{"id": 77, "name": "production"}, "current_user_can_approve": true}, {"environment": obj{"id": 78, "name": "other"}, "current_user_can_approve": false}})
	b.set("GET /api/v1/repos/home/lab/actions/runs", obj{"workflow_runs": []obj{{"id": 3, "run_number": 3, "display_title": "Nightly", "head_branch": "main", "status": "completed", "conclusion": "success", "started_at": b.ago(100), "completed_at": b.ago(95)}}})
	b.set("GET /api/v1/repos/home/lab/actions/runs/3/jobs", obj{"jobs": []obj{{"id": 9, "name": "all", "status": "completed", "conclusion": "success"}}})
}

func (b *bench) do(method, path string, body any, want int) []byte {
	b.t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: userID, Username: "ana", Role: "viewer"}))
	mux := http.NewServeMux()
	b.m.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != want {
		b.t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body)
	}
	return w.Body.Bytes()
}

func (b *bench) view(query string) (v View) {
	b.t.Helper()
	if err := json.Unmarshal(b.do("GET", "/api/ci-pipelines"+query, nil, 200), &v); err != nil {
		b.t.Fatal(err)
	}
	return v
}

func find(t *testing.T, v View, id int64) Pipeline {
	t.Helper()
	i := slices.IndexFunc(v.Pipelines, func(p Pipeline) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("no pipeline %d in %+v", id, v)
	}
	return v.Pipelines[i]
}

func told(p Pipeline) string {
	s := []string{}
	for _, x := range p.Stages {
		s = append(s, x.Name+"="+x.State)
	}
	return fmt.Sprintf("%s %s #%d %q %s %s %d/%d", p.State, p.Ref, p.Number, p.Title, p.By, strings.Join(s, ","), p.Seconds, p.Usual)
}

// TestView reads three kinds of servers into one view.
func TestView(t *testing.T) {
	b := newBench(t)
	v := b.view("")
	if len(v.Projects) != 3 || v.Projects[0].Name != "team/app" || len(v.Problems) != 0 || !v.Manage || v.Accounts != 3 || v.Preferences.Layout != "state" {
		t.Fatalf("%+v", v)
	}
	for id, want := range map[int64]string{
		91:  `running !12 #91 "Fix the cart" ana build=passed,test=running,deploy=pending 0/1200`,
		90:  `failed main #90 ""  build=passed,test=failed,ship=waiting 900/1200`,
		80:  `passed main #80 ""   1200/0`,
		501: `waiting main #33 "Release 2" bo build=passed,deploy=waiting 0/0`,
		500: `failed page #32 "Add a page" ana test=failed 240/0`,
		3:   `passed main #3 "Nightly"  all=passed 300/0`,
	} {
		if got := told(find(t, v, id)); got != want {
			t.Errorf("%d:\n got %s\nwant %s", id, got, want)
		}
	}
	if v.Pipelines[0].ID != 501 {
		t.Error("the newest is not first")
	}

	// A second look within 10 seconds asks nothing, and a later one only the
	// project where something runs, whose finished jobs are known.
	b.asked = nil
	b.view("")
	if len(b.asked) != 0 {
		t.Fatal(b.asked)
	}
	b.now = b.now.Add(15 * time.Second)
	b.view("")
	if len(b.asked) != 2 || len(b.calls("/pipelines/91/jobs")) != 1 {
		t.Fatal(b.asked)
	}

	// A server that asks for a pause keeps what was read, with the reason.
	b.set("GET /lab/projects/7/pipelines", 429)
	b.now = b.now.Add(15 * time.Second)
	if v = b.view(""); len(v.Problems) != 1 || v.Problems[0].Name != "team/shop" || find(t, v, 91).State != Running {
		t.Fatalf("%+v", v.Problems)
	}
	// A repository without workflows is not a problem; a refused token is.
	b.set("GET /hub/repos/team/app/actions/runs", 404)
	b.set("GET /api/v1/repos/home/lab/actions/runs", 403)
	b.now = b.now.Add(2 * time.Minute)
	if v = b.view(""); len(v.Problems) != 2 || !strings.Contains(fmt.Sprint(v.Problems), "may not do this") {
		t.Fatalf("%+v", v.Problems)
	}
	// An account that cannot be read does not hide the others.
	b.set("GET /hub/user/repos", 401)
	b.now = b.now.Add(10 * time.Minute)
	if v = b.view(""); !strings.Contains(fmt.Sprint(v.Problems), "{GitHub The server refused the account's token") || len(v.Projects) != 3 {
		t.Fatalf("%+v", v)
	}
}

// TestPreferences keeps each person's projects, and lets projects join.
func TestPreferences(t *testing.T) {
	b := newBench(t)
	app, shop := githubID+":team/app", gitlabID+":7"
	b.do("PUT", "/api/ci-pipelines/preferences", Preferences{Projects: []string{app}, Layout: "project"}, 200)
	v := b.view("")
	if len(v.Projects) != 1 || v.Projects[0].Key != app || v.Preferences.Layout != "project" || len(b.calls("/lab/projects/7")) != 0 {
		t.Fatalf("%+v %v", v, b.asked)
	}
	if v = b.view("?scope=all"); len(v.Projects) != 3 {
		t.Fatalf("%+v", v.Projects)
	}
	// ana's own pipeline in team/shop adds it.
	b.do("PUT", "/api/ci-pipelines/preferences", Preferences{Projects: []string{app}, Layout: "state", Names: []string{" @Ana"}, Follow: true}, 200)
	v = b.view("")
	if len(v.Projects) != 2 || !slices.Contains(v.Preferences.Projects, shop) || slices.Contains(v.Preferences.Projects, giteaID+":home/lab") {
		t.Fatalf("%+v", v.Preferences)
	}
	if p, err := b.m.preferences(t.Context(), userID); err != nil || len(p.Projects) != 2 || p.Names[0] != "Ana" {
		t.Fatal(p, err)
	}
	for _, bad := range []Preferences{{Layout: "x"}, {Layout: "state", Projects: []string{"7"}}, {Layout: "state", Names: []string{"a b"}}, {Layout: "state", Projects: []string{app + "?x=1"}}} {
		b.do("PUT", "/api/ci-pipelines/preferences", bad, 400)
	}
}

// TestDetailAndActions looks into pipelines and acts on them.
func TestDetailAndActions(t *testing.T) {
	b := newBench(t)
	app, shop, lab := githubID+":team/app", gitlabID+":7", giteaID+":home/lab"
	detail := func(project string, id int) (d Detail) {
		t.Helper()
		if err := json.Unmarshal(b.do("GET", fmt.Sprintf("/api/ci-pipelines/pipeline?project=%s&id=%d", url.QueryEscape(project), id), nil, 200), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := detail(shop, 90); strings.Join(d.Can, " ") != "retry approve" || len(d.Jobs) != 3 || d.Jobs[0].ID != 13 {
		t.Fatalf("%+v", d)
	}
	if d := detail(app, 501); strings.Join(d.Can, " ") != "cancel approve" || strings.Join(d.Gates, "") != "production" {
		t.Fatalf("%+v", d)
	}
	if d := detail(lab, 3); len(d.Can) != 0 {
		t.Fatalf("%+v", d)
	}
	b.do("GET", "/api/ci-pipelines/pipeline?project="+url.QueryEscape(shop)+"&id=4", nil, 404)
	b.do("GET", "/api/ci-pipelines/pipeline?project="+url.QueryEscape(gitlabID+":8")+"&id=4", nil, 404)

	// Logs: GitLab's folds and colors, and GitHub's storage, which must not
	// get the token.
	b.set("GET /lab/projects/7/jobs/12/trace", "section_start:1700000000:script\r\x1b[0K\x1b[32;1m$ make test\x1b[0;m\n10%\r55%\rdone\nFAIL TestCart\nsection_end:1700000009:script\r\x1b[0K")
	var l Log
	json.Unmarshal(b.do("GET", "/api/ci-pipelines/log?project="+url.QueryEscape(shop)+"&job=12", nil, 200), &l)
	if l.Text != "$ make test\ndone\nFAIL TestCart" || l.Cut {
		t.Fatalf("%q", l.Text)
	}
	b.set("GET /hub/repos/team/app/actions/jobs/3/logs", 302)
	b.set("GET /storage/log", strings.Repeat("2026-12-31T11:00:00.1234567Z a line\n", 5000)+"2026-12-31T11:00:01.1234567Z ##[error]Process completed with exit code 1.\n")
	json.Unmarshal(b.do("GET", "/api/ci-pipelines/log?project="+url.QueryEscape(app)+"&job=3", nil, 200), &l)
	if !strings.HasPrefix(l.Text, "a line\na line") || !strings.HasSuffix(l.Text, "a line\n##[error]Process completed with exit code 1.") || !l.Cut || strings.Count(l.Text, "\n") != logLines-1 {
		t.Fatalf("%v %q", l.Cut, l.Text[max(0, len(l.Text)-200):])
	}

	b.asked = nil
	b.set("POST /lab/projects/7/pipelines/90/retry", obj{"id": 90})
	b.set("POST /lab/projects/7/jobs/14/play", obj{"id": 14})
	b.set("POST /hub/repos/team/app/actions/runs/501/pending_deployments", []obj{})
	b.set("POST /hub/repos/team/app/actions/runs/501/cancel", 202)
	b.set("POST /hub/repos/team/app/actions/runs/500/rerun-failed-jobs", 201)
	b.set("POST /api/v1/repos/home/lab/actions/runs/3/rerun", 201)
	b.do("POST", "/api/ci-pipelines/retry", Action{shop, 90, 0}, 200)
	b.do("POST", "/api/ci-pipelines/approve", Action{shop, 90, 14}, 200)
	b.do("POST", "/api/ci-pipelines/approve", Action{shop, 90, 12}, 409) // it does not wait
	b.do("POST", "/api/ci-pipelines/approve", Action{app, 501, 0}, 200)
	b.do("POST", "/api/ci-pipelines/cancel", Action{app, 501, 0}, 200)
	b.do("POST", "/api/ci-pipelines/retry", Action{app, 500, 0}, 200)
	b.do("POST", "/api/ci-pipelines/retry", Action{lab, 3, 0}, 200)
	b.do("POST", "/api/ci-pipelines/cancel", Action{lab, 3, 0}, 502)
	b.do("POST", "/api/ci-pipelines/delete", Action{lab, 3, 0}, 404)
	if got := b.calls("POST"); len(got) != 6 || !strings.Contains(got[2], `"environment_ids":[77]`) || !strings.Contains(got[2], `"approved"`) {
		t.Fatal(strings.Join(got, "\n"))
	}
	var audited int
	if err := b.db.QueryRow(t.Context(), `SELECT count(*) FROM audit WHERE action LIKE 'cipipelines.%'`).Scan(&audited); err != nil || audited != 7 {
		t.Fatal(audited, err)
	}
	// What changed is asked again at once.
	b.asked = nil
	b.view("")
	if len(b.calls("GET /lab/projects/7/pipelines")) == 0 {
		t.Fatal(b.asked)
	}
}

// TestRights tells looking and acting apart.
func TestRights(t *testing.T) {
	b := newBench(t)
	b.rights = []string{ReadRight}
	if v := b.view(""); v.Manage {
		t.Fatal("a reader may manage")
	}
	b.do("POST", "/api/ci-pipelines/retry", Action{gitlabID + ":7", 90, 0}, 403)
	b.rights = nil
	for _, p := range []string{"", "/projects", "/pipeline", "/log"} {
		b.do("GET", "/api/ci-pipelines"+p, nil, 403)
	}
	b.do("PUT", "/api/ci-pipelines/preferences", Preferences{Layout: "state"}, 403)
}

// TestStages sums up jobs that may fail, wait or be left out.
func TestStages(t *testing.T) {
	for _, c := range []struct {
		want string
		jobs []Job
	}{
		{Passed, []Job{{State: Passed}, {State: Failed, Optional: true}}},
		{Failed, []Job{{State: Running}, {State: Failed}}},
		{Running, []Job{{State: Passed}, {State: Pending}}},
		{Queued, []Job{{State: Queued}, {State: Pending}}},
		{Pending, []Job{{State: Pending}}},
		{Waiting, []Job{{State: Passed}, {State: Waiting}}},
		{Skipped, []Job{{State: Waiting, Optional: true}}},
	} {
		if got := stages(c.jobs); len(got) != 1 || got[0].State != c.want {
			t.Errorf("%+v: %+v", c, got)
		}
	}
}
