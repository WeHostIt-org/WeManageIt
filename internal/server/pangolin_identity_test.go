package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pangolin/pangolintest"
	"wemanageit/internal/platform"
)

// TestPangolinRoleAlignment aligns WeManageIt identities with Pangolin
// organization roles: correspondence only through a verified provider or
// an approved link, one owner per grant, reviewed plans applied by jobs
// with evidence, and revocation that never touches what WeManageIt did
// not assign or the global Pangolin account.
func TestPangolinRoleAlignment(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolintest.New()
	t.Cleanup(p.Close)
	p.Lock()
	p.RoleList = append(p.RoleList,
		&pangolintest.Role{RoleID: 1, Name: "Member", Org: "acme"},
		&pangolintest.Role{RoleID: 2, Name: "Ops", Org: "acme"},
		&pangolintest.Role{RoleID: 3, Name: "Admins", IsAdmin: true, Org: "acme"},
		&pangolintest.Role{RoleID: 4, Name: "Auditors", Org: "acme"})
	user := func(id, username, kind, idp string, roles ...int) *pangolintest.User {
		u := &pangolintest.User{ID: id, Username: username, Type: kind, IdpID: idp, IdpName: "Corp IdP", Roles: map[string][]int{"acme": roles}}
		p.Users = append(p.Users, u)
		return u
	}
	user("u-ana", "sub-ana", "oidc", "7", 1)
	ben := user("u-ben", "sub-ben", "oidc", "7", 1, 2)
	cy := user("u-cy", "cy", "internal", "", 1, 4)
	dee := user("u-dee", "sub-dee", "oidc", "7", 1)
	user("u-x", "sub-x", "oidc", "9", 1)
	gil := user("u-gil", "sub-gil", "oidc", "7", 2)
	gil.Roles["other"] = []int{1}
	p.Unlock()
	conn := newPangolinConnection(f, p, "Edge", "org-key", nil)

	// WeManageIt side: a provider, people and the groups they reported.
	provider := platform.ID()
	if _, err := f.db.Exec(f.ctx, `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled) VALUES($1,'Corp','oidc','https://idp.example.org','wmi','',true)`, provider); err != nil {
		t.Fatal(err)
	}
	account := func(name, subject string, groups ...string) string {
		id := platform.ID()
		if _, err := f.db.Exec(f.ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source) VALUES($1,$2,'','viewer','active','default')`, id, name); err != nil {
			t.Fatal(err)
		}
		if subject != "" {
			if groups == nil {
				groups = []string{}
			}
			f.db.Exec(f.ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject,groups,groups_at,groups_state) VALUES($1,$2,$3,$4,$5,now(),'complete')`, platform.ID(), id, provider, subject, groups)
		}
		return id
	}
	ana := account("ana", "sub-ana", "ops")
	account("ben", "sub-ben")
	cyID := account("cy", "")
	deeID := account("dee", "sub-dee", "ops")
	gilID := account("gil", "sub-gil", "ops")
	account("eve", "sub-eve", "ops")
	base := "/api/pangolin/connections/" + conn + "/identity"

	// Correspondence needs an explicit, attested provider link.
	f.call("PUT", base+"/idp-links", map[string]any{"pangolinIdpId": "7", "providerId": provider}, 400)
	f.call("PUT", base+"/idp-links", map[string]any{"pangolinIdpId": "7", "providerId": provider, "attest": true}, 200)

	binding := func(in pangolin.BindingInput, want int) string {
		var out map[string]string
		json.Unmarshal(f.call("POST", base+"/bindings", in, want), &out)
		return out["id"]
	}
	binding(pangolin.BindingInput{Name: "Admins", ProviderID: provider, Group: "ops", PangolinRoleID: 3, Mode: "managed"}, 400)
	binding(pangolin.BindingInput{Name: "Ghost", ProviderID: provider, Group: "ops", PangolinRoleID: 99, Mode: "managed"}, 400)
	ops := binding(pangolin.BindingInput{Name: "Ops", ProviderID: provider, Group: "ops", PangolinRoleID: 2, Mode: "managed"}, 200)
	binding(pangolin.BindingInput{Name: "Auditors admin", PangolinRoleID: 4, Mode: "import", WMIRole: "admin"}, 400)
	binding(pangolin.BindingInput{Name: "Ops import", PangolinRoleID: 2, Mode: "import", WMIRole: "operator"}, 409)
	binding(pangolin.BindingInput{Name: "Auditors", PangolinRoleID: 4, Mode: "import", WMIRole: "operator"}, 200)

	plan := func() pangolin.RolePlan {
		var out pangolin.RolePlan
		json.Unmarshal(f.call("POST", base+"/plan", nil, 200), &out)
		return out
	}
	summary := func(items []pangolin.RoleItem) string {
		out := []string{}
		for _, it := range items {
			who := it.Username
			if who == "" {
				who = it.PangolinUser
			}
			out = append(out, it.Action+":"+who+":"+it.Role)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	reconcile := func(id string) (string, pangolin.RoleRun) {
		t.Helper()
		var queued struct {
			Job   json.RawMessage `json:"job"`
			RunID string          `json:"runId"`
		}
		json.Unmarshal(f.call("POST", base+"/reconcile", map[string]string{"planId": id}, 202), &queued)
		state, _ := f.waitJob(queued.Job)
		var runs []pangolin.RoleRun
		json.Unmarshal(f.call("GET", base+"/runs", nil, 200), &runs)
		for _, r := range runs {
			if r.ID == queued.RunID {
				return state, r
			}
		}
		t.Fatal("run not recorded")
		return "", pangolin.RoleRun{}
	}

	first := plan()
	// Ana and Dee are in ops; Ben's Ops was assigned in Pangolin and is
	// left alone; Cy holds Auditors but corresponds to nobody yet; an
	// unverified provider's user never matches; Gil's Ops counts as theirs.
	if got := summary(first.Changes); got != "add-role:ana:Ops add-role:dee:Ops" {
		t.Fatalf("changes %s", got)
	}
	if got := summary(first.Drift); got != "drift:ben:Ops" {
		t.Fatalf("drift %s", got)
	}
	if got := summary(first.Blocked); got != "grant:cy:Auditors" {
		t.Fatalf("blocked %s", got)
	}
	unlinked := []string{}
	for _, u := range first.Unlinked {
		unlinked = append(unlinked, u.PangolinUser)
	}
	if strings.Join(unlinked, ",") != "cy,sub-x" || len(first.People) != 4 || len(first.Reach) != 4 {
		t.Fatalf("people %+v unlinked %v reach %d", first.People, unlinked, len(first.Reach))
	}
	// An approved link brings Cy in: the imported grant appears.
	f.call("PUT", base+"/user-links", map[string]string{"userId": cyID, "pangolinUserId": "u-cy"}, 200)
	f.call("PUT", base+"/user-links", map[string]string{"userId": ana, "pangolinUserId": "u-cy"}, 409)
	second := plan()
	if got := summary(second.Changes); got != "add-role:ana:Ops add-role:dee:Ops grant:cy:Auditors" {
		t.Fatalf("changes after link %s", got)
	}
	// A plan applies only as reviewed.
	if state, run := reconcile(first.ID); state != "failed" || !strings.Contains(run.Summary, "changed since the plan was reviewed") {
		t.Fatalf("stale plan %s %+v", state, run)
	}
	state, run := reconcile(second.ID)
	if state != "succeeded" || run.State != "succeeded" || len(run.Items) != 3 {
		t.Fatalf("reconcile %s %+v", state, run)
	}
	p.Lock()
	anaRoles := slices.Clone(p.Users[0].Roles["acme"])
	p.Unlock()
	if !slices.Equal(anaRoles, []int{1, 2}) {
		t.Fatalf("ana roles %v", anaRoles)
	}
	var cyRole, cySource string
	f.db.QueryRow(f.ctx, `SELECT role,role_source FROM users WHERE id=$1`, cyID).Scan(&cyRole, &cySource)
	if cyRole != "operator" || !strings.HasPrefix(cySource, "pangolin:") {
		t.Fatalf("import %s %s", cyRole, cySource)
	}

	// Revocation: Ana leaves ops, Dee is suspended, Cy loses Auditors in
	// Pangolin, Gil (only Ops, assigned by WeManageIt) is disabled.
	f.db.Exec(f.ctx, `UPDATE auth_identities SET groups='{}' WHERE user_id=$1`, ana)
	f.db.Exec(f.ctx, `UPDATE users SET status='suspended',status_changed_at=now()-interval '90 seconds' WHERE id=$1`, deeID)
	f.db.Exec(f.ctx, `UPDATE users SET status='disabled',status_changed_at=now() WHERE id=$1`, gilID)
	f.db.Exec(f.ctx, `INSERT INTO pangolin_role_assignments(connection_id,pangolin_user_id,role_id,binding_id) VALUES($1,'u-gil',2,$2)`, conn, ops)
	p.Lock()
	cy.Roles["acme"] = []int{1}
	p.Unlock()
	third := plan()
	if got := summary(third.Changes); got != "remove-membership:gil:Ops remove-role:ana:Ops remove-role:dee:Ops revoke:cy:Auditors" {
		t.Fatalf("revocations %s", got)
	}
	if state, run = reconcile(third.ID); state != "succeeded" {
		t.Fatalf("revoke %s %+v", state, run)
	}
	for _, ev := range run.Items {
		if ev.Username == "dee" && (ev.RevocationSecond == nil || *ev.RevocationSecond < 60) {
			t.Fatalf("revocation delay %+v", ev)
		}
	}
	if !strings.Contains(run.Summary, "not ended through the Integration API") {
		t.Fatalf("summary %q", run.Summary)
	}
	p.Lock()
	_, gilInAcme := gil.Roles["acme"]
	gilOther := gil.Roles["other"]
	deeRoles, benRoles := slices.Clone(dee.Roles["acme"]), slices.Clone(ben.Roles["acme"])
	p.Unlock()
	if gilInAcme || !slices.Equal(gilOther, []int{1}) || !slices.Equal(deeRoles, []int{1}) || !slices.Equal(benRoles, []int{1, 2}) {
		t.Fatalf("after revoke gil %v %v dee %v ben %v", gilInAcme, gilOther, deeRoles, benRoles)
	}
	f.db.QueryRow(f.ctx, `SELECT role FROM users WHERE id=$1`, cyID).Scan(&cyRole)
	if cyRole != "viewer" {
		t.Fatalf("import revoke %s", cyRole)
	}

	// Single-role editions: learned at the first assignment, never by
	// silently replacing someone's role.
	f.db.Exec(f.ctx, `UPDATE users SET status='active' WHERE id=$1`, deeID)
	f.db.Exec(f.ctx, `UPDATE pangolin_role_settings SET multi_role='unknown' WHERE connection_id=$1`, conn)
	p.Lock()
	p.SingleRole = true
	p.Unlock()
	fourth := plan()
	if got := summary(fourth.Changes); got != "add-role:dee:Ops" {
		t.Fatalf("single-role plan %s", got)
	}
	if state, run = reconcile(fourth.ID); state != "failed" || !strings.Contains(run.Items[0].Error, "one role") {
		t.Fatalf("single-role apply %s %+v", state, run)
	}
	p.Lock()
	deeRoles = slices.Clone(dee.Roles["acme"])
	p.Unlock()
	if !slices.Equal(deeRoles, []int{1}) {
		t.Fatalf("role replaced %v", deeRoles)
	}
	fifth := plan()
	if fifth.MultiRole != "no" || len(fifth.Changes) != 0 || !strings.Contains(summary(fifth.Blocked), "add-role:dee:Ops") {
		t.Fatalf("learned single role %+v", fifth)
	}
	// A renamed role stops the binding until it is reviewed.
	p.Lock()
	p.RoleList[1].Name = "Operations"
	p.SingleRole = false
	p.Unlock()
	if got := summary(plan().Blocked); !strings.Contains(got, "binding::Ops") {
		t.Fatalf("renamed %s", got)
	}
}

// TestPangolinRoleAlignmentBoundaries: another organization's roles and
// members stay out of reach, deleted roles stop their bindings, and a
// change Pangolin keeps refusing leaves a partial run with evidence while
// the others apply.
func TestPangolinRoleAlignmentBoundaries(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolintest.New()
	t.Cleanup(p.Close)
	p.Lock()
	p.Orgs["other"] = "Other"
	p.RoleList = append(p.RoleList,
		&pangolintest.Role{RoleID: 1, Name: "Member", Org: "acme"},
		&pangolintest.Role{RoleID: 2, Name: "Ops", Org: "acme"},
		&pangolintest.Role{RoleID: 5, Name: "Theirs", Org: "other"})
	for _, u := range []*pangolintest.User{
		{ID: "u-a", Username: "sub-a", Type: "oidc", IdpID: "7", Roles: map[string][]int{"acme": {1}}},
		{ID: "u-b", Username: "sub-b", Type: "oidc", IdpID: "7", Roles: map[string][]int{"acme": {1}}},
		{ID: "u-o", Username: "sub-o", Type: "oidc", IdpID: "7", Roles: map[string][]int{"other": {5}}},
	} {
		p.Users = append(p.Users, u)
	}
	p.Unlock()
	conn := newPangolinConnection(f, p, "Edge", "org-key", nil)
	provider := platform.ID()
	f.db.Exec(f.ctx, `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled) VALUES($1,'Corp','oidc','https://idp.example.org','wmi','',true)`, provider)
	for _, name := range []string{"a", "b", "o"} {
		id := platform.ID()
		f.db.Exec(f.ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source) VALUES($1,$2,'','viewer','active','default')`, id, "user-"+name)
		f.db.Exec(f.ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject,groups,groups_at,groups_state) VALUES($1,$2,$3,$4,'{ops}',now(),'complete')`, platform.ID(), id, provider, "sub-"+name)
	}
	base := "/api/pangolin/connections/" + conn + "/identity"
	f.call("PUT", base+"/idp-links", map[string]any{"pangolinIdpId": "7", "providerId": provider, "attest": true}, 200)
	// The other organization's role is not this connection's to bind.
	f.call("POST", base+"/bindings", pangolin.BindingInput{Name: "Theirs", ProviderID: provider, Group: "ops", PangolinRoleID: 5, Mode: "managed"}, 400)
	f.call("POST", base+"/bindings", pangolin.BindingInput{Name: "Ops", ProviderID: provider, Group: "ops", PangolinRoleID: 2, Mode: "managed"}, 200)
	var plan pangolin.RolePlan
	json.Unmarshal(f.call("POST", base+"/plan", nil, 200), &plan)
	if len(plan.Changes) != 2 || len(plan.People) != 2 {
		t.Fatalf("plan %+v", plan)
	}
	for _, person := range append(plan.People, plan.Unlinked...) {
		if person.PangolinUserID == "u-o" {
			t.Fatal("another organization's member listed")
		}
	}
	// Pangolin keeps refusing one change: the other still applies.
	p.Lock()
	p.Fail["/user/u-b/add-role/2"] = 100
	p.Unlock()
	var queued struct {
		Job   json.RawMessage `json:"job"`
		RunID string          `json:"runId"`
	}
	json.Unmarshal(f.call("POST", base+"/reconcile", map[string]string{"planId": plan.ID}, 202), &queued)
	f.waitJob(queued.Job)
	var runs []pangolin.RoleRun
	json.Unmarshal(f.call("GET", base+"/runs", nil, 200), &runs)
	run := runs[0]
	failed := 0
	for _, ev := range run.Items {
		if ev.State == "failed" {
			failed++
			if ev.Attempts != 3 || ev.PangolinUserID != "u-b" {
				t.Fatalf("failed evidence %+v", ev)
			}
		}
	}
	if run.State != "partial" || failed != 1 || !strings.Contains(run.Summary, "1 of 2 changes applied") {
		t.Fatalf("partial run %+v", run)
	}
	// A deleted role stops its binding until reviewed.
	p.Lock()
	p.RoleList = p.RoleList[:1]
	delete(p.Fail, "/user/u-b/add-role/2")
	p.Unlock()
	json.Unmarshal(f.call("POST", base+"/plan", nil, 200), &plan)
	if len(plan.Changes) != 0 || len(plan.Blocked) != 1 || !strings.Contains(plan.Blocked[0].Blocked, "deleted") {
		t.Fatalf("deleted role %+v", plan.Blocked)
	}
}
