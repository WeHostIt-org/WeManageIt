package migrate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedirects(t *testing.T) {
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var location string
	var leaked bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" && r.Header.Get("X-Api-Key") != "" {
			leaked = true
		}
		if location != "" {
			w.Header().Set("Location", location)
		}
		w.WriteHeader(302)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	for _, c := range []struct{ location, want string }{
		{"https://auth.example.org/login?redirect=x", "redirects to auth.example.org, probably the sign-in page of a proxy"},
		{"https://" + host + "/read", "redirects to HTTPS; use https://" + host},
		{"/login", "redirects /read to http://" + host + "/login, probably a sign-in page"},
		{"", "without a destination"},
	} {
		location = c.location
		_, err := KomodoClient{HTTP: noFollow, Address: srv.URL + "/", Key: "key", Secret: "secret"}.Inventory(context.Background())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("Komodo redirect to %q: %v", c.location, err)
		}
	}
	location = "https://auth.example.org/login"
	_, err := PortainerClient{HTTP: noFollow, Address: srv.URL, Token: "token"}.Inventory(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Portainer's address redirects to auth.example.org") {
		t.Fatalf("Portainer redirect: %v", err)
	}
	location = "/login"
	if _, err = Portainer(context.Background(), noFollow, srv.URL, "token", nil); err == nil || !strings.Contains(err.Error(), "Portainer redirects") {
		t.Fatalf("Portainer import redirect: %v", err)
	}
	if leaked {
		t.Fatal("the API key followed a redirect")
	}
}
