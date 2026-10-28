package versions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"1.4.0", "1.3.9", 1, true},
		{"v1.4.0", "1.4.0", 0, true},
		{"1.4.0", "1.10.0", -1, true},
		{"2.0.0-rc.1", "1.9.9", 1, true},
		{"dev", "1.0.0", 0, false},
		{"0.0.0-git.abc123", "1.0.0", 0, false},
		{"1.4", "1.4.0", 0, false},
	} {
		if got, ok := Compare(c.a, c.b); got != c.want || ok != c.ok {
			t.Errorf("Compare(%q, %q) = %d %v", c.a, c.b, got, ok)
		}
	}
}

func TestAgentEligibility(t *testing.T) {
	id := "3f4e1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7"
	for _, c := range []struct {
		kind, container, image string
		want                   bool
	}{
		{"docker", id, "registry.example/wemanageit/agent:latest", true},
		{"docker", id, "registry.example/wemanageit/agent:1.4.0", false},
		{"docker", "none", "", false},
		{"kubernetes", id, "registry.example/wemanageit/agent:latest", false},
		// Agents from before in-app upgrades are checked when upgraded.
		{"docker", "", "", true},
	} {
		if got := agentEligibility(c.kind, c.container, c.image, ""); got.Eligible != c.want || (!got.Eligible && got.Reason == "") {
			t.Errorf("agentEligibility(%q, %q, %q) = %+v", c.kind, c.container, c.image, got)
		}
	}
}

// TestDevelopment decides development builds from the version alone: a
// release image carries X.Y.Z (the release job's -ldflags), whether or not
// a release check worked.
func TestDevelopment(t *testing.T) {
	for v, want := range map[string]bool{
		"1.21.0": false, "v1.21.0": false, "2.0.0-rc.1": false,
		"dev": true, "": true, "0.0.0-git.59230577": true, "1.21": true,
	} {
		if got := Development(v); got != want {
			t.Errorf("Development(%q) = %v", v, got)
		}
	}
}

// TestFetchFailures turns every answer that is not a release into a
// FeedError saying what came back, never the body itself.
func TestFetchFailures(t *testing.T) {
	var gotAuth string
	mux := http.NewServeMux()
	mux.HandleFunc("/private", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(404)
		w.Write([]byte(`{"message":"404 Project Not Found"}`))
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<!DOCTYPE html><html><body>Sign in</body></html>"))
	})
	mux.HandleFunc("/html404", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(404)
		w.Write([]byte("<html>Not found</html>"))
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/users/sign_in?redirect=secret", http.StatusFound)
	})
	mux.HandleFunc("/users/sign_in", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>Sign in</html>"))
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/list", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"tag_name":"v1.21.2"}]`))
	})
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`{"tag_name":"v1.21.2","released_at":"2026-10-20T12:00:00Z","_links":{"self":"https://git.example.org/r/v1.21.2"}}`))
	})
	feed := httptest.NewTLSServer(mux)
	defer feed.Close()
	m := &Module{Client: feed.Client()}
	for _, c := range []struct {
		path, token string
		want        []string
	}{
		{"/private", "", []string{"HTTP 404", "404 Project Not Found", "needs an access token"}},
		{"/private", "glpat-test", []string{"HTTP 404", "Check that the access token is valid"}},
		{"/html", "", []string{"didn't return JSON (HTTP 200, text/html)", "access token"}},
		{"/html404", "", []string{"HTTP 404", "needs an access token"}},
		{"/redirect", "", []string{"didn't return JSON", "after redirecting to https://" + feed.Listener.Addr().String() + "/users/sign_in"}},
		{"/empty", "", []string{"empty answer (HTTP 200)"}},
		{"/list", "", []string{"not one release", "permalink/latest"}},
	} {
		_, err := m.fetch(context.Background(), feed.URL+c.path, c.token)
		var fe *FeedError
		if !errors.As(err, &fe) {
			t.Fatalf("%s: %v is not a FeedError", c.path, err)
		}
		for _, w := range c.want {
			if !strings.Contains(fe.Message, w) {
				t.Errorf("%s: %q lacks %q", c.path, fe.Message, w)
			}
		}
		if strings.Contains(fe.Message, "<") || strings.Contains(fe.Message, "secret") {
			t.Errorf("%s: the message repeats the answer or its query: %q", c.path, fe.Message)
		}
	}
	if gotAuth != "Bearer glpat-test" {
		t.Errorf("the token was sent as %q", gotAuth)
	}
	r, err := m.fetch(context.Background(), feed.URL+"/latest", "")
	if err != nil || r.Version != "1.21.2" || r.URL != "https://git.example.org/r/v1.21.2" || gotAuth != "" {
		t.Fatalf("latest: %+v %v, Authorization %q", r, err, gotAuth)
	}
	closed := httptest.NewTLSServer(mux)
	closed.Close()
	if _, err = m.fetch(context.Background(), closed.URL+"/latest", ""); !errors.As(err, new(*FeedError)) || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("unreachable: %v", err)
	}
}

// TestMissing lists what an older agent lacks.
func TestMissing(t *testing.T) {
	if got := strings.Join(missing("1.16.1"), ", "); got != "outage checks from servers (1.18.5), signed tasks (1.19.0), website previews (1.19.0), host metrics and logs (1.20.0)" {
		t.Errorf("1.16.1 lacks %s", got)
	}
	if got := missing("1.20.0"); len(got) != 0 {
		t.Errorf("1.20.0 lacks %v", got)
	}
}
