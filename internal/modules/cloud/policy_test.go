package cloud

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (s *scaler) policy(p Pool, f func(*PoolInput, *PoolPolicy)) Pool {
	s.t.Helper()
	p = s.poolNow(p.ID)
	in, x := poolToInputGo(p), p.Policy
	f(&in, &x)
	in.Policy = &x
	code, body := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in)
	s.decode(code, 200, body, &p)
	return p
}

// host reports how full each enrolled server of the pool is.
func (s *scaler) host(p Pool, h HostReport) {
	s.t.Helper()
	list, _ := s.m.members(s.ctx, s.m.DB, p.ID)
	for _, x := range list {
		if x.state == "enrolled" {
			code, body := s.call("admin", "PUT", "/api/cloud/servers/"+x.id+"/report", ReportInput{Host: &h})
			s.decode(code, 200, body, nil)
		}
	}
}

func (s *scaler) says(p Pool, want string) {
	s.t.Helper()
	if got := s.poolNow(p.ID); !strings.Contains(got.Decision, want) {
		s.t.Fatalf("decision %q does not say %q", got.Decision, want)
	}
}

// TestPoolRoom: a pool that weighs capacity adds a server when its guests'
// room runs out or orders wait, trusts only fresh reports, and gives one
// back when there is room to spare.
func TestPoolRoom(t *testing.T) {
	s := newScaler(t, false)
	s.workloads()
	p := s.grown(3)
	in := poolToInputGo(p)
	in.Metric = "capacity"
	if code, _ := s.call("admin", "PUT", "/api/cloud/pools/"+p.ID, in); code != 400 {
		t.Fatal("a pool that counts guests of no size was accepted:", code)
	}
	p = s.policy(p, func(in *PoolInput, x *PoolPolicy) {
		in.Metric, in.ScaleIn, x.GuestMemoryMB, x.Headroom, x.MinFreePorts = "capacity", true, 1024, 1, 5
	})
	s.tick()
	s.says(p, "Nothing reported how full")
	s.host(p, HostReport{Kind: "pterodactyl", MemoryMB: 4096, UsedMB: 1024, FreePorts: 20, Guests: 1})
	s.tick()
	if s.creates() != 1 {
		t.Fatal("added a server with room left")
	}
	// Orders wait for more than fits.
	code, body := s.call("user", "PUT", "/api/cloud/pools/"+p.ID+"/queue", QueueInput{Orders: 1, MemoryMB: 3500})
	s.decode(code, 200, body, nil)
	s.tick()
	s.says(p, "too little room")
	s.tick()
	s.enrolAll(p)
	if s.creates() != 2 || s.poolNow(p.ID).Enrolled != 2 {
		t.Fatal("creates:", s.creates())
	}
	// Old reports count for nothing.
	s.advance(11 * time.Minute)
	s.tick()
	s.says(p, "Nothing reported how full")
	// Too few free allocations.
	s.advance(15 * time.Minute)
	s.host(p, HostReport{MemoryMB: 4096, FreePorts: 2})
	s.tick()
	s.says(p, "too little room")
	s.tick()
	s.enrolAll(p)
	// Guests everywhere: nothing is set aside, however much room there is.
	s.advance(2 * time.Hour)
	s.host(p, HostReport{MemoryMB: 4096, UsedMB: 256, FreePorts: 20, Guests: 1, Players: 2})
	s.tick()
	if len(s.drained(p)) != 0 {
		t.Fatal("set aside a server with players")
	}
	// Told to wait for them, it sets one aside, and removes it only once
	// it was empty for the whole drain time.
	p = s.policy(p, func(_ *PoolInput, x *PoolPolicy) { x.WaitHours = 48 })
	s.host(p, HostReport{MemoryMB: 4096, UsedMB: 256, FreePorts: 20, Guests: 1})
	s.tick()
	if len(s.drained(p)) != 1 {
		t.Fatalf("not set aside: %+v", s.poolNow(p.ID).Decision)
	}
	for i := 0; i < 5; i++ {
		s.advance(time.Hour)
		s.host(p, HostReport{MemoryMB: 4096, UsedMB: 256, FreePorts: 20, Guests: 1})
		s.tick()
	}
	if s.deletes() != 0 || len(s.drained(p)) != 1 {
		t.Fatal("did not wait for the guests")
	}
	for i := 0; i <= p.DrainMinutes+4; i++ {
		s.host(p, HostReport{MemoryMB: 4096, FreePorts: 20})
		if s.tick(); i < p.DrainMinutes-2 && s.deletes() != 0 {
			t.Fatal("removed before the drain time")
		}
	}
	if s.deletes() != 1 {
		t.Fatalf("not removed: %+v", s.poolNow(p.ID).Decision)
	}
}

// TestPoolHoursHoldAndPause: outside its hours a pool acts on nothing it
// measures; scheduled capacity, a hold and a pause win over it; notify
// tells without changing.
func TestPoolHoursHoldAndPause(t *testing.T) {
	s := newScaler(t, false)
	s.workloads()
	p := s.grown(3)
	hour := s.m.now().UTC().Hour()
	p = s.policy(p, func(in *PoolInput, x *PoolPolicy) {
		in.ScaleIn, x.FromHour, x.ToHour = true, (hour+3)%24, (hour+5)%24
	})
	s.load(p, 95)
	s.tick()
	s.says(p, "Outside the hours")
	// An event: two servers from now for an hour, at any hour of the policy.
	now := s.m.now()
	ev := WindowInput{Name: "Launch Night", StartsAt: now, EndsAt: now.Add(time.Hour), Servers: 2, Repeats: "daily"}
	if code, _ := s.call("user", "POST", "/api/cloud/pools/"+p.ID+"/windows", ev); code != 403 {
		t.Fatal("a person who is not an administrator scheduled capacity:", code)
	}
	bad := ev
	bad.Servers = 4
	if code, _ := s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/windows", bad); code != 400 {
		t.Fatal("more than the pool's most:", code)
	}
	var list []Window
	code, body := s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/windows", ev)
	s.decode(code, 201, body, &list)
	s.tick()
	s.says(p, "Launch Night")
	s.tick()
	s.enrolAll(p)
	if s.creates() != 2 {
		t.Fatal("creates:", s.creates())
	}
	if code, _ = s.call("admin", "DELETE", "/api/cloud/pools/"+p.ID+"/windows/"+list[0].ID, nil); code != 204 {
		t.Fatal(code)
	}
	// A hold wins over a low signal.
	p = s.policy(p, func(_ *PoolInput, x *PoolPolicy) { x.FromHour, x.ToHour = 0, 0 })
	s.stepUp = false
	if code, _ = s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/hold", HoldInput{Servers: 2, Hours: 5}); code != 403 {
		t.Fatal("held without a recent sign-in:", code)
	}
	s.stepUp = true
	code, body = s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/hold", HoldInput{Servers: 2, Hours: 5})
	s.decode(code, 200, body, nil)
	s.advance(2 * time.Hour)
	s.load(p, 3)
	s.tick()
	s.says(p, "Held")
	// It ends by itself; then the pool drains, and a pause ends the drain.
	s.advance(4 * time.Hour)
	s.load(p, 3)
	s.tick()
	if len(s.drained(p)) != 1 {
		t.Fatalf("the hold did not end: %+v", s.poolNow(p.ID).Decision)
	}
	s.stepUp = false
	code, body = s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/pause", PauseInput{Paused: true})
	s.decode(code, 200, body, nil)
	if len(s.drained(p)) != 0 {
		t.Fatal("a paused pool goes on draining")
	}
	s.load(p, 99)
	s.tick()
	s.says(p, "Paused by")
	if code, _ = s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/pause", PauseInput{}); code != 403 {
		t.Fatal("went on without a recent sign-in:", code)
	}
	s.stepUp = true
	s.call("admin", "POST", "/api/cloud/pools/"+p.ID+"/pause", PauseInput{})
	p = s.setMode(p, "notify")
	s.advance(time.Hour)
	s.load(p, 99)
	alerts := len(s.raised)
	s.tick()
	if s.creates() != 2 || len(s.raised) == alerts {
		t.Fatalf("notify: creates %d, alerts %d", s.creates(), len(s.raised)-alerts)
	}
}

// TestPoolSpendCap: a pool never adds a server its own caps do not cover,
// and says why.
func TestPoolSpendCap(t *testing.T) {
	s := newScaler(t, false)
	p := s.grown(3)
	// One server costs 3.79 a month, so about 0.125 a day.
	p = s.policy(p, func(_ *PoolInput, x *PoolPolicy) { x.DayCap = "0.09" })
	s.load(p, 95)
	s.tick()
	s.tick()
	if s.creates() != 1 {
		t.Fatal("passed the day's cap")
	}
	s.says(p, "cap")
	p = s.policy(p, func(_ *PoolInput, x *PoolPolicy) { x.DayCap = ""; x.MonthCap = "5" })
	s.advance(time.Hour)
	s.load(p, 95)
	s.tick()
	s.tick()
	if s.creates() != 1 {
		t.Fatal("passed the month's cap")
	}
	p = s.policy(p, func(_ *PoolInput, x *PoolPolicy) { x.MonthCap = "50" })
	s.advance(time.Hour)
	s.load(p, 95)
	s.tick()
	s.tick()
	if s.creates() != 2 {
		t.Fatalf("a cap that covers it stopped the pool: %+v", s.poolNow(p.ID).Decision)
	}
}

// TestSpend: costs are counted by the minute into the day, customer and
// game they belong to; the forecast, the budget, revenue and margin follow;
// a reader sees only the Servers they may read.
func TestSpend(t *testing.T) {
	c := newChanges(t, false)
	a := c.up(CreateInput{Name: "node-1", Extras: Extras{Customer: "Acme", Game: "Rust", Tags: map[string]string{"team": "ops"}}})
	b := c.up(CreateInput{Name: "node-2"})
	c.m.countCosts(c.ctx)
	base := c.m.now()
	rev := "20"
	code, body := c.call("admin", "PUT", "/api/cloud/servers/"+a.ID+"/report", ReportInput{Revenue: &rev})
	c.decode(code, 200, body, nil)
	c.advance(73 * time.Hour)
	c.m.countCosts(c.ctx)
	c.m.countCosts(c.ctx)
	a, _ = c.m.server(c.ctx, a.ID)
	code, body = c.call("admin", "PUT", "/api/cloud/servers/"+a.ID+"/details", LabelInput{Customer: "Beta", Game: "Rust", TTLHours: -1, Version: a.Version})
	c.decode(code, 200, body, nil)
	c.advance(73 * time.Hour)
	c.m.countCosts(c.ctx)
	month := base.Format("2006-01")
	get := func(role, q string) Spend {
		t.Helper()
		var x Spend
		code, body := c.call(role, "GET", "/api/cloud/spend?month="+month+q, nil)
		c.decode(code, 200, body, &x)
		return x
	}
	row := func(x Spend, key string) SpendRow {
		for _, r := range x.Rows {
			if r.Key == key {
				return r
			}
		}
		t.Fatalf("no row %q in %+v", key, x.Rows)
		return SpendRow{}
	}
	near := func(what, got string, want float64) {
		t.Helper()
		v, err := parseMicros(got)
		if d := float64(v)/1e6 - want; err != nil || d < -0.02 || d > 0.02 {
			t.Errorf("%s: %s, want about %.2f", what, got, want)
		}
	}
	x := get("admin", "&by=customer")
	near("Acme", row(x, "Acme").Spent, 0.379)
	near("Acme's revenue", row(x, "Acme").Revenue, 2)
	near("Acme's margin", row(x, "Acme").Margin, 1.62)
	near("Beta", row(x, "Beta").Spent, 0.379)
	near("no customer", row(x, "").Spent, 0.758)
	near("total", x.Totals[0].Spent, 1.516)
	if row(x, "").Revenue != "" || len(x.Days) < 6 || !slices.Contains(x.Tags, "team") {
		t.Errorf("%+v", x)
	}
	left := time.Date(base.Year(), base.Month()+1, 1, 0, 0, 0, 0, time.UTC).Sub(c.m.now()).Hours() / hoursPerMonth
	// Acme pays nothing more; Beta goes on.
	near("Acme's forecast", row(x, "Acme").Forecast, 0.379)
	near("Beta's forecast", row(x, "Beta").Forecast, 0.379+3.79*left)
	near("the forecast", x.Totals[0].Forecast, 1.516+2*3.79*left)
	if r := row(get("admin", "&by=provider"), c.conn.ID); r.Budget == "" || r.Percent <= 0 || r.Servers != 2 {
		t.Errorf("budget: %+v", r)
	}
	near("team ops", row(get("admin", "&by=tag&tag=team"), "ops").Spent, 0.758)
	if code, _ := c.call("admin", "GET", "/api/cloud/spend?by=tag", nil); code != 400 {
		t.Error("a tag with no name:", code)
	}
	c.rights[ReadRight] = true
	c.m.CanRead = func(_ context.Context, _, _, env string) bool { return env == b.EnvironmentID }
	x = get("user", "&by=server")
	if len(x.Rows) != 1 || x.Rows[0].Key != b.ID || !x.Restricted {
		t.Errorf("a reader sees %+v", x.Rows)
	}
}

// TestInvoices compares a bill with the estimate: a CSV with its columns
// guessed or named, and DigitalOcean's own.
func TestInvoices(t *testing.T) {
	c := newChanges(t, false)
	s := c.up(CreateInput{Name: "node-1"})
	other := c.up(CreateInput{Name: "node-2"})
	c.m.countCosts(c.ctx)
	month := c.m.now().Format("2006-01")
	c.advance(73 * time.Hour)
	c.m.countCosts(c.ctx)
	in := InvoiceInput{Connection: c.conn.ID, Month: month, Name: "R1", Preview: true,
		CSV: "Type;Description;Server ID;Total Price\nServer;CX22;" + s.ExternalID + ";0,40 €\nBackup;Extra for node-1;;0,10 €\nOther;Support;;1.200,00 €\n"}
	var pre InvoicePreview
	code, body := c.call("admin", "POST", "/api/cloud/invoices", in)
	c.decode(code, 200, body, &pre)
	if pre.Columns["amount"] != "Total Price" || pre.Columns["externalId"] != "Server ID" || pre.Lines != 3 {
		t.Fatalf("preview: %+v", pre)
	}
	in.Preview = false
	if code, _ = c.call("user", "POST", "/api/cloud/invoices", in); code != 403 {
		t.Fatal("a person who is not an administrator imported a bill:", code)
	}
	var v InvoiceView
	for i := 0; i < 2; i++ {
		// A second import replaces the first.
		code, body = c.call("admin", "POST", "/api/cloud/invoices", in)
		c.decode(code, 201, body, &v)
	}
	if v.Total != "1200.50" || v.Matched != 2 || v.Lines != 3 || len(v.Missing) != 1 || v.Missing[0].ServerID != other.ID || v.Items[0].ServerID != "" || v.Items[1].ServerID != s.ID || v.Items[1].Estimate == "" || v.Items[2].Estimate != "" {
		t.Fatalf("invoice: %+v", v)
	}
	var list []InvoiceView
	code, body = c.call("admin", "GET", "/api/cloud/invoices", nil)
	c.decode(code, 200, body, &list)
	if len(list) != 1 || list[0].Partial || list[0].Estimate != "0.76" {
		t.Fatalf("list: %+v", list)
	}
	in.CSV = strings.Replace(in.CSV, "0,10", "free", 1)
	if code, body = c.call("admin", "POST", "/api/cloud/invoices", in); code != 400 || !strings.Contains(string(body), "Line 3") {
		t.Fatal(code, string(body))
	}
	in.CSV = ""
	if code, _ = c.call("admin", "POST", "/api/cloud/invoices", in); code != 400 {
		t.Fatal("Hetzner has no invoices in its API:", code)
	}
	if code, _ = c.call("admin", "DELETE", "/api/cloud/invoices/"+v.ID, nil); code != 204 {
		t.Fatal(code)
	}
	do := c.connect(DigitalOcean, true)
	c.fake.bill = []map[string]any{{"product": "Droplets", "resource_id": "77", "description": "web (s-1vcpu-1gb)", "amount": "6.00"}, {"product": "Credit", "amount": "-1.50"}}
	in = InvoiceInput{Connection: do.ID, Month: "2026-11"}
	code, body = c.call("admin", "POST", "/api/cloud/invoices", in)
	c.decode(code, 201, body, &v)
	if v.Total != "4.50" || v.Source != "api" || v.Month != "2026-11" {
		t.Fatalf("from the API: %+v", v)
	}
	in.Month = "2026-10"
	if code, body = c.call("admin", "POST", "/api/cloud/invoices", in); code != 502 || !strings.Contains(string(body), "no invoice") {
		t.Fatal(code, string(body))
	}
	c.noSecret(testToken)
}

// TestQuotasAndUnused: an account near its limit raises an alert that
// clears; volumes, addresses and old snapshots nothing uses are findings,
// and one found in the account is deleted only through Approvals.
func TestQuotasAndUnused(t *testing.T) {
	c := newChanges(t, false)
	raised := func(prefix string) (n int) {
		for _, e := range c.raised {
			if strings.HasPrefix(e.Key, prefix) {
				n++
			}
		}
		return
	}
	set := func(limit int) {
		t.Helper()
		conn, _ := c.m.connection(c.ctx, c.conn.ID)
		code, body := c.call("admin", "PUT", "/api/cloud/providers/"+c.conn.ID, ConnectionInput{Name: conn.Name, Sync: true, Actions: true, Destroy: true, MaxServers: 3, MaxVCPUs: 8, MaxMemoryGB: 16, MaxMonthly: "30", ServerLimit: &limit, Revision: conn.Revision})
		c.decode(code, 200, body, nil)
	}
	set(1)
	c.up(CreateInput{Name: "node-1"})
	c.turn(time.Hour)
	var q []QuotaView
	code, body := c.call("admin", "GET", "/api/cloud/quotas", nil)
	c.decode(code, 200, body, &q)
	if len(q) == 0 || q[0].Name != "Servers" || q[0].Percent != 100 || raised("cloud-quota:") == 0 {
		t.Fatalf("quotas: %+v, alerts %d", q, raised("cloud-quota:"))
	}
	now := c.m.now()
	c.fake.thing(Hetzner, fakeThing{Kind: "volume", Name: "forgotten", Size: 50, Location: "nbg1"})
	c.fake.thing(Hetzner, fakeThing{Kind: "ip", Name: "spare", Location: "nbg1"})
	c.fake.thing(Hetzner, fakeThing{Kind: "snapshot", Name: "ancient", Size: 10, Created: now.Add(-100 * 24 * time.Hour)})
	c.fake.thing(Hetzner, fakeThing{Kind: "snapshot", Name: "recent", Size: 10, Created: now})
	c.turn(time.Minute)
	kinds := func() map[string]Finding {
		var f Findings
		code, body := c.call("admin", "GET", "/api/cloud/findings", nil)
		c.decode(code, 200, body, &f)
		out := map[string]Finding{}
		for _, x := range f.Findings {
			out[x.Kind] = x
		}
		return out
	}
	if _, soon := kinds()["volume_unused"]; soon {
		t.Fatal("a volume seen a minute ago is a finding")
	}
	c.turn(25 * time.Hour)
	k := kinds()
	if k["volume_unused"].Monthly != "2.20" || k["ip_unused"].ResourceID == "" || k["snapshot_old"].Name != "ancient" {
		t.Fatalf("findings: %+v", k)
	}
	code, body = c.call("admin", "POST", "/api/cloud/resources/"+k["volume_unused"].ResourceID+"/delete", map[string]string{"confirm": "forgotten"})
	c.decode(code, 202, body, nil)
	c.turn(time.Minute)
	if len(c.fake.of(Hetzner, "volume")) != 1 {
		t.Fatal("deleted before it was approved")
	}
	c.answer("approved")
	c.turn(time.Minute)
	if len(c.fake.of(Hetzner, "volume")) != 0 {
		t.Fatal("an approved clean-up did nothing")
	}
}

// TestOneResourceDeletePath: a resource a person asked to delete is deleted
// in one place only.
func TestOneResourceDeletePath(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	var callers []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "DeleteResource" {
							callers = append(callers, fn.Name.Name)
						}
					}
					return true
				})
			}
		}
	}
	// ensureFirewall takes back only the one it made a moment before.
	if !slices.Equal(callers, []string{"ensureFirewall", "runDelete"}) {
		t.Fatal("DeleteResource is called from:", callers)
	}
}
