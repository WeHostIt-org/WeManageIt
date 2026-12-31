package advertising

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform/tenant"
)

func (d *desk) sql(q string, args ...any) {
	d.t.Helper()
	if _, err := d.m.DB.Exec(context.Background(), q, args...); err != nil {
		d.t.Fatal(err)
	}
}

// ran puts an ad with one day's figures in an account.
func (d *desk) ran(account, id, name string, ago int, f Figures) {
	d.t.Helper()
	now := d.m.now()
	d.sql(`INSERT INTO advertising_ads(account_id,external_id,campaign,adset,name,state,seen_at,first_at) VALUES($1,$2,'c1','s1',$3,'running',$4,$4) ON CONFLICT DO NOTHING`, account, id, name, now)
	d.sql(`INSERT INTO advertising_ad_days(account_id,ad,day,spend,impressions,clicks,outbound,results,plays3,thruplays,leads,value) VALUES($1,$2,$3::date,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		account, id, day(now.UTC().AddDate(0, 0, -ago)), f.Spend, f.Impressions, f.Clicks, f.Outbound, f.Results, f.Plays3, f.Thru, f.Leads, f.Value)
}

func (d *desk) clear() {
	d.t.Helper()
	d.sql(`DELETE FROM advertising_ad_days`)
	d.sql(`DELETE FROM advertising_ads`)
}

func TestReport(t *testing.T) {
	d := newDesk(t)
	d.clear()
	d.ran(d.ids[Meta], "9000001", "Summer", 1, Figures{Spend: 30e6, Impressions: 10000, Clicks: 200, Outbound: 100, Results: 5, Plays3: 3000, Thru: 600, Leads: 4, Value: 90e6})
	d.ran(d.ids[Meta], "9000001", "Summer", 2, Figures{Spend: 10e6, Impressions: 10000, Clicks: 200, Outbound: 100, Results: 3, Plays3: 1000, Thru: 200})
	d.ran(d.ids[Meta], "9000002", "=cmd", 1, Figures{Spend: 5e6, Impressions: 1000, Clicks: 10})
	d.ran(d.ids[Google], "9000003", "Search", 1, Figures{Spend: 7e6, Impressions: 500, Clicks: 50, Results: 2})
	get := func(who, q string) Report {
		return read[Report](d.bench, d.as(who, "GET", "/api/advertising/report?"+q, nil), 200)
	}
	r := get("ada", "view=funnel&columns=spend,results,costPerResult,hookRate,holdRate,return,leads,resultRate,value")
	if r.Total != 3 || r.Rows[0].Name != "Summer" || r.Rows[0].Values["costPerResult"] != 5e6 || r.Rows[0].Values["hookRate"] != 0.2 || r.Rows[0].Values["holdRate"] != 0.2 || r.Rows[0].Values["return"] != 2.25 || r.Rows[0].Values["resultRate"] != 0.04 {
		t.Fatalf("%+v", r.Rows)
	}
	google := r.Rows[slices.IndexFunc(r.Rows, func(x ReportRow) bool { return x.Network == Google })]
	if google.Values["leads"] != nil || google.Values["hookRate"] != nil || google.Values["costPerResult"] != 3.5e6 {
		t.Fatalf("what Google does not say shows: %+v", google.Values)
	}
	if r = get("ada", "by=day&account="+d.ids[Meta]+"&sort=day"); r.Total != 3 || r.Rows[2].Values["spend"] != 10e6 {
		t.Fatalf("%+v", r.Rows)
	}
	if r = get("ada", "by=campaign&event=leads&account="+d.ids[Meta]); r.Total != 1 || r.Rows[0].Values["results"] != 4.0 || r.Totals[0].Values["spend"] != 45e6 {
		t.Fatalf("%+v", r)
	}
	if r = get("ada", "q=search"); r.Total != 1 {
		t.Fatalf("%+v", r)
	}
	currencies := map[string]bool{}
	for _, x := range get("ada", "").Totals {
		currencies[x.Currency] = true
	}
	if len(currencies) < 1 {
		t.Fatal("no totals")
	}
	d.as("ada", "GET", "/api/advertising/report?columns=nothing", nil)
	res := d.as("ada", "GET", "/api/advertising/report/export?columns=spend,clickRate", nil)
	b := res.Body.String()
	if !strings.Contains(b, "'=cmd") || !strings.Contains(b, "40.00,2.00") {
		t.Fatalf("%s", b)
	}
	if res = d.as("ada", "GET", "/api/advertising/report?by=nothing", nil); res.Code != 400 {
		t.Fatal(res.Code)
	}

	// A view is saved, and one that is sent needs the manage right.
	v := read[View](d.bench, d.as("ada", "POST", "/api/advertising/views", View{Name: "Weekly", Columns: []string{"spend", "results"}, Days: 7, Schedule: "weekly"}), 200)
	if l := read[ViewList](d.bench, d.as("ada", "GET", "/api/advertising/report/views", nil), 200); len(l.Views) != 7 || !l.Views[0].Ready || l.Views[6].ID != v.ID {
		t.Fatalf("%+v", l.Views)
	}
	sent := []alerts.Event{}
	d.m.Notify = func(_ context.Context, e alerts.Event) error { sent = append(sent, e); return nil }
	ctx := tenant.With(context.Background(), tenant.Platform)
	was := d.m.now
	at := time.Now().UTC().Truncate(24 * time.Hour)
	for at.Weekday() != time.Monday || !at.After(time.Now()) {
		at = at.AddDate(0, 0, 1)
	}
	d.m.now = func() time.Time { return at.AddDate(0, 0, 7).Add(9 * time.Hour) }
	for range 2 {
		if err := d.m.sendReports(ctx); err != nil {
			t.Fatal(err)
		}
	}
	d.m.now = was
	if len(sent) != 1 || sent[0].Type != alerts.AdvertisingReport {
		t.Fatalf("%+v", sent)
	}
}

func TestWearingOut(t *testing.T) {
	d := newDesk(t)
	d.clear()
	for ago := range 21 {
		clicks := int64(30)
		if ago < 7 {
			clicks = 10
		}
		d.ran(d.ids[Meta], "9000001", "Tired", ago, Figures{Spend: 1e6, Impressions: 1000, Clicks: clicks})
		d.ran(d.ids[Meta], "9000002", "Fresh", ago, Figures{Spend: 1e6, Impressions: 1000, Clicks: 30})
		d.ran(d.ids[Meta], "9000003", "Seen", ago, Figures{Spend: 1e6, Impressions: 1000, Clicks: 30})
	}
	d.sql(`UPDATE advertising_ads SET frequency=4.2 WHERE external_id='9000003'`)
	l := read[[]Worn](d.bench, d.as("ada", "GET", "/api/advertising/wearing", nil), 200)
	if len(l) != 2 || slices.ContainsFunc(l, func(w Worn) bool { return w.Name == "Fresh" || w.Why == "" }) {
		t.Fatalf("%+v", l)
	}
	ctx := tenant.With(context.Background(), tenant.Platform)
	d.told = nil
	for range 2 {
		if err := d.m.watchWear(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(d.told) != 2 {
		t.Fatalf("%v", d.told)
	}
}

func TestPatternsOfAds(t *testing.T) {
	d := newDesk(t)
	d.clear()
	for i := range 12 {
		a := d.upload("ada", "Ad", testPNG(20+i, 20))
		light, results := "soft", 0.0
		if i < 3 {
			light, results = "hard", 10
		}
		d.sql(`UPDATE advertising_assets SET details=jsonb_build_object('lighting',$2::text) WHERE id=$1`, a.ID, light)
		id := "90000" + string(rune('a'+i))
		d.ran(d.ids[Meta], id, "Ad", 10, Figures{Spend: 50e6, Impressions: 2000, Clicks: 100, Results: results})
		d.sql(`UPDATE advertising_ads SET asset_id=$2 WHERE external_id=$1`, id, a.ID)
	}
	d.ran(d.ids[Meta], "9999999", "Unknown", 10, Figures{Spend: 1e6, Impressions: 10})
	p := read[Patterns](d.bench, d.as("ada", "GET", "/api/advertising/patterns?days=28", nil), 200)
	if p.Eligible != 12 || p.Winners != 3 || p.Unlinked != 1 || !slices.ContainsFunc(p.Patterns, func(x Pattern) bool {
		return x.Strong && x.Traits[0] == Trait{"lighting", "hard"} && len(x.Assets) == 3
	}) {
		t.Fatalf("%+v", p)
	}
}

func TestResultsComeInAndGoBack(t *testing.T) {
	d := newDesk(t)
	d.clear()
	d.ran(d.ids[Meta], "9000001", "Summer", 1, Figures{Spend: 30e6, Impressions: 1000, Clicks: 20})
	s := read[Source](d.bench, d.as("ada", "POST", "/api/advertising/sources", Source{Name: "Shop", From: "webhook", Counts: "purchase", Currency: "USD", Consent: true,
		Targets: []Target{{AccountID: d.ids[Meta], ID: "41"}, {AccountID: d.ids[Google], ID: "77"}, {AccountID: d.ids[TikTok], ID: "PIXEL1"}}}), 200)
	first := read[HookAddress](d.bench, d.as("ada", "POST", "/api/advertising/sources/"+s.ID+"/address", nil), 200)
	h := read[HookAddress](d.bench, d.as("ada", "POST", "/api/advertising/sources/"+s.ID+"/address", nil), 200)
	mux := http.NewServeMux()
	d.m.RegisterPublic(mux)
	send := func(address, body string, code int) HookAnswer {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", address[strings.Index(address, "/hooks/"):], strings.NewReader(body)))
		if w.Code != code {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		var a HookAnswer
		_ = json.Unmarshal(w.Body.Bytes(), &a)
		return a
	}
	send(first.Address, `{"id":"1"}`, 404)
	send(h.Address, `{"kind":"lead"}`, 400)
	list := `[{"id":"o1","value":49.9,"adId":"9000001","fbclid":"IwAR0123456789","email":"x@example.com"},{"id":"o2","value":"10","gclid":"Cj0KCQabcdefgh"},{"id":"o3","kind":"customer","adId":9000001,"ttclid":"E.C.P.0123456789"},{"id":"o4","kind":"lead"},{"id":"o5","gclid":"no spaces allowed"}]`
	if a := send(h.Address, list, 200); a.Added != 4 || a.Refused != 1 {
		t.Fatalf("%+v", a)
	}
	if a := send(h.Address, list, 200); a.Added != 0 || a.Known != 4 {
		t.Fatalf("%+v", a)
	}
	bodies := map[string]string{}
	d.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		for _, p := range []string{"/meta/41/events", "/google/events:ingest", "/tiktok/event/track/"} {
			if r.URL.Path == p {
				b, _ := io.ReadAll(r.Body)
				bodies[p] = string(b)
				if strings.HasPrefix(p, "/google") {
					reply(w, 403, map[string]any{"error": map[string]any{"message": "no", "status": "PERMISSION_DENIED", "details": []any{map[string]any{"reason": "ACCESS_TOKEN_SCOPE_INSUFFICIENT"}}}})
				} else {
					reply(w, 200, map[string]any{"code": 0, "message": "OK", "data": map[string]any{}})
				}
				return true
			}
		}
		return false
	})
	if err := d.m.sendResults(tenant.AsPlatform(context.Background())); err != nil {
		t.Fatal(err)
	}
	out := read[[]Result](d.bench, d.as("ada", "GET", "/api/advertising/results", nil), 200)
	states := map[string]string{}
	for _, x := range out {
		states[x.Network+x.Kind] = x.State + " " + x.Message
	}
	// The click ID says TikTok, where no ad has that ID.
	if len(out) != 4 || states["metapurchase"] != "sent 41" || !strings.HasPrefix(states["googlepurchase"], "refused Sign in to Google Ads again") || !strings.HasPrefix(states["tiktokcustomer"], "sent") || !strings.HasPrefix(states["lead"], "kept") {
		t.Fatalf("%v", states)
	}
	if !strings.Contains(bodies["/meta/41/events"], "fb.1.") || strings.Contains(bodies["/meta/41/events"], "example.com") || !strings.Contains(bodies["/google/events:ingest"], `"adUserData":"CONSENT_GRANTED"`) || !strings.Contains(bodies["/tiktok/event/track/"], "PIXEL1") {
		t.Fatalf("%v", bodies)
	}
	send(h.Address, `{"id":"o9","kind":"customer","adId":"9000001"}`, 200)
	r := read[Report](d.bench, d.as("ada", "GET", "/api/advertising/report?columns=customers,costPerCustomer&account="+d.ids[Meta], nil), 200)
	if r.Rows[0].Values["customers"] != 1.0 || r.Rows[0].Values["costPerCustomer"] != 30e6 {
		t.Fatalf("%+v", r.Rows)
	}

	// A goal of a site counts through its own source.
	site := "0b4e8c1a-1111-4222-8333-444455556666"
	d.m.SiteGoals = func(context.Context, *http.Request) ([]SiteGoals, error) {
		return []SiteGoals{{ID: site, Name: "Shop", Goals: []string{"Signed Up"}, Clicks: true}}, nil
	}
	if res := d.as("ada", "POST", "/api/advertising/sources", Source{Name: "Site", From: "site", Site: site, Goal: "Nothing"}); res.Code != 400 {
		t.Fatal(res.Code)
	}
	read[Source](d.bench, d.as("ada", "POST", "/api/advertising/sources", Source{Name: "Site", From: "site", Site: site, Goal: "Signed Up", Counts: "customer"}), 200)
	ctx := tenant.With(context.Background(), tenant.Platform)
	for range 2 {
		if err := d.m.GoalReached(ctx, site, "visit-1", "Signed Up", "", "", "9000001", d.m.now(), d.m.now()); err != nil {
			t.Fatal(err)
		}
	}
	r = read[Report](d.bench, d.as("ada", "GET", "/api/advertising/report?columns=customers&account="+d.ids[Meta], nil), 200)
	if r.Rows[0].Values["customers"] != 2.0 {
		t.Fatalf("%+v", r.Rows)
	}
}
