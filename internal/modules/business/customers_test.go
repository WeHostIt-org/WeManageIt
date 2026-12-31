package business

import (
	"context"
	"net/http"
	"testing"

	"wemanageit/internal/platform/tenant"
)

const assetID = "00000000-0000-0000-0000-0000000000e1"

func (b *bench) company(name, kind string) Company {
	b.t.Helper()
	var c Company
	b.as("ada", "POST", "/companies", map[string]string{"name": name, "kind": kind}, 200, &c)
	return c
}

func TestTimeline(t *testing.T) {
	b := newBench(t)
	c, other := b.company("Tallpine", "customer"), b.company("Harbour", "customer")
	var k Contact
	b.as("ada", "POST", "/companies/"+c.ID+"/contacts", map[string]string{"name": "Drew"}, 200, &k)
	path := "/companies/" + c.ID + "/activities"
	b.as("ben", "GET", path, nil, 403, nil)
	b.rights[CustomersRead] = true
	b.as("ben", "POST", path, map[string]string{"body": "x"}, 403, nil)

	var call Activity
	b.as("ada", "POST", path, map[string]any{"kind": "call", "contactId": k.ID, "body": " Asked for a quote \n", "at": "2026-12-30T10:00:00Z"}, 200, &call)
	b.as("ada", "POST", path, map[string]any{"body": "A note"}, 200, nil)
	for _, wrong := range []map[string]any{{"body": " "}, {"body": "x", "kind": "fax"}, {"body": "x", "at": "2027-02-01T10:00:00Z"}} {
		b.as("ada", "POST", path, wrong, 400, nil)
	}
	b.as("ada", "POST", "/companies/"+other.ID+"/activities", map[string]any{"body": "x", "contactId": k.ID}, 400, nil)
	var list ActivityList
	b.as("ben", "GET", path+"?limit=1", nil, 200, &list)
	if list.Total != 2 || len(list.Activities) != 1 || list.Activities[0].Body != "A note" {
		t.Fatalf("newest first: %+v", list)
	}
	if call.Contact != "Drew" || call.Body != "Asked for a quote" || call.By != "ada" {
		t.Fatalf("call %+v", call)
	}
	// A change keeps the time unless it names one, and an old copy loses.
	var after Activity
	b.as("ada", "PUT", "/activities/"+call.ID, map[string]any{"kind": "meeting", "body": "Met", "revision": 1}, 200, &after)
	if !after.At.Equal(call.At) || after.Kind != "meeting" || after.ContactID != "" {
		t.Fatalf("after %+v", after)
	}
	b.as("ada", "PUT", "/activities/"+call.ID, map[string]any{"body": "Old", "revision": 1}, 409, nil)
	b.as("ada", "DELETE", "/activities/"+call.ID, nil, 200, nil)
	b.as("ada", "DELETE", "/activities/"+call.ID, nil, 404, nil)
	var leaked int
	if err := b.db.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action LIKE 'business.activity.%' AND to_jsonb(audit)::text LIKE '%quote%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("the audit trail holds what was said: %d %v", leaked, err)
	}
}

func TestLinks(t *testing.T) {
	b := newBench(t)
	c := b.company("Tallpine", "customer")
	visible := true
	b.m.Assets = func(_ *http.Request, ids []string) ([]Asset, error) {
		if !visible || len(ids) != 1 || ids[0] != assetID {
			return nil, nil
		}
		return []Asset{{ID: assetID, Kind: "server", Name: "tall-1"}}, nil
	}
	path := "/companies/" + c.ID + "/links"
	b.as("ada", "PUT", path+"/"+orgID, nil, 404, nil)
	b.as("ada", "PUT", path+"/nonsense", nil, 404, nil)
	for range 2 {
		b.as("ada", "PUT", path+"/"+assetID, nil, 200, nil)
	}
	var l Links
	b.as("ada", "GET", path, nil, 200, &l)
	if len(l.Assets) != 1 || l.Hidden != 0 {
		t.Fatalf("links %+v", l)
	}
	var every AllLinks
	b.as("ada", "GET", "/links", nil, 200, &every)
	if len(every.Assets) != 1 || len(every.Companies[assetID]) != 1 || every.Companies[assetID][0].Name != "Tallpine" {
		t.Fatalf("all links %+v", every)
	}
	visible = false
	b.as("ada", "GET", path, nil, 200, &l)
	if len(l.Assets) != 0 || l.Hidden != 1 {
		t.Fatalf("a server the person may not see: %+v", l)
	}
	b.as("ada", "DELETE", path+"/"+assetID, nil, 200, nil)
	b.as("ada", "GET", path, nil, 200, &l)
	if l.Hidden != 0 {
		t.Fatalf("still linked: %+v", l)
	}
}

func TestDeals(t *testing.T) {
	b := newBench(t)
	c := b.company("Fairlead", "prospect")
	var d Deal
	b.as("ada", "POST", "/deals", map[string]any{"companyId": c.ID, "name": "Hosting", "value": "0.10", "nextStep": "Call"}, 200, &d)
	if d.Value != "0.10" || d.Stage != "new" || d.Per != "month" || d.Company != "Fairlead" || d.ClosedAt != nil {
		t.Fatalf("deal %+v", d)
	}
	for _, wrong := range []map[string]any{{"name": "x"}, {"companyId": c.ID}, {"companyId": c.ID, "name": "x", "value": "-1"}, {"companyId": c.ID, "name": "x", "value": "1e3"},
		{"companyId": c.ID, "name": "x", "stage": "won"}, {"companyId": c.ID, "name": "x", "per": "week"}, {"companyId": c.ID, "name": "x", "ownerId": orgID}} {
		b.as("ada", "POST", "/deals", wrong, 400, nil)
	}
	move := func(stage string, revision, status int) (out Deal) {
		b.as("ada", "PUT", "/deals/"+d.ID, map[string]any{"companyId": c.ID, "name": "Hosting", "value": "1250.50", "stage": stage, "revision": revision}, status, &out)
		return out
	}
	if x := move("agreed", 1, 200); x.ClosedAt == nil || x.Value != "1250.50" {
		t.Fatalf("agreed %+v", x)
	}
	move("talking", 1, 409)
	var page CompanyPage
	b.as("ada", "GET", "/companies/"+c.ID, nil, 200, &page)
	if page.Kind != "customer" || page.Since != "2026-12-31" {
		t.Fatalf("a prospect that agreed: %+v", page.Company)
	}
	if x := move("talking", 2, 200); x.ClosedAt != nil {
		t.Fatalf("open again %+v", x)
	}
	move("lost", 3, 200)
	var list DealList
	b.as("ada", "GET", "/deals?company="+c.ID, nil, 200, &list)
	if len(list.Deals) != 1 || list.Currency != "USD" {
		t.Fatalf("list %+v", list)
	}
	b.exec(`UPDATE business_deals SET closed_at='2026-06-01'`)
	b.as("ada", "GET", "/deals", nil, 200, &list)
	if len(list.Deals) != 0 {
		t.Fatalf("closed long ago %+v", list)
	}
	b.as("ada", "DELETE", "/deals/"+d.ID, nil, 200, nil)
	b.as("ada", "PUT", "/deals/"+d.ID, map[string]any{"companyId": c.ID, "name": "x"}, 404, nil)
}

func TestScore(t *testing.T) {
	for name, x := range map[string]struct {
		s    Signals
		want int
	}{
		"nothing measured": {Signals{}, -1},
		"all well":         {Signals{Up: 1000, Met: 4, Ratings: 2, Rating: 5, Requests: true, Open: 3}, 100},
		"only uptime":      {Signals{Up: 99, Down: 1}, 50},
		"long outage":      {Signals{Up: 90, Down: 10}, 0},
		"SLAs half missed": {Signals{Met: 2, Missed: 2}, 50},
		"mixed":            {Signals{Up: 100, Missed: 1, Requests: true, Waiting: 9}, 44},
	} {
		got, parts := score(x.s, usualWeights)
		if got == nil && x.want != -1 || got != nil && *got != x.want {
			t.Errorf("%s: %v %+v", name, got, parts)
		}
	}
}

func TestHealth(t *testing.T) {
	b := newBench(t)
	c := b.company("Tallpine", "customer")
	b.company("Parts Ltd", "supplier")
	b.company("Quiet", "customer")
	b.m.Signals = func(context.Context, []string) (map[string]Signals, error) {
		return map[string]Signals{c.ID: {Up: 100, Missed: 1}}, nil
	}
	b.exec(`INSERT INTO business_health(tenant_id,company_id,day,score) VALUES(1,$1,'2026-11-29',90),(1,$1,'2026-12-20',10),(1,$1,'2025-01-01',5)`, c.ID)
	var l HealthList
	b.as("ada", "GET", "/health", nil, 200, &l)
	if len(l.Health) != 2 || l.Health[0].Score != nil || *l.Health[1].Score != 58 || *l.Health[1].Before != 90 {
		t.Fatalf("health %+v", l)
	}
	b.rights[CustomersRead] = true
	in := Settings{Currency: "cad", Weights: Weights{Uptime: 100}}
	b.as("ben", "PUT", "/settings", in, 403, nil)
	b.as("ada", "PUT", "/settings", in, 200, nil)
	b.as("ada", "PUT", "/settings", Settings{Currency: "CAD"}, 400, nil)
	b.as("ada", "PUT", "/settings", Settings{Currency: "$", Weights: usualWeights}, 400, nil)
	b.as("ben", "GET", "/health?company="+c.ID, nil, 200, &l)
	if len(l.Health) != 1 || *l.Health[0].Score != 100 {
		t.Fatalf("other weights %+v", l)
	}
	ctx := tenant.AsPlatform(context.Background())
	for range 2 {
		if err := b.m.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var days string
	if err := b.db.QueryRow(ctx, `SELECT string_agg(day||'='||score,',' ORDER BY day) FROM business_health`).Scan(&days); err != nil || days != "2026-11-29=90,2026-12-20=10,2026-12-31=100" {
		t.Fatalf("kept %s %v", days, err)
	}
}
