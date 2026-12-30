package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestFlowSteps: a change a Flow's node asks for is checked first without
// saving anything, and then made on the Approval of exactly that by another
// active administrator, in place of a recent sign-in and of Cloud's own
// approval.
func TestFlowSteps(t *testing.T) {
	c := newChanges(t, true)
	people := map[string]platform.User{"u-admin": {ID: "u-admin", Role: "admin"}, "u-other": {ID: "u-other", Username: "other", Role: "admin"}, "u-viewer": {ID: "u-viewer", Role: "viewer"}}
	c.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) { u, ok := people[id]; return u, ok }
	signIns := 0
	c.m.StepUp = func(w http.ResponseWriter, _ *http.Request) bool {
		signIns++
		platform.Error(w, 403, "Sign in again")
		return false
	}
	step := func(by, print, path string, in any) (int, []byte) {
		raw, _ := json.Marshal(in)
		r := httptest.NewRequest("POST", path, bytes.NewReader(raw))
		ctx := platform.WithFlowRun(platform.WithUser(r.Context(), people["u-admin"]), "run")
		w := httptest.NewRecorder()
		c.mux.ServeHTTP(w, r.WithContext(platform.WithApprovedStep(ctx, platform.ApprovedStepInfo{By: "other", ByID: by, Fingerprint: print})))
		return w.Code, w.Body.Bytes()
	}
	check := func(path string, in any) (p Plan) {
		t.Helper()
		code, body := c.call("admin", "POST", path, in)
		c.decode(code, 200, body, &p)
		if p.State != "checked" || len(p.Fingerprint) != 64 || p.Label == "" {
			t.Fatalf("plan: %+v", p)
		}
		return p
	}
	rows := func() (n int) {
		_ = c.m.DB.QueryRow(c.ctx, `SELECT (SELECT count(*) FROM cloud_operations)+(SELECT count(*) FROM cloud_servers WHERE origin='created')`).Scan(&n)
		return
	}
	in := CreateInput{Connection: c.conn.ID, Name: "node-1", Type: "cx22", Location: "nbg1", Image: "ubuntu-24.04"}
	dry := in
	dry.Check = true
	p := check("/api/cloud/servers", dry)
	if p.Monthly != "3.79" || p.Currency != "EUR" || !strings.Contains(p.Label, "node-1") || rows() != 0 || signIns != 0 || len(c.approvals) != 0 {
		t.Fatalf("a check: %+v, rows %d, sign-ins %d, approvals %d", p, rows(), signIns, len(c.approvals))
	}
	// Without an Approval behind it the same request needs the sign-in.
	if code, _ := c.call("admin", "POST", "/api/cloud/servers", in); code != 403 || signIns != 1 {
		t.Fatal("no sign-in was asked for:", code)
	}
	for name, x := range map[string]struct {
		by, print string
		code      int
	}{"another change": {"u-other", strings.Repeat("0", 64), 409}, "the requester": {"u-admin", p.Fingerprint, 403}, "not an administrator": {"u-viewer", p.Fingerprint, 403}, "gone": {"u-left", p.Fingerprint, 403}} {
		if code, body := step(x.by, x.print, "/api/cloud/servers", in); code != x.code || rows() != 0 {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	bigger := in
	bigger.Type = "cx32"
	if code, _ := step("u-other", p.Fingerprint, "/api/cloud/servers", bigger); code != 409 {
		t.Error("another size passed on the Approval of this one:", code)
	}
	// A price that went up is another change.
	price := func(from, to string) {
		t.Helper()
		if tag, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_catalog_cache SET prices=replace(prices::text,$1,$2)::jsonb,monthly=CASE WHEN monthly=$1::bigint THEN $2::bigint ELSE monthly END WHERE kind='type' AND item='cx22'`, from, to); err != nil || tag.RowsAffected() != 1 {
			t.Fatal("price:", err)
		}
	}
	price("3790000", "4790000")
	if code, _ := step("u-other", p.Fingerprint, "/api/cloud/servers", in); code != 409 || rows() != 0 {
		t.Error("a new price passed on the Approval of the old one:", code)
	}
	price("4790000", "3790000")
	code, body := step("u-other", p.Fingerprint, "/api/cloud/servers", in)
	var o Operation
	c.decode(code, 202, body, &o)
	if o.State != "queued" || o.AnsweredBy != "other" || o.ApprovalID != "" || len(c.approvals) != 0 || signIns != 1 {
		t.Fatalf("an approved step: %+v", o)
	}
	// Approver groups in Cloud's settings still answer for themselves.
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE cloud_settings SET approval_groups=$1`, []string{"cloud-owners"}); err != nil {
		t.Fatal(err)
	}
	in.Name, dry.Name = "node-2", "node-2"
	p = check("/api/cloud/servers", dry)
	code, body = step("u-other", p.Fingerprint, "/api/cloud/servers", in)
	o = Operation{}
	c.decode(code, 202, body, &o)
	if o.State != "approval" || len(c.approvals) != 1 {
		t.Fatalf("approver groups were skipped: %+v", o)
	}
}
