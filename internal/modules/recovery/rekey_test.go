package recovery

import (
	"bytes"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestRecordsMoveToANewMasterKey: plans and run records keep their
// signatures over a replacement, one that was changed is still refused, and
// the old key signs nothing afterwards.
func TestRecordsMoveToANewMasterKey(t *testing.T) {
	r := newRunFixture(t)
	first, second := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	vault, _ := platform.NewVault(first)
	r.m.Vault = vault
	set := func(k platform.Keys) {
		t.Helper()
		if err := vault.SetKeys(k); err != nil {
			t.Fatal(err)
		}
	}
	ctx := tenant.With(r.ctx, tenant.Platform)
	plan := r.publish("Shop", twoStages())
	begin := func() string {
		t.Helper()
		run, code, msg := r.start("admin", "admin", plan.ID, StartInput{})
		if code >= 300 {
			t.Fatalf("start: %d %s", code, msg)
		}
		for i := 0; i < 8; i++ {
			for _, id := range []string{"a", "b", "c"} {
				r.ex.set(id, stSucceeded, "done")
			}
			r.tick()
		}
		return run.ID
	}
	good := begin()
	bad := begin()
	if _, err := r.db.Exec(ctx, `UPDATE recovery_run_events SET actor='mallory' WHERE run_id::text=$1 AND seq=2`, bad); err != nil {
		t.Fatal(err)
	}
	all := func(when string) {
		t.Helper()
		if p := r.m.verifyEvents(ctx, 1, good); p != "" {
			t.Fatal(when, p)
		}
		if p := r.m.verifyEvents(ctx, 1, bad); !strings.HasPrefix(p, "Event 2 ") {
			t.Fatal(when, "the changed record:", p)
		}
		if _, _, err := r.m.published(ctx, 1, plan1(t, r, plan.ID)); err != nil {
			t.Fatal(when, err)
		}
	}
	rekey := func(dry, any bool) {
		t.Helper()
		if n, err := r.m.Rekey(ctx, dry); err != nil || n > 0 != any {
			t.Fatal("left ", n, err)
		}
	}
	all("before")
	set(platform.Keys{Master: second, Data: first, Partner: first})
	all("started")
	rekey(true, true)
	rekey(false, false)
	rekey(true, false)
	all("moved")
	set(platform.Keys{Master: first, Data: first, Partner: second})
	rekey(true, true)
	rekey(false, false)
	set(platform.Keys{Master: first, Data: first})
	all("back")
	set(platform.Keys{Master: second, Data: first, Partner: first})
	rekey(false, false)
	set(platform.Keys{Master: second, Data: first, Retired: [][]byte{first}})
	all("committed")
	var version int
	var hash string
	if err := r.db.QueryRow(ctx, `SELECT version,definition_hash FROM recovery_plan_versions WHERE plan_id::text=$1`, plan.ID).Scan(&version, &hash); err != nil {
		t.Fatal(err)
	}
	old, _ := platform.NewVault(first)
	if r.m.verifyVersion(plan.ID, version, hash, signVersionWith(old.Derive("recovery-plan-versions"), plan.ID, version, hash)) {
		t.Fatal("a version signed with the old key counts")
	}
}

func plan1(t *testing.T, r *runFixture, id string) Plan {
	t.Helper()
	return decode[Plan](t, r.as("admin", "admin", "GET", "/api/recovery/plans/"+id, nil, tenant.Platform))
}
