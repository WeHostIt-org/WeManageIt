package registries

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform/perfcache"
)

// TestTokenRealm: a registry says where to sign in, so its credentials go
// to its own host or to one an administrator allowed, and nowhere else.
func TestTokenRealm(t *testing.T) {
	var got []string
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		got = append(got, user+":"+pass)
		fmt.Fprint(w, `{"token":"t"}`)
	}))
	defer elsewhere.Close()
	realm := ""
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`",service="x"`)
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer reg.Close()
	ca := ""
	for _, s := range []*httptest.Server{reg, elsewhere} {
		ca += string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
	}
	host, other := strings.TrimPrefix(reg.URL, "https://"), strings.TrimPrefix(elsewhere.URL, "https://")
	allowed := false
	ask := func() error {
		s := (&Module{}).session(&credential{Registry: Registry{ID: "r1", Address: host, Username: "robot"}, password: "s3cret", ca: ca})
		s.signsInAt = func(_ context.Context, h string) (bool, error) { return allowed && h == other, nil }
		res, err := s.get(context.Background(), "/v2/", "")
		if err == nil {
			res.Body.Close()
		}
		return err
	}
	for _, realm = range []string{elsewhere.URL + "/token", "http://" + other + "/token", "https://" + host + "@" + other + "/token", "https://169.254.169.254/token", "https://" + host + ".example.com/token"} {
		if err := ask(); err == nil || len(got) != 0 || strings.Contains(err.Error(), "s3cret") {
			t.Fatalf("%s: %v, sent %v", realm, err, got)
		}
	}
	realm, allowed = elsewhere.URL+"/token", true
	if err := ask(); err != nil || len(got) != 1 || got[0] != "robot:s3cret" {
		t.Fatalf("an allowed host: %v %v", err, got)
	}
}

// TestListLimits: a registry cannot fill memory or the cache with names.
func TestListLimits(t *testing.T) {
	pages, long := 0, false
	reg := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		tags := make([]string, 9000)
		for i := range tags {
			tags[i] = fmt.Sprintf("1.%d.%d", pages, i)
			if long {
				tags[i] = strings.Repeat("x", 100) + tags[i]
			}
		}
		tags[0] = strings.Repeat("y", 129)
		w.Header().Set("Link", `</v2/team/web/tags/list?last=`+fmt.Sprint(pages)+`>; rel="next"`)
		_ = json.NewEncoder(w).Encode(map[string]any{"tags": tags})
	}))
	defer reg.Close()
	c := &credential{Registry: Registry{ID: "r1", Address: strings.TrimPrefix(reg.URL, "https://")}, ca: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: reg.Certificate().Raw}))}
	m := &Module{}
	list, err := m.listTags(context.Background(), c, "team/web")
	if err != nil || len(list) != maxNames || strings.HasPrefix(list[0], "y") {
		t.Fatalf("%d tags, %v", len(list), err)
	}
	pages, long = 0, true
	if list, err = m.listTags(context.Background(), c, "team/web"); err == nil {
		b, _ := json.Marshal(list)
		if len(b) > perfcache.MaxAnswer {
			t.Fatalf("%d bytes would not fit the cache", len(b))
		}
	} else if !strings.Contains(err.Error(), "lists more") {
		t.Fatal(err)
	}
}
