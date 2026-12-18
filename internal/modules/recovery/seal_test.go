package recovery

import (
	"strings"
	"testing"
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
	if got := r.run("admin", "admin", run.ID); !strings.Contains(got.RecordProblem, "audit trail sealed") {
		t.Fatalf("a shortened record: %q", got.RecordProblem)
	}
}
