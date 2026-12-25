package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/secrets"
)

// scripted is a rotator over a system that accepts a set of values, which
// fails at the steps a test names.
type scripted struct {
	mu    sync.Mutex
	valid map[string]bool
	fail  map[string]bool
	calls []string
	made  int
	// later counts down to the one call of a step that fails.
	later map[string]int
	saw   func(value string)
}

func (s *scripted) Info() secrets.RotatorInfo {
	return secrets.RotatorInfo{ID: "scripted", Label: "Scripted", Overlap: true, Fields: []secrets.RotatorField{}}
}
func (s *scripted) Validate(map[string]string) error { return nil }
func (s *scripted) Generate(map[string]string, string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.made++
	v := fmt.Sprintf("Rotated%dKq7vTz4mRk9wXc2p", s.made)
	s.saw(v)
	return v, nil
}
func (s *scripted) do(step string, value string, f func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, step)
	if s.later[step]--; s.fail[step] || s.later[step] == 0 {
		// A careless rotator quotes the value; the engine must hide it.
		return errors.New("refused " + value)
	}
	f()
	return nil
}
func (s *scripted) works(step, value string) error {
	ok := false
	if err := s.do(step, value, func() { ok = s.valid[value] }); err != nil {
		return err
	}
	if !ok {
		return errors.New("the value does not work")
	}
	return nil
}
func (s *scripted) Current(_ context.Context, t secrets.Target) error {
	return s.works("current", t.Old)
}
func (s *scripted) Apply(_ context.Context, t secrets.Target) error {
	return s.do("apply", t.New, func() { s.valid[t.New] = true })
}
func (s *scripted) Verify(_ context.Context, t secrets.Target) error {
	return s.works("verify", t.New)
}
func (s *scripted) Revert(_ context.Context, t secrets.Target) error {
	return s.do("revert", t.Old, func() { delete(s.valid, t.New) })
}
func (s *scripted) Revoke(_ context.Context, t secrets.Target) error {
	return s.do("revoke", t.Old, func() { delete(s.valid, t.Old) })
}
func (s *scripted) set(steps ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls, s.fail, s.later = nil, map[string]bool{}, map[string]int{}
	for _, x := range steps {
		s.fail[x] = true
	}
}

// failAt lets a step fail the nth time only.
func (s *scripted) failAt(step string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.later[step] = n
}
func (s *scripted) accepts(value string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.valid[value]
}

// rotationFixture adds a scripted source and consumers that remember the
// value they were last deployed with.
type rotationFixture struct {
	*secretsFixture
	source *scripted
	mu     sync.Mutex
	// holds is each consumer's value; broken fail with a new one, and
	// stopped are not running.
	holds   map[string]string
	order   []string
	broken  map[string]bool
	stopped map[string]bool
}

func newRotationFixture(t *testing.T, name string) *rotationFixture {
	f := &rotationFixture{secretsFixture: newSecretsFixture(t, name), holds: map[string]string{}, broken: map[string]bool{}, stopped: map[string]bool{}}
	f.source = &scripted{valid: map[string]bool{}, fail: map[string]bool{}, later: map[string]int{}, saw: func(v string) {
		f.plantedMu.Lock()
		defer f.plantedMu.Unlock()
		f.planted = append(f.planted, v)
	}}
	f.app.Secrets.AddRotator(f.source)
	f.app.Secrets.Redeploy = func(ctx context.Context, u secrets.Usage, out io.Writer) (bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.stopped[u.Name] {
			return false, nil
		}
		v := f.value("APP_DB_PASSWORD")
		if !f.source.accepts(v) {
			return true, errors.New("it could not sign in")
		}
		f.order = append(f.order, u.Name)
		if f.broken[u.Name] {
			f.broken[u.Name] = false
			return true, errors.New(u.Name + " reports unhealthy")
		}
		f.holds[u.Name] = v
		// Output goes into the execution, which has to mask it.
		fmt.Fprintln(out, "deployed with "+v)
		return true, nil
	}
	return f
}

func (f *rotationFixture) value(name string) string {
	var sealed string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name=$1`, name).Scan(&sealed); err != nil {
		f.t.Error(err)
		return ""
	}
	v, err := f.vault.Open(sealed)
	if err != nil {
		f.t.Error(err)
	}
	return v
}

func (f *rotationFixture) run(id string) secrets.Run {
	f.t.Helper()
	var r secrets.Run
	b := f.call(f.admin, "GET", "/api/secret-rotations/"+id, nil, 200)
	f.clean("a rotation", b)
	f.decode(b, &r)
	return r
}

// settle waits until a run's execution is over.
func (f *rotationFixture) settle(id string) secrets.Run {
	f.t.Helper()
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		r := f.run(id)
		var busy bool
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE kind='secret.rotate' AND state IN ('pending','running'))`).Scan(&busy); err != nil {
			f.t.Fatal(err)
		}
		if r.State != "running" && !busy {
			return r
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("the rotation did not end: %+v", r)
		}
	}
}

func (f *rotationFixture) rotate(id string) secrets.Run {
	f.t.Helper()
	var r secrets.Run
	f.decode(f.call(f.admin, "POST", "/api/secrets/"+id+"/rotate", map[string]string{"reason": "Quarterly rotation"}, 202), &r)
	return f.settle(r.ID)
}

func (f *rotationFixture) consumers(want string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, v := range f.holds {
		if v != want {
			f.t.Errorf("%s holds another value than it should", name)
		}
	}
}

func (f *rotationFixture) alerts() (level string) {
	f.t.Helper()
	_ = f.app.Auth.DB.QueryRow(f.ctx, `SELECT level FROM alerts WHERE type=$1 AND resolved_at IS NULL`, alerts.SecretRotation).Scan(&level)
	return level
}

func (f *rotationFixture) kept(id string) (n int) {
	f.t.Helper()
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM secret_rotation_runs WHERE id::text=$1 AND (new_value<>'' OR old_value<>'')`, id).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// TestSecretsRotation is phase SM2's safe sequence, and what happens when
// each of its steps fails.
func TestSecretsRotation(t *testing.T) {
	f := newRotationFixture(t, "secretsrotation")
	const first = "Vq7dTz4mRk9wXc2pLh6s"
	x := f.secret("APP_DB_PASSWORD", first)
	f.source.valid[first] = true
	for _, s := range []string{"api", "shop", "web"} {
		f.stack(s, map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD"})
		f.holds[s] = first
	}
	f.stack("asleep", map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD"})
	f.stopped["asleep"] = true
	path := "/api/secrets/" + x.ID

	// Who may, and what a policy may say.
	operator := f.user("rotator", "operator")
	for _, r := range []string{"GET " + path + "/rotation", "PUT " + path + "/rotation", "POST " + path + "/rotate", "GET /api/secret-rotations", "GET /api/secret-rotations/rotators", "GET /api/secret-rotations/x", "POST /api/secret-rotations/x/resolve", "POST /api/secret-rotations/incident"} {
		method, p, _ := strings.Cut(r, " ")
		f.call(operator, method, p, map[string]any{}, 403)
	}
	f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "Before a policy"}, 409)
	policy := map[string]any{"rotator": "scripted", "everyDays": 30, "enabled": false, "approval": true, "graceMinutes": 0, "batch": 2, "pauseSeconds": 0, "config": map[string]string{}, "version": 0}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range policy {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	for _, bad := range []map[string]any{{"rotator": "none"}, {"everyDays": 0}, {"batch": 0}, {"graceMinutes": -1}, {"config": map[string]string{"x": "y"}}, {"rotator": "supplied", "enabled": true}} {
		f.call(f.admin, "PUT", path+"/rotation", with(bad), 400)
	}
	f.call(f.admin, "PUT", path+"/rotation", policy, 200)
	f.call(f.admin, "PUT", path+"/rotation", policy, 409)
	f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "no"}, 400)
	var rotation secrets.Rotation
	f.decode(f.call(f.admin, "GET", path+"/rotation", nil, 200), &rotation)
	if !rotation.CanRotate || !rotation.Overlap || len(rotation.Plan) == 0 {
		t.Fatalf("%+v", rotation)
	}

	// It works: in order, everything has the new value, the old is revoked.
	f.source.set()
	r := f.rotate(x.ID)
	second := f.value("APP_DB_PASSWORD")
	if r.State != "succeeded" || second == first || f.source.accepts(first) || !f.source.accepts(second) || f.kept(r.ID) != 0 {
		t.Fatalf("%+v", r)
	}
	f.consumers(second)
	if want := []string{"current", "apply", "verify", "verify", "revoke"}; !slices.Equal(f.source.calls, want) {
		t.Fatalf("calls %v", f.source.calls)
	}
	skipped := 0
	for _, s := range r.Steps {
		if s.State == "skipped" {
			skipped++
		}
	}
	if skipped != 1 || f.holds["asleep"] != "" {
		t.Fatalf("a stopped Stack was started: %+v", r.Steps)
	}
	if n := f.list(f.admin)["shared/APP_DB_PASSWORD"]; n.ChangedAt == nil {
		t.Fatal("the inventory does not know the value changed")
	}

	// Each failure leaves the old value working everywhere.
	for _, c := range []struct {
		step, state string
	}{{"current", "failed"}, {"apply", "rolled_back"}, {"verify", "rolled_back"}} {
		f.source.set(c.step)
		r = f.rotate(x.ID)
		if r.State != c.state || f.value("APP_DB_PASSWORD") != second || !f.source.accepts(second) || f.kept(r.ID) != 0 || f.alerts() != "warning" {
			t.Fatalf("%s fails: %+v", c.step, r)
		}
		if c.step == "current" && slices.Contains(f.source.calls, "apply") {
			t.Fatal("the source was changed although the current value does not work")
		}
		f.consumers(second)
	}
	// A consumer that does not come back up: the ones before it, and it,
	// get the old value again.
	f.source.set()
	f.order, f.broken["shop"] = nil, true
	r = f.rotate(x.ID)
	if r.State != "rolled_back" || f.value("APP_DB_PASSWORD") != second || !f.source.accepts(second) {
		t.Fatalf("a consumer fails: %+v", r)
	}
	f.consumers(second)
	if !slices.Equal(f.order, []string{"api", "shop", "api", "shop"}) {
		t.Fatalf("deployed %v", f.order)
	}
	// The rollback fails too: stuck, with both values kept, until a person
	// settles it.
	f.source.set("verify", "revert")
	r = f.rotate(x.ID)
	if r.State != "stuck" || f.kept(r.ID) != 1 || f.alerts() != "critical" {
		t.Fatalf("stuck: %+v", r)
	}
	f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "While stuck"}, 409)
	f.call(f.admin, "POST", path+"/delete", map[string]any{"confirm": "APP_DB_PASSWORD", "reason": "While stuck", "force": true}, 409)
	resolve := func(id, action string, want int) {
		t.Helper()
		f.call(f.admin, "POST", "/api/secret-rotations/"+id+"/resolve", map[string]string{"action": action, "reason": "Settling it"}, want)
	}
	resolve(r.ID, "nothing", 400)
	f.source.set()
	resolve(r.ID, "rollback", 200)
	if r = f.settle(r.ID); r.State != "rolled_back" || f.kept(r.ID) != 0 || !f.source.accepts(second) {
		t.Fatalf("settled: %+v", r)
	}
	f.consumers(second)
	resolve(r.ID, "rollback", 409)

	// The grace period: both work, then the old one is revoked; or the
	// rotation is undone within it.
	f.call(f.admin, "PUT", path+"/rotation", with(map[string]any{"graceMinutes": 60, "version": 1}), 200)
	f.source.set()
	r = f.rotate(x.ID)
	third := f.value("APP_DB_PASSWORD")
	if r.State != "grace" || r.GraceUntil == nil || !f.source.accepts(second) || !f.source.accepts(third) {
		t.Fatalf("grace: %+v", r)
	}
	if err := f.app.Secrets.Tick(f.ctx); err != nil || f.run(r.ID).State != "grace" {
		t.Fatalf("the grace period ended early: %v", err)
	}
	resolve(r.ID, "rollback", 200)
	if r = f.settle(r.ID); r.State != "rolled_back" || f.value("APP_DB_PASSWORD") != second || f.source.accepts(third) {
		t.Fatalf("undone: %+v", r)
	}
	f.consumers(second)
	r = f.rotate(x.ID)
	f.app.Secrets.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if err := f.app.Secrets.Tick(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.app.Secrets.Now = nil
	if r = f.run(r.ID); r.State != "succeeded" || f.source.accepts(second) || f.kept(r.ID) != 0 {
		t.Fatalf("after the grace period: %+v", r)
	}

	// Nobody settles a stuck one: a reminder every day, and after the days
	// in the settings both kept values are destroyed.
	f.source.set("verify", "revert")
	r = f.rotate(x.ID)
	if r.State != "stuck" || !r.KeepsValues {
		t.Fatalf("stuck: %+v", r)
	}
	f.source.set()
	reminders := func() (n int) {
		t.Helper()
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE type=$1 AND title LIKE '%is still stuck' AND level='critical'`, alerts.SecretRotation).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, c := range []struct {
		after           time.Duration
		reminders, kept int
	}{{23 * time.Hour, 0, 1}, {25 * time.Hour, 1, 1}, {26 * time.Hour, 1, 1}, {13*24*time.Hour + time.Hour, 2, 1}, {14*24*time.Hour + time.Minute, 3, 0}, {14*24*time.Hour + time.Hour, 3, 0}, {16 * 24 * time.Hour, 4, 0}} {
		f.app.Secrets.Now = func() time.Time { return time.Now().Add(c.after) }
		err := f.app.Secrets.Tick(f.ctx)
		f.app.Secrets.Now = nil
		if err != nil || reminders() != c.reminders || f.kept(r.ID) != c.kept {
			t.Fatalf("after %s: %d reminders, %d kept, %v", c.after, reminders(), f.kept(r.ID), err)
		}
	}
	if r = f.run(r.ID); r.State != "stuck" || r.KeepsValues {
		t.Fatalf("after the limit: %+v", r)
	}
	resolve(r.ID, "rollback", 409)
	resolve(r.ID, "close", 200)
	// The value in Shared Configuration was never touched.
	if v := f.value("APP_DB_PASSWORD"); !f.source.accepts(v) {
		t.Fatal("the value in use was lost")
	}
	r = f.rotate(x.ID)
	if r.State != "succeeded" && r.State != "grace" {
		t.Fatalf("after closing: %+v", r)
	}
	if r.State == "grace" {
		// A value that is not bound to this run is not used, though it was
		// sealed by this Core.
		if _, err := f.app.Auth.DB.Exec(f.ctx, `UPDATE secret_rotation_runs SET old_value=$2 WHERE id::text=$1`, r.ID, f.vault.Seal("planted-by-somebody")); err != nil {
			t.Fatal(err)
		}
		f.source.set()
		resolve(r.ID, "rollback", 200)
		if r = f.settle(r.ID); r.State != "stuck" || len(f.source.calls) != 0 {
			t.Fatalf("an unbound value was used: %+v", r)
		}
		resolve(r.ID, "close", 200)
	}

	// Core stopped in the middle of one.
	if _, err := f.app.Auth.DB.Exec(f.ctx, `UPDATE secret_rotation_runs SET state='running',changed=true,finished_at=NULL WHERE id::text=$1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Secrets.Tick(f.ctx); err != nil || f.run(r.ID).State != "stuck" {
		t.Fatalf("an interrupted rotation is not stuck: %v", err)
	}
	resolve(r.ID, "close", 200)
	if f.run(r.ID).State != "closed" || f.alerts() != "" {
		t.Fatal("closing it did not settle it")
	}
	f.sweep()
}

// TestSecretsRotationStarts is what starts a rotation without somebody
// pressing the button on that secret: the schedule, offboarding and an
// incident, with their approvals and a freeze window.
func TestSecretsRotationStarts(t *testing.T) {
	f := newRotationFixture(t, "secretsstarts")
	db := f.app.Auth.DB
	const first = "Vq7dTz4mRk9wXc2pLh6s"
	x := f.secret("APP_DB_PASSWORD", first)
	f.source.valid[first] = true
	f.stack("shop", map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD"})
	manual := f.secret("BY_HAND", "Hs8kPw3nZr6tYb9cQf4m")
	f.stack("other", map[string]string{"KEY": "BY_HAND"})
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	path := "/api/secrets/" + x.ID
	save := func(changes map[string]any, want int) {
		t.Helper()
		in := map[string]any{"rotator": "scripted", "everyDays": 30, "enabled": true, "approval": true, "batch": 1, "pauseSeconds": 0, "config": map[string]string{}}
		var version int
		_ = db.QueryRow(f.ctx, `SELECT version FROM secret_rotation_policies WHERE secret_id::text=$1`, x.ID).Scan(&version)
		in["version"] = version
		for k, v := range changes {
			in[k] = v
		}
		f.call(f.admin, "PUT", path+"/rotation", in, want)
	}
	later := func(d time.Duration) {
		t.Helper()
		f.app.Secrets.Now = func() time.Time { return time.Now().Add(d) }
		err := f.app.Secrets.Tick(f.ctx)
		f.app.Secrets.Now = nil
		if err != nil {
			t.Fatal(err)
		}
	}
	latest := func() secrets.Run {
		t.Helper()
		var runs []secrets.Run
		f.decode(f.call(f.admin, "GET", "/api/secret-rotations", nil, 200), &runs)
		if len(runs) == 0 {
			return secrets.Run{}
		}
		return runs[0]
	}

	// Due: it waits for an administrator by default. Rejecting it changes
	// nothing; approving it rotates.
	save(nil, 200)
	later(time.Hour)
	if latest().ID != "" {
		t.Fatal("a rotation started before it was due")
	}
	later(31 * 24 * time.Hour)
	r := latest()
	if r.State != "awaiting_approval" || r.Trigger != "scheduled" || f.value("APP_DB_PASSWORD") != first {
		t.Fatalf("due: %+v", r)
	}
	f.approve(f.other, "reject", 200)
	if r = latest(); r.State != "cancelled" || f.value("APP_DB_PASSWORD") != first {
		t.Fatalf("rejected: %+v", r)
	}
	later(62 * 24 * time.Hour)
	f.approve(f.other, "approve", 200)
	if r = f.settle(latest().ID); r.State != "succeeded" || r.Approver != "second-admin" || f.value("APP_DB_PASSWORD") == first {
		t.Fatalf("approved: %+v", r)
	}

	// Without the approval, which needs a recent sign-in to turn off, it
	// runs as whoever saved the policy.
	if _, err := db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()-interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	save(map[string]any{"approval": false}, 403)
	if _, err := db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()`); err != nil {
		t.Fatal(err)
	}
	save(map[string]any{"approval": false}, 200)
	later(200 * 24 * time.Hour)
	if r = f.settle(latest().ID); r.State != "succeeded" || r.RequestedBy != "infra-admin" {
		t.Fatalf("unattended: %+v", r)
	}

	// A freeze window stops it before anything is recorded or changed.
	frozen := f.app.Secrets.Frozen
	f.app.Secrets.Frozen = func(ctx context.Context, tx pgx.Tx, c secrets.Change) (func(string) error, error) {
		if len(c.Servers) != 1 || c.Servers[0] != f.env {
			t.Errorf("servers %v", c.Servers)
		}
		return nil, errors.New("Changes are frozen")
	}
	before := latest().ID
	f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "During a freeze"}, 400)
	if latest().ID != before {
		t.Fatal("a frozen rotation was recorded")
	}
	f.app.Secrets.Frozen = frozen

	// The owner leaves.
	f.user("leaver", "admin")
	var detail secrets.Detail
	f.decode(f.call(f.admin, "GET", path, nil, 200), &detail)
	f.call(f.admin, "PUT", path, map[string]any{"owner": "leaver", "version": detail.Secret.Version}, 200)
	save(map[string]any{"enabled": false, "onOffboarding": true}, 200)
	later(0)
	if latest().ID != before {
		t.Fatal("a rotation started while the owner is active")
	}
	if _, err := db.Exec(f.ctx, `UPDATE users SET status='disabled' WHERE username='leaver'`); err != nil {
		t.Fatal(err)
	}
	later(0)
	if r = latest(); r.Trigger != "offboarding" || r.State != "awaiting_approval" {
		t.Fatalf("offboarding: %+v", r)
	}
	f.approve(f.other, "reject", 200)
	later(0)
	if latest().ID != r.ID {
		t.Fatal("the same offboarding asked twice")
	}

	// An incident on the Server: first the plan, then everything that can.
	var plan secrets.IncidentPlan
	f.call(f.admin, "POST", "/api/secret-rotations/incident", map[string]any{}, 400)
	f.decode(f.call(f.admin, "POST", "/api/secret-rotations/incident", map[string]any{"serverId": f.env}, 200), &plan)
	if len(plan.Items) != 2 || plan.Started != 0 || !plan.Items[0].Rotates || plan.Items[1].Rotates || plan.Items[1].SecretID != manual.ID || latest().ID != r.ID {
		t.Fatalf("plan: %+v", plan)
	}
	f.call(f.admin, "POST", "/api/secret-rotations/incident", map[string]any{"serverId": f.env, "start": true}, 400)
	f.decode(f.call(f.admin, "POST", "/api/secret-rotations/incident", map[string]any{"serverId": f.env, "start": true, "reason": "The Server was broken into"}, 200), &plan)
	if plan.Started != 1 || f.settle(plan.Items[0].RunID).State != "succeeded" {
		t.Fatalf("incident: %+v", plan)
	}

	// The Change Calendar keeps a record of a rotation it allowed.
	var recorded int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM change_events WHERE kind=$1 AND job_id IS NOT NULL`, secrets.JobKind).Scan(&recorded); err != nil || recorded == 0 {
		t.Fatalf("%d rotations in the change ledger, %v", recorded, err)
	}

	// With the second approver on for reveals, every rotation waits too,
	// and whoever saved the policy cannot let it run.
	var strict secrets.Settings
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &strict)
	strict.SecondApprover = true
	f.decode(f.call(f.admin, "PUT", "/api/secrets/settings", strict, 200), &strict)
	held := f.value("APP_DB_PASSWORD")
	f.call(f.admin, "POST", path+"/rotate", map[string]string{"reason": "Quarterly rotation"}, 202)
	if r = latest(); r.State != "awaiting_approval" {
		t.Fatalf("with a second approver: %+v", r)
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "reject", 200)
	f.decode(f.call(f.admin, "POST", "/api/secret-rotations/incident", map[string]any{"serverId": f.env, "start": true, "reason": "The Server was broken into"}, 200), &plan)
	if r = latest(); r.Trigger != "incident" || r.State != "awaiting_approval" {
		t.Fatalf("an incident with a second approver: %+v", r)
	}
	f.approve(f.other, "reject", 200)
	save(map[string]any{"approval": false}, 200)
	later(400 * 24 * time.Hour)
	if r = latest(); r.Trigger != "scheduled" || r.State != "awaiting_approval" || f.value("APP_DB_PASSWORD") != held {
		t.Fatalf("due with a second approver: %+v", r)
	}
	f.approve(f.admin, "approve", 403)
	// Nobody answers: the run ends with its approval.
	later(8 * 24 * time.Hour)
	if r = f.run(r.ID); r.State != "cancelled" {
		t.Fatalf("an unanswered rotation: %+v", r)
	}
	if _, err := db.Exec(f.ctx, `UPDATE approvals SET state='cancelled' WHERE state='waiting'`); err != nil {
		t.Fatal(err)
	}
	save(map[string]any{"enabled": false}, 200)

	// A supplied value, and rotations that need a second administrator.
	f.call(f.admin, "PUT", "/api/secrets/"+manual.ID+"/rotation", map[string]any{"rotator": "supplied", "everyDays": 90, "approval": true, "batch": 1}, 200)
	var s secrets.Settings
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.ApproveRotations = true
	f.call(f.admin, "PUT", "/api/secrets/settings", s, 200)
	f.stopped["other"] = true
	rotate := "/api/secrets/" + manual.ID + "/rotate"
	f.call(f.admin, "POST", rotate, map[string]string{"reason": "No value given"}, 400)
	const supplied = "Zx5cVb8nMq2wEr7tYu4i"
	f.planted = append(f.planted, supplied)
	// The Stack has the secret from before the rule: nothing changes until
	// another administrator agrees to it as well.
	by := map[string]string{"reason": "Changed at the provider", "value": supplied}
	f.decode(f.call(f.admin, "POST", rotate, by, 202), &r)
	f.approve(f.other, "approve", 200)
	if r = f.settle(r.ID); r.State != "failed" || !strings.Contains(r.Message, "agree that the Stack other") || f.value("BY_HAND") == supplied {
		t.Fatalf("a Stack nobody agreed to: %+v", r)
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	b := f.call(f.admin, "POST", rotate, by, 202)
	f.clean("start", b)
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	f.decode(b, &r)
	if r = f.settle(r.ID); r.State != "succeeded" || f.value("BY_HAND") != supplied {
		t.Fatalf("supplied: %+v", r)
	}
	// Whoever asked is gone: nobody can be asked for them, and nothing
	// changes.
	by["value"] = "Pw4eRt6yUi8oPa2sDf3g"
	f.planted = append(f.planted, by["value"])
	f.decode(f.call(f.admin, "POST", rotate, by, 202), &r)
	f.exec(`UPDATE secret_rotation_runs SET requested_by='nobody' WHERE id::text=$1`, r.ID)
	f.approve(f.other, "approve", 200)
	if r = f.settle(r.ID); r.State != "failed" || !strings.Contains(r.Message, "has no account any more") || f.value("BY_HAND") != supplied {
		t.Fatalf("asked for by nobody: %+v", r)
	}
	f.sweep()
	var output string
	rows, err := db.Query(f.ctx, `SELECT to_jsonb(j)::text FROM jobs j WHERE kind='secret.rotate'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(&output); err != nil {
			t.Fatal(err)
		}
		f.clean("an execution", []byte(output))
	}
}
