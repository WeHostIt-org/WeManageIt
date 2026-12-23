package recovery

import (
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A review of objectives shows each service before and after with the
// policy that backs it up, by the same rules as the change, and saves
// nothing.
func TestReviewObjectives(t *testing.T) {
	f := newFixture(t)
	f.evaluate()
	f.rights["manager"] = map[string]bool{RightManage: true}
	f.hidden["server:"+srvB] = true
	item := func(id string, rpo, version int) map[string]any {
		return map[string]any{"serviceKey": "server:" + id, "rtoMinutes": 120, "rpoMinutes": rpo, "site": "", "notes": "", "excluded": false, "version": version}
	}
	const path = "/api/recovery/objectives/review"
	rows := func() (n int) {
		t.Helper()
		if err := f.db.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM recovery_objectives)+(SELECT count(*) FROM audit)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := rows()
	body := map[string]any{"items": []any{item(srvA, 1440, 0), item(srvB, 60, 0)}}
	w := f.as("admin", "admin", "POST", path, body, tenant.Platform)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	v := decode[platform.Review](t, w)
	by := map[string]platform.ReviewChange{}
	for _, c := range v.Changes {
		by[c.Name] = c
	}
	if a := by["alpha"]; !strings.Contains(a.Detail, "RPO not set to 1 d") || !strings.Contains(a.Detail, "Backed up by Nightly") {
		t.Errorf("alpha %+v", a)
	}
	// Its newest copy is ten hours old.
	if b := by["bravo"]; !strings.Contains(b.Detail, "too old for the new RPO") {
		t.Errorf("bravo %+v", b)
	}
	if v.Blocked || v.Total != 2 {
		t.Errorf("%+v", v)
	}
	if after := rows(); after != before {
		t.Errorf("wrote %d rows", after-before)
	}
	if w = f.as("nobody", "operator", "POST", path, body, tenant.Platform); w.Code != 403 {
		t.Errorf("without the right: %d", w.Code)
	}
	// A service the person may not see reads as not found, and policies they
	// may not open are counted, not named.
	if w = f.as("manager", "operator", "POST", path, body, tenant.Platform); w.Code != 404 {
		t.Errorf("hidden service: %d %s", w.Code, w.Body.String())
	}
	w = f.as("manager", "operator", "POST", path, map[string]any{"items": []any{item(srvA, 60, 0)}}, tenant.Platform)
	if w.Code != 200 || strings.Contains(w.Body.String(), "Nightly") || !strings.Contains(w.Body.String(), "1 policy you may not open") {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	// A change made since blocks it.
	if w = f.as("admin", "admin", "PUT", "/api/recovery/objectives", map[string]any{"items": []any{item(srvA, 60, 0)}}, tenant.Platform); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if v = decode[platform.Review](t, f.as("admin", "admin", "POST", path, map[string]any{"items": []any{item(srvA, 60, 0)}}, tenant.Platform)); !v.Blocked {
		t.Errorf("%+v", v)
	}
}
