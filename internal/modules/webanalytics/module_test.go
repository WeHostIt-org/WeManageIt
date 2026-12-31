package webanalytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

const logServer = "00000000-0000-0000-0000-0000000000a1"

type bench struct {
	t    *testing.T
	m    *Module
	db   *pgxpool.Pool
	now  time.Time
	sent []string
}

func newBench(t *testing.T) *bench {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "webanalytics_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, db: db, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)}
	for range 2 { // the schema is repeatable
		if b.m, err = New(ctx, db, vault); err != nil {
			t.Fatal(err)
		}
	}
	b.m.now = func() time.Time { return b.now }
	b.m.Country = func(netip.Addr) string { return "DE" }
	b.m.ServerVisible = func(_ *http.Request, id string) bool { return id == logServer }
	b.m.TenantOpen = func(context.Context, tenant.ID) bool { return true }
	b.m.Notify = func(_ context.Context, _, title, message string) error {
		b.sent = append(b.sent, title+"\n"+message)
		return nil
	}
	return b
}

// as answers a signed-in person's request.
func (b *bench) as(role string, id tenant.ID, method, path string, body any) *httptest.ResponseRecorder {
	b.t.Helper()
	var in bytes.Buffer
	if s, ok := body.(string); ok {
		in.WriteString(s)
	} else if body != nil {
		_ = json.NewEncoder(&in).Encode(body)
	}
	r := httptest.NewRequest(method, path, &in)
	r = r.WithContext(tenant.With(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "someone", Role: role}), id))
	mux := http.NewServeMux()
	b.m.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func read[T any](b *bench, w *httptest.ResponseRecorder, code int) T {
	b.t.Helper()
	var v T
	if w.Code != code {
		b.t.Fatalf("got %d, want %d: %s", w.Code, code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		b.t.Fatal(err, w.Body)
	}
	return v
}

func (b *bench) site(id tenant.ID, change func(*SiteInput)) SiteSecret {
	b.t.Helper()
	in := SiteInput{SiteSettings: SiteSettings{Name: "Shop", Domains: []string{"example.com"}, Enabled: true, RespectSignals: true}}
	if change != nil {
		change(&in)
	}
	return read[SiteSecret](b, b.as("admin", id, "POST", "/api/web-analytics/sites", in), 201)
}

// hit sends what a browser would.
func (b *bench) hit(h Hit, address, agent string, header ...string) int {
	b.t.Helper()
	body, _ := json.Marshal(h)
	r := httptest.NewRequest("POST", "/hooks/web-analytics/collect", bytes.NewReader(body))
	r.RemoteAddr = address + ":4000"
	r.Header.Set("User-Agent", agent)
	r.Header.Set("Origin", "https://www.example.com")
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return b.public(r).Code
}

func (b *bench) public(r *http.Request) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	b.m.RegisterPublic(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func (b *bench) report(s Site, query string) Report {
	b.t.Helper()
	return read[Report](b, b.as("admin", s.tenant, "GET", "/api/web-analytics/sites/"+s.ID+"/report?"+query, nil), 200)
}

func view(s SiteSecret, path string) Hit {
	return Hit{Site: s.Key, Kind: KindView, URL: "https://www.example.com" + path}
}

func (b *bench) count(sql string, args ...any) (n int) {
	b.t.Helper()
	if err := b.db.QueryRow(b.t.Context(), sql, args...).Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return
}

// TestFunnels counts the visits that go through several steps in order.
func TestFunnels(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, func(in *SiteInput) {
		in.Funnels = []Funnel{{"Order", []Goal{{"Shop", "page", "/shop*"}, {"Cart", "page", "/shop/cart"}, {"Paid", "event", "paid"}}}}
	})
	visit := func(ip string, steps ...string) {
		t.Helper()
		for _, x := range steps {
			h := view(s, x)
			if x == "paid" {
				h = Hit{Site: s.Key, Kind: KindEvent, URL: "https://www.example.com/", Name: x}
			}
			if got := b.hit(h, ip, chrome); got != 204 {
				t.Fatal(got)
			}
			b.now = b.now.Add(time.Minute)
		}
	}
	visit("198.51.100.1", "/", "/shop", "/about", "/shop/cart", "paid") // all three, with a detour
	visit("198.51.100.2", "/shop/cart", "paid")                         // the cart alone is only the first step
	visit("198.51.100.3", "paid", "/shop/cart", "/shop")                // the wrong way round
	visit("198.51.100.4", "/shop/cart", "/shop/cart")                   // the cart twice
	visit("198.51.100.5", "/")
	r := b.report(s.Site, "days=2")
	if len(r.Funnels) != 1 || len(r.Funnels[0].Steps) != 3 {
		t.Fatalf("%+v", r.Funnels)
	}
	var got []int64
	for _, x := range r.Funnels[0].Steps {
		got = append(got, x.Visits)
	}
	if x := r.Funnels[0].Steps; !slices.Equal(got, []int64{4, 2, 1}) || *x[0].Rate != 1 || x[0].Kept != nil || *x[2].Rate != 0.25 || *x[2].Kept != 0.5 {
		t.Fatalf("%v %+v", got, x)
	}
	// Filters narrow it, and a time without visits has no shares.
	if x := b.report(s.Site, "days=2&page=/about").Funnels[0].Steps; x[0].Visits != 1 || x[2].Visits != 1 {
		t.Fatalf("%+v", x)
	}
	if x := b.report(s.Site, "from=2020-01-01&to=2020-01-02").Funnels[0].Steps; x[0].Visits != 0 || x[0].Rate != nil || x[1].Kept != nil {
		t.Fatalf("%+v", x)
	}
}

func TestCollectAndReport(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, func(in *SiteInput) {
		in.Goals = []Goal{{"Signed up", "event", "signup"}, {"Read the docs", "page", "/docs*"}}
	})
	h := view(s, "/pricing?utm_source=news&email=ann@example.com")
	h.Referrer = "https://www.google.com/search?q=secret"
	send := func(h Hit, ip, agent string, want int, header ...string) {
		t.Helper()
		if got := b.hit(h, ip, agent, header...); got != want {
			t.Fatalf("%+v: %d, want %d", h, got, want)
		}
	}
	send(h, "198.51.100.1", chrome, 204)
	b.now = b.now.Add(2 * time.Minute)
	send(view(s, "/docs/start"), "198.51.100.1", chrome, 204)
	send(Hit{Site: s.Key, Kind: KindEvent, URL: "https://www.example.com/docs/start", Name: "signup"}, "198.51.100.1", chrome, 204)
	send(Hit{Site: s.Key, Kind: KindOutbound, URL: "https://www.example.com/", Name: "https://example.org/a?user=1"}, "198.51.100.1", chrome, 204)
	b.now = b.now.Add(3 * time.Minute)
	send(Hit{Site: s.Key, Kind: kindLeave, URL: "https://www.example.com/"}, "198.51.100.1", chrome, 204)
	send(view(s, "/"), "198.51.100.2", safari, 204)

	// What is not counted.
	send(view(s, "/"), "198.51.100.3", "Mozilla/5.0 (compatible; Googlebot/2.1)", 204)
	send(view(s, "/"), "198.51.100.4", chrome, 204, "DNT", "1")
	send(view(s, "/"), "198.51.100.4", chrome, 204, "Sec-GPC", "1")
	send(view(s, "/"), "198.51.100.4", chrome, 403, "Origin", "https://example.net")
	send(view(s, "/"), "198.51.100.4", chrome, 403, "Origin", "")
	send(Hit{Site: s.Key, Kind: KindView, URL: "https://example.net/"}, "198.51.100.4", chrome, 400)
	send(Hit{Site: s.Key, Kind: "other", URL: "https://example.com/"}, "198.51.100.4", chrome, 400)
	send(Hit{Site: strings.Repeat("0", 24), Kind: KindView, URL: "https://example.com/"}, "198.51.100.4", chrome, 403)
	send(Hit{Site: s.Key, Kind: KindEvent, URL: "https://example.com/", Name: strings.Repeat("x", 9000)}, "198.51.100.4", chrome, 413)

	r := b.report(s.Site, "days=7")
	if r.Totals.Visitors != 2 || r.Totals.Visits != 2 || r.Totals.Views != 3 || r.Totals.Events != 2 || *r.Totals.Bounce != 0.5 || *r.Totals.Seconds != 150 {
		t.Fatalf("totals %+v", r.Totals)
	}
	if len(r.Series) != 7 || r.Series[6].Views != 3 || r.Unit != "day" {
		t.Fatalf("series %s %+v", r.Unit, r.Series)
	}
	first := func(d string) Row {
		if len(r.Breakdowns[d]) == 0 {
			t.Fatal("no", d)
		}
		return r.Breakdowns[d][0]
	}
	if first("event").Value != "signup" || first("outbound").Value != "example.org/a" || first("referrer").Value != "google.com" || first("country").Value != "DE" {
		t.Fatalf("%+v", r.Breakdowns)
	}
	if !slices.ContainsFunc(r.Breakdowns["source"], func(x Row) bool { return x.Value == "news" }) {
		t.Fatalf("source %+v", r.Breakdowns["source"])
	}
	if r.Goals[0].Visits != 1 || *r.Goals[0].Rate != 0.5 || r.Goals[1].Visits != 1 {
		t.Fatalf("goals %+v", r.Goals)
	}
	if f := b.report(s.Site, "days=7&browser=Safari"); f.Totals.Visits != 1 || f.Breakdowns["page"][0].Value != "/" {
		t.Fatalf("filtered %+v", f)
	}
	if f := b.report(s.Site, "days=7&page=/docs/start"); f.Totals.Visits != 1 || f.Totals.Views != 2 {
		t.Fatalf("by page %+v", f.Totals)
	}
	live := read[Live](b, b.as("admin", tenant.Platform, "GET", "/api/web-analytics/sites/"+s.ID+"/live", nil), 200)
	if live.Visitors != 2 || live.Minutes[29] != 1 {
		t.Fatalf("live %+v", live)
	}

	// Nothing kept says who came.
	var kept string
	if err := b.db.QueryRow(t.Context(), `SELECT (SELECT string_agg(to_jsonb(v)::text,'') FROM web_analytics_visits v)||(SELECT string_agg(to_jsonb(e)::text,'') FROM web_analytics_events e)||(SELECT string_agg(to_jsonb(a)::text,'') FROM audit a)`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"198.51.100.", "Mozilla", "ann@", "ann%40", "q=secret", "user=1", s.Secret} {
		if strings.Contains(kept, secret) {
			t.Errorf("%q was kept", secret)
		}
	}
}

func TestVisitsAndSalts(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, nil)
	b.hit(view(s, "/"), "198.51.100.1", chrome)
	b.now = b.now.Add(31 * time.Minute)
	b.hit(view(s, "/"), "198.51.100.1", chrome)
	if r := b.report(s.Site, "days=1"); r.Totals.Visits != 2 || r.Totals.Visitors != 1 {
		t.Fatalf("%+v", r.Totals)
	}
	b.now = b.now.Add(24 * time.Hour)
	if err := b.m.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := b.count(`SELECT count(*) FROM web_analytics_salts`); n != 0 {
		t.Fatalf("%d salts outlived their day", n)
	}
	b.hit(view(s, "/"), "198.51.100.1", chrome)
	if n := b.count(`SELECT count(DISTINCT visitor) FROM web_analytics_visits`); n != 2 {
		t.Fatalf("a visitor can be followed from day to day: %d", n)
	}
	// Retention.
	b.now = b.now.AddDate(0, 24, 2)
	if err := b.m.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := b.count(`SELECT count(*) FROM web_analytics_events`) + b.count(`SELECT count(*) FROM web_analytics_visits`); n != 0 {
		t.Fatalf("%d rows past retention", n)
	}
}

func TestServerEvents(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, nil)
	send := func(secret, address string) int {
		body, _ := json.Marshal(ServerHit{Hit: view(s, "/"), Address: address, UserAgent: chrome})
		r := httptest.NewRequest("POST", "/hooks/web-analytics/events", bytes.NewReader(body))
		if secret != "" {
			r.Header.Set("Authorization", "Bearer "+secret)
		}
		return b.public(r).Code
	}
	if a, c, d, e := send(s.Secret, "198.51.100.9"), send("", "198.51.100.9"), send(s.Key, "198.51.100.9"), send(s.Secret, "x"); a != 204 || c != 401 || d != 401 || e != 400 {
		t.Fatal(a, c, d, e)
	}
	fresh := read[SiteSecret](b, b.as("admin", tenant.Platform, "POST", "/api/web-analytics/sites/"+s.ID+"/rotate", nil), 200)
	if send(s.Secret, "198.51.100.9") != 401 || send(fresh.Secret, "198.51.100.9") != 204 {
		t.Fatal("rotation")
	}
	if n := b.count(`SELECT count(*) FROM web_analytics_sites WHERE secret LIKE '%'||$1||'%'`, fresh.Secret); n != 0 {
		t.Fatal("the secret is stored in the clear")
	}
}

func TestAccessAndTenants(t *testing.T) {
	b := newBench(t)
	ours, theirs := b.site(tenant.Platform, nil), b.site(7, nil)
	b.hit(view(theirs, "/theirs"), "198.51.100.1", chrome)
	if n := b.count(`SELECT count(*) FROM web_analytics_events WHERE tenant_id=7`); n != 1 {
		t.Fatal("the event is not the tenant's")
	}
	base := "/api/web-analytics/sites/"
	calls := [][2]string{{"GET", "/report"}, {"GET", "/breakdown?dimension=page"}, {"GET", "/live"}, {"GET", "/export"}, {"POST", "/import"}, {"GET", "/shares"}, {"POST", "/shares"}, {"DELETE", "/shares/x"},
		{"GET", "/views"}, {"POST", "/views"}, {"DELETE", "/views/x"}, {"POST", "/rotate"}, {"PUT", ""}, {"DELETE", ""}}
	for _, c := range calls {
		for _, x := range []struct {
			id   tenant.ID
			site string
		}{{tenant.Platform, theirs.ID}, {7, ours.ID}, {8, theirs.ID}} {
			if w := b.as("admin", x.id, c[0], base+x.site+c[1], SiteInput{}); w.Code != 404 {
				t.Errorf("tenant %d reached %s %s: %d", x.id, c[0], c[1], w.Code)
			}
		}
	}
	if l := read[SiteList](b, b.as("viewer", 7, "GET", "/api/web-analytics/sites", nil), 200); len(l.Sites) != 1 || l.Sites[0].ID != theirs.ID || l.Manage || !l.Tenant {
		t.Fatalf("%+v", l)
	}
	// A member may read, not change.
	for _, c := range calls {
		want := 403
		if c[0] == "GET" && c[1] != "/shares" {
			want = 200
		}
		if w := b.as("viewer", 7, c[0], base+theirs.ID+c[1], SiteInput{}); w.Code != want {
			t.Errorf("member %s %s: %d, want %d", c[0], c[1], w.Code, want)
		}
	}
	if w := b.as("viewer", 7, "POST", "/api/web-analytics/sites", SiteInput{}); w.Code != 403 {
		t.Error("a member added a site")
	}
	b.m.HoldsRight = func(_ *http.Request, right string) bool { return right == ManageRight }
	b.site(7, nil)
	for _, change := range []func(*SiteInput){func(in *SiteInput) { in.LogServer = logServer }, func(in *SiteInput) { in.Report = "weekly" }} {
		in := SiteInput{SiteSettings: SiteSettings{Name: "x", Domains: []string{"example.com"}}}
		change(&in)
		if w := b.as("operator", 7, "POST", "/api/web-analytics/sites", in); w.Code != 400 {
			t.Error("a tenant reached the platform's servers or Alerters", w.Code)
		}
	}
	// A suspended tenant collects nothing, and a quota ends the month.
	b.m.TenantOpen = func(context.Context, tenant.ID) bool { return false }
	if c := b.hit(view(theirs, "/"), "198.51.100.1", chrome); c != 403 {
		t.Error("suspended", c)
	}
	b.m.TenantOpen = func(context.Context, tenant.ID) bool { return true }
	b.m.Limit = func(context.Context, tenant.ID) *int64 { n := int64(1); return &n }
	if c := b.hit(view(theirs, "/"), "198.51.100.1", chrome); c != 429 {
		t.Error("quota", c)
	}
	if n := b.count(`SELECT refused FROM web_analytics_usage WHERE site_id=$1`, theirs.ID); n != 1 {
		t.Error("refused", n)
	}
	if c := b.hit(view(ours, "/"), "198.51.100.1", chrome); c != 204 {
		t.Error("the platform has no quota", c)
	}
}

func TestSettings(t *testing.T) {
	b := newBench(t)
	for name, change := range map[string]func(*SiteInput){
		"no name":      func(in *SiteInput) { in.Name = " " },
		"no domain":    func(in *SiteInput) { in.Domains = nil },
		"a URL":        func(in *SiteInput) { in.Domains = []string{"https://example.com/"} },
		"zone":         func(in *SiteInput) { in.Timezone = "Mars/Base" },
		"months":       func(in *SiteInput) { in.KeepMonths = 61 },
		"a credential": func(in *SiteInput) { in.KeepQuery = []string{"reset_token"} },
		"funnel":       func(in *SiteInput) { in.Funnels = []Funnel{{"a", []Goal{{"a", "page", "/"}}}} },
		"funnel step":  func(in *SiteInput) { in.Funnels = []Funnel{{"a", []Goal{{"a", "page", "/"}, {"b", "other", "/"}}}} },
		"goal":         func(in *SiteInput) { in.Goals = []Goal{{"a", "other", "b"}} },
		"log path":     func(in *SiteInput) { in.LogServer, in.LogPath = logServer, "/etc/shadow" },
		"server":       func(in *SiteInput) { in.LogServer = "00000000-0000-0000-0000-0000000000ff" },
	} {
		in := SiteInput{SiteSettings: SiteSettings{Name: "x", Domains: []string{"example.com"}}}
		change(&in)
		if w := b.as("admin", tenant.Platform, "POST", "/api/web-analytics/sites", in); w.Code != 400 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	s := b.site(tenant.Platform, nil)
	if s.KeepMonths != 24 || s.Timezone != "UTC" {
		t.Fatalf("defaults %+v", s.Site)
	}
	in := SiteInput{s.SiteSettings, s.Revision}
	in.Name = "Renamed"
	path := "/api/web-analytics/sites/" + s.ID
	if got := read[Site](b, b.as("admin", tenant.Platform, "PUT", path, in), 200); got.Name != "Renamed" || got.Revision != s.Revision+1 {
		t.Fatalf("%+v", got)
	}
	if w := b.as("admin", tenant.Platform, "PUT", path, in); w.Code != 409 {
		t.Fatal("a stale change was saved", w.Code)
	}
	// The right to manage analytics is no right to read a server's log.
	b.m.HoldsRight = func(_ *http.Request, right string) bool { return right == ManageRight }
	logged := b.site(tenant.Platform, func(in *SiteInput) { in.LogServer = logServer })
	for name, change := range map[string]func(*SiteInput){
		"server": func(in *SiteInput) { in.LogServer = "00000000-0000-0000-0000-0000000000a2" },
		"path":   func(in *SiteInput) { in.LogPath = "/var/log/other.log" },
		"domain": func(in *SiteInput) { in.Domains = append(in.Domains, "example.org") },
	} {
		in := SiteInput{logged.SiteSettings, logged.Revision}
		in.Domains = slices.Clone(in.Domains)
		change(&in)
		if w := b.as("operator", tenant.Platform, "PUT", "/api/web-analytics/sites/"+logged.ID, in); w.Code != 403 {
			t.Errorf("an operator changed the log's %s: %d", name, w.Code)
		}
	}
	if w := b.as("operator", tenant.Platform, "PUT", "/api/web-analytics/sites/"+logged.ID, SiteInput{logged.SiteSettings, logged.Revision}); w.Code != 200 {
		t.Error("an operator could not save the rest", w.Code)
	}
	b.m.HoldsRight = nil
	v := read[View](b, b.as("admin", tenant.Platform, "POST", path+"/views", ViewInput{Name: "Phones", Query: "days=7&device=Phone&evil=1"}), 201)
	if v.Query != "days=7&device=Phone" {
		t.Fatalf("%+v", v)
	}
	if l := read[[]View](b, b.as("viewer", tenant.Platform, "GET", path+"/views", nil), 200); len(l) != 1 {
		t.Fatal(l)
	}
	read[any](b, b.as("admin", tenant.Platform, "DELETE", path+"/views/"+v.ID, nil), 200)
	read[any](b, b.as("admin", tenant.Platform, "DELETE", path, nil), 200)
	if n := b.count(`SELECT count(*) FROM audit WHERE action LIKE 'webanalytics.%'`); n < 5 {
		t.Fatal("audit", n)
	}
}

func TestShare(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, nil)
	b.hit(view(s, "/"), "198.51.100.1", chrome)
	n := read[NewShare](b, b.as("admin", tenant.Platform, "POST", "/api/web-analytics/sites/"+s.ID+"/shares", ShareInput{"Client", 7}), 201)
	token := strings.TrimPrefix(n.Path, "/analytics/")
	open := func(token string) *httptest.ResponseRecorder {
		return b.public(httptest.NewRequest("GET", "/hooks/web-analytics/shared/"+token, nil))
	}
	w := open(token)
	if r := read[Report](b, w, 200); r.Totals.Views != 1 || strings.Contains(w.Body.String(), s.Key) || strings.Contains(w.Body.String(), s.ID) {
		t.Fatalf("%s", w.Body)
	}
	if b.count(`SELECT count(*) FROM web_analytics_shares WHERE digest=$1`, token) != 0 {
		t.Fatal("the link is stored in the clear")
	}
	if open("x").Code != 404 {
		t.Fatal("an unknown link")
	}
	b.now = b.now.AddDate(0, 0, 8)
	if open(token).Code != 404 {
		t.Fatal("an expired link")
	}
}

func TestReports(t *testing.T) {
	b := newBench(t) // a Wednesday
	s := b.site(tenant.Platform, func(in *SiteInput) { in.Name, in.Report = "Shop *bold*", "weekly" })
	if _, err := b.db.Exec(t.Context(), `UPDATE web_analytics_sites SET created_at=$1`, b.now.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	b.hit(view(s, "/"), "198.51.100.1", chrome)
	step := func(want int) {
		t.Helper()
		if err := b.m.step(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(b.sent) != want {
			t.Fatalf("%d reports, want %d: %q", len(b.sent), want, b.sent)
		}
	}
	step(0) // the site is younger than the week that ended
	b.now = time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC)
	step(0) // Monday, before eight
	b.now = b.now.Add(2 * time.Hour)
	step(1)
	step(1)
	if !strings.Contains(b.sent[0], "had 1 visitors") || !strings.Contains(b.sent[0], "14 Dec 2026 to 20 Dec 2026") || strings.Contains(b.sent[0], "*") {
		t.Fatal(b.sent[0])
	}
}

func TestImportAndExport(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, nil)
	b.hit(view(s, "/=now"), "198.51.100.1", chrome)
	path := "/api/web-analytics/sites/" + s.ID
	got := read[Imported](b, b.as("admin", tenant.Platform, "POST", path+"/import", "Date,Unique Visitors,Sessions,Pageviews\n2026-12-10,\"1,000\",1100,2000\n20261211,5,6,7\n2026-12-16,9,9,9\nbad,1,1,1\n"), 200)
	if got.Rows != 2 || got.Skipped != 2 || got.Dimension != "total" {
		t.Fatalf("%+v", got)
	}
	read[Imported](b, b.as("admin", tenant.Platform, "POST", path+"/import", "date,page,visitors\n2026-12-10,/a?email=x@example.com,3\n2026-12-10,https://example.com/a,4\n"), 200)
	r := b.report(s.Site, "days=30")
	if r.Totals.Visitors != 1006 || r.Totals.Views != 2008 || !r.Imported || r.Breakdowns["page"][0] != (Row{"/a", 7, 0, 0}) {
		t.Fatalf("%+v %+v", r.Totals, r.Breakdowns["page"])
	}
	if f := b.report(s.Site, "days=30&device=Desktop"); f.Totals.Visitors != 1 || f.Imported {
		t.Fatal("imported numbers cannot be filtered")
	}
	if w := b.as("admin", tenant.Platform, "POST", path+"/import", "name,count\na,1\n"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := b.as("admin", tenant.Platform, "GET", path+"/export?days=30", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "start,visitors,visits,views\n") || !strings.Contains(w.Body.String(), "2026-12-10T00:00:00Z,1000,1100,2000") {
		t.Fatal(w.Body)
	}
	if cell("=1+1") != "'=1+1" || cell("/a") != "/a" {
		t.Fatal("formula")
	}
}

func TestAccessLog(t *testing.T) {
	b := newBench(t)
	s := b.site(tenant.Platform, func(in *SiteInput) { in.LogServer = logServer })
	var asked []agentprotocol.ProxyLogRequest
	answer := agentprotocol.ProxyLog{State: agentprotocol.ProxyOK, Cursor: "c1", Pages: []agentprotocol.ProxyPage{}}
	var fail error
	b.m.ProxyLog = func(_ context.Context, server string, in agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error) {
		asked = append(asked, in)
		return answer, fail
	}
	step := func() {
		t.Helper()
		if err := b.m.step(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	step()
	page := agentprotocol.ProxyPage{At: b.now.Add(-time.Minute), Client: "198.51.100.1", Host: "example.com", Path: "/a", UserAgent: chrome}
	signal, other := page, page
	signal.Signal, other.Host = true, "example.net"
	answer.Pages, answer.Cursor = []agentprotocol.ProxyPage{page, signal, other}, "c2"
	step()
	if len(asked) != 2 || asked[0].Cursor != "" || asked[1].Cursor != "c1" || !slices.Equal(asked[1].Hosts, []string{"example.com"}) {
		t.Fatalf("%+v", asked)
	}
	// The script of a site read from its log adds events, not views.
	b.hit(view(s, "/a"), "198.51.100.1", chrome)
	b.hit(Hit{Site: s.Key, Kind: KindEvent, URL: "https://example.com/a", Name: "signup"}, "198.51.100.1", chrome)
	if r := b.report(s.Site, "days=2"); r.Totals.Views != 1 || r.Totals.Visits != 1 || r.Totals.Events != 1 {
		t.Fatalf("%+v", r.Totals)
	}
	state := func() Site {
		return read[SiteList](b, b.as("admin", tenant.Platform, "GET", "/api/web-analytics/sites", nil), 200).Sites[0]
	}
	answer.Pages = nil
	step()
	if x := state(); x.LogState != "error" || !strings.Contains(x.LogMessage, "update it") {
		t.Fatalf("%+v", x)
	}
	fail = errors.New("offline")
	step()
	if x := state(); x.LogMessage != "offline" || b.count(`SELECT count(*) FROM web_analytics_logs WHERE cursor='c2'`) != 1 {
		t.Fatalf("%+v", x)
	}
}

func TestScriptAndLimits(t *testing.T) {
	b := newBench(t)
	w := b.public(httptest.NewRequest("GET", "/hooks/web-analytics/script.js", nil))
	if w.Code != 200 || w.Body.Len() > 3<<10 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Fatal(w.Code, w.Body.Len())
	}
	for _, no := range []string{"document.cookie", "localStorage", "sessionStorage", "indexedDB", "canvas", "eval("} {
		if strings.Contains(w.Body.String(), no) {
			t.Error("the script uses", no)
		}
	}
	r := httptest.NewRequest("OPTIONS", "/hooks/web-analytics/collect", nil)
	if w = b.public(r); w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal(w.Header())
	}
	s := b.site(tenant.Platform, nil)
	last := 0
	for range perAddress + 1 {
		last = b.hit(view(s, "/"), "198.51.100.1", chrome)
	}
	if last != 429 {
		t.Fatal(last)
	}
	b.now = b.now.Add(2 * time.Minute)
	if err := b.m.step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b.m.rate.Remembered() != 0 {
		t.Fatal("addresses stay in memory")
	}
}

// slow is a body that arrives only when it is let go.
type slow struct {
	started, let chan struct{}
	once         sync.Once
	rest         io.Reader
}

func (s *slow) Read(p []byte) (int, error) {
	s.once.Do(func() { s.started <- struct{}{}; <-s.let })
	return s.rest.Read(p)
}

func TestConcurrentEvents(t *testing.T) {
	b := newBench(t)
	b.m.Limits.Default = Limits{Concurrent: 4, ConcurrentSite: 1, ImportRows: 1000}
	s, o := b.site(5, nil), b.site(6, nil)
	l := b.m.Limits.Get(t.Context())
	leave, ok := b.m.taking.Enter(l.belongs(s.Site)...)
	if !ok {
		t.Fatal("busy")
	}
	if got := b.hit(view(s, "/"), "198.51.100.1", chrome); got != 429 {
		t.Error("no limit for a site", got)
	}
	if got := b.hit(view(o, "/"), "198.51.100.1", chrome); got != 204 {
		t.Error("another site is locked out", got)
	}
	leave()
	leave, _ = b.m.taking.Enter(l.arrived("198.51.100.1")...)
	if got := b.hit(view(s, "/"), "198.51.100.1", chrome); got != 429 {
		t.Error("no limit for an address", got)
	}
	if got := b.hit(view(s, "/"), "198.51.100.2", chrome); got != 204 {
		t.Error("another address is locked out", got)
	}
	leave()
	// Who sends slowly holds no place.
	body := &slow{started: make(chan struct{}, 1), let: make(chan struct{}), rest: strings.NewReader("{}")}
	done := make(chan struct{})
	go func() {
		r := httptest.NewRequest("POST", "/hooks/web-analytics/collect", body)
		r.RemoteAddr = "198.51.100.1:4000"
		b.public(r)
		close(done)
	}()
	<-body.started
	if got := b.hit(view(s, "/"), "198.51.100.1", chrome); got != 204 {
		t.Error("a slow sender holds a place", got)
	}
	close(body.let)
	<-done
}

func TestImportStorage(t *testing.T) {
	b := newBench(t)
	most := int64(3)
	b.m.ImportLimit = func(_ context.Context, id tenant.ID) *int64 {
		if id == 5 {
			return &most
		}
		return nil
	}
	s, second, o := b.site(5, nil), b.site(5, nil), b.site(6, nil)
	send := func(x SiteSecret, days string, want int) string {
		t.Helper()
		owner := tenant.ID(5)
		if x.ID == o.ID {
			owner = 6
		}
		w := b.as("admin", owner, "POST", "/api/web-analytics/sites/"+x.ID+"/import", "date,visitors\n"+days)
		if w.Code != want {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	two := "2025-01-01,1\n2025-01-02,1\n"
	send(s, two, 200)
	if got := send(second, two, 409); !strings.Contains(got, "2 already") {
		t.Error(got)
	}
	send(s, two, 200) // the same days again
	send(second, "2025-01-01,1\n", 200)
	send(o, two+"2025-01-03,1\n2025-01-04,1\n", 200)
	if l := read[SiteList](b, b.as("viewer", 5, "GET", "/api/web-analytics/sites", nil), 200); l.Imported != 3 || l.ImportRows != 3 {
		t.Fatalf("%+v", l)
	}
	if l := read[SiteList](b, b.as("viewer", 6, "GET", "/api/web-analytics/sites", nil), 200); l.Imported != 4 || l.ImportRows != defaultLimits().ImportRows {
		t.Fatalf("%+v", l)
	}
	// One tenant imports a file at a time, and others do not wait for it.
	leave, _ := b.m.files.Enter(intake.Seat{Key: "5", Most: 1})
	defer leave()
	send(o, two, 200)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := b.m.files.Wait(ctx, intake.Seat{Key: "", Most: 3}, intake.Seat{Key: "5", Most: 1}); err == nil {
		t.Error("two files at once")
	}
}

func TestSecretParameters(t *testing.T) {
	b := newBench(t)
	s := read[intake.Saved[Limits]](b, b.as("admin", tenant.Platform, "GET", "/api/web-analytics/settings", nil), 200)
	for _, w := range []string{"token", "code", "key", "password", "signature"} {
		if !slices.Contains(s.Limits.SecretParameters, w) {
			t.Error(w, "is not there from the start")
		}
	}
	s.Limits.SecretParameters = []string{"</script>"}
	read[any](b, b.as("admin", tenant.Platform, "PUT", "/api/web-analytics/settings", s), 400)
	s.Limits.SecretParameters = []string{" Invite ", "token", "token"}
	read[any](b, b.as("operator", tenant.Platform, "PUT", "/api/web-analytics/settings", s), 403)
	read[any](b, b.as("admin", 5, "PUT", "/api/web-analytics/settings", s), 403)
	read[any](b, b.as("admin", tenant.Platform, "PUT", "/api/web-analytics/settings", s), 200)
	js := b.public(httptest.NewRequest("GET", "/hooks/web-analytics/script.js", nil)).Body.String()
	if !strings.Contains(js, `secret = ["invite","token"]`) || strings.Contains(js, "location.href") || strings.Contains(js, "SECRET_PARAMETERS") {
		t.Fatal(js)
	}
}

func TestAdGoals(t *testing.T) {
	b := newBench(t)
	got := []AdGoal{}
	b.m.AdGoal = func(_ context.Context, g AdGoal) error { got = append(got, g); return nil }
	link := "https://www.example.com/?gclid=Cj0KCQabcdefgh&ad_id=9000001"
	for i, keep := range []bool{false, true} {
		s := b.site(tenant.Platform, func(in *SiteInput) {
			in.Domains, in.AdClicks = []string{"example.com"}, keep
			in.Goals = []Goal{{"Signed up", "event", "signup"}}
		})
		if s.AdClicks != keep {
			t.Fatal("not kept")
		}
		address := []string{"203.0.113.7", "203.0.113.8"}[i]
		const agent = "Mozilla/5.0 (X11; Linux x86_64) Chrome/140.0"
		b.hit(Hit{Site: s.Key, Kind: KindView, URL: link}, address, agent)
		b.hit(Hit{Site: s.Key, Kind: KindEvent, URL: "https://www.example.com/join", Name: "signup"}, address, agent)
		if n := b.count(`SELECT count(*) FROM web_analytics_visits WHERE site_id=$1 AND click_id<>''`, s.ID); n != i {
			t.Fatalf("%d visits keep a click", n)
		}
	}
	if len(got) != 1 || got[0].ClickID != "Cj0KCQabcdefgh" || got[0].Ad != "9000001" || got[0].Goal != "Signed up" {
		t.Fatalf("%+v", got)
	}
}
