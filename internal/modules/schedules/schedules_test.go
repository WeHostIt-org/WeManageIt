package schedules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/platform"
)

func instant(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}
func TestCronPreview(t *testing.T) {
	for _, tc := range []struct{ expr, zone, after, want string }{
		{"0 2 * * *", "UTC", "2026-10-03T01:00:00Z", "2026-10-03T02:00:00Z"},
		{"*/15 9-17 * * MON-FRI", "America/Toronto", "2026-10-02T21:45:00Z", "2026-10-05T13:00:00Z"},
		{"30 2 * * *", "America/Toronto", "2026-03-08T06:00:00Z", "2026-03-09T06:30:00Z"},
		{"30 1 * * *", "America/Toronto", "2026-11-01T05:30:00Z", "2026-11-01T06:30:00Z"},
		{"0 0 29 2 *", "UTC", "2026-10-03T00:00:00Z", "2028-02-29T00:00:00Z"},
	} {
		t.Run(tc.expr+tc.after, func(t *testing.T) {
			out, err := upcoming(tc.expr, tc.zone, instant(tc.after))
			if err != nil || len(out) != 5 || !out[0].Equal(instant(tc.want)) {
				t.Fatalf("got %v, %v", out, err)
			}
		})
	}
	for _, tc := range [][2]string{{"* * * * * *", "UTC"}, {"@daily", "UTC"}, {"* * * * *", "Local"}, {"* * * * *", "Bad/Zone"}, {"*/0 * * * *", "UTC"}, {"0 0 31 2 *", "UTC"}, {"TZ=UTC * * * * *", "UTC"}} {
		if _, err := upcoming(tc[0], tc[1], time.Now()); err == nil {
			t.Fatalf("accepted %v", tc)
		}
	}
}
func fixture(t *testing.T) (*Module, *http.ServeMux, platform.User, string) {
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
	schema := "schedule_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	_, err = procedures.New(ctx, db, vault, queue, nil)
	if err != nil {
		t.Fatal(err)
	}
	queue.Handle("procedure.run", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	actor := platform.User{ID: platform.ID(), Username: "scheduler-admin", Role: "admin"}
	id := platform.ID()
	// Core's auth module adds account expiry, which owners are checked
	// against; this fixture has no auth module.
	if _, err = db.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS expires_at timestamptz`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'test','admin')`, actor.ID, actor.Username); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO procedures(id,name,description,definition,owner_id) VALUES($1,'Workflow','','[]',$2)`, id, actor.ID); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, queue, func(ctx context.Context, id string) (jobs.Prepared, int, error) {
		p, err := jobs.Prepare("procedure.run", "procedure:"+id, "Workflow", map[string]string{"secret": "scheduled-secret"})
		return p, 1, err
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	return m, mux, actor, id
}
func request(t *testing.T, h http.Handler, u platform.User, method, path string, body any, want int) []byte {
	t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r = r.WithContext(platform.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.Bytes()
}
func add(t *testing.T, m *Module, h http.Handler, u platform.User, p, policy string, due time.Time) string {
	t.Helper()
	b := request(t, h, u, "POST", "/api/schedules", input{Name: platform.ID(), ProcedureID: p, Expression: "* * * * *", Timezone: "UTC", MissedPolicy: policy, Enabled: true}, 200)
	var result struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(b, &result)
	if _, err := m.DB.Exec(context.Background(), `UPDATE schedules SET next_run=$2 WHERE id=$1`, result.ID, due); err != nil {
		t.Fatal(err)
	}
	return result.ID
}
func scalar(t *testing.T, m *Module, query string, args ...any) int {
	t.Helper()
	var n int
	if err := m.DB.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func tick(t *testing.T, m *Module, now time.Time) {
	t.Helper()
	if err := m.Tick(context.Background(), now); err != nil {
		t.Fatal(err)
	}
}
func TestConcurrentOccurrenceAndPersistence(t *testing.T) {
	m, h, u, p := fixture(t)
	now := time.Now().UTC().Truncate(time.Minute).Add(10 * time.Second)
	id := add(t, m, h, u, p, "once", now.Add(-time.Hour))
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- m.Tick(context.Background(), now) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if scalar(t, m, `SELECT count(*) FROM jobs`) != 1 || scalar(t, m, `SELECT count(*) FROM schedule_occurrences`) != 1 {
		t.Fatal("duplicate or missing submission")
	}
	var encrypted string
	if err := m.DB.QueryRow(context.Background(), `SELECT payload FROM jobs`).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "scheduled-secret") {
		t.Fatal("plaintext snapshot")
	}
	restored, err := New(context.Background(), m.DB, m.Jobs, m.Prepare)
	if err != nil {
		t.Fatal(err)
	}
	tick(t, restored, now)
	if scalar(t, m, `SELECT count(*) FROM jobs`) != 1 {
		t.Fatal("restart replayed occurrence")
	}
	b := request(t, h, u, "GET", "/api/schedules/"+id+"/history", nil, 200)
	if !bytes.Contains(b, []byte(`"jobState":"pending"`)) {
		t.Fatalf("missing linked history: %s", b)
	}
	tick(t, m, now.Add(time.Minute))
	if scalar(t, m, `SELECT count(*) FROM schedule_occurrences WHERE outcome='skipped'`) != 1 {
		t.Fatal("overlap not skipped")
	}
	if scalar(t, m, `SELECT count(*) FROM audit WHERE action='schedule.occurrence'`) != 2 {
		t.Fatal("missing audit")
	}
}
func TestMissedPausedDisabledAndRevoked(t *testing.T) {
	for _, scenario := range []string{"skip", "once", "paused", "disabled", "revoked", "demoted"} {
		t.Run(scenario, func(t *testing.T) {
			m, h, u, p := fixture(t)
			now := time.Now().UTC()
			policy := "once"
			if scenario == "skip" {
				policy = "skip"
			}
			id := add(t, m, h, u, p, policy, now.Add(-24*time.Hour))
			ctx := context.Background()
			var err error
			switch scenario {
			case "paused":
				_, err = m.DB.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{paused}','true') WHERE key='jobs'`)
			case "disabled":
				_, err = m.DB.Exec(ctx, `UPDATE schedules SET enabled=false WHERE id=$1`, id)
			case "revoked":
				_, err = m.DB.Exec(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, u.ID)
			case "demoted":
				_, err = m.DB.Exec(ctx, `UPDATE users SET role='viewer' WHERE id=$1`, u.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			tick(t, m, now)
			wantJobs := 0
			if scenario == "once" {
				wantJobs = 1
			}
			if got := scalar(t, m, `SELECT count(*) FROM jobs`); got != wantJobs {
				t.Fatalf("got %d jobs", got)
			}
			wantOccurrences := 1
			if scenario == "paused" || scenario == "disabled" {
				wantOccurrences = 0
			}
			if scalar(t, m, `SELECT count(*) FROM schedule_occurrences`) != wantOccurrences {
				t.Fatal("incorrect history")
			}
			if scenario == "revoked" || scenario == "demoted" {
				if scalar(t, m, `SELECT count(*) FROM schedule_occurrences WHERE outcome='blocked'`) != 1 {
					t.Fatal("owner not blocked")
				}
			}
			if scenario == "paused" {
				_, err = m.DB.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{paused}','false') WHERE key='jobs'`)
				if err != nil {
					t.Fatal(err)
				}
				tick(t, m, now)
				if scalar(t, m, `SELECT count(*) FROM jobs`) != 1 {
					t.Fatal("catch-up after pause")
				}
			}
		})
	}
}
func TestAtomicFailureAndStalePreparation(t *testing.T) {
	m, h, u, p := fixture(t)
	now := time.Now().UTC()
	id := add(t, m, h, u, p, "once", now.Add(-time.Minute))
	original := m.Prepare
	m.Prepare = func(context.Context, string) (jobs.Prepared, int, error) {
		return jobs.Prepared{}, 0, errors.New("do not expose secret")
	}
	tick(t, m, now)
	if scalar(t, m, `SELECT count(*) FROM schedule_occurrences WHERE outcome='failed'`) != 1 {
		t.Fatal("missing failure")
	}
	b := request(t, h, u, "GET", "/api/schedules/"+id+"/history", nil, 200)
	if bytes.Contains(b, []byte("do not expose secret")) {
		t.Fatal("leaked preparation error")
	}
	m.Prepare = original
	_, err := m.DB.Exec(context.Background(), `CREATE FUNCTION reject_schedule_record() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit failure'; END $$; CREATE TRIGGER fail_record BEFORE INSERT ON schedule_occurrences FOR EACH ROW EXECUTE FUNCTION reject_schedule_record()`)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Tick(context.Background(), now.Add(time.Minute)); err == nil {
		t.Fatal("expected storage failure")
	}
	if scalar(t, m, `SELECT count(*) FROM jobs`) != 0 {
		t.Fatal("partial job escaped rollback")
	}
	_, err = m.DB.Exec(context.Background(), `DROP TRIGGER fail_record ON schedule_occurrences; UPDATE procedures SET version=2`)
	if err != nil {
		t.Fatal(err)
	}
	tick(t, m, now.Add(time.Minute))
	if scalar(t, m, `SELECT count(*) FROM schedule_occurrences`) != 1 {
		t.Fatal("stale procedure consumed occurrence")
	}
}
func TestAPIValidationAndLifecycle(t *testing.T) {
	m, h, u, p := fixture(t)
	now := time.Now().UTC()
	id := add(t, m, h, u, p, "once", now.Add(-time.Minute))
	viewer := u
	viewer.Role = "viewer"
	for _, route := range []struct{ method, path string }{{"GET", "/api/schedules"}, {"POST", "/api/schedules"}, {"PUT", "/api/schedules/" + id}, {"DELETE", "/api/schedules/" + id}, {"POST", "/api/schedules/preview"}, {"GET", "/api/schedules/" + id + "/history"}} {
		request(t, h, viewer, route.method, route.path, nil, 403)
	}
	request(t, h, u, "POST", "/api/schedules/preview", map[string]string{"expression": "bad", "timezone": "UTC"}, 400)
	request(t, h, u, "POST", "/api/schedules/preview", map[string]string{"expression": "0 2 * * *", "timezone": "America/Toronto"}, 200)
	in := input{Name: "Edited", ProcedureID: p, Expression: "0 3 * * *", Timezone: "UTC", MissedPolicy: "skip", Enabled: false, Version: 1}
	request(t, h, u, "PUT", "/api/schedules/"+id, in, 200)
	request(t, h, u, "PUT", "/api/schedules/"+id, in, 409)
	tick(t, m, now)
	if scalar(t, m, `SELECT count(*) FROM jobs`) != 0 {
		t.Fatal("disabled schedule ran")
	}
	in.Enabled = true
	in.Version = 2
	request(t, h, u, "PUT", "/api/schedules/"+id, in, 200)
	if scalar(t, m, `SELECT count(*) FROM schedules WHERE next_run>now() AND enabled`) != 1 {
		t.Fatal("cursor not reset")
	}
	request(t, h, u, "DELETE", "/api/schedules/"+id, map[string]int{"version": 2}, 409)
	request(t, h, u, "DELETE", "/api/schedules/"+id, map[string]int{"version": 3}, 200)
	if scalar(t, m, `SELECT count(*) FROM schedules`) != 0 {
		t.Fatal("not deleted")
	}
}

func TestEditsDuringPreparationAndAcceptedJobSurvivesDeletion(t *testing.T) {
	m, h, u, p := fixture(t)
	now := time.Now().UTC().Truncate(time.Minute).Add(10 * time.Second)
	id := add(t, m, h, u, p, "skip", now.Add(-10*time.Second))
	candidate, err := scan(m.DB.QueryRow(context.Background(), `SELECT `+columns+` FROM schedules s JOIN users u ON u.id=s.owner_id WHERE s.id=$1`, id))
	if err != nil {
		t.Fatal(err)
	}
	original := m.Prepare
	m.Prepare = func(ctx context.Context, p string) (jobs.Prepared, int, error) {
		_, err := m.DB.Exec(ctx, `UPDATE schedules SET enabled=false,version=version+1 WHERE id=$1`, id)
		if err != nil {
			return jobs.Prepared{}, 0, err
		}
		return original(ctx, p)
	}
	if err = m.dispatch(context.Background(), candidate, now); err != nil {
		t.Fatal(err)
	}
	if scalar(t, m, `SELECT count(*) FROM schedule_occurrences`) != 0 {
		t.Fatal("stale schedule submitted")
	}
	m.Prepare = original
	_, err = m.DB.Exec(context.Background(), `UPDATE schedules SET enabled=true WHERE id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	tick(t, m, now)
	if scalar(t, m, `SELECT count(*) FROM jobs`) != 1 {
		t.Fatal("on-time skip-policy occurrence missing")
	}
	if _, err = m.DB.Exec(context.Background(), `DELETE FROM procedures WHERE id=$1`, p); err == nil {
		t.Fatal("deleted referenced procedure")
	}
	request(t, h, u, "DELETE", "/api/schedules/"+id, map[string]int{"version": 2}, 200)
	if scalar(t, m, `SELECT count(*) FROM jobs WHERE state='pending'`) != 1 {
		t.Fatal("deleting schedule affected accepted job")
	}
}
