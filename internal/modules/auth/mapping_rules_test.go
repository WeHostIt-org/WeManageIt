package auth

import (
	"context"
	"strings"
	"testing"
)

func TestEvaluatePrecedenceAndConditions(t *testing.T) {
	ws := "workspace:11111111-1111-4111-8111-111111111111"
	rules := []RoleMapping{
		{ProviderID: "p", Group: "eng", Target: "instance", Effect: "allow", Role: "operator"},
		{ProviderID: "p", Group: "eng", Target: ws, Effect: "allow", Role: "viewer"},
		{ProviderID: "p", Group: "leads", Target: ws, Effect: "allow", Role: "admin"},
		{ProviderID: "p", Group: "root", Target: "instance", Effect: "allow", Role: "admin", AllowAdmin: true},
		{ProviderID: "p", Group: "root2", Target: "instance", Effect: "allow", Role: "admin", AllowAdmin: true, Status: "pending"},
		{ProviderID: "p", Group: "", Target: "instance", Effect: "allow", Role: "operator", Conditions: []Condition{{Claim: "org.department", Op: "equals", Values: []string{"sre"}}}},
		{ProviderID: "p", Group: "eng", Target: "instance", Effect: "deny", Conditions: []Condition{{Claim: "contractor", Op: "equals", Values: []string{"true"}}}},
	}
	ev := EvaluateSubject(rules, "p", Subject{Groups: []string{"eng", "leads"}, Complete: true}, "")
	if ev.Role != "operator" || ev.Workspaces["11111111-1111-4111-8111-111111111111"] != "admin" || ev.Denied {
		t.Fatalf("allow %+v", ev)
	}
	// Deny wins over every allow, across targets.
	ev = EvaluateSubject(rules, "p", Subject{Groups: []string{"eng", "root"}, Claims: map[string]any{"contractor": true}, Complete: true}, "")
	if !ev.Denied || ev.Role != "" || len(ev.Workspaces) != 0 {
		t.Fatalf("deny %+v", ev)
	}
	// The ceiling caps; pending rules do nothing.
	ev = EvaluateSubject(rules, "p", Subject{Groups: []string{"root", "root2"}, Complete: true}, "operator")
	if ev.Role != "operator" || !ev.Capped {
		t.Fatalf("ceiling %+v", ev)
	}
	ev = EvaluateSubject(rules, "p", Subject{Groups: []string{"root2"}, Complete: true}, "")
	if ev.Role != "" {
		t.Fatal("pending rule applied")
	}
	// Nested claim paths match; a value of the wrong type fails the rule and says so.
	ev = EvaluateSubject(rules, "p", Subject{Claims: map[string]any{"org": map[string]any{"department": "sre"}}, Complete: true}, "")
	if ev.Role != "operator" {
		t.Fatalf("condition %+v", ev)
	}
	ev = EvaluateSubject(rules, "p", Subject{Claims: map[string]any{"org": map[string]any{"department": []any{"sre"}}}, Complete: true}, "")
	if ev.Role != "" || len(ev.Problems) != 1 {
		t.Fatalf("type mismatch %+v", ev)
	}
	ok, _ := matchConditions([]Condition{{Claim: "roles", Op: "contains", Values: []string{"a"}}, {Claim: "email_verified", Op: "present"}}, map[string]any{"roles": []any{"b", "a"}, "email_verified": false})
	if !ok {
		t.Fatal("contains/present")
	}
	// Incomplete and overflowing group claims are not authoritative.
	if _, complete := claimGroupsChecked(map[string]any{}, "groups"); complete {
		t.Fatal("missing claim treated as complete")
	}
	if _, complete := claimGroupsChecked(map[string]any{"groups": "a b"}, "groups"); !complete {
		t.Fatal("single string")
	}
	s := subjectFromClaims(Provider{Directory: DirectoryConfig{Groups: "groups"}}, map[string]any{"_claim_names": map[string]any{"groups": "src1"}})
	if s.Complete {
		t.Fatal("overage treated as complete")
	}
	for _, bad := range []MappingInput{
		{Group: "", Role: "viewer"},
		{Group: "g", Target: "workspace:nope", Role: "viewer"},
		{Group: "g", Target: "workspace:11111111-1111-4111-8111-111111111111", Role: "owner"},
		{Group: "g", Conditions: []Condition{{Claim: "a..b", Op: "equals", Values: []string{"x"}}}, Role: "viewer"},
		{Group: "g", Conditions: []Condition{{Claim: "a", Op: "matches", Values: []string{".*"}}}, Role: "viewer"},
		{Group: "g", Conditions: []Condition{{Claim: "a.b.c.d.e.f", Op: "equals", Values: []string{"x"}}}, Role: "viewer"},
	} {
		if err := bad.validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// Workspace grants, deny and no-access defaults, incomplete evidence,
// approvals, ceilings, history, simulation with recorded claims, stale
// entitlements and the access inspector, end to end over OIDC.
func TestScopedMappingsOverOIDC(t *testing.T) {
	f := fixture(t)
	f.m.Operations = func() []Operation {
		return []Operation{{"GET", "/api/servers", "List servers", "user"}, {"POST", "/api/servers/{id}/restart", "Restart a server", "operator"}, {"PUT", "/api/authentication/settings", "Save settings", "session-admin"}}
	}
	idp := newIdP(t, f)
	ops := f.workspace(t, "Ops")
	p := idp.provider(t, "Corp", ProviderPolicy{Provisioning: "jit", MaxRole: "operator"}, "groups")
	rule := func(in MappingInput, status int) map[string]string {
		in.ProviderID = p.ID
		return decode[map[string]string](t, f.call(t, "POST", "/api/authentication/mappings", in, f.admin, status))
	}
	rule(MappingInput{Group: "eng", Role: "operator"}, 200)
	rule(MappingInput{Group: "eng", Target: "workspace:" + ops, Role: "viewer"}, 200)
	rule(MappingInput{Group: "eng-leads", Target: "workspace:" + ops, Role: "admin"}, 200)
	rule(MappingInput{Group: "blocked", Effect: "deny"}, 200)
	rule(MappingInput{Group: "x", Target: "workspace:00000000-0000-4000-8000-000000000000", Role: "viewer"}, 400)
	// The ceiling refuses an administrator rule outright.
	rule(MappingInput{Group: "root", Role: "admin", AllowAdmin: true}, 400)

	_, ana := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"eng", "eng-leads"}})
	anaID := f.me(t, ana)["id"]
	if f.me(t, ana)["role"] != "operator" || f.membership(t, ops, anaID) != "admin" {
		t.Fatal("scoped grants")
	}
	// A manual membership is never touched by mappings.
	_, ben := idp.signIn(t, p.ID, map[string]any{"sub": "ben", "groups": []any{}})
	benID := f.me(t, ben)["id"]
	f.m.DB.Exec(context.Background(), `INSERT INTO workspace_members VALUES($1,$2,'admin','administrator')`, ops, benID)
	idp.signIn(t, p.ID, map[string]any{"sub": "ben", "groups": []any{"eng"}})
	if f.membership(t, ops, benID) != "admin" {
		t.Fatal("manual membership changed")
	}
	idp.signIn(t, p.ID, map[string]any{"sub": "ben", "groups": []any{}})
	if f.membership(t, ops, benID) != "admin" {
		t.Fatal("manual membership removed")
	}

	// A missing groups claim is incomplete evidence: nothing changes.
	if _, c := idp.signIn(t, p.ID, map[string]any{"sub": "ana"}); c == nil || f.me(t, c)["role"] != "operator" || f.membership(t, ops, anaID) != "admin" {
		t.Fatal("incomplete evidence removed access")
	}
	// Overage pointers likewise.
	idp.signIn(t, p.ID, map[string]any{"sub": "ana", "_claim_names": map[string]any{"groups": "src1"}, "_claim_sources": map[string]any{"src1": map[string]any{"endpoint": "https://graph"}}})
	if f.membership(t, ops, anaID) != "admin" {
		t.Fatal("overage removed access")
	}
	access := decode[Access](t, f.call(t, "GET", "/api/authentication/users/"+anaID+"/access", nil, f.admin, 200))
	if access.Identities[0].GroupsState != "incomplete" || len(access.Identities[0].Matched) != 3 {
		t.Fatalf("identity state %+v", access.Identities[0])
	}
	found := false
	for _, w := range access.Workspaces {
		found = found || (w.ID == ops && strings.Contains(w.Via, "role mapping of Corp"))
	}
	if !found {
		t.Fatalf("workspace provenance %+v", access.Workspaces)
	}

	// A deny rule refuses sign-in and removes what the provider granted.
	if to, c := idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"eng", "blocked"}}); c != nil || to != "/?auth=no-access" {
		t.Fatalf("deny %s", to)
	}
	var role string
	f.m.DB.QueryRow(context.Background(), `SELECT role FROM users WHERE id=$1`, anaID).Scan(&role)
	if role != "viewer" || f.membership(t, ops, anaID) != "" {
		t.Fatalf("deny kept grants: %s %s", role, f.membership(t, ops, anaID))
	}
	// With a no-access default, a subject no rule allows is refused.
	p = f.getProvider(t, p.ID)
	p.Policy.RequireMapping = true
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: p}, f.admin, 200)
	if to, c := idp.signIn(t, p.ID, map[string]any{"sub": "cy", "groups": []any{"marketing"}}); c != nil || to != "/?auth=no-access" {
		t.Fatalf("no-access default %s", to)
	}
	_, ana = idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"eng"}})
	if ana == nil || f.membership(t, ops, anaID) != "viewer" {
		t.Fatal("allowed sign-in")
	}

	// Administrator rules wait for a second administrator.
	p.Policy.MaxRole = ""
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: p}, f.admin, 200)
	admin := rule(MappingInput{Group: "root", Role: "admin", AllowAdmin: true}, 200)
	if admin["status"] != "pending" {
		t.Fatalf("admin rule %v", admin)
	}
	_, ana = idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"eng", "root"}})
	if f.me(t, ana)["role"] != "operator" {
		t.Fatal("pending rule granted admin")
	}
	f.call(t, "POST", "/api/authentication/mappings/"+admin["id"]+"/approve", nil, f.admin, 403)
	// Approving it makes administrators: a second super administrator.
	secondID, second := f.addUser(t, "second-admin", "admin")
	f.call(t, "POST", "/api/authentication/mappings/"+admin["id"]+"/approve", nil, second, 403)
	f.call(t, "PUT", "/api/iam/users/"+secondID+"/super-admin", map[string]bool{"superAdmin": true}, f.admin, 200)
	second = findCookie(t, f.login(t, "second-admin", 200), "wmi_session")
	f.call(t, "POST", "/api/authentication/mappings/"+admin["id"]+"/approve", nil, second, 200)
	f.call(t, "POST", "/api/authentication/mappings/"+admin["id"]+"/approve", nil, second, 409)

	// Simulation against Ana's recorded sign-in shows the change without making it.
	sim := decode[Simulation](t, f.call(t, "POST", "/api/authentication/mappings/simulate", SimulateInput{ProviderID: p.ID, UserID: anaID}, f.admin, 200))
	if sim.Subject.Role != "admin" || len(sim.SubjectClaims) == 0 || len(sim.Affected) != 1 || sim.Affected[0].Decision.Role != "admin" {
		t.Fatalf("simulation %+v", sim)
	}
	if f.me(t, ana)["role"] != "operator" {
		t.Fatal("simulation applied")
	}
	draft := []MappingInput{{Group: "eng", Target: "workspace:" + ops, Role: "admin"}}
	sim = decode[Simulation](t, f.call(t, "POST", "/api/authentication/mappings/simulate", SimulateInput{ProviderID: p.ID, Rules: &draft}, f.admin, 200))
	changes := ""
	for _, a := range sim.Affected {
		if a.UserID == anaID {
			changes = strings.Join(a.Decision.Added, ",") + "|" + a.Decision.Role
		}
	}
	if changes != "workspace Ops admin|viewer" {
		t.Fatalf("draft diff %q %+v", changes, sim.Affected)
	}
	if f.membership(t, ops, anaID) != "viewer" {
		t.Fatal("draft simulation applied")
	}

	// History and rollback restore an earlier rule set; admin rules need approval again.
	versions := decode[[]MappingVersion](t, f.call(t, "GET", "/api/authentication/mappings/versions?provider="+p.ID, nil, f.admin, 200))
	if len(versions) < 5 || !strings.Contains(versions[0].Reason, "Approved") {
		t.Fatalf("versions %+v", versions)
	}
	restored := decode[map[string]int](t, f.call(t, "POST", "/api/authentication/mappings/versions/"+itoa(versions[0].ID)+"/restore", nil, f.admin, 200))
	if restored["pending"] != 1 {
		t.Fatalf("restore %v", restored)
	}
	f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/reconcile", nil, f.admin, 200)
	_, ana = idp.signIn(t, p.ID, map[string]any{"sub": "ana", "groups": []any{"eng", "root"}})
	if f.me(t, ana)["role"] != "operator" {
		t.Fatal("restored admin rule active without approval")
	}

	// Who can restart a server? Operators and administrators, with provenance.
	who := decode[ResourceAccess](t, f.call(t, "GET", "/api/authentication/access?method=POST&path=/api/servers/abc/restart", nil, f.admin, 200))
	vias := map[string]string{}
	for _, h := range who.Holders {
		vias[h.Username] = h.Via
	}
	if len(who.Holders) != 3 || !strings.Contains(vias["administrator"], "set by an administrator") || !strings.Contains(vias[f.me(t, ana)["username"]], "Corp role mappings") {
		t.Fatalf("holders %+v", who.Holders)
	}
	settings := decode[ResourceAccess](t, f.call(t, "GET", "/api/authentication/access?method=PUT&path=/api/authentication/settings", nil, f.admin, 200))
	if len(settings.Holders) != 2 || len(settings.Notes) == 0 || settings.Holders[0].Keys != 0 {
		t.Fatalf("session-admin %+v", settings)
	}
	inWS := decode[ResourceAccess](t, f.call(t, "GET", "/api/authentication/access?workspace="+ops, nil, f.admin, 200))
	if len(inWS.Holders) < 3 {
		t.Fatalf("workspace holders %+v", inWS)
	}

	// Stale evidence: older than the provider allows, the grants are withdrawn.
	f.m.DB.Exec(context.Background(), `UPDATE auth_identities SET groups_at=now()-interval '200 hours' WHERE user_id=$1`, anaID)
	if n, err := f.m.expireEntitlements(context.Background()); err != nil || n != 1 {
		t.Fatalf("expired %d %v", n, err)
	}
	if f.me(t, ana)["role"] != "viewer" || f.membership(t, ops, anaID) != "" {
		t.Fatal("stale grants survived")
	}
	var outcome string
	f.m.DB.QueryRow(context.Background(), `SELECT outcome FROM audit WHERE action='auth.mapping.stale' AND resource=$1`, anaID).Scan(&outcome)
	if !strings.Contains(outcome, "stale, not a verified removal") {
		t.Fatalf("stale audit %q", outcome)
	}
}

func itoa(n int64) string {
	b := []byte{}
	for n > 0 || len(b) == 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
