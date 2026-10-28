package git

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// TestGitStackInfo reads a Git Stack's deployed and latest commits from a
// real HTTPS Git server: how far behind it is, its Compose files and its
// env files at both commits, with env values masked unless an
// administrator reveals them.
func TestGitStackInfo(t *testing.T) {
	m, mux, user := fixture(t)
	m.Stacks.Register(mux)
	ctx := context.Background()
	address, ca, first, push := gitServerPush(t, map[string]string{
		"deploy/compose.yaml": "services:\n  web:\n    image: nginx:1.25\n",
		"deploy/common.env":   "# shared\nTAG=1\nPASSWORD=hunter2\n",
	})
	account := idFrom(request(t, mux, user, "POST", "/api/git/accounts", map[string]any{"name": "work", "address": strings.TrimSuffix(address, "/project.git"), "username": "reader", "token": "private-token", "ca": ca}, 200))
	repoID := idFrom(request(t, mux, user, "POST", "/api/git/repositories", map[string]any{"name": "blog", "url": address, "provider": "gitlab", "accountId": account, "branch": "main"}, 200))
	envID := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags,tls_secret) VALUES($1,'lab','unix:///var/run/docker.sock','{}','')`, envID); err != nil {
		t.Fatal(err)
	}
	config := map[string]any{"source": "git", "files": []any{}, "hostFiles": []string{}, "envFile": "", "bindings": map[string]string{}, "arguments": map[string][]string{}, "ignoredServices": []string{},
		"git":                stacks.GitSource{RepositoryID: repoID, RunDirectory: "deploy", FilePaths: []string{"compose.yaml", "compose.prod.yaml"}},
		"additionalEnvFiles": []map[string]any{{"path": "common.env", "track": true}}}
	stackID := idFrom(request(t, mux, user, "POST", "/api/stacks", map[string]any{"name": "blog", "environmentId": envID, "configuration": config}, 200))
	// Deployed at the first commit; two commits follow on the branch.
	if _, err := m.DB.Exec(ctx, `UPDATE stacks SET git_commit=$2 WHERE id=$1`, stackID, first); err != nil {
		t.Fatal(err)
	}
	push(map[string]string{"deploy/compose.prod.yaml": "services:\n  web:\n    restart: always\n"}, "Add production overrides")
	latest := push(map[string]string{"deploy/compose.yaml": "services:\n  web:\n    image: nginx:1.27\n"}, "Upgrade nginx")
	jobID := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,state,payload,finished_at) VALUES($1,'compose.deploy','compose:unix:///var/run/docker.sock:blog','blog · lab',$2,'deployer','succeeded','{}',now())`, jobID, user.ID); err != nil {
		t.Logf("no deploy execution recorded (%v); deployedBy is not checked", err)
		jobID = ""
	}

	get := func(path string, as platform.User, want int) StackInfo {
		t.Helper()
		var info StackInfo
		if b := request(t, mux, as, "GET", path, nil, want); want == 200 {
			if err := json.Unmarshal(b, &info); err != nil {
				t.Fatal(err)
			}
		}
		return info
	}
	info := get("/api/stacks/"+stackID+"/git", user, 200)
	if info.Deployed == nil || info.Deployed.SHA != first || info.Deployed.Message != "fixture" || info.Deployed.Author != "Test" || info.Deployed.Time.IsZero() {
		t.Fatalf("deployed %+v", info.Deployed)
	}
	if info.Latest == nil || info.Latest.SHA != latest || info.Latest.Message != "Upgrade nginx" || !strings.HasSuffix(info.Latest.URL, "/project/-/commit/"+latest) {
		t.Fatalf("latest %+v", info.Latest)
	}
	if info.Behind != 2 || info.Unknown || info.Branch != "main" || info.Repository != "blog" {
		t.Fatalf("behind %d unknown %v branch %q", info.Behind, info.Unknown, info.Branch)
	}
	if jobID != "" && info.DeployedBy != "deployer" {
		t.Fatalf("deployed by %q", info.DeployedBy)
	}
	files := map[string]StackFile{}
	for _, f := range info.Files {
		files[f.Path] = f
	}
	compose, prod, env := files["deploy/compose.yaml"], files["deploy/compose.prod.yaml"], files["deploy/common.env"]
	if compose.Deployed == nil || !strings.Contains(*compose.Deployed, "nginx:1.25") || compose.Latest == nil || !strings.Contains(*compose.Latest, "nginx:1.27") {
		t.Fatalf("compose %+v", compose)
	}
	if prod.Deployed != nil || prod.DeployedError == "" || prod.Latest == nil {
		t.Fatalf("a file added after the deploy %+v", prod)
	}
	if env.Kind != "env" || env.Deployed == nil || *env.Deployed != "# shared\nTAG=••••••\nPASSWORD=••••••\n" || strings.Contains(*env.Latest, "hunter2") {
		t.Fatalf("env %+v", env)
	}
	if _, ok := files["deploy/.env"]; ok {
		t.Fatal("an env file path the repository lacks is listed")
	}
	var latestSeen string
	_ = m.DB.QueryRow(ctx, `SELECT git_latest FROM stacks WHERE id=$1`, stackID).Scan(&latestSeen)
	if latestSeen != latest {
		t.Fatalf("latest commit not recorded: %q", latestSeen)
	}
	// Administrators may reveal env values; the reveal is audited.
	revealed := get("/api/stacks/"+stackID+"/git?reveal=true", user, 200)
	for _, f := range revealed.Files {
		if f.Path == "deploy/common.env" && (f.Deployed == nil || !strings.Contains(*f.Deployed, "PASSWORD=hunter2")) {
			t.Fatalf("revealed %+v", f)
		}
	}
	var audited int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='stack.git.reveal' AND resource=$1`, stackID).Scan(&audited)
	if audited != 1 || !revealed.Revealed {
		t.Fatalf("reveal audited %d", audited)
	}
	// Someone reading through a permission sees keys only.
	reader := platform.User{ID: platform.ID(), Username: "reader", Role: "admin"}
	req := httptest.NewRequest("GET", "/api/stacks/"+stackID+"/git?reveal=true", nil)
	req = req.WithContext(platform.WithDelegation(platform.WithUser(req.Context(), reader), platform.Delegation{Grant: "stack:" + stackID + ":read", Role: "viewer"}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("delegated reveal %d", w.Code)
	}
	// Once deployed at the head it is up to date; editor Stacks have no Info.
	if _, err := m.DB.Exec(ctx, `UPDATE stacks SET git_commit=$2 WHERE id=$1`, stackID, latest); err != nil {
		t.Fatal(err)
	}
	if info = get("/api/stacks/"+stackID+"/git?fresh=true", user, 200); info.Behind != 0 || info.Unknown || info.Deployed.SHA != latest {
		t.Fatalf("up to date %+v", info)
	}
	editor := idFrom(request(t, mux, user, "POST", "/api/stacks", map[string]any{"name": "plain", "environmentId": envID, "definition": "services: {}\n", "configuration": map[string]any{"source": "editor", "files": []any{}, "hostFiles": []string{}, "bindings": map[string]string{}, "arguments": map[string][]string{}, "ignoredServices": []string{}}}, 200))
	get("/api/stacks/"+editor+"/git", user, 400)
	get("/api/stacks/"+platform.ID()+"/git", user, 404)
}

func TestCommitURL(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for provider, want := range map[string]string{
		"github":  "https://github.com/team/app/commit/" + sha,
		"gitlab":  "https://github.com/team/app/-/commit/" + sha,
		"gitea":   "https://github.com/team/app/commit/" + sha,
		"generic": "",
	} {
		if got := CommitURL(Repo{URL: "https://github.com/team/app.git", Provider: provider}, sha); got != want {
			t.Errorf("%s: %q", provider, got)
		}
	}
	if got := stacks.MaskEnv("A=1\n# c\n\nB=two=three"); got != "A=••••••\n# c\n\nB=••••••" {
		t.Errorf("mask %q", got)
	}
}
