package gitops

import (
	"context"
	"encoding/json"
	"io"
	"testing"
)

func TestWebhookPlanPinsPushAndApplyRequiresReview(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	repo := idOf(f.call(t, f.admin, "POST", "/api/git/repositories", map[string]any{"name": "infra", "url": infraURL, "provider": "gitlab", "branch": "main"}, 200))
	id := idOf(f.call(t, f.admin, "POST", "/api/gitops/syncs", map[string]any{"name": "infra", "repositoryId": repo, "path": "."}, 200))
	first := f.remote.push(infraURL, map[string]string{"config.toml": "# empty reviewed configuration"})
	second := f.remote.push(infraURL, map[string]string{"config.toml": "# newer configuration"})
	p, _, err := f.m.PrepareWebhook(ctx, id, repo, "gitops.refresh", first, "", f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.m.executePlan(ctx, p.Payload, io.Discard); err != nil {
		t.Fatal(err)
	}
	var plan Plan
	json.Unmarshal(f.call(t, f.admin, "GET", "/api/gitops/syncs/"+id+"/plan", nil, 200), &plan)
	if plan.Commit != first {
		t.Fatal("followed moving head", plan.Commit, second)
	}
	if _, _, err = f.m.PrepareWebhook(ctx, id, repo, "gitops.apply", second, plan.Digest, f.admin); err == nil {
		t.Fatal("unreviewed commit accepted")
	}
	if _, _, err = f.m.PrepareWebhook(ctx, id, repo, "gitops.apply", first, "wrong", f.admin); err == nil {
		t.Fatal("unreviewed digest accepted")
	}
	if _, _, err = f.m.PrepareWebhook(ctx, id, repo, "gitops.apply", first, plan.Digest, f.admin); err != nil {
		t.Fatal(err)
	}
}
