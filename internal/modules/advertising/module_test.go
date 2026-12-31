package advertising

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const (
	adaID   = "00000000-0000-0000-0000-0000000000a1"
	benID   = "00000000-0000-0000-0000-0000000000b1"
	groupID = "00000000-0000-0000-0000-0000000000c1"
)

type bench struct {
	t      *testing.T
	m      *Module
	db     *pgxpool.Pool
	now    time.Time
	net    *fakeNetworks
	rights map[string]string
	gone   map[string]bool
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
	schema := "advertising_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person',ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active';
 CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text); CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid,user_id uuid)`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'ada','x','admin'),($2,'ben','x','viewer')`, adaID, benID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO iam_groups(id,name) VALUES($1,'Buyers')`, groupID); err != nil {
		t.Fatal(err)
	}
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, db: db, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), rights: map[string]string{}, gone: map[string]bool{}}
	for range 2 { // the schema is repeatable
		if b.m, err = New(ctx, db, vault); err != nil {
			t.Fatal(err)
		}
	}
	b.m.now = func() time.Time { return b.now }
	b.m.HoldsRight = func(r *http.Request, right string) bool { return b.rights[platform.CurrentUser(r).ID] == right }
	b.m.UserHoldsRight = func(_ context.Context, id, right string) bool { return b.rights[id] == right }
	b.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		if b.gone[id] {
			return platform.User{}, false
		}
		return map[string]platform.User{adaID: {ID: adaID, Username: "ada", Role: "admin"}, benID: {ID: benID, Username: "ben", Role: "viewer"}}[id], true
	}
	b.m.PublicURL = func(context.Context) string { return "https://wmi.example.com/" }
	b.net = newFakeNetworks(t, func() time.Time { return b.now })
	b.net.use(b.m)
	return b
}

func (b *bench) as(who, method, path string, body any) *httptest.ResponseRecorder {
	b.t.Helper()
	var in bytes.Buffer
	if raw, ok := body.([]byte); ok {
		in.Write(raw)
	} else if body != nil {
		_ = json.NewEncoder(&in).Encode(body)
	}
	r := httptest.NewRequest(method, path, &in)
	u := platform.User{ID: benID, Username: "ben", Role: "viewer"}
	if who == "ada" {
		u = platform.User{ID: adaID, Username: "ada", Role: "admin"}
	}
	r = r.WithContext(tenant.With(platform.WithUser(r.Context(), u), tenant.Platform))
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

func (b *bench) appFor(network string) {
	b.t.Helper()
	in := NetworkInput{ClientID: network + "-client", ClientSecret: network + "-secret"}
	if network == Google {
		in.DeveloperToken = "developer-1"
	}
	read[NetworkList](b, b.as("ada", "PUT", "/api/advertising/networks/"+network, in), 200)
}

// back returns from the network to the callback.
func (b *bench) back(query string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", callbackPath+"?"+query, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	mux := http.NewServeMux()
	b.m.RegisterPublic(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func (b *bench) connect(network string) Connection {
	b.t.Helper()
	w := b.as("ada", "POST", "/api/advertising/networks/"+network+"/sign-in", nil)
	state := stateOf(b.t, read[SignInStart](b, w, 200).URL)
	param := "code"
	if network == TikTok {
		param = "auth_code"
	}
	res := b.back("state="+state+"&"+param+"="+network+"-code", w.Result().Cookies())
	if res.Code != 303 || !strings.HasPrefix(res.Header().Get("Location"), "/#Advertising%20connections?connected=") {
		b.t.Fatalf("callback answered %d %s: %s", res.Code, res.Header().Get("Location"), res.Body)
	}
	id := strings.TrimPrefix(res.Header().Get("Location"), "/#Advertising%20connections?connected=")
	return b.connection(id)
}

func (b *bench) connection(id string) Connection {
	b.t.Helper()
	list := read[ConnectionList](b, b.as("ada", "GET", "/api/advertising/connections", nil), 200).Connections
	i := slices.IndexFunc(list, func(c Connection) bool { return c.ID == id })
	if i < 0 {
		b.t.Fatalf("connection %s is not listed", id)
	}
	return list[i]
}

func (b *bench) useAccounts(c Connection, names ...string) []string {
	b.t.Helper()
	ids := []string{}
	for _, n := range names {
		i := slices.IndexFunc(c.Accounts, func(a Account) bool { return a.Name == n })
		if i < 0 {
			b.t.Fatalf("no account %s in %+v", n, c.Accounts)
		}
		ids = append(ids, c.Accounts[i].ID)
	}
	read[map[string]bool](b, b.as("ada", "PUT", "/api/advertising/connections/"+c.ID+"/accounts", AccountChoice{ids}), 200)
	return ids
}

func (b *bench) round() {
	b.t.Helper()
	if err := b.m.step(context.Background()); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) overview(who, query string) Overview {
	b.t.Helper()
	return read[Overview](b, b.as(who, "GET", "/api/advertising"+query, nil), 200)
}

// everything connects all three networks and reads one account of each.
func everything(t *testing.T) (*bench, map[string]Connection, map[string]string) {
	b := newBench(t)
	conns, ids := map[string]Connection{}, map[string]string{}
	for n, name := range map[string]string{Meta: "Shop EU", Google: "Search", TikTok: "Clips"} {
		b.appFor(n)
		conns[n] = b.connect(n)
		ids[n] = b.useAccounts(conns[n], name)[0]
	}
	b.round()
	return b, conns, ids
}

func TestFirstVisitSaysWhatIsMissing(t *testing.T) {
	b := newBench(t)
	o := b.overview("ada", "")
	if !o.Manage || o.Setup != (Setup{PublicURL: true}) || len(o.Accounts) != 0 || len(o.Spend) != 0 || len(o.Needs) != 0 {
		t.Fatalf("%+v", o)
	}
	if o = b.overview("ben", ""); o.Manage || o.Setup != (Setup{}) {
		t.Fatalf("someone who may not manage sees the setup: %+v", o)
	}
	if w := b.as("ada", "POST", "/api/advertising/networks/meta/sign-in", nil); w.Code != 409 {
		t.Fatalf("signing in without an app answered %d", w.Code)
	}
	b.appFor(Meta)
	b.m.PublicURL = func(context.Context) string { return "" }
	if w := b.as("ada", "POST", "/api/advertising/networks/meta/sign-in", nil); w.Code != 409 || !strings.Contains(w.Body.String(), "public address") {
		t.Fatalf("signing in without a public URL answered %d %s", w.Code, w.Body)
	}
}

func TestSecretsAreSealedAndNeverShown(t *testing.T) {
	b, _, _ := everything(t)
	for _, path := range []string{"/api/advertising/networks", "/api/advertising/connections", "/api/advertising/accounts", "/api/advertising"} {
		body := b.as("ada", "GET", path, nil).Body.String()
		for _, secret := range []string{"meta-secret", "google-secret", "tiktok-secret", "developer-1", "meta-long", "google-1", "google-refresh", "tiktok-token"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s shows %s", path, secret)
			}
		}
	}
	var stored string
	if err := b.db.QueryRow(t.Context(), `SELECT (SELECT string_agg(a::text,' ') FROM advertising_apps a)||(SELECT string_agg(c::text,' ') FROM advertising_connections c)`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"meta-secret", "developer-1", "meta-long", "google-refresh", "tiktok-token"} {
		if strings.Contains(stored, secret) {
			t.Errorf("%s is stored as it is", secret)
		}
	}
	for _, q := range b.net.queries {
		if strings.Contains(q, "meta-long") || strings.Contains(q, "google-refresh") || strings.Contains(q, "tiktok-token") {
			t.Errorf("a token is in an address: %s", q)
		}
	}
}

func TestAppIsSavedWithItsRevision(t *testing.T) {
	b := newBench(t)
	put := func(network string, in NetworkInput) *httptest.ResponseRecorder {
		return b.as("ada", "PUT", "/api/advertising/networks/"+network, in)
	}
	for name, in := range map[string]NetworkInput{"no ID": {ClientSecret: "x"}, "no secret": {ClientID: "1"}, "a space": {ClientID: "1 2", ClientSecret: "x"},
		"a developer token at Meta": {ClientID: "1", ClientSecret: "x", DeveloperToken: "y"}} {
		if w := put(Meta, in); w.Code != 400 {
			t.Errorf("%s answered %d", name, w.Code)
		}
	}
	if w := put(Google, NetworkInput{ClientID: "1", ClientSecret: "x"}); w.Code != 400 {
		t.Errorf("Google without a developer token answered %d", w.Code)
	}
	if w := put("myspace", NetworkInput{ClientID: "1", ClientSecret: "x"}); w.Code != 404 {
		t.Errorf("an unknown network answered %d", w.Code)
	}
	b.appFor(Meta)
	if w := put(Meta, NetworkInput{ClientID: "meta-client"}); w.Code != 409 {
		t.Errorf("an old revision answered %d", w.Code)
	}
	if w := put(Meta, NetworkInput{ClientID: "other", Revision: 1}); w.Code != 400 {
		t.Errorf("another app without its secret answered %d", w.Code)
	}
	c := b.connect(Meta)
	if w := b.as("ada", "DELETE", "/api/advertising/networks/meta", nil); w.Code != 409 {
		t.Errorf("removing an app in use answered %d", w.Code)
	}
	if w := put(Meta, NetworkInput{ClientID: "other", ClientSecret: "new", Revision: 1}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := b.connection(c.ID); got.State != "signin" {
		t.Errorf("a sign-in of the earlier app stays %s", got.State)
	}
}

func TestSignInIsBoundToItsBrowserPersonAndTime(t *testing.T) {
	b := newBench(t)
	b.appFor(Meta)
	start := func() (string, []*http.Cookie) {
		w := b.as("ada", "POST", "/api/advertising/networks/meta/sign-in", nil)
		return stateOf(t, read[SignInStart](b, w, 200).URL), w.Result().Cookies()
	}
	state, cookies := start()
	if c := cookies[0]; !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != callbackPath {
		t.Fatalf("cookie %+v", c)
	}
	if w := b.back("state="+state+"&code=meta-code", nil); w.Code != 400 {
		t.Errorf("another browser answered %d", w.Code)
	}
	if w := b.back("state="+state+"&code=meta-code", cookies); w.Code != 400 {
		t.Errorf("a used state answered %d", w.Code)
	}
	if w := b.back("state=forged&code=meta-code", cookies); w.Code != 400 {
		t.Errorf("a forged state answered %d", w.Code)
	}
	state, cookies = start()
	b.now = b.now.Add(11 * time.Minute)
	if w := b.back("state="+state+"&code=meta-code", cookies); w.Code != 400 {
		t.Errorf("a late return answered %d", w.Code)
	}
	state, cookies = start()
	b.gone[adaID] = true
	if w := b.back("state="+state+"&code=meta-code", cookies); w.Code != 403 {
		t.Errorf("someone no longer active answered %d", w.Code)
	}
	delete(b.gone, adaID)
	state, cookies = start()
	w := b.back("state="+state+"&error=access_denied&error_description="+url.QueryEscape("<b>No</b>"), cookies)
	if w.Code != 400 || strings.Contains(w.Body.String(), "<b>No") {
		t.Errorf("a refusal answered %d %s", w.Code, w.Body)
	}
	state, cookies = start()
	if w = b.back("state="+state+"&code=wrong", cookies); w.Code != 502 || strings.Contains(w.Body.String(), "meta-secret") {
		t.Errorf("a refused code answered %d %s", w.Code, w.Body)
	}
	if n := b.net.count("GET /meta/me"); n != 0 {
		t.Errorf("%d reads followed a refused sign-in", n)
	}
	if w := b.as("ben", "POST", "/api/advertising/networks/meta/sign-in", nil); w.Code != 403 {
		t.Errorf("someone who may not manage answered %d", w.Code)
	}
}

func TestEachNetworkListsItsAccounts(t *testing.T) {
	b := newBench(t)
	want := map[string][]string{
		Meta:   {"Shop EU EUR Europe/Berlin active ", "Shop Japan JPY Asia/Tokyo limited Meta has an unpaid bill for this account"},
		Google: {"Old USD America/Toronto closed Closed at Google", "Own EUR Europe/Berlin active ", "Search USD America/Toronto active "},
		TikTok: {"Clips USD America/New_York active "},
	}
	people := map[string]string{Meta: "Ada Buyer", Google: "buyer@example.com", TikTok: "Tik Buyer"}
	for n, list := range want {
		b.appFor(n)
		c := b.connect(n)
		got := []string{}
		for _, a := range c.Accounts {
			if a.Used {
				t.Errorf("%s is used before anyone chose it", a.Name)
			}
			got = append(got, strings.Join([]string{a.Name, a.Currency, a.Zone, a.Status, a.StatusNote}, " "))
		}
		slices.Sort(got)
		if !slices.Equal(got, list) || c.Person != people[n] {
			t.Errorf("%s as %s: %q", n, c.Person, got)
		}
		if ends := c.ExpiresAt != nil; ends != (n == Meta) {
			t.Errorf("%s ends: %v", n, c.ExpiresAt)
		}
	}
	// Signing in again renews the connection.
	first := read[ConnectionList](b, b.as("ada", "GET", "/api/advertising/connections", nil), 200)
	b.connect(Meta)
	if again := read[ConnectionList](b, b.as("ada", "GET", "/api/advertising/connections", nil), 200); len(again.Connections) != len(first.Connections) {
		t.Errorf("signing in again made %d connections of %d", len(again.Connections), len(first.Connections))
	}
}

func TestSpendIsReadAndCurrenciesStayApart(t *testing.T) {
	b, _, ids := everything(t)
	o := b.overview("ada", "")
	if o.Setup != (Setup{true, true, true, true, true}) || len(o.Needs) != 0 || len(o.Accounts) != 3 {
		t.Fatalf("%+v %+v", o.Setup, o.Needs)
	}
	if len(o.Spend) != 2 || o.Spend[0].Currency != "USD" || o.Spend[1].Currency != "EUR" {
		t.Fatalf("%+v", o.Spend)
	}
	usd, eur := o.Spend[0], o.Spend[1]
	if len(usd.Totals) != 2 || usd.Totals[0] != (NetworkSum{Google, 70_000_000, 70_000_000, 3500, 210, 10.5}) || usd.Totals[1] != (NetworkSum{TikTok, 73_500_000, 73_500_000, 6300, 63, 0}) {
		t.Errorf("%+v", usd.Totals)
	}
	if len(eur.Totals) != 1 || eur.Totals[0].Spend != 71_750_000 || eur.Totals[0].Results != 14 {
		t.Errorf("%+v", eur.Totals)
	}
	if len(usd.Days) != 7 || usd.Days[6] != (SpendDay{"2026-12-16", 0, 10_000_000, 10_500_000}) {
		t.Errorf("%+v", usd.Days)
	}
	list := read[CampaignList](b, b.as("ada", "GET", "/api/advertising/campaigns", nil), 200)
	got := map[string]CampaignRow{}
	for _, c := range list.Campaigns {
		got[c.Name] = c
	}
	if list.Total != 3 || len(got) != 3 {
		t.Fatalf("%+v", list)
	}
	if c := got["Spring Sale"]; c.State != "running" || *c.Budget != 50_000_000 || c.BudgetKind != "daily" || *c.CostPerResult != 5_125_000 {
		t.Errorf("%+v", c)
	}
	if c := got["Launch"]; *c.Budget != 120_500_000 || c.BudgetKind != "total" || c.CostPerResult != nil {
		t.Errorf("%+v", c)
	}
	all := read[CampaignList](b, b.as("ada", "GET", "/api/advertising/campaigns?state=all&account="+ids[Meta], nil), 200)
	if all.Total != 2 {
		t.Errorf("all campaigns of an account: %+v", all)
	}
	if found := read[CampaignList](b, b.as("ada", "GET", "/api/advertising/campaigns?state=all&q=AD+SET", nil), 200); found.Total != 1 || found.Campaigns[0].Budget != nil {
		t.Errorf("a search: %+v", found)
	}
	for _, q := range []string{"days=8", "limit=0", "network=x", "state=x", "offset=-1"} {
		if w := b.as("ada", "GET", "/api/advertising/campaigns?"+q, nil); w.Code != 400 {
			t.Errorf("%s answered %d", q, w.Code)
		}
	}
}

func TestReadingAgainReplacesRecentDaysOnly(t *testing.T) {
	b, _, _ := everything(t)
	reads := b.net.count("/insights")
	b.round()
	if b.net.count("/insights") != reads {
		t.Fatal("an account was read again before it was due")
	}
	b.net.spend = 20
	b.net.gone["12"] = true
	b.now = b.now.Add(time.Hour)
	b.round()
	eur := b.overview("ada", "").Spend[1]
	if eur.Days[3].Meta != 10_250_000 || eur.Days[4].Meta != 20_250_000 || eur.Days[6].Meta != 20_250_000 {
		t.Errorf("%+v", eur.Days)
	}
	removed := read[CampaignList](b, b.as("ada", "GET", "/api/advertising/campaigns?state=removed", nil), 200)
	if removed.Total != 1 || removed.Campaigns[0].Name != "By Ad Set" {
		t.Errorf("%+v", removed)
	}
	// Once a day the past 30 days are read again.
	b.now = b.now.Add(24 * time.Hour)
	b.round()
	if d := b.overview("ada", "?days=30").Spend[1].Days; d[0].Meta != 20_250_000 {
		t.Errorf("%+v", d[0])
	}
}

func TestOneNetworkFailingLeavesTheOthers(t *testing.T) {
	b, _, ids := everything(t)
	b.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/meta") {
			return false
		}
		w.WriteHeader(503)
		return true
	})
	b.now = b.now.Add(time.Hour)
	b.net.spend = 30
	b.round()
	o := b.overview("ada", "")
	if len(o.Needs) != 1 || o.Needs[0].Kind != "unread" || o.Needs[0].AccountID != ids[Meta] {
		t.Fatalf("%+v", o.Needs)
	}
	if o.Spend[0].Days[6].Google != 30_000_000 || o.Spend[1].Days[6].Meta != 10_250_000 {
		t.Errorf("%+v", o.Spend)
	}
	next := func() time.Duration {
		i := slices.IndexFunc(b.overview("ada", "").Accounts, func(a Account) bool { return a.ID == ids[Meta] })
		return b.overview("ada", "").Accounts[i].NextAt.Sub(b.now)
	}
	if next() != 5*time.Minute {
		t.Errorf("tries again in %s", next())
	}
	b.now = b.now.Add(5 * time.Minute)
	b.round()
	if next() != 10*time.Minute {
		t.Errorf("tries again in %s", next())
	}
	// A limit is waited out, for every account of the sign-in.
	b.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/meta") {
			return false
		}
		metaRefusal(w, 17, "User request limit reached")
		return true
	})
	b.now = b.now.Add(10 * time.Minute)
	b.round()
	if next() != time.Hour {
		t.Errorf("tries again in %s", next())
	}
	b.net.set(nil)
	b.now = b.now.Add(time.Hour)
	b.round()
	if o = b.overview("ada", ""); len(o.Needs) != 0 {
		t.Errorf("%+v", o.Needs)
	}
}

func TestSignInsThatEndAskForSomeone(t *testing.T) {
	b, conns, _ := everything(t)
	// Google renews by itself.
	b.now = b.now.Add(2 * time.Hour)
	b.round()
	if b.net.refreshes != 1 || b.connection(conns[Google].ID).State != "connected" {
		t.Fatalf("%d refreshes, %+v", b.net.refreshes, b.connection(conns[Google].ID))
	}
	// Meta's ends after 60 days; a week before, someone is asked.
	b.now = b.now.Add(54 * 24 * time.Hour)
	if o := b.overview("ada", ""); len(o.Needs) != 1 || o.Needs[0].Kind != "ending" {
		t.Errorf("%+v", o.Needs)
	}
	b.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/tiktok") {
			reply(w, 200, obj{"code": 40105, "message": "Access token is incorrect or has been revoked."})
			return true
		}
		return false
	})
	b.now = b.now.Add(7 * 24 * time.Hour)
	b.round()
	o := b.overview("ada", "")
	if len(o.Needs) != 2 || o.Needs[0].Kind != "signin" || o.Needs[0].Network != Meta || o.Needs[1].Network != TikTok {
		t.Fatalf("%+v", o.Needs)
	}
	reads := b.net.count("tiktok")
	b.now = b.now.Add(24 * time.Hour)
	b.round()
	if b.net.count("tiktok") != reads {
		t.Error("a connection without a sign-in is still used")
	}
	b.net.set(nil)
	b.connect(Meta)
	b.connect(TikTok)
	b.round()
	if o = b.overview("ada", ""); len(o.Needs) != 0 || o.Spend[1].Days[6].Meta == 0 {
		t.Errorf("%+v", o.Needs)
	}
}

func TestPeopleSeeOnlyTheirAccounts(t *testing.T) {
	b, _, ids := everything(t)
	if o := b.overview("ben", ""); len(o.Accounts) != 0 || len(o.Spend) != 0 {
		t.Fatalf("%+v", o)
	}
	for _, path := range []string{"/api/advertising/networks", "/api/advertising/connections"} {
		if w := b.as("ben", "GET", path, nil); w.Code != 403 {
			t.Errorf("%s answered %d", path, w.Code)
		}
	}
	access := "/api/advertising/accounts/" + ids[Google] + "/access"
	if w := b.as("ben", "GET", access, nil); w.Code != 404 {
		t.Errorf("an account of others answered %d", w.Code)
	}
	give := func(who string, code int, g ...Grant) {
		t.Helper()
		if w := b.as(who, "PUT", access, AccessInput{g}); w.Code != code {
			t.Fatalf("got %d, want %d: %s", w.Code, code, w.Body)
		}
	}
	give("ada", 400, Grant{Kind: "user", ID: benID, Level: "king"})
	give("ada", 400, Grant{Kind: "user", ID: platform.ID(), Level: "viewer"})
	give("ada", 400, Grant{Kind: "user", ID: benID, Level: "viewer"}, Grant{Kind: "user", ID: benID, Level: "admin"})
	give("ada", 200, Grant{Kind: "user", ID: benID, Level: "viewer"})
	o := b.overview("ben", "")
	if len(o.Accounts) != 1 || o.Accounts[0].Level != "viewer" || len(o.Spend) != 1 || o.Spend[0].Currency != "USD" || len(o.Spend[0].Totals) != 1 {
		t.Fatalf("%+v", o)
	}
	if list := read[CampaignList](b, b.as("ben", "GET", "/api/advertising/campaigns?account="+ids[Meta], nil), 200); list.Total != 0 {
		t.Errorf("campaigns of an account of others: %+v", list)
	}
	give("ben", 403, Grant{Kind: "user", ID: benID, Level: "admin"})
	// A group's level counts too, and the highest one wins.
	if _, err := b.db.Exec(t.Context(), `INSERT INTO iam_group_members VALUES($1,$2)`, groupID, benID); err != nil {
		t.Fatal(err)
	}
	give("ada", 200, Grant{Kind: "user", ID: benID, Level: "viewer"}, Grant{Kind: "group", ID: groupID, Level: "admin"})
	got := read[Access](b, b.as("ben", "GET", access, nil), 200)
	if len(got.Grants) != 2 || got.Grants[0].Name != "Buyers" {
		t.Errorf("%+v", got)
	}
	if people := read[[]Person](b, b.as("ben", "GET", "/api/advertising/accounts/"+ids[Google]+"/people?q=AD", nil), 200); len(people) != 1 || people[0].Name != "ada" {
		t.Errorf("%+v", people)
	}
	b.rights[benID] = ReadRight
	if o = b.overview("ben", ""); len(o.Accounts) != 3 || o.Manage {
		t.Errorf("the right to read shows %d accounts", len(o.Accounts))
	}
	b.rights[benID] = ManageRight
	if o = b.overview("ben", ""); !o.Manage {
		t.Error("the right to manage does not manage")
	}
}

func TestDisconnectForgetsTokensAndKeepsNumbers(t *testing.T) {
	b, conns, ids := everything(t)
	for _, n := range networkOrder {
		if d := read[Disconnected](b, b.as("ada", "POST", "/api/advertising/connections/"+conns[n].ID+"/disconnect", nil), 200); !d.Revoked {
			t.Errorf("%s was not asked to take access back", n)
		}
	}
	var kept int
	if err := b.db.QueryRow(t.Context(), `SELECT count(*) FROM advertising_connections WHERE access<>'' OR refresh<>''`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("%d tokens are kept, %v", kept, err)
	}
	o := b.overview("ada", "")
	if len(o.Accounts) != 3 || o.Spend[0].Totals[0].Spend == 0 || len(o.Needs) != 0 {
		t.Errorf("%+v", o)
	}
	if w := b.as("ada", "POST", "/api/advertising/accounts/"+ids[Meta]+"/sync", nil); w.Code != 409 {
		t.Errorf("reading without a sign-in answered %d", w.Code)
	}
	read[Disconnected](b, b.as("ada", "DELETE", "/api/advertising/connections/"+conns[Meta].ID, nil), 200)
	if o = b.overview("ada", ""); len(o.Accounts) != 2 || len(o.Spend) != 1 {
		t.Errorf("%+v", o)
	}
}

func TestReadNow(t *testing.T) {
	b, _, ids := everything(t)
	path := "/api/advertising/accounts/" + ids[Meta] + "/sync"
	if w := b.as("ada", "POST", path, nil); w.Code != 409 {
		t.Errorf("reading right after a reading answered %d", w.Code)
	}
	b.now = b.now.Add(2 * time.Minute)
	reads := b.net.count("/insights")
	if w := b.as("ada", "POST", path, nil); w.Code != 202 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	b.round()
	if b.net.count("/insights") <= reads {
		t.Error("the account was not read")
	}
}

func TestMoneyIsExact(t *testing.T) {
	for _, c := range []struct {
		in   string
		by   int64
		want int64
	}{{"12.34", 1_000_000, 12_340_000}, {"0.1", 1_000_000, 100_000}, {"5000", 10_000, 50_000_000}, {"", 1, 0}, {"1234567.891234", 1_000_000, 1_234_567_891_234}} {
		if got, err := micros(c.in, c.by); err != nil || got != c.want {
			t.Errorf("%q is %d, %v", c.in, got, err)
		}
	}
	for _, s := range []string{"1/3", "1e9", "x", "NaN", "99999999999999999999"} {
		if _, err := micros(s, 1_000_000); err == nil {
			t.Errorf("%q is an amount", s)
		}
	}
	if v, _ := metaBudget("5000", "JPY"); *v != 5_000_000_000 {
		t.Errorf("5000 yen is %d", *v)
	}
}
