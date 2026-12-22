package git

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/supplytest"
)

// TestReplaceBranch keeps one branch up to date on a real Git server and
// never writes over a commit someone else put there.
func TestReplaceBranch(t *testing.T) {
	g := supplytest.NewGit(t, map[string]string{"compose.yaml": "a\n", "keep.txt": "keep\n"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := Repo{URL: g.URL, Provider: "gitlab", Branch: "main"}
	c := Credential{Username: supplytest.Username, Token: supplytest.Token, CA: g.CA}
	first, err := CommitBranch(ctx, r, c, "wmi/updates/web", map[string][]byte{"compose.yaml": []byte("b\n")}, "Update web", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CommitBranch(ctx, r, c, "wmi/updates/web", map[string][]byte{"compose.yaml": []byte("c\n")}, "x", "", ""); err == nil {
		t.Fatal("an existing branch was taken")
	}
	// The base moves; the branch is made again from its new head.
	g.Commit("main", map[string]string{"other.txt": "new\n"})
	second, err := ReplaceBranch(ctx, r, c, "wmi/updates/web", first, map[string][]byte{"compose.yaml": []byte("c\n")}, "Update web")
	if err != nil || second == first || g.File("wmi/updates/web", "other.txt") != "new" || g.File("wmi/updates/web", "compose.yaml") != "c" || g.File("wmi/updates/web", "keep.txt") != "keep" {
		t.Fatal(second, err)
	}
	theirs := g.Commit("wmi/updates/web", map[string]string{"compose.yaml": "theirs\n"})
	if _, err = ReplaceBranch(ctx, r, c, "wmi/updates/web", second, map[string][]byte{"compose.yaml": []byte("d\n")}, "Update web"); !errors.Is(err, ErrBranchTaken) || g.Head("wmi/updates/web") != theirs {
		t.Fatal("someone's commit was replaced", err)
	}
	for _, bad := range []string{"main", "--force", "a..b", ""} {
		if _, err = ReplaceBranch(ctx, r, c, bad, second, nil, "x"); err == nil {
			t.Errorf("branch %q", bad)
		}
	}
	if log := g.Log("main"); strings.Contains(log, "Update web") {
		t.Fatal("main was written")
	}
}

// TestRequestProviders reads, merges and closes requests at each provider.
func TestRequestProviders(t *testing.T) {
	sha := strings.Repeat("a", 40)
	var got []string
	checks := "success"
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(b))
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/check-runs"):
			answer(map[string]any{"total_count": 1, "check_runs": []any{map[string]string{"status": "completed", "conclusion": checks}}})
		case strings.HasSuffix(p, "/status"):
			answer(map[string]any{"total_count": 1, "state": checks})
		case strings.HasSuffix(p, "/labels") && r.Method == "GET":
			answer([]any{map[string]any{"id": 7, "name": "updates"}})
		case strings.HasSuffix(p, "/merge") && strings.Contains(p, "/pulls/") && r.Method == "PUT":
			answer(map[string]any{"merged": true})
		case strings.HasSuffix(p, "/merge") && r.Method == "POST": // Gitea answers nothing.
		case strings.Contains(p, "/merge_requests/"):
			answer(map[string]any{"iid": 3, "state": "opened", "sha": sha, "has_conflicts": true, "head_pipeline": map[string]string{"status": checks, "sha": sha}})
		default:
			answer(map[string]any{"number": 3, "state": "open", "mergeable": false, "mergeable_state": "dirty", "head": map[string]string{"sha": sha}})
		}
	}))
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.TLS.Certificates[0].Certificate[0]}))
	ctx := context.Background()
	for _, provider := range []string{"gitlab", "github", "gitea", "forgejo"} {
		a, err := apiFor(Repo{Provider: provider, URL: "https://git.example.com/team/infra.git"}, Credential{Token: "tok", CA: ca, API: api.URL + "/api"})
		if err != nil {
			t.Fatal(err)
		}
		for word, want := range map[string]string{"success": ChecksPassed, "failure": ChecksFailed, "running": ChecksPending, "never-heard-of": ChecksPending} {
			checks = word
			st, err := a.status(ctx, 3)
			if err != nil || st.Checks != want || st.State != RequestOpen || st.Commit != sha || !st.Conflict {
				t.Errorf("%s %s: %+v %v", provider, word, st, err)
			}
		}
		if err = a.label(ctx, 3, []string{"updates"}); err != nil {
			t.Errorf("%s label: %v", provider, err)
		}
	}
	if _, err := apiFor(Repo{Provider: "github", URL: "https://github.com/a/b"}, Credential{}); err == nil {
		t.Error("no token")
	}
	if _, err := apiFor(Repo{Provider: "bitbucket", URL: "https://bitbucket.org/a/b"}, Credential{Token: "x"}); err == nil {
		t.Error("bitbucket")
	}
}

// TestAPITokenStaysOnItsHost: a provider that redirects elsewhere does not
// get the token carried along.
func TestAPITokenStaysOnItsHost(t *testing.T) {
	leaked := false
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true; w.Write([]byte("{}")) }))
	defer other.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer api.Close()
	ca := ""
	for _, s := range []*httptest.Server{api, other} {
		ca += string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.TLS.Certificates[0].Certificate[0]}))
	}
	var out map[string]any
	err := apiCall(context.Background(), Credential{CA: ca}, "GET", api.URL+"/x", map[string]string{"PRIVATE-TOKEN": "secret"}, nil, &out)
	if err == nil || leaked || strings.Contains(err.Error(), "secret") {
		t.Fatal("redirect followed", err)
	}
}
