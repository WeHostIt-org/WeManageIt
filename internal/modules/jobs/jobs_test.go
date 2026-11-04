package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"wemanageit/internal/platform"
)

func fixture(t *testing.T) (*Module, platform.User) {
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
	schema := "jobs_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	m.PollInterval = 10 * time.Millisecond
	actor := platform.User{ID: platform.ID(), Username: "jobs-admin", Role: "admin"}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'unused','admin')`, actor.ID, actor.Username); err != nil {
		t.Fatal(err)
	}
	return m, actor
}
func waitJob(t *testing.T, m *Module, id, state string) Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		j, err := m.Get(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == state {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("wanted %s, got %+v", state, j)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func enqueue(t *testing.T, m *Module, u platform.User, key string) Job {
	t.Helper()
	j, err := m.Enqueue(context.Background(), u, "test", key, "test label", map[string]string{"secret": "private-payload"})
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func runWorker(t *testing.T, m *Module) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil && !errors.Is(err, context.Canceled) {
					t.Error(err)
				}
			case <-time.After(8 * time.Second):
				t.Error("worker did not stop")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}
func TestQueueCancellationAndEncryptedProgress(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(ctx context.Context, p json.RawMessage, w io.Writer) error {
		fmt.Fprintln(w, "private-progress")
		<-ctx.Done()
		return ctx.Err()
	})
	first := enqueue(t, m, u, "same-resource")
	if _, err := m.Enqueue(context.Background(), u, "test", "same-resource", "duplicate", nil); !errors.Is(err, ErrBusy) {
		t.Fatal("duplicate was not rejected", err)
	}
	if _, err := m.Cancel(context.Background(), u, first.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, m, first.ID, "cancelled")
	second := enqueue(t, m, u, "same-resource")
	runWorker(t, m)
	waitJob(t, m, second.ID, "running")
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, _ := m.Get(context.Background(), second.ID)
		if strings.Contains(j.Output, "private-progress") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("progress was not persisted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var payload, output string
	if err := m.DB.QueryRow(context.Background(), `SELECT payload,output FROM jobs WHERE id=$1`, second.ID).Scan(&payload, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "private-payload") || strings.Contains(output, "private-progress") {
		t.Fatal("plaintext persisted")
	}
	if _, err := m.Cancel(context.Background(), u, second.ID); err != nil {
		t.Fatal(err)
	}
	finished := waitJob(t, m, second.ID, "cancelled")
	if !strings.Contains(finished.Output, "not rolled back") {
		t.Fatal("missing partial-application warning")
	}
	if _, err := m.Cancel(context.Background(), u, second.ID); !errors.Is(err, ErrFinished) {
		t.Fatal("terminal state changed")
	}
	var n int
	if err := m.DB.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE resource=$1`, second.ID).Scan(&n); err != nil || n != 4 {
		t.Fatalf("wanted 4 transactional audit records, got %d (%v)", n, err)
	}
}
func TestConcurrentEnqueueOneWinner(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := m.Enqueue(context.Background(), u, "test", "resource", "label", nil)
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, ErrBusy) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d jobs accepted", wins.Load())
	}
}
func TestRecoveryRetainsOutputAndDoesNotRetry(t *testing.T) {
	m, u := fixture(t)
	var calls atomic.Int32
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { calls.Add(1); return nil })
	old := enqueue(t, m, u, "old")
	owner := platform.ID()
	if _, _, _, err := m.claim(context.Background(), owner, 2, []string{""}, DefaultFlowSlots); err != nil {
		t.Fatal(err)
	}
	_, err := m.DB.Exec(context.Background(), `UPDATE jobs SET output=$1 WHERE id=$2`, m.Vault.Seal("saved before crash"), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	pending := enqueue(t, m, u, "pending")
	stop := runWorker(t, m)
	recovered := waitJob(t, m, old.ID, "failed")
	waitJob(t, m, pending.ID, "succeeded")
	stop()
	if !recovered.Interrupted || !strings.Contains(recovered.Output, "saved before crash") {
		t.Fatalf("bad recovery %+v", recovered)
	}
	if calls.Load() != 1 {
		t.Fatalf("interrupted work was retried: %d calls", calls.Load())
	}
	again, err := New(context.Background(), m.DB, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	j, err := again.Get(context.Background(), old.ID)
	if err != nil || j.State != "failed" {
		t.Fatal("history did not survive module restart")
	}
}
func TestRequestDisconnectAndPermissionRecheck(t *testing.T) {
	m, u := fixture(t)
	var calls atomic.Int32
	m.Handle("test", func(ctx context.Context, _ json.RawMessage, w io.Writer) error {
		calls.Add(1)
		fmt.Fprintln(w, "finished")
		return ctx.Err()
	})
	request, cancel := context.WithCancel(context.Background())
	j, err := m.Enqueue(request, u, "test", "detached", "label", nil)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	stop := runWorker(t, m)
	waitJob(t, m, j.ID, "succeeded")
	stop()
	revoked := enqueue(t, m, u, "revoked")
	_, err = m.DB.Exec(context.Background(), `UPDATE users SET role='viewer' WHERE id=$1`, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	runWorker(t, m)
	waitJob(t, m, revoked.ID, "failed")
	if calls.Load() != 1 {
		t.Fatal("revoked actor executed work")
	}
}
func TestConcurrencyPauseAndSingleDispatcher(t *testing.T) {
	m, u := fixture(t)
	gate := make(chan struct{})
	m.Handle("test", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error {
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	_, err := m.DB.Exec(context.Background(), `UPDATE settings SET value='{"concurrency":2,"timeoutMinutes":30,"paused":true}' WHERE key='jobs'`)
	if err != nil {
		t.Fatal(err)
	}
	a := enqueue(t, m, u, "a")
	b := enqueue(t, m, u, "b")
	c := enqueue(t, m, u, "c")
	runWorker(t, m)
	// Wait until the dispatcher holds its lock, then verify that pause is respected.
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := m.DB.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var locked bool
		err = conn.QueryRow(context.Background(), `SELECT pg_try_advisory_lock(hashtext(current_schema() || ':wmi.jobs.worker'))`).Scan(&locked)
		if locked {
			_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext(current_schema() || ':wmi.jobs.worker'))`)
		}
		conn.Release()
		if err != nil {
			t.Fatal(err)
		}
		if !locked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("dispatcher did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitJob(t, m, a.ID, "pending")
	second, err := New(context.Background(), m.DB, m.Vault)
	if err != nil {
		t.Fatal(err)
	}
	// A second dispatcher waits in standby, naming the lock's holder.
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- second.Run(ctx) }()
	for deadline := time.Now().Add(10 * time.Second); second.Health().State != "standby"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("second dispatcher: %+v", second.Health())
		}
	}
	if h := second.Health(); h.Leader || h.Restarts != 0 || !strings.Contains(h.Holder, "wemanageit:wmi.jobs.worker") {
		t.Fatalf("second dispatcher: %+v", h)
	}
	cancel()
	if err = <-stopped; err != nil {
		t.Fatal(err)
	}
	if h := m.Health(); !h.Leader || h.State != "running" {
		t.Fatalf("first dispatcher: %+v", h)
	}
	if _, err = m.DB.Exec(context.Background(), `UPDATE settings SET value=jsonb_set(value,'{paused}','false') WHERE key='jobs'`); err != nil {
		t.Fatal(err)
	}
	waitJob(t, m, a.ID, "running")
	waitJob(t, m, b.ID, "running")
	waitJob(t, m, c.ID, "pending")
	close(gate)
	waitJob(t, m, c.ID, "succeeded")
}
func TestTimeoutAndShutdown(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(ctx context.Context, _ json.RawMessage, _ io.Writer) error { <-ctx.Done(); return ctx.Err() })
	j := enqueue(t, m, u, "timeout")
	owner := platform.ID()
	id, payload, kind, err := m.claim(context.Background(), owner, 1, []string{""}, DefaultFlowSlots)
	if err != nil {
		t.Fatal(err)
	}
	m.execute(context.Background(), owner, id, kind, payload, 40*time.Millisecond)
	waitJob(t, m, j.ID, "failed")
	j = enqueue(t, m, u, "shutdown")
	stop := runWorker(t, m)
	waitJob(t, m, j.ID, "running")
	stop()
	finished := waitJob(t, m, j.ID, "failed")
	if !finished.Interrupted {
		t.Fatal("shutdown not marked interrupted")
	}
}
func TestOutputTailBounded(t *testing.T) {
	var out Output
	large := bytes.Repeat([]byte{'x'}, MaxOutput*2)
	n, err := out.Write(large)
	if n != len(large) || err != nil {
		t.Fatal("invalid write contract")
	}
	fmt.Fprint(&out, "latest error")
	if len(out.String()) > MaxOutput+100 || !strings.HasSuffix(out.String(), "latest error") || !strings.Contains(out.String(), "truncated") {
		t.Fatal("output is not a bounded tail")
	}
}
func TestHistoryPaginationAndHTTPPermissions(t *testing.T) {
	m, u := fixture(t)
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	for i := 0; i < 51; i++ {
		enqueue(t, m, u, fmt.Sprint(i))
	}
	mux := http.NewServeMux()
	m.Register(mux)
	request := func(method, path string, user platform.User, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r = r.WithContext(platform.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	first := request("GET", "/api/jobs", u, "")
	if first.Code != 200 || strings.Contains(first.Body.String(), "private-payload") {
		t.Fatal("unsafe or broken history", first.Code)
	}
	var page struct {
		Items []Job `json:"items"`
		Next  int64 `json:"nextCursor"`
	}
	if json.Unmarshal(first.Body.Bytes(), &page) != nil || len(page.Items) != 50 || page.Next == 0 {
		t.Fatal("bad first page")
	}
	second := request("GET", fmt.Sprintf("/api/jobs?before=%d", page.Next), u, "")
	var tail struct {
		Items []Job `json:"items"`
	}
	_ = json.Unmarshal(second.Body.Bytes(), &tail)
	if len(tail.Items) != 1 || tail.Items[0].Sequence >= page.Next {
		t.Fatal("pagination overlap")
	}
	for _, role := range []string{"viewer", "operator"} {
		user := u
		user.Role = role
		for _, path := range []string{"/api/jobs", "/api/jobs/settings", "/api/jobs/" + page.Items[0].ID} {
			if request("GET", path, user, "").Code != 403 {
				t.Fatal("history permission bypass")
			}
		}
		if request("POST", "/api/jobs/"+page.Items[0].ID+"/cancel", user, "").Code != 403 {
			t.Fatal("cancel permission bypass")
		}
	}
	if request("GET", "/api/jobs?before=invalid", u, "").Code != 400 {
		t.Fatal("invalid cursor accepted")
	}
	if request("PUT", "/api/jobs/settings", u, `{"concurrency":33,"timeoutMinutes":30,"paused":false}`).Code != 400 || request("PUT", "/api/jobs/settings", u, `{"concurrency":2,"timeoutMinutes":1441,"paused":false}`).Code != 400 {
		t.Fatal("invalid settings accepted")
	}
	if request("PUT", "/api/jobs/settings", u, `{"concurrency":1,"timeoutMinutes":5,"paused":true}`).Code != 200 {
		t.Fatal("settings not saved")
	}
}
