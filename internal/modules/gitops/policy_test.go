package gitops

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/stacks"
)

// fakeRules refuses what says so.
type fakeRules struct{ checked []string }

func (f *fakeRules) StackNotes(_ context.Context, _ string, d stacks.Deployment) []PolicyNote {
	if strings.Contains(strings.Join(d.Files, ""), "privileged") {
		return []PolicyNote{{Mode: "block", Message: "Baseline: web: runs privileged"}}
	}
	return nil
}
func (f *fakeRules) ContainerNotes(context.Context, string, string, map[string]any) []PolicyNote {
	return []PolicyNote{{Mode: "warn", Message: "Baseline: no memory limit"}}
}
func (f *fakeRules) CheckStack(_ context.Context, e environments.Environment, d stacks.Deployment, _ io.Writer) error {
	f.checked = append(f.checked, "stack "+d.Project+"@"+e.Name)
	if len(f.StackNotes(context.Background(), "", d)) > 0 {
		return errors.New("Blocked by deploy policy")
	}
	return nil
}
func (f *fakeRules) CheckContainer(_ context.Context, e environments.Environment, name string, _ map[string]any, _ io.Writer) error {
	f.checked = append(f.checked, "container "+name+"@"+e.Name)
	return nil
}

// A plan shows what the deploy policies would say, and one deployment they
// refuse stops the whole sync before its first change.
func TestPlanDeployPolicies(t *testing.T) {
	f := setup(t)
	rules := &fakeRules{}
	f.m.Rules = rules
	ctx := context.Background()
	f.call(t, f.admin, "POST", "/api/git/accounts", map[string]any{"name": "work", "address": "https://git.example.org/team", "username": "reader", "token": "reader-token"}, 200)
	account := ""
	_ = f.m.DB.QueryRow(ctx, `SELECT id FROM git_accounts`).Scan(&account)
	infra := idOf(f.call(t, f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": infraURL, "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	f.remote.push(infraURL, resources(""))
	f.remote.push(appsURL, map[string]string{"web/compose.yaml": "services:\n  web:\n    image: nginx:1.27\n    privileged: true\n"})
	sync := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "production", "repositoryId": infra, "path": "resources"}, 200))

	plan := f.refresh(t, sync)
	notes := map[string][]PolicyNote{}
	for _, s := range plan.Steps {
		notes[s.Name] = s.Policy
	}
	if len(notes["web"]) != 1 || notes["web"][0].Mode != "block" || len(notes["db"]) != 1 || len(notes["monitoring"]) != 0 {
		t.Fatalf("notes %+v", notes)
	}
	j := f.apply(t, sync, plan, "failed")
	if out := j.Output; !strings.Contains(out, "Blocked by deploy policy") || len(f.log()) != 0 {
		t.Fatalf("applied %v: %s", f.log(), out)
	}
	if strings.Join(rules.checked, ", ") != "container db@data, stack web@edge" {
		t.Fatalf("checked %v", rules.checked)
	}

	f.remote.push(appsURL, map[string]string{"web/compose.yaml": "services:\n  web:\n    image: nginx:1.27\n"})
	f.apply(t, sync, f.refresh(t, sync), "succeeded")
	if len(f.log()) != 2 {
		t.Fatalf("applied %v", f.log())
	}
}
