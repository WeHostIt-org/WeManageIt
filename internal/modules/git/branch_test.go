package git

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestCreateBranch (WMI-3945) makes a branch at each provider, from the
// repository's own branch, and never over one that is there.
func TestCreateBranch(t *testing.T) {
	sha := strings.Repeat("b", 40)
	var got []string
	exists, refuse := false, false
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, _ := json.Marshal(body)
		if r.Method == "POST" {
			got = append(got, r.URL.EscapedPath()+" "+string(b))
			if refuse {
				w.WriteHeader(403)
				return
			}
		}
		if strings.Contains(r.URL.Path, "/branches/") && !exists {
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]string{"sha": sha}})
	}))
	defer api.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.TLS.Certificates[0].Certificate[0]}))
	ctx, c := context.Background(), Credential{Token: "tok", CA: ca, API: api.URL}
	repo := Repo{URL: "https://git.example.com/team/shop.git", Branch: "trunk"}
	for provider, want := range map[string][2]string{
		"gitlab":  {`/projects/team%2Fshop/repository/branches {"branch":"fix/OPS-1-slow","ref":"trunk"}`, "https://git.example.com/team/shop/-/tree/fix/OPS-1-slow"},
		"github":  {`/repos/team/shop/git/refs {"ref":"refs/heads/fix/OPS-1-slow","sha":"` + sha + `"}`, "https://git.example.com/team/shop/tree/fix/OPS-1-slow"},
		"forgejo": {`/repos/team/shop/branches {"new_branch_name":"fix/OPS-1-slow","old_branch_name":"trunk"}`, "https://git.example.com/team/shop/src/branch/fix/OPS-1-slow"},
	} {
		got, exists, refuse = nil, false, false
		repo.Provider = provider
		link, err := createBranch(ctx, repo, c, "fix/OPS-1-slow")
		if err != nil || link != want[1] || !slices.Equal(got, []string{want[0]}) {
			t.Errorf("%s: %q %v %v", provider, link, got, err)
		}
		got, exists = nil, true
		if _, err := createBranch(ctx, repo, c, "fix/OPS-1-slow"); !errors.Is(err, ErrBranchExists) || len(got) != 0 {
			t.Errorf("%s: a branch that exists: %v %v", provider, err, got)
		}
		exists, refuse = false, true
		if link, err := createBranch(ctx, repo, c, "fix/OPS-1-slow"); err == nil || link != "" {
			t.Errorf("%s: a refusal answers %q", provider, link)
		}
	}
	got = nil
	for _, bad := range []string{"", "-x", "a..b", "a b", "refs heads"} {
		if _, err := createBranch(ctx, repo, c, bad); err == nil {
			t.Errorf("made %q", bad)
		}
	}
	if _, err := createBranch(ctx, repo, Credential{}, "ok"); err == nil || len(got) != 0 {
		t.Error("made a branch without an account")
	}
}
