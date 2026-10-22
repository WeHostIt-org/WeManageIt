package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSCIMEmailFormat(t *testing.T) {
	in := func(email string) *scimUserInput {
		u := &scimUserInput{UserName: "ana"}
		u.Emails = append(u.Emails, struct {
			Value   string `json:"value"`
			Primary any    `json:"primary"`
			Type    string `json:"type"`
		}{email, true, "work"})
		return u
	}
	for _, bad := range []string{"not an address", "Ana <ana@example.com>", "ana@", "@example.com"} {
		if err := in(bad).validate(); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	for _, good := range []string{"", "ana@example.com"} {
		if err := in(good).validate(); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestSCIMExternalIDIsFixedOnceSet(t *testing.T) {
	cases := []struct {
		old, next string
		ok        bool
	}{{"", "", true}, {"", "e1", true}, {"e1", "e1", true}, {"e1", " e1 ", true}, {"e1", "e2", false}, {"e1", "", false}}
	for _, c := range cases {
		if err := externalIDChange(c.old, c.next); (err == nil) != c.ok {
			t.Errorf("%q -> %q: %v", c.old, c.next, err)
		}
	}
}

func TestSCIMLinksOnlyViewers(t *testing.T) {
	for role, want := range map[string]bool{"viewer": true, "operator": false, "admin": false, "": false, "owner": false} {
		if scimLinkable(role) != want {
			t.Errorf("%q: linkable %v", role, !want)
		}
	}
}

func TestSCIMEmailChangeDetection(t *testing.T) {
	if emailChanged("Ana@Example.com", "ana@example.com") || !emailChanged("ana@example.com", "") || !emailChanged("", "ana@example.com") || !emailChanged("a@x.io", "b@x.io") {
		t.Fatal("email change detection is wrong")
	}
}

func TestFederationRuleIDsValidate(t *testing.T) {
	issuer := func(kind string, rule JWTRule) *JWTIssuer {
		rule.ServiceAccountID = "6f1c2a7e-8d1b-4c0e-9a55-3a1f2b3c4d5e"
		return &JWTIssuer{Name: "ci", Kind: kind, Audience: "wmi", Rules: []JWTRule{rule}}
	}
	ok := []*JWTIssuer{
		issuer("github", JWTRule{Repository: "acme/app"}),
		issuer("github", JWTRule{RepositoryID: "123456", RepositoryOwnerID: " 42 "}),
		issuer("gitlab", JWTRule{ProjectID: "77", NamespaceID: "9"}),
	}
	for _, i := range ok {
		if err := i.validate(); err != nil {
			t.Errorf("%s %+v: %v", i.Kind, i.Rules[0], err)
		}
	}
	if ok[1].Rules[0].RepositoryOwnerID != "42" {
		t.Errorf("IDs are not trimmed: %q", ok[1].Rules[0].RepositoryOwnerID)
	}
	bad := []*JWTIssuer{
		issuer("github", JWTRule{}),
		issuer("github", JWTRule{RepositoryID: "acme/app"}),
		issuer("github", JWTRule{Repository: "acme/app", ProjectID: "1"}),
		issuer("gitlab", JWTRule{RepositoryID: "1"}),
		issuer("gitlab", JWTRule{NamespaceID: "9"}),
		issuer("generic", JWTRule{Subject: "x", RepositoryID: "1"}),
	}
	for _, i := range bad {
		if err := i.validate(); err == nil {
			t.Errorf("%s %+v was accepted", i.Kind, i.Rules[0])
		}
	}
}

func TestFederationRulesMatchImmutableIDs(t *testing.T) {
	gh := map[string]any{"repository": "acme/app", "repository_id": "123456", "repository_owner_id": float64(42), "ref": "refs/heads/main", "event_name": "push"}
	cases := []struct {
		rule JWTRule
		want string
	}{
		{JWTRule{Repository: "acme/app"}, ""},
		{JWTRule{Repository: "acme/app", RepositoryID: "123456", RepositoryOwnerID: "42"}, ""},
		{JWTRule{RepositoryID: "123456"}, ""},
		{JWTRule{Repository: "acme/app", RepositoryID: "999"}, "repository_id"},
		{JWTRule{Repository: "acme/app", RepositoryOwnerID: "43"}, "repository_owner_id"},
		{JWTRule{}, "repository"},
	}
	for _, c := range cases {
		if got := matchRule("github", c.rule, "", gh); got != c.want {
			t.Errorf("github %+v: %q, want %q", c.rule, got, c.want)
		}
	}
	// A recreated repository of the same name has a new ID.
	squatted := map[string]any{"repository": "acme/app", "repository_id": "777", "ref": "refs/heads/main"}
	if got := matchRule("github", JWTRule{Repository: "acme/app", RepositoryID: "123456"}, "", squatted); got != "repository_id" {
		t.Errorf("recreated repository admitted: %q", got)
	}
	gl := map[string]any{"project_path": "acme/app", "project_id": "77", "namespace_id": "9", "ref": "main", "ref_type": "branch"}
	if got := matchRule("gitlab", JWTRule{ProjectID: "77", NamespaceID: "9"}, "", gl); got != "" {
		t.Errorf("gitlab IDs: %q", got)
	}
	if got := matchRule("gitlab", JWTRule{Repository: "acme/app", ProjectID: "78"}, "", gl); got != "project_id" {
		t.Errorf("gitlab project ID mismatch: %q", got)
	}
	if got := matchRule("gitlab", JWTRule{Repository: "acme/app", NamespaceID: "10"}, "", gl); got != "namespace_id" {
		t.Errorf("gitlab namespace ID mismatch: %q", got)
	}
	if idMatches("1", nil) || idMatches("1", float64(1.5)) || !idMatches("12345678901", float64(12345678901)) || !idMatches("", nil) {
		t.Error("idMatches is wrong")
	}
}

func TestFederationSingleflight(t *testing.T) {
	var g flightGroup
	var calls int32
	release := make(chan struct{})
	var wg sync.WaitGroup
	results := make([]any, 8)
	for n := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[n], _ = g.do("k", func() (any, error) {
				atomic.AddInt32(&calls, 1)
				<-release
				return "v", nil
			})
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls != 1 {
		t.Fatalf("%d calls for one key", calls)
	}
	for _, r := range results {
		if r != "v" {
			t.Fatalf("result %v", r)
		}
	}
	if v, _ := g.do("k", func() (any, error) { return "again", nil }); v != "again" {
		t.Fatal("a finished call is reused")
	}
}

func TestFederationRateLimits(t *testing.T) {
	now := time.Now()
	l := newWindowLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for n := 0; n < 3; n++ {
		if !l.allow("1.2.3.4") {
			t.Fatalf("request %d refused", n+1)
		}
	}
	if l.allow("1.2.3.4") || !l.blocked("1.2.3.4") || l.blocked("5.6.7.8") {
		t.Fatal("the limit does not hold per address")
	}
	now = now.Add(time.Minute)
	if l.blocked("1.2.3.4") || !l.allow("1.2.3.4") {
		t.Fatal("the window does not reset")
	}
}

func TestFederationLastErrorThrottle(t *testing.T) {
	now := time.Now()
	th := errorThrottle{now: func() time.Time { return now }}
	if !th.shouldWrite("i", "a") || th.shouldWrite("i", "a") || th.shouldWrite("i", "b") {
		t.Fatal("errors are not throttled")
	}
	now = now.Add(2 * time.Minute)
	if th.shouldWrite("i", "a") || !th.shouldWrite("i", "b") {
		t.Fatal("a changed error is not written after a minute")
	}
	th.clear("i")
	if !th.shouldWrite("i", "b") {
		t.Fatal("success does not reset the throttle")
	}
}

func TestFederationKeyFetchBackoff(t *testing.T) {
	var hits int32
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if fail.Load() {
			http.Error(w, "down", 503)
			return
		}
		w.Write([]byte(`{"keys":[]}`))
	}))
	defer srv.Close()
	m := &Module{}
	m.jwks.fetcher = srv.Client()
	i := JWTIssuer{ID: "issuer-backoff", JWKSURL: srv.URL + "/jwks"}
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = m.keysFor(ctx, i, "k1") }()
	}
	wg.Wait()
	first := atomic.LoadInt32(&hits)
	if first < 1 || first > 5 {
		t.Fatalf("%d fetches", first)
	}
	// With nothing cached, failures still back off for a minute.
	for range 10 {
		if _, err := m.keysFor(ctx, i, "k1"); err == nil {
			t.Fatal("a failed fetch answered keys")
		}
	}
	if got := atomic.LoadInt32(&hits); got != first {
		t.Fatalf("fetched %d more times during the backoff", got-first)
	}
	// Once the backoff passes, it fetches again.
	fail.Store(false)
	m.jwks.mu.Lock()
	c := m.jwks.sets[i.ID]
	c.tried = time.Now().Add(-2 * time.Minute)
	m.jwks.sets[i.ID] = c
	m.jwks.mu.Unlock()
	if _, err := m.keysFor(ctx, i, ""); err != nil || atomic.LoadInt32(&hits) != first+1 {
		t.Fatalf("no refetch after the backoff: %v", err)
	}
}

func TestFederatedKeysAreCapped(t *testing.T) {
	if !federatedKey("federation:6f1c2a7e") || federatedKey("") || federatedKey("manual") {
		t.Fatal("federatedKey is wrong")
	}
}
