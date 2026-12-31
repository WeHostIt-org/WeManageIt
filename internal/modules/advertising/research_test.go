package advertising

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

func TestResearch(t *testing.T) {
	d := newDesk(t)
	ad := func(id, page, company, body string) obj {
		return obj{"id": id, "page_id": page, "page_name": company, "ad_creative_bodies": []string{body}, "ad_creative_link_titles": []string{"Beans"}, "ad_delivery_start_time": "2026-01-02", "publisher_platforms": []string{"FACEBOOK"}, "ad_snapshot_url": "https://x/?access_token=secret"}
	}
	ads := []obj{ad("7000001", "55501", "Bean Co", "Fresh coffee"), ad("7000002", "55501", "Bean Co", "Fresh coffee"), ad("7000003", "55502", "Pod Co", "Coffee capsules"), ad("7000004", "55503", "Bad Co", "Coffee"), ad("7000005", "55504", "Tea Co", "Tea scam")}
	queries := []string{}
	d.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/meta/ads_archive" {
			return false
		}
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("after") == "" {
			reply(w, 200, obj{"data": ads[:2], "paging": obj{"next": "x", "cursors": obj{"after": "A"}}})
		} else {
			reply(w, 200, obj{"data": ads[2:]})
		}
		return true
	})
	search := func(s Search, code int) FoundList {
		t.Helper()
		return read[FoundList](d.bench, d.as("ada", "POST", "/api/advertising/research/search", s), code)
	}
	search(Search{Words: "coffee", Country: "US"}, 400)
	search(Search{Country: "DE"}, 400)
	read[Block](d.bench, d.as("ada", "POST", "/api/advertising/research/blocks", Block{What: "company", Value: "bad co"}), 200)
	read[Block](d.bench, d.as("ada", "POST", "/api/advertising/research/blocks", Block{What: "word", Value: "SCAM"}), 200)
	topic := read[Topic](d.bench, d.as("ada", "POST", "/api/advertising/research/topics", Topic{Name: "Coffee"}), 200)
	q := Search{Words: "coffee", Country: "de", Without: []string{"capsules"}, Topic: topic.ID, Repeat: "daily"}
	out := search(q, 200)
	if out.Total != 1 || out.New != 1 || out.Repeats != 1 || out.Blocked != 3 || out.Usage.Used != 2 || !out.Ads[0].New || out.Ads[0].Days < 100 || !strings.HasSuffix(out.Ads[0].Library, "?id=7000001") || strings.Contains(out.Ads[0].Library, "secret") {
		t.Fatalf("%+v", out)
	}
	if out = search(q, 200); out.New != 0 || out.Ads[0].Seen != 2 {
		t.Fatalf("%+v", out)
	}
	x := out.Ads[0]
	x = read[FoundAd](d.bench, d.as("ada", "PUT", "/api/advertising/research/ads/"+x.ID, FoundInput{Saved: true, Notes: "Nice", Topic: topic.ID}), 200)
	if x.SavedAt == nil || x.SavedBy != "ada" || x.Notes != "Nice" {
		t.Fatalf("%+v", x)
	}
	read[FoundAd](d.bench, d.as("ada", "POST", "/api/advertising/research/ads", FoundInput{Company: "Roast Co", Headline: "By hand", Address: "https://example.com/ad"}), 200)
	d.as("ada", "POST", "/api/advertising/research/ads", FoundInput{Company: "Roast Co", Headline: "x", Address: "javascript:alert(1)"})
	if l := read[FoundList](d.bench, d.as("ada", "GET", "/api/advertising/research/ads?saved=true&sort=saved", nil), 200); l.Total != 2 || l.Companies != 2 {
		t.Fatalf("%+v", l)
	}
	read[Company](d.bench, d.as("ada", "POST", "/api/advertising/research/followed", Company{Name: "Beans", Page: "https://www.facebook.com/ads/library/?view_all_page_id=55501", Topic: topic.ID}), 200)
	c := read[[]CompanyRow](d.bench, d.as("ada", "GET", "/api/advertising/research/companies", nil), 200)
	if len(c) != 2 || c[0].Name != "Beans" || c[0].Ads != 1 || c[0].Saved != 1 {
		t.Fatalf("%+v", c)
	}

	// A saved search repeats by itself and tells only what is new.
	s := read[Search](d.bench, d.as("ada", "POST", "/api/advertising/research/searches", q), 200)
	ctx, was := tenant.With(context.Background(), tenant.Platform), d.m.now
	d.told = nil
	for i, days := range []int{0, 0, 1} {
		d.m.now = func() time.Time { return was().AddDate(0, 0, days).Add(time.Minute) }
		if i == 2 {
			ads[0] = ad("7000009", "55509", "New Co", "Coffee now")
		}
		if err := d.m.repeatSearches(ctx); err != nil {
			t.Fatal(err)
		}
	}
	d.m.now = was
	if len(d.told) != 1 || !strings.HasPrefix(d.told[0], "1 New Ads for") {
		t.Fatalf("%v", d.told)
	}
	rows := read[[]SearchRow](d.bench, d.as("ada", "GET", "/api/advertising/research/schedule", nil), 200)
	if len(rows) != 1 || rows[0].ID != s.ID || rows[0].Last == nil || rows[0].NextAt == nil {
		t.Fatalf("%+v", rows)
	}
	if u := read[Research](d.bench, d.as("ada", "GET", "/api/advertising/research", nil), 200); !u.Ready || len(u.Runs) != 4 || len(u.Days) == 0 {
		t.Fatalf("%+v", u)
	}
	d.sql(`UPDATE advertising_searches SET calls=200,at=now()`)
	search(q, 409)
	if !strings.Contains(queries[0], "ad_reached_countries=%5B%22DE%22%5D") {
		t.Fatal(queries[0])
	}
}
