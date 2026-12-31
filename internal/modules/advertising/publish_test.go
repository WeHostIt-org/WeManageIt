package advertising

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// desk is a bench on which campaigns can be published: a landing page that
// answers, approvals and alerts that are only noted.
type desk struct {
	*bench
	ids   map[string]string
	link  string
	page  int
	asked []approvals.Request
	mu    sync.Mutex
	told  []string
}

func newDesk(t *testing.T) *desk {
	b, _, ids := everything(t)
	d := &desk{bench: b, ids: ids, page: 200}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(d.page) }))
	t.Cleanup(srv.Close)
	d.link = srv.URL + "/shoes"
	b.m.Pages = srv.Client()
	b.m.Approve = func(_ context.Context, r approvals.Request) (approvals.Approval, error) {
		d.asked = append(d.asked, r)
		return approvals.Approval{ID: platform.ID()}, nil
	}
	b.m.Notify = func(_ context.Context, e alerts.Event) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.told = append(d.told, e.Title)
		return nil
	}
	d.set(func(s *Settings) {
		s.Pace.GapSeconds = 0
		s.Limits = []Limit{{Currency: "EUR", Amount: 5000e6}, {Currency: "USD", Amount: 9000e6}}
	})
	return d
}

func (d *desk) set(change func(*Settings)) {
	d.t.Helper()
	s := read[Settings](d.bench, d.as("ada", "GET", "/api/advertising/settings", nil), 200)
	change(&s)
	read[Settings](d.bench, d.as("ada", "PUT", "/api/advertising/settings", s), 200)
}

func (d *desk) work() {
	d.t.Helper()
	if err := d.m.stepQueue(context.Background()); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) job(id string) Job {
	d.t.Helper()
	return read[Job](d.bench, d.as("ada", "GET", "/api/advertising/queue/"+id, nil), 200)
}

func (d *desk) approve(j Job) Job {
	d.t.Helper()
	d.m.ApprovalResolved(context.Background(), approvals.Approval{RunID: j.ID, State: "approved", Responder: "cleo"})
	return d.job(j.ID)
}

func (d *desk) draft(account string, change func(*Draft)) Draft {
	d.t.Helper()
	square, tall := d.upload("ada", "Square", testPNG(1080, 1080)), d.upload("ada", "Tall", testPNG(1080, 1920))
	x := Draft{AccountID: account, Name: "Running Shoes", Objective: "OUTCOME_SALES", BudgetAt: "campaign", Budget: 20e6, Page: Named{ID: "31", Name: "Shoe Page"}, Link: d.link, Button: "SHOP_NOW",
		Sets: []AdSet{{ID: "s1", Name: "Canada", Goal: "OFFSITE_CONVERSIONS", Pixel: Named{ID: "41"}, Event: "PURCHASE", Places: []Named{{ID: "CA", Kind: "country", Name: "Canada"}, {ID: "2421", Kind: "city", Name: "Toronto", Radius: 25}},
			Placements: []string{"facebook:feed", "instagram:reels"}, Broaden: true}},
		Pictures: []AdPicture{{ID: "p1", Asset: square.ID}, {ID: "p2", Asset: tall.ID}},
		Texts:    []AdText{{ID: "t1", Headline: "Run Faster", Text: "Light shoes for long days."}},
		Pairs:    []Pair{{Picture: "p1", Text: "t1"}, {Picture: "p2", Text: "t1"}}}
	if change != nil {
		change(&x)
	}
	return read[Draft](d.bench, d.as("ada", "POST", "/api/advertising/drafts", x), 200)
}

func (d *desk) check(x Draft) Preflight {
	d.t.Helper()
	return read[Preflight](d.bench, d.as("ada", "GET", "/api/advertising/drafts/"+x.ID+"/check", nil), 200)
}

func (p Preflight) errors() string {
	l := []string{}
	for _, c := range p.Checks {
		if c.State == "error" {
			l = append(l, c.Title)
		}
	}
	return strings.Join(l, "; ")
}

func (d *desk) publish(x Draft, code int) Job {
	d.t.Helper()
	return read[Job](d.bench, d.as("ada", "POST", "/api/advertising/drafts/"+x.ID+"/publish", PublishInput{x.Revision}), code)
}

func (d *desk) change(who string, c Change, code int) Job {
	d.t.Helper()
	return read[Job](d.bench, d.as(who, "POST", "/api/advertising/changes", c), code)
}

func TestMetaCampaignFromDraftToRunning(t *testing.T) {
	d := newDesk(t)
	x := d.draft(d.ids[Meta], nil)
	if !strings.Contains(x.Tracking, "campaign_id={{campaign.id}}") {
		t.Fatalf("no usual tracking: %q", x.Tracking)
	}
	p := d.check(x)
	if !p.Ready || len(p.Ads) != 2 || p.Daily != 20e6 || p.Approval == "" || p.Left == nil {
		t.Fatalf("%+v %s", p, p.errors())
	}
	j := d.publish(x, 200)
	d.publish(x, 409) // not twice
	d.work()
	if j = d.job(j.ID); j.State != "done" || j.Done != 6 {
		t.Fatalf("%+v", j)
	}
	campaigns, sets, ads := d.net.of(Meta, "campaign", ""), d.net.of(Meta, "set", ""), d.net.of(Meta, "ad", "")
	c, s, a := campaigns[len(campaigns)-1], sets[len(sets)-1], ads[len(ads)-1]
	for _, m := range []*item{c, s, a} {
		if m.status != "PAUSED" {
			t.Fatalf("made running: %+v", m)
		}
	}
	if c.name != "Running Shoes" || c.budget != "2000" || c.sent["bid_strategy"] != "LOWEST_COST_WITHOUT_CAP" || s.sent["daily_budget"] != nil {
		t.Fatalf("%+v %+v", c, s)
	}
	who := s.sent["targeting"].(map[string]any)
	if len(who["geo_locations"].(map[string]any)["cities"].([]any)) != 1 || who["targeting_automation"].(map[string]any)["advantage_audience"] != 1.0 || len(who["publisher_platforms"].([]any)) != 2 {
		t.Fatalf("%v", who)
	}
	made := a.sent["creative"].(map[string]any)
	if made["url_tags"] == nil || made["use_page_actor_override"] != true || made["object_story_spec"].(map[string]any)["link_data"].(map[string]any)["name"] != "Run Faster" {
		t.Fatalf("%v", made)
	}
	if got := read[Draft](d.bench, d.as("ada", "GET", "/api/advertising/drafts/"+x.ID, nil), 200); got.State != "published" {
		t.Fatalf("%+v", got)
	}
	// The ads are there at once, with their pictures.
	list := read[Rows[AdRow]](d.bench, d.as("ada", "GET", "/api/advertising/ads?state=paused&campaign="+c.id, nil), 200)
	if list.Total != 2 || list.Rows[0].AssetID == "" {
		t.Fatalf("%+v", list)
	}
	// A picture's ads are found by it, and these are tied to one already.
	of := list.Rows[0].AssetID
	list = read[Rows[AdRow]](d.bench, d.as("ada", "GET", "/api/advertising/ads?state=all&assets="+of, nil), 200)
	if list.Total == 0 || slices.ContainsFunc(list.Rows, func(r AdRow) bool { return r.AssetID != of }) {
		t.Fatalf("the ads of a picture: %+v", list)
	}
	list = read[Rows[AdRow]](d.bench, d.as("ada", "GET", "/api/advertising/ads?state=all&unlinked=true", nil), 200)
	if slices.ContainsFunc(list.Rows, func(r AdRow) bool { return r.AssetID != "" }) {
		t.Fatalf("ads without a picture: %+v", list)
	}

	// Starting asks someone else, and only then starts everything.
	if read[platformError](d.bench, d.as("ada", "POST", "/api/advertising/changes", Change{AccountID: d.ids[Meta], Level: "campaign", ID: c.id, Action: "start"}), 400); len(d.asked) != 0 {
		t.Fatal("asked without a reason")
	}
	go1 := Change{AccountID: d.ids[Meta], Level: "campaign", ID: c.id, Action: "start", Reason: "Ready"}
	j = d.change("ada", go1, 200)
	if j.State != "approval" || len(d.asked) != 1 || !d.asked[0].DisallowSelf || !strings.Contains(d.asked[0].Description, "20.00 EUR a day") {
		t.Fatalf("%+v %+v", j, d.asked)
	}
	d.change("ada", go1, 409)
	d.work()
	if c.status != "PAUSED" {
		t.Fatal("started without approval")
	}
	d.approve(j)
	d.work()
	if j = d.job(j.ID); j.State != "done" || j.ApprovedBy != "cleo" || c.status != "ACTIVE" || s.status != "ACTIVE" || a.status != "ACTIVE" {
		t.Fatalf("%+v %+v %+v %+v", j, c, s, a)
	}
	if j.Steps[len(j.Steps)-1].Level != "campaign" {
		t.Fatal("the campaign must start last")
	}
}

type platformError struct {
	Error string `json:"error"`
}

func TestNothingIsPublishedPastTheRules(t *testing.T) {
	d := newDesk(t)
	for _, c := range []struct {
		want   string
		change func(*Draft)
	}{
		{"Facebook Page", func(x *Draft) { x.Page = Named{} }},
		{"daily budget", func(x *Draft) { x.Budget = 0 }},
		{"would pass its monthly limit", func(x *Draft) { x.Budget = 900e6 }},
		{"pixel", func(x *Draft) { x.Sets[0].Pixel = Named{} }},
		{"both included and left out", func(x *Draft) { x.Sets[0].LeaveOut = []Named{{ID: "CA", Kind: "country"}} }},
		{"every age", func(x *Draft) {
			x.Special, x.SpecialCountries, x.Sets[0].AgeFrom = []string{"HOUSING"}, []string{"CA"}, 25
		}},
		{"in the past", func(x *Draft) { x.Start = "2020-01-01T10:00" }},
		{"not a placement", func(x *Draft) { x.Sets[0].Placements = []string{"instagram:explore"} }},
		{"Tick which", func(x *Draft) { x.Pairs = nil }},
	} {
		x := d.draft(d.ids[Meta], c.change)
		if p := d.check(x); p.Ready || !strings.Contains(p.errors(), c.want) {
			t.Errorf("%s: %s", c.want, p.errors())
		}
		d.publish(x, 409)
	}
	x := d.draft(d.ids[Meta], nil)
	d.page = 404
	if p := d.check(x); p.Ready || !strings.Contains(p.errors(), "404") {
		t.Fatal(p.errors())
	}
	d.page = 200
	d.set(func(s *Settings) { s.Limits = s.Limits[1:] })
	if p := d.check(x); p.Ready || !strings.Contains(p.errors(), "Set a monthly spending limit") {
		t.Fatal(p.errors())
	}
	if n := d.net.count("POST /meta/act_111"); n != 0 {
		t.Fatalf("%d requests were made", n)
	}
}

func TestUnansweredStepIsLookedForAndNotRepeated(t *testing.T) {
	d := newDesk(t)
	hung := false
	d.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/act_111/campaigns") && !hung {
			// Made, but the answer is lost.
			hung = true
			d.net.make(&item{network: Meta, level: "campaign", name: "Running Shoes", status: "PAUSED"})
			reply(w, 502, obj{})
			return true
		}
		return false
	})
	j := d.publish(d.draft(d.ids[Meta], nil), 200)
	d.work()
	if j = d.job(j.ID); j.State != "unsure" {
		t.Fatalf("%+v", j)
	}
	d.now = d.now.Add(3 * time.Minute)
	d.work()
	if j = d.job(j.ID); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	n := 0
	for _, c := range d.net.of(Meta, "campaign", "") {
		if c.name == "Running Shoes" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d campaigns were made", n)
	}

	// Two that fit are for a person to tell apart.
	hung = false
	j = d.publish(d.draft(d.ids[Meta], nil), 200)
	d.work()
	other := d.net.make(&item{network: Meta, level: "campaign", name: "Running Shoes", status: "PAUSED"})
	d.now = d.now.Add(3 * time.Minute)
	d.work()
	if j = d.job(j.ID); j.State != "unsure" {
		t.Fatalf("%+v", j)
	}
	found := read[[]Found](d.bench, d.as("ada", "GET", "/api/advertising/queue/"+j.ID+"/found", nil), 200)
	if len(found) < 2 {
		t.Fatalf("%+v", found)
	}
	d.as("ada", "POST", "/api/advertising/queue/"+j.ID+"/settle", Settlement{Found: "12345"})
	read[Job](d.bench, d.as("ada", "POST", "/api/advertising/queue/"+j.ID+"/settle", Settlement{Found: other}), 200)
	d.work()
	if j = d.job(j.ID); j.State != "done" {
		t.Fatalf("%+v", j)
	}
}

func TestFailedJobGoesOnWithTheCorrectedDraft(t *testing.T) {
	d := newDesk(t)
	d.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/act_111/adsets") {
			metaRefusal(w, 100, "The audience is too narrow")
			return true
		}
		return false
	})
	x := d.draft(d.ids[Meta], nil)
	j := d.publish(x, 200)
	d.work()
	if j = d.job(j.ID); j.State != "failed" || !strings.Contains(j.Message, "too narrow") || !slices.Contains(d.told, "Running Shoes Failed at Meta") {
		t.Fatalf("%+v %v", j, d.told)
	}
	d.net.set(nil)
	x = read[Draft](d.bench, d.as("ada", "GET", "/api/advertising/drafts/"+x.ID, nil), 200)
	x.Sets[0].Places = x.Sets[0].Places[:1]
	read[Draft](d.bench, d.as("ada", "PUT", "/api/advertising/drafts/"+x.ID, x), 200)
	read[Job](d.bench, d.as("ada", "POST", "/api/advertising/queue/"+j.ID+"/retry", nil), 200)
	d.work()
	if j = d.job(j.ID); j.State != "done" || len(d.net.of(Meta, "campaign", "")) != 3 {
		t.Fatalf("%+v", j)
	}
}

func TestBudgetsAndPausing(t *testing.T) {
	d := newDesk(t)
	acc := d.ids[Meta]
	spring := d.net.thing(Meta, "11")
	c := Change{AccountID: acc, Level: "campaign", ID: "11", Action: "budget", Budget: 80e6, Was: 50e6, Reason: "It works"}
	d.change("ada", c, 409) // more than half as much again
	c.Confirm = true
	if j := d.change("ada", c, 200); j.State != "approval" {
		t.Fatalf("%+v", j)
	} else {
		read[Job](d.bench, d.as("ada", "POST", "/api/advertising/queue/"+j.ID+"/cancel", nil), 200)
	}
	c.Budget = 55e6 // within what needs nobody
	j := d.change("ada", c, 200)
	d.work()
	if spring.budget != "5500" || d.job(j.ID).State != "done" {
		t.Fatalf("%+v %+v", spring, d.job(j.ID))
	}
	c.Was, c.Budget = 55e6, 60e6
	spring.budget = "7000" // someone changed it at Meta
	j = d.change("ada", c, 200)
	d.work()
	if j = d.job(j.ID); j.State != "failed" || !strings.Contains(j.Message, "Someone changed the budget") {
		t.Fatalf("%+v", j)
	}
	c.Budget, c.Was = 4900e6, 55e6
	if e := read[platformError](d.bench, d.as("ada", "POST", "/api/advertising/changes", c), 409); !strings.Contains(e.Error, "monthly limit") {
		t.Fatal(e)
	}

	// Pausing needs nobody, and goes through a paused queue.
	read[Brakes](d.bench, d.as("ada", "PUT", "/api/advertising/queue", QueueSwitch{true}), 200)
	lower := d.change("ada", Change{AccountID: acc, Level: "campaign", ID: "11", Action: "budget", Budget: 40e6, Reason: "Less"}, 200)
	d.change("ada", Change{AccountID: acc, Level: "campaign", ID: "11", Action: "pause", Reason: "Stock is out"}, 200)
	d.work()
	if spring.status != "PAUSED" || d.job(lower.ID).State != "queued" {
		t.Fatalf("%+v %+v", spring, d.job(lower.ID))
	}
}

func TestPauseAllAds(t *testing.T) {
	d := newDesk(t)
	d.as("ben", "PUT", "/api/advertising/stop", StopInput{true, "x"})
	if s, _ := d.m.IsStopped(context.Background()); s {
		t.Fatal("a viewer stopped everything")
	}
	x := d.draft(d.ids[Meta], nil)
	out := read[Stopped](d.bench, d.as("ada", "PUT", "/api/advertising/stop", StopInput{true, "Prices are wrong"}), 200)
	if out.Campaigns != 3 || !out.Brakes.Stopped {
		t.Fatalf("%+v", out)
	}
	d.work()
	for n, id := range map[string]string{Meta: "11", Google: "51", TikTok: "71"} {
		if s := d.net.thing(n, id).status; s != "PAUSED" && s != "DISABLE" {
			t.Errorf("%s still runs: %s", n, s)
		}
	}
	d.publish(x, 409)
	d.change("ada", Change{AccountID: d.ids[Meta], Level: "campaign", ID: "11", Action: "start", Reason: "Again"}, 409)
	read[Stopped](d.bench, d.as("ada", "PUT", "/api/advertising/stop", StopInput{false, "Fixed"}), 200)
	d.work()
	if d.net.thing(Meta, "11").status != "PAUSED" {
		t.Fatal("lifting it started a campaign")
	}
}

func TestGoogleSearchCampaign(t *testing.T) {
	d := newDesk(t)
	x := read[Draft](d.bench, d.as("ada", "POST", "/api/advertising/drafts", Draft{AccountID: d.ids[Google], Name: "It's Shoes", Objective: "SEARCH", Budget: 30e6, Link: d.link,
		Sets: []AdSet{{Name: "Shoes", Places: []Named{{ID: "2124", Name: "Canada"}}, Languages: []Named{{ID: "1000", Name: "English"}}}},
		Search: SearchPart{Keywords: []Keyword{{"running shoes", "phrase"}}, Negatives: []Keyword{{"free", "broad"}},
			Ads: []SearchAd{{Headlines: []string{"Running Shoes", "Light and Fast", "Free Returns"}, Descriptions: []string{"Shoes for long days.", "Order today."}, Path1: "shoes"}}}}), 200)
	if p := d.check(x); !p.Ready || len(p.Ads) != 1 {
		t.Fatalf("%+v", p.Checks)
	}
	j := d.publish(x, 200)
	d.work()
	if j = d.job(j.ID); j.State != "done" {
		t.Fatalf("%+v", j)
	}
	l := d.net.of(Google, "campaign", "")
	c := l[len(l)-1]
	if c.status != "PAUSED" || c.budget != "30000000" || len(c.sent["operations"].([]map[string]any)) != 8 {
		t.Fatalf("%+v", c)
	}
	d.approve(d.change("ada", Change{AccountID: d.ids[Google], Level: "campaign", ID: c.id, Action: "start", Reason: "Go"}, 200))
	d.change("ada", Change{AccountID: d.ids[Google], Level: "campaign", ID: "51", Action: "negatives", Keywords: []Keyword{{"cheap", "exact"}}, Reason: "Bad clicks"}, 200)
	d.work()
	if c.status != "ENABLED" || d.net.count("campaignCriteria:mutate") != 1 {
		t.Fatalf("%+v", c)
	}
	x.ID, x.Search.Ads[0].Headlines[0] = "", "This headline is far too long for Google"
	x = read[Draft](d.bench, d.as("ada", "POST", "/api/advertising/drafts", x), 200)
	if p := d.check(x); !strings.Contains(p.errors(), "longer than 30") {
		t.Fatal(p.errors())
	}
}

func TestTikTokCampaign(t *testing.T) {
	d := newDesk(t)
	video := d.upload("ada", "Clip", append([]byte("\x00\x00\x00\x18ftypmp42"), make([]byte, 5000)...))
	for _, objective := range []string{"WEB_CONVERSIONS", "TRAFFIC"} {
		x := d.draft(d.ids[TikTok], func(x *Draft) {
			x.Objective, x.Budget, x.Pictures, x.Pairs = objective, 60e6, []AdPicture{{ID: "p1", Asset: video.ID}}, x.Pairs[:1]
			x.Identity = Identity{ID: "abc", Kind: "TT_USER", Name: "Shoes"}
			x.Sets[0].Placements, x.Sets[0].Goal, x.Sets[0].Event, x.Sets[0].AgeTo = nil, "CONVERT", "SHOPPING", 34
			if objective == "TRAFFIC" {
				x.Sets[0].Goal = "CLICK"
			}
		})
		if p := d.check(x); !p.Ready {
			t.Fatal(p.errors())
		}
		j := d.publish(x, 200)
		d.work()
		if j = d.job(j.ID); j.State != "done" || j.Done != 5 {
			t.Fatalf("%+v", j)
		}
		sets, ads := d.net.of(TikTok, "set", ""), d.net.of(TikTok, "ad", "")
		s, a := sets[len(sets)-1], ads[len(ads)-1]
		if smart := objective != "TRAFFIC"; s.sent["smart"] != smart || a.sent["smart"] != smart || s.status != "DISABLE" || s.sent["request_id"] == nil && smart {
			t.Fatalf("%+v %+v", s, a)
		}
		d.approve(d.change("ada", Change{AccountID: d.ids[TikTok], Level: "campaign", ID: s.parent, Action: "start", Reason: "Go"}, 200))
		d.work()
		if s.status != "ENABLE" || a.status != "ENABLE" || d.net.thing(TikTok, s.parent).status != "ENABLE" {
			t.Fatalf("%+v %+v", s, a)
		}
	}
	if x := d.draft(d.ids[TikTok], nil); !strings.Contains(d.check(x).errors(), "not a video") {
		t.Fatal("a picture was accepted")
	}
}

func TestPlannedStart(t *testing.T) {
	d := newDesk(t)
	x := d.draft(d.ids[Meta], func(x *Draft) { x.Start, x.Launch = "2026-12-20T09:00", true })
	d.publish(x, 200)
	d.work()
	q := read[Queue](d.bench, d.as("ada", "GET", "/api/advertising/queue", nil), 200)
	i := slices.IndexFunc(q.Jobs, func(j Job) bool { return j.Kind == "change" })
	if i < 0 || q.Jobs[i].State != "approval" {
		t.Fatalf("%+v", q)
	}
	j := d.approve(q.Jobs[i])
	d.work()
	if j = d.job(j.ID); j.State != "queued" {
		t.Fatalf("started early: %+v", j)
	}
	d.now = time.Date(2026, 12, 20, 8, 1, 0, 0, time.UTC)
	d.work()
	if j = d.job(j.ID); j.State != "done" || len(j.Steps) != 4 {
		t.Fatalf("%+v", j)
	}
}

func TestLimitsWarnAndPause(t *testing.T) {
	d := newDesk(t)
	d.set(func(s *Settings) { s.Limits[0].Amount, s.StopAtLimit = 100e6, true })
	d.now = d.now.Add(2 * time.Hour)
	d.round()
	d.round()
	n := 0
	for _, s := range d.told {
		if strings.Contains(s, "Reached Its Monthly Limit") {
			n++
		}
	}
	d.work()
	if n != 1 || d.net.thing(Meta, "11").status != "PAUSED" || d.net.thing(Google, "51").status != "ENABLED" {
		t.Fatalf("%v %+v", d.told, d.net.thing(Meta, "11"))
	}
	l := read[LimitList](d.bench, d.as("ada", "GET", "/api/advertising/limits", nil), 200)
	if len(l.Limits) != 2 || l.Limits[0].Spent < 100e6 || l.Limits[0].PassesOn == "" {
		t.Fatalf("%+v", l)
	}
}

func TestPaceHoldsANetworkBack(t *testing.T) {
	d := newDesk(t)
	d.net.set(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/meta") {
			w.Header().Set("X-Business-Use-Case-Usage", `{"111":[{"type":"ads_management","call_count":91,"total_cputime":5,"total_time":5,"estimated_time_to_regain_access":20}]}`)
		}
		return false
	})
	read[[]Choice](d.bench, d.as("ada", "GET", "/api/advertising/accounts/"+d.ids[Meta]+"/choices/pages", nil), 200)
	read[platformError](d.bench, d.as("ada", "GET", "/api/advertising/accounts/"+d.ids[Meta]+"/choices/pages", nil), 502)
	q := read[Queue](d.bench, d.as("ada", "GET", "/api/advertising/queue", nil), 200)
	i := slices.IndexFunc(q.Use, func(u NetworkUse) bool { return u.Network == Meta })
	if i < 0 || q.Use[i].HeldUntil == nil || !strings.Contains(q.Use[i].Why, "91%") || q.Use[i].Reads == 0 {
		t.Fatalf("%+v", q.Use)
	}
	// Pausing still goes out.
	d.change("ada", Change{AccountID: d.ids[Meta], Level: "campaign", ID: "11", Action: "pause", Reason: "Stop"}, 200)
	d.work()
	if d.net.thing(Meta, "11").status != "PAUSED" {
		t.Fatal("a pause waited")
	}
}

func TestChoicesAndMatching(t *testing.T) {
	d := newDesk(t)
	for kind, want := range map[string]string{"pages": "Shoe Page", "pixels": "Shop Pixel", "places?q=Tor": "Toronto"} {
		l := read[[]Choice](d.bench, d.as("ada", "GET", "/api/advertising/accounts/"+d.ids[Meta]+"/choices/"+kind, nil), 200)
		if !slices.ContainsFunc(l, func(c Choice) bool { return c.Name == want }) {
			t.Errorf("%s: %+v", kind, l)
		}
	}
	x := d.draft(d.ids[Meta], nil)
	got := read[Draft](d.bench, d.as("ada", "POST", "/api/advertising/drafts/"+x.ID+"/match", Matching{Way: "even", Sets: 2}), 200)
	if len(got.Sets) != 2 || len(got.ads(nil)) != 2 || got.Pictures[0].Sets[0] == got.Pictures[1].Sets[0] {
		t.Fatalf("%+v", got)
	}
}
