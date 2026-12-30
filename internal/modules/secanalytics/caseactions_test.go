package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

type fakeAccounts struct {
	may map[string]bool
	set []string
	err error
}

func (a *fakeAccounts) MayChangeAccount(_ context.Context, u platform.User, _ string) bool {
	return a.may[u.ID]
}

func (a *fakeAccounts) SetUserStatus(_ context.Context, actor, id, to, reason string, _ bool) (int, error) {
	if a.err != nil {
		return 409, a.err
	}
	a.set = append(a.set, actor+" "+id+" "+to+" "+reason)
	return 200, nil
}

// TestCaseAccounts closes an account from a Case only after another
// administrator approved it, as whoever asked, and only while they still
// may.
func TestCaseAccounts(t *testing.T) {
	c := newCaseFixture(t)
	acc := &fakeAccounts{may: map[string]bool{c.admin: true}}
	var asked approvals.Request
	c.m.Accounts = acc
	c.m.OpenApproval = func(_ context.Context, q approvals.Request) (approvals.Approval, error) {
		asked = q
		return approvals.Approval{ID: "a1", State: "waiting"}, nil
	}
	cs := c.open(c.admin, CaseInput{Title: "Stolen password", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	path := "/api/cases/" + cs.ID + "/accounts"
	in := AccountInput{UserID: c.outsider, Action: "disable", Reason: "Signed in from two continents", Confirm: "oli"}
	if code, _ := c.do(c.admin, "POST", path, in); code != 403 {
		t.Fatalf("while responses are off %d", code)
	}
	var s CaseSettings
	c.fixture.admin("GET", "/api/cases/settings", nil, &s)
	s.Responses = true
	c.fixture.admin("PUT", "/api/cases/settings", s, &s)
	c.m.forgetCaseSettings()
	ask := func(user string, in AccountInput, want int) {
		t.Helper()
		if code, b := c.do(user, "POST", path, in); code != want {
			t.Fatalf("ask %d %s, want %d", code, b, want)
		}
	}
	ask(c.worker, in, 403)
	wrong := in
	wrong.Confirm = "ada"
	ask(c.admin, wrong, 400)
	self := in
	self.UserID, self.Confirm = c.admin, "ada"
	ask(c.admin, self, 409)
	ask(c.admin, in, 200)
	ask(c.admin, in, 409) // already asked for
	if asked.Kind != AccountApprovalKind || !asked.DisallowSelf || !asked.RequireAuth || !strings.Contains(asked.Description, "API keys are deleted") || len(acc.set) != 0 {
		t.Fatalf("approval %+v, done %v", asked, acc.set)
	}
	last := func() CaseItem {
		t.Helper()
		_, b := c.do(c.admin, "GET", "/api/cases/"+cs.ID, nil)
		var x Case
		if err := json.Unmarshal(b, &x); err != nil {
			t.Fatal(err)
		}
		return x.Items[len(x.Items)-1]
	}
	if it := last(); it.Kind != "response" || it.State != "approval" || it.Title != "Disable the account oli" {
		t.Fatalf("item %+v", it)
	}
	a := approvals.Approval{ID: "a1", RunID: asked.RunID, SourceName: asked.SourceName, State: "approved", Responder: "bea", ResponderID: "b"}
	if ok, _ := c.m.AccountApprovalPermit(c.ctx, a, platform.User{ID: c.outsider, Role: "admin"}); ok {
		t.Fatal("the account's own holder may answer")
	}
	if ok, why := c.m.AccountApprovalPermit(c.ctx, a, platform.User{ID: c.admin, Role: "admin"}); !ok {
		t.Fatal(why)
	}
	c.m.AccountApprovalResolved(c.ctx, a)
	c.m.AccountApprovalResolved(c.ctx, a)
	if len(acc.set) != 1 || !strings.HasPrefix(acc.set[0], c.admin+" "+c.outsider+" disabled CASE-") {
		t.Fatalf("set %v", acc.set)
	}
	if it := last(); it.State != "done" {
		t.Fatalf("item %+v", it)
	}
	// Refused by the account itself, rejected, and asked by someone who
	// lost the right meanwhile.
	for _, x := range []struct {
		state, want string
		before      func()
	}{
		{"approved", "failed", func() { acc.err = errors.New("Keep at least one active administrator") }},
		{"rejected", "rejected", func() { acc.err = nil }},
		{"approved", "failed", func() { acc.may = nil }},
	} {
		acc.may = map[string]bool{c.admin: true}
		in.Action = "suspend"
		ask(c.admin, in, 200)
		x.before()
		a.RunID, a.State = asked.RunID, x.state
		c.m.AccountApprovalResolved(c.ctx, a)
		if it := last(); it.State != x.want {
			t.Fatalf("%s: %+v", x.want, it)
		}
	}
	if len(acc.set) != 1 {
		t.Fatalf("set %v", acc.set)
	}
}

// TestCaseResponseKinds records an isolation and a rotation someone asked
// for, and refuses another firewall change.
func TestCaseResponseKinds(t *testing.T) {
	c := newCaseFixture(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := c.m.DB.Exec(c.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE secret_inventory(id uuid PRIMARY KEY, name text)`)
	exec(`CREATE TABLE secret_rotation_runs(id uuid PRIMARY KEY, secret_id uuid, state text, requested_by text, created_at timestamptz)`)
	secret, run, isolate, apply := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO secret_inventory VALUES($1,'DB password')`, secret)
	exec(`INSERT INTO secret_rotation_runs VALUES($1,$2,'running','ada',$3)`, run, secret, c.now)
	for id, kind := range map[string]string{isolate: "isolate", apply: "apply"} {
		exec(`INSERT INTO fw_rule_applications(id,environment_id,server_name,kind,state,previous_digest,next_digest,script_digest,digest,window_seconds,confirm_mode,requested_by,created_at)
 VALUES($1,$2,'web-1',$3,'confirmed','','','','',120,'auto',$4,$5)`, id, c.envA, kind, c.admin, c.now)
	}
	cs := c.open(c.admin, CaseInput{Title: "Break-in", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	var s CaseSettings
	c.fixture.admin("GET", "/api/cases/settings", nil, &s)
	s.Responses = true
	c.fixture.admin("PUT", "/api/cases/settings", s, &s)
	c.m.forgetCaseSettings()
	for _, x := range []struct {
		tool, id, title, state string
		code                   int
	}{{"firewall", isolate, "Isolate web-1", "confirmed", 200}, {"firewall", apply, "", "", 404}, {"secret", run, "Rotate the secret DB password", "running", 200}, {"users", run, "", "", 400}} {
		code, b := c.do(c.admin, "POST", "/api/cases/"+cs.ID+"/responses", ResponseInput{Tool: x.tool, Request: x.id})
		if code != x.code {
			t.Fatalf("%+v: %d %s", x, code, b)
		}
		if code != 200 {
			continue
		}
		_ = json.Unmarshal(b, &cs)
		if it := cs.Items[len(cs.Items)-1]; it.Title != x.title || it.State != x.state {
			t.Fatalf("%+v: %+v", x, it)
		}
	}
}
