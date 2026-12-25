package work

import (
	"strings"
	"testing"
)

func TestTrace(t *testing.T) {
	ann := Viewer{UserID: "a", Groups: map[string]bool{"ops": true}}
	everyone := Rule{PrincipalKind: "everyone", PrincipalName: "Everyone", Permissions: []string{"browse"}}
	group := Rule{PrincipalKind: "group", PrincipalID: "ops", PrincipalName: "Operations", Permissions: []string{"browse", "edit"}}
	for _, c := range []struct {
		name       string
		v          Viewer
		lead       string
		rules      []Rule
		permission string
		why        string
	}{
		{"given", ann, "", []Rule{everyone, group}, "edit", "Given by the rule for the group Operations"},
		{"not given", ann, "", []Rule{everyone, group}, "delete", "No rule that applies gives it"},
		{"nobody named", ann, "", []Rule{{PrincipalKind: "user", PrincipalID: "b"}}, "browse", "No rule applies"},
		{"denied", ann, "", []Rule{everyone, {PrincipalKind: "user", PrincipalID: "a", PrincipalName: "Ann", Deny: true}}, "browse", "Denied by the rule for Ann"},
		{"administer", ann, "", []Rule{{PrincipalKind: "user", PrincipalID: "a", PrincipalName: "Ann", Permissions: []string{"browse", "administer"}}}, "delete", "Included in Administer, given by the rule for Ann"},
		{"no browse", ann, "", []Rule{{PrincipalKind: "user", PrincipalID: "a", Permissions: []string{"edit"}}}, "edit", "Needs Browse"},
		{"lead", ann, "a", nil, "delete", "lead holds every right"},
		{"administrator", Viewer{UserID: "z", Admin: true}, "", nil, "delete", "Administrators hold"},
		{"limited", Viewer{UserID: "c", Limited: true}, "", []Rule{everyone}, "browse", "holds no project rights"},
	} {
		can := Evaluate(c.v, c.lead, c.rules)
		rights := trace(c.v, c.lead, c.rules)
		if len(rights) != len(Permissions) {
			t.Fatalf("%s: %d rights", c.name, len(rights))
		}
		for _, r := range rights {
			if r.Allowed != can[r.Permission] {
				t.Errorf("%s: %s says %v, Core decides %v", c.name, r.Permission, r.Allowed, can[r.Permission])
			}
			if r.Permission == c.permission && !strings.Contains(r.Why, c.why) {
				t.Errorf("%s: %s: %q, want %q", c.name, r.Permission, r.Why, c.why)
			}
		}
	}
}

func TestPreviewRules(t *testing.T) {
	h := newHarness(t)
	admin, op, bob := h.person("ada", "admin", ""), h.person("otto", "operator", ""), h.person("bob", "viewer", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "PRE", Name: "Preview", Template: "software"}, 201)
	saved := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/PRE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/PRE/rules", RulesInput{Fingerprint: saved.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "administer"}},
	}}, 200)
	in := RulesPreviewInput{UserID: bob.id, Rules: []Rule{{PrincipalKind: "everyone", Permissions: []string{"browse", "comment"}}}}
	got := decode[RulesPreview](t, h.call(op, "POST", "/api/work/projects/PRE/rules/preview", in, 200))
	if got.Name != "bob" || len(got.Rights) != len(Permissions) || !got.Rights[0].Allowed || got.Rights[2].Allowed {
		t.Fatalf("preview: %+v", got)
	}
	// Nothing was saved, and only project administrators may ask.
	h.call(bob, "GET", "/api/work/projects/PRE", nil, 404)
	h.call(bob, "POST", "/api/work/projects/PRE/rules/preview", in, 404)
	h.call(op, "POST", "/api/work/projects/PRE/rules/preview", RulesPreviewInput{UserID: "nobody"}, 400)
}
