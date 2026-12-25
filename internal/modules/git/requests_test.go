package git

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/supplytest"
)

// TestSilence: Git gives a server that says nothing longer when the
// operation may take longer, so a busy one does not fail it at 30 seconds.
func TestSilence(t *testing.T) {
	for left, want := range map[time.Duration]time.Duration{0: leastSilence, 20 * time.Second: leastSilence, 10 * time.Minute: 5 * time.Minute, 2 * time.Hour: 10 * time.Minute} {
		ctx, cancel := context.WithCancel(context.Background())
		if left > 0 {
			ctx, cancel = context.WithTimeout(context.Background(), left)
		}
		if got := silence(ctx); got > want || got < want-time.Minute || got < leastSilence {
			t.Errorf("%s left: %s, not %s", left, got, want)
		}
		cancel()
	}
}

// TestReplaceBranch keeps one branch up to date on a real Git server and
// never writes over a commit someone else put there.
func TestReplaceBranch(t *testing.T) {
	g := supplytest.NewGit(t, map[string]string{"compose.yaml": "a\n", "keep.txt": "keep\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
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
			answer(map[string]any{"iid": 3, "state": "opened", "sha": sha, "has_conflicts": true, "source_branch": "wmi/updates/web", "target_branch": "main", "project_id": 7, "source_project_id": 7, "target_project_id": 7, "head_pipeline": map[string]string{"status": checks, "sha": sha}})
		default:
			answer(map[string]any{"number": 3, "state": "open", "mergeable": false, "mergeable_state": "dirty",
				"head": map[string]any{"sha": sha, "ref": "wmi/updates/web", "repo": map[string]int{"id": 7}}, "base": map[string]any{"ref": "main", "repo": map[string]int{"id": 7}}})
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
			if err != nil || st.Checks != want || st.State != RequestOpen || st.Commit != sha || !st.Conflict || st.Request != (Request{Number: 3, Project: "7", SourceProject: "7", Source: "wmi/updates/web", Target: "main"}) {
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

// TestRetargetedRequest: whoever may edit a request can point it at another
// branch, or answer with another project's; neither is merged, at any
// provider, and one retargeted during the merge is reported.
func TestRetargetedRequest(t *testing.T) {
	sha := strings.Repeat("a", 40)
	source, target, project, sourceProject, during := "", "", 0, 0, ""
	merges, state := 0, "open"
	// GitLab answers the commit at the top, the others inside head.
	top, head := "", ""
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		p := r.URL.Path
		if strings.HasSuffix(p, "/merge") {
			if merges++; during != "" {
				target = during
			}
			state = "merged"
			answer(map[string]any{"merged": true})
			return
		}
		if strings.HasSuffix(p, "/status") || strings.HasSuffix(p, "/check-runs") {
			answer(map[string]any{"total_count": 0})
			return
		}
		if !strings.Contains(p, "/merge_requests") && !strings.Contains(p, "/pulls") {
			answer(map[string]any{"id": 7})
			return
		}
		answer(map[string]any{"iid": 3, "number": 3, "state": state, "merged": state == "merged", "sha": top, "web_url": "https://git.example.com/3", "source_branch": source, "target_branch": target,
			"source_project_id": sourceProject, "target_project_id": project,
			"head": map[string]any{"sha": head, "ref": source, "repo": map[string]int{"id": sourceProject}}, "base": map[string]any{"ref": target, "repo": map[string]int{"id": project}}})
	}))
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.TLS.Certificates[0].Certificate[0]}))
	ctx := context.Background()
	was := Request{Number: 3, Project: "7", SourceProject: "7", Source: "wmi/updates/web", Target: "main"}
	for _, provider := range []string{"gitlab", "github", "gitea", "forgejo"} {
		a, err := apiFor(Repo{Provider: provider, URL: "https://git.example.com/team/infra.git"}, Credential{Token: "tok", CA: ca, API: api.URL + "/api"})
		if err != nil {
			t.Fatal(err)
		}
		if top, head = "", sha; provider == "gitlab" {
			top, head = sha, ""
		}
		set := func(s, to string, p, sp int) {
			source, target, project, sourceProject, during, state = s, to, p, sp, "", "open"
		}
		set("wmi/updates/web", "main", 7, 7)
		if got, _, err := a.open(ctx, "wmi/updates/web", "main", "t", "d"); err != nil || got != was {
			t.Errorf("%s open: %+v %v", provider, got, err)
		}
		for name, change := range map[string]func(){
			"target":         func() { set("wmi/updates/web", "production", 7, 7) },
			"source":         func() { set("feature/x", "main", 7, 7) },
			"project":        func() { set("wmi/updates/web", "main", 8, 7) },
			"source project": func() { set("wmi/updates/web", "main", 7, 8) },
			"nothing said":   func() { set("", "", 0, 0) },
		} {
			change()
			before := merges
			if merged, err := a.merge(ctx, was, sha); !errors.Is(err, ErrRequestChanged) || merged || merges != before {
				t.Errorf("%s: merged with another %s: %v", provider, name, err)
			}
			if _, _, err := a.open(ctx, "wmi/updates/web", "main", "t", "d"); err == nil {
				t.Errorf("%s: took a request with another %s", provider, name)
			}
		}
		set("wmi/updates/web", "main", 7, 7)
		if merged, err := a.merge(ctx, was, sha); err != nil || !merged {
			t.Errorf("%s: %v", provider, err)
		}
		set("wmi/updates/web", "main", 7, 7)
		during = "production"
		if merged, err := a.merge(ctx, was, sha); !errors.Is(err, ErrRequestChanged) || !merged {
			t.Errorf("%s: retargeted during the merge: %v %v", provider, merged, err)
		}
	}
}

// TestRateLimits: an account that used up its requests is held back until
// the provider's time, for every call, and other accounts are not.
func TestRateLimits(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name   string
		status int
		header map[string]string
		want   time.Duration
	}{
		{"fine", 200, map[string]string{"RateLimit-Remaining": "12", "RateLimit-Reset": "9999999999"}, 0},
		{"not found", 404, nil, 0},
		{"forbidden", 403, map[string]string{"X-RateLimit-Remaining": "5"}, 0},
		{"retry after", 429, map[string]string{"Retry-After": "90"}, 90 * time.Second},
		{"no time given", 429, nil, time.Minute},
		{"GitHub", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(now.Add(5*time.Minute).Unix(), 10)}, 5 * time.Minute},
		{"the last one", 200, map[string]string{"RateLimit-Remaining": "0", "RateLimit-Reset": "30"}, 30 * time.Second},
		{"far too long", 429, map[string]string{"Retry-After": "999999999999"}, maxHold},
	} {
		h := http.Header{}
		for k, v := range c.header {
			h.Set(k, v)
		}
		got := time.Duration(0)
		if until := limitedUntil(c.status, h, now); !until.IsZero() {
			got = until.Sub(now)
		}
		if d := got - c.want; d < -time.Second || d > time.Second {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	asked := 0
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked++; r.Header.Get("PRIVATE-TOKEN") == "busy" {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(429)
			return
		}
		w.Write([]byte("{}"))
	}))
	defer api.Close()
	c := Credential{CA: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.TLS.Certificates[0].Certificate[0]}))}
	for range 3 {
		var limited *LimitedError
		if err := apiCall(context.Background(), c, "GET", api.URL, map[string]string{"PRIVATE-TOKEN": "busy"}, nil, nil); !errors.As(err, &limited) || strings.Contains(err.Error(), "busy") {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times while held back", asked)
	}
	if err := apiCall(context.Background(), c, "GET", api.URL, map[string]string{"PRIVATE-TOKEN": "other"}, nil, nil); err != nil {
		t.Error(err)
	}
}
