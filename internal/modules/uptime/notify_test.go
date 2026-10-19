package uptime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type sent struct {
	kind, key, level, title string
}

func fakeNotifier(log *[]sent) Notifier {
	return Notifier{
		Raise: func(_ context.Context, a Alert) error {
			*log = append(*log, sent{"raise", a.Key, a.Level, a.Title})
			return nil
		},
		Resolve: func(_ context.Context, key, msg string) error {
			*log = append(*log, sent{"resolve", key, "", msg})
			return nil
		},
		Notify: func(_ context.Context, a Alert) error {
			*log = append(*log, sent{"notify", a.Key, a.Level, a.Title})
			return nil
		},
	}
}

// TestExpiry follows a certificate through the warning days: the first
// day crossed opens the alert, later ones remind, renewal resolves.
func TestExpiry(t *testing.T) {
	var log []sent
	m := &Module{Notifier: fakeNotifier(&log)}
	// route reads the database; give it none.
	ctx := context.Background()
	days := []int{7, 14, 21}
	at := func(d int) time.Time { return time.Now().Add(time.Duration(d)*24*time.Hour + time.Hour) }
	m.DB = nil
	step := func(left, notified int) int {
		return m.expiry(ctx, "k", "The certificate", "id", "shop", at(left), days, notified)
	}
	n := step(30, 0)
	if n != 0 || len(log) != 0 {
		t.Fatalf("30 days left: %d %v", n, log)
	}
	n = step(20, n)
	if n != 21 || len(log) != 1 || log[0].kind != "raise" || log[0].level != "warning" {
		t.Fatalf("20 days left: %d %v", n, log)
	}
	if n = step(19, n); len(log) != 1 {
		t.Fatalf("19 days left notified again: %v", log)
	}
	n = step(6, n)
	if n != 7 || len(log) != 2 || log[1].kind != "notify" || log[1].level != "critical" {
		t.Fatalf("6 days left: %d %v", n, log)
	}
	n = step(-1, n)
	if n != -1 || len(log) != 3 || !strings.Contains(log[2].title, "has expired") {
		t.Fatalf("expired: %d %v", n, log)
	}
	if n = step(-2, n); len(log) != 3 {
		t.Fatalf("expired twice: %v", log)
	}
	if n = step(90, n); n != 0 || len(log) != 4 || log[3].kind != "resolve" {
		t.Fatalf("renewed: %d %v", n, log)
	}
}

func TestDomainExpiry(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dns.json":
			fmt.Fprintf(w, `{"services":[[["org","net"],["%s/rdap/"]]]}`, srv.URL)
		case "/rdap/domain/example.org":
			w.Write([]byte(`{"events":[{"eventAction":"registration","eventDate":"1995-08-31T04:00:00Z"},{"eventAction":"expiration","eventDate":"2030-08-30T04:00:00Z"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := RDAPBootstrap
	RDAPBootstrap = srv.URL + "/dns.json"
	defer func() { RDAPBootstrap = old }()
	rdap.servers = nil
	m := &Module{}
	domain, exp, err := m.domainExpiry(context.Background(), "status.shop.example.org")
	if err != nil || domain != "example.org" || exp.Year() != 2030 {
		t.Fatalf("%s %s %v", domain, exp, err)
	}
	if _, _, err := m.domainExpiry(context.Background(), "x.example.com"); err == nil || !strings.Contains(err.Error(), "no RDAP") {
		t.Fatalf("unknown TLD: %v", err)
	}
	if _, _, err := m.domainExpiry(context.Background(), "192.0.2.1"); err == nil {
		t.Fatal("an IP address has no registration")
	}
	if h := hostOf(map[string]any{"url": "https://status.example.org:8443/x"}); h != "status.example.org" {
		t.Fatal(h)
	}
}
