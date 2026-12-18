package recovery

import (
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// A run's record is sealed in the audit trail when it ends: removing its
// last events and lowering its count together, which the events alone do
// not show, no longer goes unseen.
func TestARunsRecordIsSealedInTheAuditTrail(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	for _, id := range []string{"a", "b", "c"} {
		r.ex.set(id, stSucceeded, "done")
	}
	for i := 0; i < 8; i++ {
		r.tick()
	}
	got := r.run("admin", "admin", run.ID)
	if got.State != runSucceeded || got.RecordProblem != "" {
		t.Fatalf("run %s %q", got.State, got.RecordProblem)
	}
	var seals int
	if err := r.db.QueryRow(r.ctx, `SELECT count(*) FROM audit WHERE action=$1 AND resource=$2`, sealAction, "recovery-run:"+run.ID).Scan(&seals); err != nil || seals == 0 {
		t.Fatalf("seals: %d %v", seals, err)
	}
	// The last two events and the count, changed together.
	if _, err := r.db.Exec(r.ctx, `DELETE FROM recovery_run_events WHERE run_id::text=$1 AND seq>(SELECT event_seq-2 FROM recovery_runs WHERE id::text=$1)`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_runs SET event_seq=event_seq-2 WHERE id::text=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "sealed at event") {
		t.Fatalf("a shortened record: %q", got.RecordProblem)
	}
}

// The run keeps its own keyed seal: it still shows a shortened record when
// audit retention removed the audit trail's copies, and a seal changed or
// put back in the database does not pass.
func TestARunsSealOutlivesAuditRetention(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	for _, id := range []string{"a", "b", "c"} {
		r.ex.set(id, stSucceeded, "done")
	}
	for i := 0; i < 8; i++ {
		r.tick()
	}
	var sealed int64
	var mac string
	if err := r.db.QueryRow(r.ctx, `SELECT sealed_seq,seal_mac FROM recovery_runs WHERE id::text=$1`, run.ID).Scan(&sealed, &mac); err != nil || sealed == 0 || mac == "" {
		t.Fatalf("the run's seal: %d %q %v", sealed, mac, err)
	}
	// A seal changed by hand does not match.
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_runs SET seal_mac=md5(seal_mac) WHERE id::text=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "seal does not match") {
		t.Fatalf("a changed seal: %q", got.RecordProblem)
	}
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_runs SET seal_mac=$2 WHERE id::text=$1`, run.ID, mac); err != nil {
		t.Fatal(err)
	}
	// The audit trail's copies are gone, as retention would remove them;
	// the record is shortened with its count.
	if _, err := r.db.Exec(r.ctx, `DELETE FROM audit WHERE action=$1`, sealAction); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(r.ctx, `DELETE FROM recovery_run_events WHERE run_id::text=$1 AND seq>(SELECT event_seq-1 FROM recovery_runs WHERE id::text=$1)`, run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Exec(r.ctx, `UPDATE recovery_runs SET event_seq=event_seq-1 WHERE id::text=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "sealed at event") {
		t.Fatalf("a shortened record without audit seals: %q", got.RecordProblem)
	}
}

// A run's record is checked in one snapshot: events written while it is
// read never make an intact record look changed.
func TestRecordIsCheckedInOneSnapshot(t *testing.T) {
	r := newRunFixture(t)
	plan := r.publish("Shop", twoStages())
	run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
	if code >= 300 {
		t.Fatalf("start: %d %s", code, msg)
	}
	ctx := tenant.With(r.ctx, tenant.Platform)
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 40; i++ {
			if err := r.m.event(ctx, r.db, 1, run.ID, "admin", "admin", "note", "", "A note"); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 40; i++ {
		if p := r.m.verifyEvents(ctx, 1, run.ID); p != "" {
			t.Fatalf("an intact record read while it grew: %q", p)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
