package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/pangolin"
)

// TestPangolinContainment restricts Pangolin access as a reviewed
// vulnerability mitigation: applied on approval with its prior policy
// recorded, kept from WeManageIt's reconcilers, the findings marked
// mitigated rather than fixed, and restored when the mitigation is revoked,
// expires or (when chosen) rescans resolve its findings.
func TestPangolinContainment(t *testing.T) {
	f := newCVEFixture(t)
	f.linkPangolin()
	request := func(advisory string, containment map[string]any, mitigation, restore string, want int) string {
		body := map[string]any{"kind": "mitigate", "advisory": advisory, "scope": "environment", "scopeId": f.shop, "justification": "Contain until patched",
			"expiresAt": time.Now().Add(48 * time.Hour), "mitigation": mitigation, "residualRisk": "low", "containment": containment, "restoreWhen": restore}
		return idFrom(f.call("POST", "/api/vulnerabilities/exceptions", body, want))
	}
	resource := func(id int) (bool, bool, []int) {
		f.p.Lock()
		defer f.p.Unlock()
		for _, r := range f.p.Resources {
			if r.ResourceID == id {
				return r.BlockAccess, r.SSO, append([]int{}, r.Roles...)
			}
		}
		return false, false, nil
	}
	block := map[string]any{"connectionId": f.conn, "resourceId": 2, "restriction": "block"}
	for _, bad := range []struct {
		containment map[string]any
		mitigation  string
		restore     string
	}{
		{block, "configuration", "expiry"},
		{map[string]any{"connectionId": f.conn, "resourceId": 99, "restriction": "block"}, "restrict-network", "expiry"},
		{map[string]any{"connectionId": f.conn, "resourceId": 2, "restriction": "firewall"}, "restrict-network", "expiry"},
		{map[string]any{"connectionId": f.conn, "resourceId": 2, "restriction": "block", "roleIds": []int{3}}, "restrict-network", "expiry"},
		{block, "restrict-network", "later"},
	} {
		request("CVE-2022-48174", bad.containment, bad.mitigation, bad.restore, 400)
	}

	// Approval applies the block before the finding counts as mitigated.
	id := request("CVE-2022-48174", block, "restrict-network", "expiry", 200)
	if blocked, _, _ := resource(2); blocked {
		t.Fatal("blocked before approval")
	}
	f.as(f.approver, "PUT", "/api/vulnerabilities/exceptions/"+id+"/decision", map[string]any{"approve": true, "note": "Blocked at Pangolin"}, 200)
	if blocked, _, _ := resource(2); !blocked {
		t.Fatal("not blocked after approval")
	}
	db := f.findings("state=all")["CVE-2022-48174"]
	if db.Workflow != "mitigated" || db.Ingress != "" {
		t.Fatalf("finding %+v", db)
	}
	var cs []pangolin.Containment
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+f.conn+"/containments", nil, 200), &cs)
	if len(cs) != 1 || cs[0].State != "applied" || cs[0].Prior == nil || cs[0].Prior.BlockAccess || cs[0].Until == nil {
		t.Fatalf("containments %+v", cs)
	}
	var inv pangolin.Inventory
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+f.conn+"/inventory", nil, 200), &inv)
	if pangolinResource(inv, "DB").ContainedBy != id {
		t.Fatalf("inventory does not show the containment: %+v", pangolinResource(inv, "DB"))
	}
	// Reconcilers leave a contained resource alone.
	bp, err := pangolin.ParseBlueprint("public-resources:\n  db:\n    name: DB\n    mode: tcp\n    proxy-port: 15432\n")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.app.Pangolin.PlanBlueprint(f.ctx, "Edge", "blueprint:prod/db", bp)
	if err != nil || len(plan.Conflicts) != 1 || !strings.Contains(plan.Conflicts[0], "contained by vulnerability mitigation "+id) {
		t.Fatalf("blueprint over containment %v %+v", err, plan.Conflicts)
	}
	ch := idFrom(f.call("POST", "/api/pangolin/changes", map[string]any{"connectionId": f.conn, "name": "Open DB", "kind": "access", "resourceId": 2, "spec": map[string]any{"blockAccess": false}}, 200))
	var change struct{ Version int }
	for _, c := range func() []pangolin.Change {
		var list []pangolin.Change
		json.Unmarshal(f.call("GET", "/api/pangolin/changes", nil, 200), &list)
		return list
	}() {
		if c.ID == ch {
			change.Version = c.Version
		}
	}
	f.as(f.approver, "POST", "/api/pangolin/changes/"+ch+"/decision", map[string]any{"approve": true, "version": change.Version}, 200)
	job := idFrom(f.call("POST", "/api/pangolin/changes/"+ch+"/run", nil, 202))
	var j struct{ State, Output string }
	for deadline := time.Now().Add(30 * time.Second); j.State != "failed" && j.State != "succeeded" && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		json.Unmarshal(f.call("GET", "/api/jobs/"+job, nil, 200), &j)
	}
	if blocked, _, _ := resource(2); j.State != "failed" || !strings.Contains(j.Output, "contained by vulnerability mitigation") || !blocked {
		t.Fatalf("change over containment %s: %s", j.State, j.Output)
	}
	// A second containment of the same resource is refused.
	request("CVE-2022-48174", block, "restrict-network", "expiry", 400)

	// Revoking restores the policy it replaced.
	f.call("DELETE", "/api/vulnerabilities/exceptions/"+id, nil, 200)
	if blocked, _, _ := resource(2); blocked {
		t.Fatal("still blocked after revocation")
	}
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+f.conn+"/containments", nil, 200), &cs)
	if cs[0].State != "released" || !strings.Contains(cs[0].Detail, "the mitigation was revoked") {
		t.Fatalf("after revoke %+v", cs[0])
	}

	// Sign-in for a security role until rescans show the fix.
	signIn := map[string]any{"connectionId": f.conn, "resourceId": 1, "restriction": "sign-in", "roleIds": []int{3}}
	fixed := request("CVE-2023-5363", signIn, "restrict-network", "fixed", 200)
	f.as(f.approver, "PUT", "/api/vulnerabilities/exceptions/"+fixed+"/decision", map[string]any{"approve": true, "note": ""}, 200)
	if _, sso, roles := resource(1); !sso || len(roles) != 1 || roles[0] != 3 {
		t.Fatalf("sign-in containment sso %v roles %v", sso, roles)
	}
	if web := f.findings("state=all")["CVE-2023-5363"]; web.Workflow != "mitigated" {
		t.Fatalf("web finding %+v", web)
	}
	f.scanner.mu.Lock()
	delete(f.scanner.advisories, "openssl")
	f.scanner.mu.Unlock()
	f.scan()
	if _, sso, roles := resource(1); !sso || len(roles) != 1 || roles[0] != 2 {
		t.Fatalf("not restored after the fix: sso %v roles %v", sso, roles)
	}
	json.Unmarshal(f.call("GET", "/api/pangolin/connections/"+f.conn+"/containments", nil, 200), &cs)
	for _, c := range cs {
		if c.ExceptionID == fixed && (c.State != "released" || !strings.Contains(c.Detail, "rescans resolved its findings")) {
			t.Fatalf("fixed containment %+v", c)
		}
	}

	// Expiry restores too.
	expiring := request("CVE-2022-48174", block, "restrict-network", "expiry", 200)
	f.as(f.approver, "PUT", "/api/vulnerabilities/exceptions/"+expiring+"/decision", map[string]any{"approve": true, "note": ""}, 200)
	if blocked, _, _ := resource(2); !blocked {
		t.Fatal("not blocked")
	}
	f.db.Exec(f.ctx, `UPDATE vuln_exceptions SET expires_at=now()-interval '1 minute' WHERE id::text=$1`, expiring)
	f.scan()
	if blocked, _, _ := resource(2); blocked {
		t.Fatal("still blocked after expiry")
	}
}
