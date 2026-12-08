package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestKubernetesGitOps covers GitOps deployments: previews, the first
// sync, following the branch, pruning, healing, webhooks, permissions and
// removal, with a stand-in Git repository.
func TestKubernetesGitOps(t *testing.T) {
	f := newInfraFixture(t, "kubegitops", nil)
	k := newKubeAPI(f)
	cluster := f.addCluster("gitops", k)
	base := "/api/environments/" + cluster + "/kubernetes"

	// A Git repository whose head the test moves.
	var mu sync.Mutex
	head := strings.Repeat("1", 40)
	tree := map[string][]byte{
		"web.yaml":  []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: web-config\ndata:\n  MODE: one\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: web\nspec:\n  selector: {app: web}\n  ports: [{port: 80}]\n"),
		"jobs.yml":  []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: jobs\n  namespace: shop\ndata:\n  QUEUE: a\n"),
		"README.md": []byte("not a manifest"),
	}
	f.app.Kubernetes.GitID = func(_ context.Context, r string) (string, error) {
		if r != "platform" {
			return "", fmt.Errorf("Git repository not found")
		}
		return "22222222-2222-2222-2222-222222222222", nil
	}
	f.app.Kubernetes.GitFiles = func(_ context.Context, r, commit, dir string) (string, map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if dir != "deploy" {
			return "", nil, fmt.Errorf("no folder %s", dir)
		}
		files := map[string][]byte{}
		for k, v := range tree {
			files[k] = v
		}
		return head, files, nil
	}
	f.app.Kubernetes.GitHead = func(_ context.Context, r string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return head, nil
	}

	dev := f.user("gitops-dev", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	devID := ""
	for _, u := range users {
		if u.Username == "gitops-dev" {
			devID = u.ID
			f.call(f.admin, "POST", base+"/access", map[string]any{"principal": "user:" + u.ID, "role": "user", "namespaces": []string{"shop"}}, 200)
		}
	}
	in := map[string]any{"name": "storefront", "repository": "platform", "path": "deploy", "namespace": "shop", "prune": true, "auto": true}
	// Reading the repository needs a permission on it.
	f.call(dev, "POST", base+"/gitops/preview", in, 403)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + devID, "kind": "repository", "target": "*", "level": "read"}, 200)
	f.call(dev, "POST", base+"/gitops/preview", map[string]any{"name": "storefront", "repository": "platform", "path": "deploy", "namespace": "default"}, 403)
	f.call(dev, "POST", base+"/gitops/preview", map[string]any{"name": "Bad", "repository": "platform", "namespace": "shop"}, 400)

	var preview struct {
		Commit  string
		Changes []struct{ Kind, Name, Action string }
		DryRun  bool
	}
	f.decode(f.call(dev, "POST", base+"/gitops/preview", in, 200), &preview)
	if !preview.DryRun || len(preview.Changes) != 3 || preview.Changes[0].Action != "create" || k.Get("v1", "ConfigMap", "shop", "web-config") != nil {
		t.Fatalf("preview %+v", preview)
	}
	var saved struct {
		ID      string
		Problem string
		Result  struct{ Commit string }
	}
	f.decode(f.call(dev, "POST", base+"/gitops", in, 200), &saved)
	if saved.Problem != "" || saved.Result.Commit != head {
		t.Fatalf("saved %+v", saved)
	}
	cm := k.Get("v1", "ConfigMap", "shop", "web-config")
	if cm == nil || cm["metadata"].(map[string]any)["labels"].(map[string]any)["wemanageit.io/gitops"] != saved.ID || k.Get("v1", "Service", "shop", "web") == nil {
		t.Fatalf("applied %+v", cm)
	}
	f.call(dev, "POST", base+"/gitops", in, 409)

	// A push changes a value and removes a file; the loop syncs and prunes.
	mu.Lock()
	head = strings.Repeat("2", 40)
	tree["web.yaml"] = []byte(strings.Replace(string(tree["web.yaml"]), "MODE: one", "MODE: two", 1))
	delete(tree, "jobs.yml")
	mu.Unlock()
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_git_syncs SET last_check=now()-interval '1 hour'`)
	// The server's own loop shares the advisory lock, so this one retries.
	f.app.Kubernetes.CheckEvery = time.Second
	f.app.Kubernetes.Interval = 200 * time.Millisecond
	f.app.Kubernetes.Start(f.ctx)
	var list struct {
		Deployments []struct {
			Name, LastCommit, LastResult, LastLog, Owner string
			Objects                                      []struct{ Kind, Name string }
		}
		Releases []any
	}
	// Wait for the recorded sync, not the cluster: objects change during a
	// sync, and its commit and result are recorded when it ends.
	deadline := time.Now().Add(loopWait)
	for {
		f.decode(f.call(dev, "GET", base+"/gitops", nil, 200), &list)
		if len(list.Deployments) == 1 && list.Deployments[0].LastCommit == head || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if k.Get("v1", "ConfigMap", "shop", "jobs") != nil || k.Get("v1", "ConfigMap", "shop", "web-config")["data"].(map[string]any)["MODE"] != "two" {
		t.Fatal("the push was not synced and pruned")
	}
	if len(list.Deployments) != 1 || list.Deployments[0].LastCommit != head || !strings.Contains(list.Deployments[0].LastResult, "1 pruned") || len(list.Deployments[0].Objects) != 2 || list.Deployments[0].Owner != "gitops-dev" {
		t.Fatalf("list %+v", list)
	}

	// Without healing, an unchanged branch is left alone; the webhook
	// forces a sync that undoes a change made in the cluster.
	live := k.Get("v1", "ConfigMap", "shop", "web-config")
	live["data"].(map[string]any)["MODE"] = "edited"
	k.Put(live)
	var hook struct{ Path, Secret string }
	f.decode(f.call(dev, "GET", base+"/gitops/"+saved.ID+"/hook", nil, 200), &hook)
	// The loop started above keeps checking the deployment; its checks do
	// not count against the webhook, so a push right after one still syncs.
	callHook := func() int {
		t.Helper()
		req, _ := http.NewRequest("POST", f.srv.URL+hook.Path, strings.NewReader(`{"ref":"refs/heads/main"}`))
		req.Header.Set("X-WMI-Token", hook.Secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("hook %v", err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := callHook(); code != 200 {
		t.Fatalf("hook %d", code)
	}
	if k.Get("v1", "ConfigMap", "shop", "web-config")["data"].(map[string]any)["MODE"] != "two" {
		t.Fatal("the webhook sync did not re-apply")
	}
	// A delivery within the window of the last one is still refused. The
	// window is restarted here so a slow sync above cannot use it up.
	f.app.Audit.DB.Exec(f.ctx, `UPDATE kube_git_syncs SET hook_at=now()`)
	if code := callHook(); code != 429 {
		t.Fatalf("repeated hook %d", code)
	}
	bad, _ := http.NewRequest("POST", f.srv.URL+hook.Path, nil)
	bad.Header.Set("X-WMI-Token", "nope")
	res, _ := http.DefaultClient.Do(bad)
	if res.StatusCode != 404 {
		t.Fatalf("bad token %d", res.StatusCode)
	}
	res.Body.Close()

	// Governance: a manifest the cluster rules refuse fails the sync.
	var m struct{ Settings struct{ Version int } }
	f.decode(f.call(f.admin, "GET", base+"/access", nil, 200), &m)
	f.call(f.admin, "PUT", base+"/settings", map[string]any{"blockLoadBalancers": true, "version": m.Settings.Version}, 200)
	mu.Lock()
	tree["lb.yaml"] = []byte("apiVersion: v1\nkind: Service\nmetadata:\n  name: public\nspec:\n  type: LoadBalancer\n  ports: [{port: 443}]\n")
	mu.Unlock()
	if msg := string(f.call(dev, "POST", base+"/gitops/"+saved.ID+"/sync", nil, 409)); !strings.Contains(msg, "load balancers") {
		t.Fatal(msg)
	}

	// Removing with prune deletes what it applied.
	mu.Lock()
	delete(tree, "lb.yaml")
	mu.Unlock()
	var removed struct{ Removed []struct{ Kind, Name string } }
	f.decode(f.call(dev, "DELETE", base+"/gitops/"+saved.ID+"?prune=true", nil, 200), &removed)
	if len(removed.Removed) != 2 || k.Get("v1", "ConfigMap", "shop", "web-config") != nil || k.Get("v1", "Service", "shop", "web") != nil {
		t.Fatalf("removed %+v", removed)
	}
	f.call(dev, "POST", base+"/gitops/"+saved.ID+"/sync", nil, 404)
}
