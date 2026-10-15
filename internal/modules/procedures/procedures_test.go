package procedures

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

func fixture(t *testing.T) (*Module, *http.ServeMux, platform.User, []string) {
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
	schema := "procedure_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	t.Cleanup(func() { db.Close(); _, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); root.Close() })
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	queue.PollInterval = 10 * time.Millisecond
	env := &environments.Module{DB: db, Vault: vault}
	stack := &stacks.Module{DB: db, Vault: vault, Environments: env, Jobs: queue}
	container := &containers.Module{DB: db, Environments: env, Jobs: queue}
	git, err := gitmodule.New(ctx, db, vault, queue, env, stack)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	stack.Register(mux)
	git.Register(mux, mux)
	container.Register(mux)
	m, err := New(ctx, db, vault, queue, func(ctx context.Context, action, id, image string) (jobs.Prepared, error) {
		if strings.HasPrefix(action, "git.") {
			return git.PrepareProcedure(ctx, id, strings.TrimPrefix(action, "git."))
		}
		if strings.HasPrefix(action, "compose.") {
			return stack.PrepareProcedure(ctx, id, strings.TrimPrefix(action, "compose."))
		}
		return container.PrepareProcedurePull(ctx, id, image)
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Register(mux, mux)
	queue.Register(mux)
	user := platform.User{ID: platform.ID(), Username: "procedure-admin", Role: "admin"}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'unused','admin')`, user.ID, user.Username); err != nil {
		t.Fatal(err)
	}
	ids := []string{platform.ID(), platform.ID()}
	for i, id := range ids {
		if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1,$2,$3,ARRAY['production','linux'])`, id, fmt.Sprintf("host-%d", i), fmt.Sprintf("http://127.0.0.1:%d", 19000+i)); err != nil {
			t.Fatal(err)
		}
	}
	return m, mux, user, ids
}
func request(t *testing.T, h http.Handler, u platform.User, method, path string, body any, want int) []byte {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func save(t *testing.T, mux *http.ServeMux, u platform.User, stages ...Stage) Procedure {
	t.Helper()
	var p Procedure
	b := request(t, mux, u, "POST", "/api/procedures", Procedure{Name: "Deploy fleet", Stages: stages, Webhook: true}, 200)
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p
}
func run(t *testing.T, mux *http.ServeMux, u platform.User, p Procedure) jobs.Job {
	t.Helper()
	var j jobs.Job
	b := request(t, mux, u, "POST", "/api/procedures/"+p.ID+"/run", map[string]int{"version": p.Version}, 202)
	if err := json.Unmarshal(b, &j); err != nil {
		t.Fatal(err)
	}
	return j
}
func start(t *testing.T, m *Module) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Jobs.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("worker failed to stop")
		}
	})
}
func wait(t *testing.T, m *Module, id, state string) jobs.Job {
	t.Helper()
	until := time.Now().Add(10 * time.Second)
	var j jobs.Job
	for time.Now().Before(until) {
		var err error
		j, err = m.Jobs.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == state {
			return j
		}
		if j.State != "pending" && j.State != "running" {
			t.Fatalf("got %s want %s: %s", j.State, state, j.Output)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %+v", j)
	return j
}
func stage(name string, ids ...string) Stage {
	return Stage{Name: name, Steps: []Step{{Action: "image.pull", Targets: ids, Image: "alpine:latest"}}}
}

func TestStagesParallelAndSequential(t *testing.T) {
	m, mux, u, ids := fixture(t)
	entered := make(chan string, 3)
	release := make(chan struct{})
	var completed atomic.Int32
	m.Jobs.Handle("image.pull", func(ctx context.Context, raw json.RawMessage, out io.Writer) error {
		var in struct {
			Image       string
			Environment environments.Environment
		}
		_ = json.Unmarshal(raw, &in)
		if in.Image == "stage-two" {
			if completed.Load() != 2 {
				return errors.New("stage started too early")
			}
			fmt.Fprintln(out, "second stage")
			return nil
		}
		entered <- in.Environment.ID
		select {
		case <-release:
			completed.Add(1)
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	next := stage("Deploy", ids[0])
	next.Steps[0].Image = "stage-two"
	p := save(t, mux, u, stage("Pull in parallel", ids...), next)
	j := run(t, mux, u, p)
	start(t, m)
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("actions did not run concurrently")
		}
	}
	children, err := m.Jobs.Children(context.Background(), j.ID)
	if err != nil || len(children) != 2 {
		t.Fatalf("children: %v %v", children, err)
	}
	close(release)
	done := wait(t, m, j.ID, "succeeded")
	if !strings.Contains(done.Output, "All stages completed") {
		t.Fatal(done.Output)
	}
	children, _ = m.Jobs.Children(context.Background(), j.ID)
	if len(children) != 3 || children[2].StageIndex == nil || *children[2].StageIndex != 1 {
		t.Fatal(children)
	}
	request(t, mux, u, "GET", "/api/procedures/runs/"+j.ID+"/children", nil, 200)
}
func TestOneWorkerAndFailureStopsLaterStages(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			m, mux, u, ids := fixture(t)
			_, err := m.DB.Exec(context.Background(), `UPDATE settings SET value='{"concurrency":1,"timeoutMinutes":1,"paused":false}' WHERE key='jobs'`)
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			m.Jobs.Handle("image.pull", func(context.Context, json.RawMessage, io.Writer) error {
				calls.Add(1)
				if fail {
					return errors.New("expected failure")
				}
				return nil
			})
			p := save(t, mux, u, stage("First", ids...), stage("Second", ids[0]))
			j := run(t, mux, u, p)
			start(t, m)
			want := "succeeded"
			count := int32(3)
			if fail {
				want = "failed"
				count = 2
			}
			wait(t, m, j.ID, want)
			if calls.Load() != count {
				t.Fatalf("calls=%d", calls.Load())
			}
		})
	}
}
func TestCancellationCancelsChildrenAndPreventsNextStage(t *testing.T) {
	m, mux, u, ids := fixture(t)
	entered := make(chan struct{}, 2)
	m.Jobs.Handle("image.pull", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
		entered <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	p := save(t, mux, u, stage("First", ids...), stage("Never", ids[0]))
	j := run(t, mux, u, p)
	start(t, m)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no child started")
	}
	request(t, mux, u, "POST", "/api/jobs/"+j.ID+"/cancel", nil, 200)
	wait(t, m, j.ID, "cancelled")
	children, _ := m.Jobs.Children(context.Background(), j.ID)
	if len(children) != 2 {
		t.Fatal(children)
	}
	for _, c := range children {
		wait(t, m, c.ID, "cancelled")
	}
}
func TestTagsSnapshotsValidationAndPermissions(t *testing.T) {
	m, mux, u, ids := fixture(t)
	s := stage("Production")
	s.Steps[0].Tags = []string{"production", "linux"}
	p := save(t, mux, u, s)
	j := run(t, mux, u, p)
	var encrypted string
	if err := m.DB.QueryRow(context.Background(), `SELECT payload FROM jobs WHERE id=$1`, j.ID).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "alpine") {
		t.Fatal("plaintext payload")
	}
	raw, err := m.Vault.Open(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	var accepted plan
	_ = json.Unmarshal([]byte(raw), &accepted)
	if len(accepted.Stages[0].Actions) != 2 {
		t.Fatal(accepted)
	}
	if _, err = m.DB.Exec(context.Background(), `UPDATE environments SET tags='{}' WHERE id=$1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	expanded, err := m.buildPlan(context.Background(), p)
	if err != nil || len(expanded.Stages[0].Actions) != 1 {
		t.Fatalf("%+v %v", expanded, err)
	}
	m.Jobs.Handle("image.pull", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	start(t, m)
	wait(t, m, j.ID, "succeeded")
	children, _ := m.Jobs.Children(context.Background(), j.ID)
	if len(children) != 2 {
		t.Fatal("accepted targets changed")
	}
	viewer := u
	viewer.Role = "viewer"
	for _, path := range []string{"/api/procedures", "/api/procedures/targets", "/api/procedures/runs/" + j.ID + "/children"} {
		request(t, mux, viewer, "GET", path, nil, 403)
	}
	request(t, mux, viewer, "POST", "/api/procedures/"+p.ID+"/run", nil, 403)
	request(t, mux, u, "PUT", "/api/procedures/"+p.ID, p, 200)
	request(t, mux, u, "PUT", "/api/procedures/"+p.ID, p, 409)
	request(t, mux, u, "POST", "/api/procedures/"+p.ID+"/run", map[string]int{"version": 1}, 409)
	p.Stages = []Stage{stage("Conflict", ids[0]), stage("Next", ids[1])}
	p.Stages[0].Steps = append(p.Stages[0].Steps, p.Stages[0].Steps[0])
	if _, err = m.buildPlan(context.Background(), p); err == nil {
		t.Fatal("duplicate stage resource accepted")
	}
	p.Stages = []Stage{stage("Missing", platform.ID())}
	if _, err = m.buildPlan(context.Background(), p); err == nil {
		t.Fatal("missing target accepted")
	}
}
func TestAtomicStageConflict(t *testing.T) {
	m, mux, u, ids := fixture(t)
	hold, err := m.Prepare(context.Background(), "image.pull", ids[1], "alpine:latest")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Jobs.Enqueue(context.Background(), u, hold.Kind, hold.Resource, hold.Label, hold.Payload); err != nil {
		t.Fatal(err)
	}
	p := save(t, mux, u, stage("Conflict", ids...))
	j := run(t, mux, u, p)
	// Keep the conflicting operation pending while directly starting the coordinator through the worker.
	_, err = m.DB.Exec(context.Background(), `UPDATE jobs SET state='running' WHERE id<>$1`, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Use EnqueueStage directly so worker recovery cannot clear the deliberate conflict.
	_, err = m.DB.Exec(context.Background(), `UPDATE jobs SET state='running' WHERE id=$1`, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := m.buildPlan(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Jobs.EnqueueStage(context.Background(), j.ID, 0, plan.Stages[0].Actions); !errors.Is(err, jobs.ErrBusy) {
		t.Fatalf("want busy: %v", err)
	}
	children, _ := m.Jobs.Children(context.Background(), j.ID)
	if len(children) != 0 {
		t.Fatal("partial stage accepted")
	}
}
func TestRestartDoesNotReplayChildOperations(t *testing.T) {
	m, mux, u, ids := fixture(t)
	p := save(t, mux, u, stage("First", ids...))
	j := run(t, mux, u, p)
	if _, err := m.DB.Exec(context.Background(), `UPDATE jobs SET state='running' WHERE id=$1`, j.ID); err != nil {
		t.Fatal(err)
	}
	plan, err := m.buildPlan(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	children, err := m.Jobs.EnqueueStage(context.Background(), j.ID, 0, plan.Stages[0].Actions)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	m.Jobs.Handle("image.pull", func(context.Context, json.RawMessage, io.Writer) error { calls.Add(1); return nil })
	start(t, m)
	wait(t, m, j.ID, "failed")
	for _, c := range children {
		wait(t, m, c.ID, "cancelled")
	}
	if calls.Load() != 0 {
		t.Fatal("replayed child")
	}
}
func TestQueuedStaleProcedureAndRevokedOwner(t *testing.T) {
	for _, mode := range []string{"edit", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			m, mux, u, ids := fixture(t)
			p := save(t, mux, u, stage("First", ids...))
			j := run(t, mux, u, p)
			if mode == "edit" {
				request(t, mux, u, "PUT", "/api/procedures/"+p.ID, p, 200)
			} else {
				if _, err := m.DB.Exec(context.Background(), `UPDATE users SET role='viewer' WHERE id=$1`, u.ID); err != nil {
					t.Fatal(err)
				}
			}
			start(t, m)
			wait(t, m, j.ID, "failed")
			children, _ := m.Jobs.Children(context.Background(), j.ID)
			if len(children) != 0 {
				t.Fatal("unauthorized children")
			}
		})
	}
}
func signed(secret, delivery string, body []byte) *http.Request {
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp + "." + delivery + "."))
	mac.Write(body)
	r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
	r.Header.Set("X-WMI-Timestamp", timestamp)
	r.Header.Set("X-WMI-Delivery", delivery)
	r.Header.Set("X-WMI-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return r
}
func TestWebhookDeduplicationRotationAndOwner(t *testing.T) {
	m, mux, u, ids := fixture(t)
	p := save(t, mux, u, stage("First", ids[0]))
	var secret map[string]string
	_ = json.Unmarshal(request(t, mux, u, "POST", "/api/procedures/"+p.ID+"/webhook-secret", nil, 200), &secret)
	delivery := platform.ID()
	body := []byte(`{"event":"deploy"}`)
	invoke := func(key, id string, payload []byte, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := signed(key, id, payload)
		r.URL.Path = "/hooks/procedures/" + p.ID
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("hook %d want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	invoke("wrong", delivery, body, 401)
	first := invoke(secret["secret"], delivery, body, 202)
	duplicate := invoke(secret["secret"], delivery, body, 200)
	var job jobs.Job
	_ = json.Unmarshal(first.Body.Bytes(), &job)
	if !strings.Contains(duplicate.Body.String(), job.ID) {
		t.Fatal("wrong duplicate job")
	}
	invoke(secret["secret"], delivery, []byte("changed"), 409)
	invoke(secret["secret"], platform.ID(), body, 409)
	listed := request(t, mux, u, "GET", "/api/procedures", nil, 200)
	if bytes.Contains(listed, []byte(secret["secret"])) {
		t.Fatal("leaked secret")
	}
	request(t, mux, u, "POST", "/api/procedures/"+p.ID+"/webhook-secret", nil, 200)
	invoke(secret["secret"], delivery, body, 401)
	_ = json.Unmarshal(request(t, mux, u, "POST", "/api/procedures/"+p.ID+"/webhook-secret", nil, 200), &secret)
	if _, err := m.DB.Exec(context.Background(), `UPDATE users SET role='viewer' WHERE id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	invoke(secret["secret"], delivery, body, 403)
}
func TestSignatureAndDefinitionValidation(t *testing.T) {
	body := []byte("test")
	delivery := platform.ID()
	r := signed("secret", delivery, body)
	if !validSignature("secret", r.Header.Get("X-WMI-Timestamp"), delivery, r.Header.Get("X-WMI-Signature"), body, time.Now()) {
		t.Fatal("valid signature rejected")
	}
	if validSignature("secret", r.Header.Get("X-WMI-Timestamp"), delivery, r.Header.Get("X-WMI-Signature"), body, time.Now().Add(6*time.Minute)) {
		t.Fatal("expired signature accepted")
	}
	if validSignature("secret", r.Header.Get("X-WMI-Timestamp"), platform.ID(), r.Header.Get("X-WMI-Signature"), body, time.Now()) {
		t.Fatal("delivery tampering accepted")
	}
	p := Procedure{Name: "Valid", Stages: []Stage{stage("First", platform.ID())}}
	if err := validate(p); err != nil {
		t.Fatal(err)
	}
	p.Stages[0].Steps[0].Tags = []string{"prod"}
	if validate(p) == nil {
		t.Fatal("ambiguous selector")
	}
	p.Stages[0].Steps[0] = Step{Action: "procedure.run", Targets: []string{platform.ID()}}
	if validate(p) == nil {
		t.Fatal("nested procedure accepted")
	}
	// A plugin step targets "<connection>|<its ID>"; one connection leaves
	// the connection empty.
	p.Stages[0].Steps[0] = Step{Action: "plugin:dev.example.edge:change", Targets: []string{platform.ID() + "|t-1", "|t-2"}}
	if err := validate(p); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"t-1", "conn|t-1", "|", "|a b", platform.ID()} {
		p.Stages[0].Steps[0].Targets = []string{bad}
		if validate(p) == nil {
			t.Fatalf("plugin target %q accepted", bad)
		}
	}
}

// TestPangolinStepsBecomePluginSteps: Procedures saved when Pangolin was
// part of Core run the Pangolin plugin's steps on the same changes and
// recoveries.
func TestPangolinStepsBecomePluginSteps(t *testing.T) {
	m, _, user, ids := fixture(t)
	ctx := context.Background()
	conn, change, recovery, gone := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	for _, s := range []string{
		`CREATE TABLE pangolin_changes(id uuid PRIMARY KEY,connection_id uuid NOT NULL)`,
		`CREATE TABLE pangolin_recoveries(id uuid PRIMARY KEY,connection_id uuid NOT NULL)`,
		`INSERT INTO pangolin_changes VALUES('` + change + `','` + conn + `')`,
		`INSERT INTO pangolin_recoveries VALUES('` + recovery + `','` + conn + `')`,
		`DELETE FROM module_migrations WHERE module='procedures' AND version=3`,
	} {
		if _, err := m.DB.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	old := []Stage{{Name: "Fail over", Steps: []Step{
		{Action: "pangolin.change", Targets: []string{change, gone}},
		{Action: "pangolin.recovery", Targets: []string{recovery}},
		{Action: "compose.deploy", Targets: []string{ids[0]}},
	}}}
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO procedures(id,name,description,definition,owner_id) VALUES($1,'Old','',$2,$3)`, id, old, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, m.DB, m.Vault, m.Jobs, m.Prepare); err != nil {
		t.Fatal(err)
	}
	var got []Stage
	if err := m.DB.QueryRow(ctx, `SELECT definition FROM procedures WHERE id=$1`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	steps := got[0].Steps
	if steps[0].Action != "plugin:wemanageit.pangolin:change" || strings.Join(steps[0].Targets, ",") != conn+"|"+change ||
		steps[1].Action != "plugin:wemanageit.pangolin:recovery" || strings.Join(steps[1].Targets, ",") != conn+"|"+recovery ||
		steps[2].Action != "compose.deploy" || steps[2].Targets[0] != ids[0] {
		t.Fatalf("migrated steps: %+v", steps)
	}
	if err := validate(Procedure{Name: "Old", Stages: got}); err != nil {
		t.Fatal(err)
	}
}

func TestScheduledPreparationUsesCurrentDefinition(t *testing.T) {
	m, mux, u, ids := fixture(t)
	p := save(t, mux, u, Stage{Name: "Pull", Steps: []Step{{Action: "image.pull", Targets: ids[:1], Image: "alpine:latest"}}})
	prepared, version, err := m.PrepareSchedule(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Kind != "procedure.run" || prepared.Resource != "procedure:"+p.ID || version != p.Version {
		t.Fatal("invalid scheduled preparation")
	}
	var snapshot plan
	if err = json.Unmarshal(prepared.Payload, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.ProcedureID != p.ID || len(snapshot.Stages) != 1 || len(snapshot.Stages[0].Actions) != 1 {
		t.Fatal("missing scheduled snapshot")
	}
	if _, _, err = m.PrepareSchedule(context.Background(), platform.ID()); err == nil {
		t.Fatal("prepared missing procedure")
	}
}

func TestConcurrentWebhookDelivery(t *testing.T) {
	_, mux, u, ids := fixture(t)
	p := save(t, mux, u, stage("First", ids[0]))
	var secret map[string]string
	_ = json.Unmarshal(request(t, mux, u, "POST", "/api/procedures/"+p.ID+"/webhook-secret", nil, 200), &secret)
	delivery := platform.ID()
	var wg sync.WaitGroup
	codes := make(chan int, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			r := signed(secret["secret"], delivery, []byte("{}"))
			r = r.WithContext(ctx)
			r.URL.Path = "/hooks/procedures/" + p.ID
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	accepted := 0
	for code := range codes {
		if code == 202 {
			accepted++
		} else if code != 200 {
			t.Fatalf("unexpected concurrent response %d", code)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d deliveries", accepted)
	}
}

func TestComposeAndGitAdaptersPreserveSnapshotsAndLocks(t *testing.T) {
	m, _, u, ids := fixture(t)
	ctx := context.Background()
	stackID, repoID := platform.ID(), platform.ID()
	definition := "services:\n  app:\n    image: alpine:latest\n"
	if _, err := m.DB.Exec(ctx, `INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'app',$3)`, stackID, ids[0], m.Vault.Seal(definition)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO git_repositories(id,name,url,provider,branch,commit_pin,compose_path,environment_id,project,owner_id) VALUES($1,'repo','https://example.com/repo.git','github','main','','compose.yaml',$2,'app',$3)`, repoID, ids[0], u.ID); err != nil {
		t.Fatal(err)
	}
	compose, err := m.Prepare(ctx, "compose.deploy", stackID, "")
	if err != nil {
		t.Fatal(err)
	}
	git, err := m.Prepare(ctx, "git.deploy", repoID, "")
	if err != nil {
		t.Fatal(err)
	}
	if compose.Resource != git.Resource || !bytes.Contains(compose.Payload, []byte("alpine:latest")) {
		t.Fatal("snapshot or shared lock lost")
	}
	p := Procedure{Name: "Rollout", Stages: []Stage{{Name: "Conflict", Steps: []Step{{Action: "compose.deploy", Targets: []string{stackID}}, {Action: "git.deploy", Targets: []string{repoID}}}}}}
	if _, err := m.buildPlan(ctx, p); err == nil {
		t.Fatal("same project accepted twice")
	}
	p.Stages = []Stage{{Name: "Git", Steps: []Step{{Action: "git.sync", Tags: []string{"production"}}}}, {Name: "Deploy", Steps: []Step{{Action: "compose.deploy", Tags: []string{"production"}}}}}
	plan, err := m.buildPlan(ctx, p)
	if err != nil || len(plan.Stages[0].Actions) != 1 || len(plan.Stages[1].Actions) != 1 {
		t.Fatalf("tag adapters: %+v %v", plan, err)
	}
}
