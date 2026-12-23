package alerts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestMust: a notice nobody's settings may silence reaches the Alerter it
// names past its minimum level, other Alerters by their rules, and every
// administrator's inbox whatever they chose.
func TestMust(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := setup(t, ctx)
	var mu sync.Mutex
	got := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		got = append(got, r.URL.Path)
		mu.Unlock()
	}))
	defer srv.Close()
	hook := func(name, level string) string {
		return m.addAlerter(t, ctx, Alerter{Name: name, Kind: "webhook", MinLevel: level, Destination: Destination{URL: srv.URL + "/" + name}})
	}
	chosen := hook("chosen", "critical")
	hook("all", "info")
	hook("critical", "critical")
	people := map[string]string{}
	for name, role := range map[string]string{"ada": "admin", "bob": "admin", "olga": "operator"} {
		people[name] = platform.ID()
		if _, err := m.DB.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, people[name], name, role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO user_notification_settings(user_id,min_level) VALUES($1,'critical')`, people["ada"]); err != nil {
		t.Fatal(err)
	}
	if err := m.Notify(ctx, Event{Key: "k", Type: Identity, Level: "warning", Title: "Approved alone", Route: []string{chosen}, Must: true}); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(got)
	if !slices.Equal(got, []string{"/all", "/chosen"}) {
		t.Fatalf("delivered to %v", got)
	}
	var n int
	var others bool
	if err := m.DB.QueryRow(ctx, `SELECT count(*),COALESCE(bool_or(user_id::text=$1),false) FROM user_notifications`, people["olga"]).Scan(&n, &others); err != nil || n != 2 || others {
		t.Fatalf("%d inbox rows, an operator's among them: %v, %v", n, others, err)
	}
}
