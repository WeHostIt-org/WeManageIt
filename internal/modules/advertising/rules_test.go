package advertising

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

func TestRules(t *testing.T) {
	d := newDesk(t)
	ctx := tenant.With(context.Background(), tenant.Platform)
	account := d.ids[Meta]
	c := d.net.of(Meta, "campaign", "")[0]
	currency := ""
	for _, a := range read[[]Account](d.bench, d.as("ada", "GET", "/api/advertising/accounts", nil), 200) {
		if a.ID == account {
			currency = a.Currency
		}
	}
	d.clear()
	d.sql(`UPDATE advertising_accounts SET read_at=$1`, d.m.now())
	d.sql(`UPDATE advertising_campaigns SET state='paused'`)
	d.sql(`INSERT INTO advertising_campaigns(account_id,external_id,name,state,budget,budget_kind,seen_at) VALUES($1,$2,'Works','running',100000000,'daily',$3) ON CONFLICT(account_id,external_id) DO UPDATE SET name='Works',state='running',budget=100000000,budget_kind='daily'`, account, c.id, d.m.now())
	d.ran(account, "9000001", "Good", 0, Figures{Spend: 50e6, Impressions: 1000, Clicks: 100, Results: 10, Leads: 10})
	d.ran(account, "9000002", "Bad", 0, Figures{Spend: 61e6, Impressions: 1000, Clicks: 100})
	d.sql(`UPDATE advertising_ads SET campaign=$1,link='https://shop.example.com/a',headline='Old',body='Text' WHERE account_id=$2`, c.id, account)

	bad := func(r Rule, code int) {
		t.Helper()
		if res := d.as("ada", "POST", "/api/advertising/rules", r); res.Code != code {
			t.Fatalf("%d %s", res.Code, res.Body)
		}
	}
	stop := Rule{Name: "Stop What Doesn't", State: "dry", Currency: currency, Then: "pause", Conditions: []Condition{{"spend", "above", 60e6, 3}, {"leads", "below", 1, 3}}}
	bad(Rule{Name: "x", Then: "pause"}, 400)
	bad(Rule{Name: "x", Then: "budget", Percent: 80, Level: "campaign", Most: 1, Currency: currency, Conditions: stop.Conditions}, 400)
	bad(Rule{Name: "x", Then: "budget", Percent: 10, Level: "campaign", Currency: currency, Conditions: stop.Conditions}, 400)
	if l := read[[]RuleHit](d.bench, d.as("ada", "POST", "/api/advertising/rules/try", stop), 200); len(l) != 1 || l[0].Name != "Bad" || l[0].State != "would" || !strings.Contains(l[0].Message, "Spend is") {
		t.Fatalf("%+v", l)
	}
	r := read[Rule](d.bench, d.as("ada", "POST", "/api/advertising/rules", stop), 200)
	step := func() {
		t.Helper()
		if err := d.m.stepRules(ctx); err != nil {
			t.Fatal(err)
		}
	}
	log := func(id string) []RuleHit {
		t.Helper()
		return read[[]RuleHit](d.bench, d.as("ada", "GET", "/api/advertising/rules/log?rule="+id, nil), 200)
	}
	step()
	step()
	if l := log(r.ID); len(l) != 1 || l[0].State != "would" || l[0].JobID != "" {
		t.Fatalf("a dry run did something: %+v", l)
	}
	r.State = "on"
	r = read[Rule](d.bench, d.as("ada", "PUT", "/api/advertising/rules/"+r.ID, r), 200)
	step()
	if l := log(r.ID); len(l) != 2 || l[0].State != "done" || d.job(l[0].JobID).Rule != "Stop What Doesn't" {
		t.Fatalf("%+v", l)
	}
	urgent := false
	if err := d.m.DB.QueryRow(ctx, `SELECT urgent FROM advertising_jobs WHERE id::text=$1`, log(r.ID)[0].JobID).Scan(&urgent); err != nil || !urgent {
		t.Fatalf("a pause waits its turn: %v", err)
	}

	// Raising goes to the most and no further, and follows approvals.
	raise := read[Rule](d.bench, d.as("ada", "POST", "/api/advertising/rules", Rule{Name: "Raise", State: "on", Level: "campaign", Currency: currency, Then: "budget", Percent: 50, Most: 140e6, Conditions: []Condition{{"costPerLead", "below", 20e6, 3}}}), 200)
	step()
	l := log(raise.ID)
	if len(l) != 1 || l[0].State != "done" || !strings.Contains(l[0].Message, "waits for approval") || d.job(l[0].JobID).State != "approval" {
		t.Fatalf("%+v", l)
	}
	row := read[RuleList](d.bench, d.as("ada", "GET", "/api/advertising/rules", nil), 200)
	if len(row.Rules) != 2 || row.Rules[0].Owner != "ada" || row.Rules[0].Last == nil || !row.Rules[0].MayEdit {
		t.Fatalf("%+v", row)
	}

	// Nothing happens on old numbers, nor once everything is stopped.
	d.sql(`DELETE FROM advertising_rule_hits`)
	d.sql(`UPDATE advertising_jobs SET state='cancelled'`)
	d.sql(`UPDATE advertising_accounts SET read_at=$1`, d.m.now().Add(-8*time.Hour))
	d.sql(`DELETE FROM advertising_marks`)
	step()
	if l = log(""); len(l) != 0 {
		t.Fatalf("%+v", l)
	}

	// A page that is down pauses its ads after five minutes.
	d.sql(`UPDATE advertising_accounts SET read_at=$1`, d.m.now())
	up := "down"
	d.m.Monitor = func(context.Context, string) string { return up }
	page := read[Rule](d.bench, d.as("ada", "POST", "/api/advertising/rules", Rule{Name: "Site Down", State: "on", When: "page", Again: true}), 200)
	d.sql(`UPDATE advertising_kept SET data=jsonb_set(data,'{state}','"off"') WHERE kind='rule' AND id::text<>$1`, page.ID)
	step()
	if l = log(page.ID); len(l) != 0 {
		t.Fatalf("too soon: %+v", l)
	}
	d.sql(`UPDATE advertising_marks SET at=at-interval '6 minutes' WHERE name LIKE 'down-%'`)
	step()
	if l = log(page.ID); len(l) != 2 || l[0].Action != "pause" || l[0].State != "done" {
		t.Fatalf("%+v", l)
	}
	d.sql(`UPDATE advertising_jobs SET state='done' WHERE state='queued'`)
	d.sql(`UPDATE advertising_ads SET state='paused'`)
	up = "up"
	step()
	step()
	l = log(page.ID)
	if len(l) != 4 || slices.ContainsFunc(l, func(h RuleHit) bool { return h.State != "undone" }) {
		t.Fatalf("%+v", l)
	}
}

func TestExperiments(t *testing.T) {
	d := newDesk(t)
	ctx := tenant.With(context.Background(), tenant.Platform)
	account := d.ids[Meta]
	d.clear()
	d.ran(account, "9000001", "Us and Them", 0, Figures{Spend: 100e6, Impressions: 10000, Clicks: 300, Results: 20})
	d.ran(account, "9000002", "Product", 0, Figures{Spend: 100e6, Impressions: 10000, Clicks: 300, Results: 18})
	in := Experiment{Name: "Layouts", AccountID: account, Sides: []Side{{"A", []string{"9000001"}}, {"B", []string{"9000002"}}}, Needed: 40, Pause: true}
	twice := in
	twice.Sides = []Side{{"A", []string{"9000001"}}, {"B", []string{"9000001"}}}
	if res := d.as("ada", "POST", "/api/advertising/experiments", twice); res.Code != 400 {
		t.Fatal(res.Code)
	}
	e := read[Experiment](d.bench, d.as("ada", "POST", "/api/advertising/experiments", in), 200)
	was := d.m.now
	at := func(days int) {
		t.Helper()
		now := was().AddDate(0, 0, days)
		d.m.now = func() time.Time { return now }
		d.sql(`UPDATE advertising_accounts SET read_at=$1`, now)
		if err := d.m.stepExperiments(ctx); err != nil {
			t.Fatal(err)
		}
	}
	now := func() ExperimentRow {
		t.Helper()
		return read[[]ExperimentRow](d.bench, d.as("ada", "GET", "/api/advertising/experiments", nil), 200)[0]
	}
	at(4)
	if x := now(); x.State != "running" || x.Percent != 45 || x.DaysLeft < 3 || x.Now[0].Value != 5e6 || x.Chance < 0.5 {
		t.Fatalf("%+v", x)
	}
	d.sql(`UPDATE advertising_ad_days SET results=CASE WHEN ad='9000001' THEN 110 ELSE 45 END`)
	at(5)
	if x := now(); x.State != "decided" || x.Winner != 0 || x.EndedAt == nil || !strings.HasPrefix(x.Result, "A is better") {
		t.Fatalf("%+v", x)
	}
	q := read[Queue](d.bench, d.as("ada", "GET", "/api/advertising/queue", nil), 200)
	if !slices.ContainsFunc(q.Jobs, func(j Job) bool { return j.Rule == "Experiment "+e.Name && j.Title == "Product" }) {
		t.Fatalf("the loser goes on: %+v", q.Jobs)
	}
	d.m.now = was
	d.sql(`UPDATE advertising_ad_days SET results=50`)
	d.sql(`DELETE FROM advertising_kept WHERE kind='experiment'`)
	read[Experiment](d.bench, d.as("ada", "POST", "/api/advertising/experiments", in), 200)
	at(15)
	if x := now(); x.State != "open" {
		t.Fatalf("%+v", x)
	}
}
