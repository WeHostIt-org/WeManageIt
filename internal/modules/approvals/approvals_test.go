package approvals

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// The rules below need no database: they decide before any lookup.

func TestAIClientNeverAnswers(t *testing.T) {
	m := &Module{}
	m.RegisterKind("crowdsec", Kind{Machine: "a test kind that lets machines approve"})
	ctx := platform.WithAIPrincipal(context.Background(), platform.AIPrincipal{Kind: "key", UserID: "u1"})
	for _, kind := range []string{"workflow", "flow", "crowdsec", "ai"} {
		a := Approval{Kind: kind, State: "waiting", startedID: "u1"}
		if ok, why := m.permit(ctx, a, platform.User{ID: "u1", Role: "admin"}); ok || !strings.Contains(why, "AI client") {
			t.Errorf("%s: an AI client answered (%v, %q)", kind, ok, why)
		}
	}
	if m.isPerson(ctx, false) {
		t.Error("an AI client counted as a person")
	}
}

func TestRaisedWithoutGrantNeverAnswers(t *testing.T) {
	m := &Module{}
	ctx := platform.WithUser(context.Background(), platform.User{ID: "u1", Role: "admin"})
	ctx = platform.WithDelegation(ctx, platform.Delegation{Role: "viewer"})
	a := Approval{Kind: "crowdsec", State: "waiting"}
	if ok, why := m.permit(ctx, a, platform.User{ID: "u1", Role: "admin"}); ok || !strings.Contains(why, "raised role") {
		t.Fatalf("a role raised without a grant answered (%v, %q)", ok, why)
	}
}

func TestMachinesApproveOnlyWhatAllowsThem(t *testing.T) {
	m := &Module{}
	m.RegisterKind("allowed", Kind{Machine: "a test kind"})
	m.RegisterKind("crowdsec", Kind{})
	cases := []struct {
		a    Approval
		want bool
	}{
		{Approval{Kind: "crowdsec", Roles: []string{"admin"}}, false},
		{Approval{Kind: "flow", RequireAuth: true}, false},
		{Approval{Kind: "workflow", Groups: []string{"release"}}, false},
		// Open workflow and Flow approvals: the resume link answers them anyway.
		{Approval{Kind: "workflow"}, true},
		{Approval{Kind: "flow"}, true},
		{Approval{Kind: "allowed", RequireAuth: true}, true},
	}
	for _, c := range cases {
		if got := m.machineRefusal(context.Background(), c.a, false) == ""; got != c.want {
			t.Errorf("%s %+v: machine may approve %v, want %v", c.a.Kind, c.a, got, c.want)
		}
		if m.machineRefusal(context.Background(), c.a, true) != "" {
			t.Errorf("%s: a person was refused as a machine", c.a.Kind)
		}
	}
}

func TestResumeLinksAnswerOnlyOpenWorkflowsAndFlows(t *testing.T) {
	cases := []struct {
		a    Approval
		want bool
	}{
		{Approval{Kind: "workflow"}, true},
		{Approval{Kind: "flow"}, true},
		{Approval{Kind: "flow", Roles: []string{"admin"}}, false},
		{Approval{Kind: "flow", DisallowSelf: true}, false},
		// A ban, a freeze change or a firewall change says who answers it,
		// which a link cannot check, even without sign-in or groups.
		{Approval{Kind: "crowdsec", Roles: []string{"admin", "operator"}}, false},
		{Approval{Kind: "fail2ban"}, false},
		{Approval{Kind: "change"}, false},
	}
	m := &Module{}
	for _, c := range cases {
		c.a.State = "waiting"
		if got := c.a.tokenAnswers(); got != c.want {
			t.Errorf("%s %+v: link answers %v, want %v", c.a.Kind, c.a, got, c.want)
		}
		if ok, _ := m.permit(context.Background(), c.a, platform.User{}); ok != c.want {
			t.Errorf("%s %+v: link permitted %v, want %v", c.a.Kind, c.a, ok, c.want)
		}
	}
}

func TestStepUpIsTheDefault(t *testing.T) {
	m := &Module{}
	m.RegisterKind("crowdsec", Kind{})
	m.RegisterKind("relaxed", Kind{NoStepUp: "a test kind"})
	m.RegisterKind("plugin", Kind{StepUp: true})
	m.RegisterKind("flow", Kind{})
	want := map[string]bool{"crowdsec": true, "remediation": true, "plugin": true, "relaxed": false, "flow": false, "workflow": false}
	for kind, w := range want {
		if got := m.needsStepUp(Approval{Kind: kind}); got != w {
			t.Errorf("%s: step-up %v, want %v", kind, got, w)
		}
	}
	// A Flow step that stands in for a recent sign-in asks for one.
	if !m.needsStepUp(Approval{Kind: "flow", StepUp: true}) {
		t.Error("a step-up Flow approval needs no recent sign-in")
	}
	// Its link never answers it.
	if (Approval{Kind: "flow", StepUp: true, RequireAuth: true, Roles: []string{"admin"}, DisallowSelf: true}).tokenAnswers() {
		t.Error("a link answers a step-up Flow approval")
	}
}

func TestNotBrowser(t *testing.T) {
	r := httptest.NewRequest("POST", "http://wmi.example/api/approvals/x/approve", nil)
	if notBrowser(r) {
		t.Error("a browser request counted as a machine")
	}
	r.Header.Set("Authorization", "Bearer wmi_x")
	if !notBrowser(r) {
		t.Error("an API key counted as a browser")
	}
	in, _ := http.NewRequest("POST", "http://core/api/approvals/x/approve", nil)
	if !notBrowser(in) {
		t.Error("an in-process call counted as a browser")
	}
	m := &Module{Session: func(context.Context) bool { return false }}
	if m.isPerson(context.Background(), false) {
		t.Error("a request without a browser session counted as a person")
	}
}
