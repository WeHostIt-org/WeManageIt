package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

func TestRoutes(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	h.nm.Channels = h.am
	h.am.Register(h.mux)

	// Channels: webhooks to a local server, and one disabled.
	var mu sync.Mutex
	got := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[strings.Trim(r.URL.Path, "/")] = append(got[strings.Trim(r.URL.Path, "/")], string(b))
		mu.Unlock()
	}))
	defer srv.Close()
	channel := func(name string, enabled bool) string {
		id := platform.ID()
		dest, _ := json.Marshal(alerts.Destination{URL: srv.URL + "/" + name})
		// Direct rules select only AI usage alerts, so only routes send here.
		if _, err := h.nm.DB.Exec(ctx, `INSERT INTO alerters(id,name,kind,enabled,destination,types,min_level,allow,block,send_resolved) VALUES($1,$2,'webhook',$3,$4,'{ai_usage}','info','[]','[]',false)`,
			id, name, enabled, h.am.Vault.SealFor(alerts.DestinationPurpose, id, string(dest))); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ops, night, off := channel("ops", true), channel("night", true), channel("off", false)
	count := func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return len(got[name])
	}

	// A source whose payloads say kind, level, key, state and total.
	v := Verification{Method: "token"}
	mp := Mapping{Type: `shop.{{.body.kind}}`, Title: `{{.body.title}}`, Severity: `{{.body.level}}`, DedupKey: `{{.body.key}}`,
		ResolveWhen: `{{eq (.body.state | default "") "ok"}}`, Fields: map[string]string{"total": `{{.body.total}}`}}
	var src SourceSecret
	h.api("POST", "/api/notify/sources", SourceInput{Name: "Shop", Verification: &v, Mapping: &mp}, 201, &src)
	send := func(body string) int64 {
		t.Helper()
		w := h.post("/hooks/notify/shop", []byte(body), map[string]string{"X-Webhook-Token": src.Secret})
		var res HookResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Status != "accepted" {
			t.Fatalf("send %s: %d %s", body, w.Code, w.Body)
		}
		return res.EventID
	}
	work := func() {
		t.Helper()
		if err := h.nm.work(ctx); err != nil {
			t.Fatal(err)
		}
		if err := h.am.Deliver(ctx); err != nil {
			t.Fatal(err)
		}
	}
	detail := func(id int64) EventDetail {
		t.Helper()
		var d EventDetail
		h.api("GET", "/api/notify/events/"+strconv.FormatInt(id, 10), nil, 200, &d)
		return d
	}
	decisions := func(r Run) string {
		out := []string{}
		for _, e := range r.Trace {
			out = append(out, e.Decision)
		}
		return strings.Join(out, ",")
	}
	route := func(in RouteInput) Route {
		t.Helper()
		var r Route
		h.api("POST", "/api/notify/routes", in, 201, &r)
		return r
	}

	orders := route(RouteInput{Name: "Orders", Match: Match{Types: []string{"shop.order.*"}},
		Steps: []Step{{Kind: "filter", Expression: `{{ne .fields.total "0"}}`}, {Kind: "send", Channels: []string{ops, off}}}})
	pager := route(RouteInput{Name: "Critical payments", Stop: true, Match: Match{Types: []string{"shop.payment.*"}, MinLevel: "critical"},
		Steps: []Step{{Kind: "send", Channels: []string{night}}}})
	route(RouteInput{Name: "All payments", Match: Match{Types: []string{"shop.payment.*"}}, Steps: []Step{{Kind: "send", Channels: []string{ops}}}})
	if orders.Priority != 10 || pager.Priority != 20 {
		t.Fatalf("priorities %d %d", orders.Priority, pager.Priority)
	}

	// An order goes to ops; the disabled Channel is skipped and said so.
	id := send(`{"kind":"order.created","title":"Order 7","level":"info","total":"5"}`)
	work()
	d := detail(id)
	if len(d.Runs) != 1 || d.Runs[0].State != "done" || decisions(d.Runs[0]) != "matched,passed,sent,skipped" || count("ops") != 1 || !strings.Contains(got["ops"][0], "Order 7") {
		t.Fatalf("order: %+v, ops %d", d.Runs, count("ops"))
	}
	if len(d.Deliveries) != 1 || d.Deliveries[0].State != "sent" || d.Deliveries[0].Channel != "ops" || len(d.Unmatched) != 2 {
		t.Fatalf("order detail %+v / %+v", d.Deliveries, d.Unmatched)
	}
	// An empty order stops at the filter.
	id = send(`{"kind":"order.created","title":"Order 8","level":"info","total":"0"}`)
	work()
	if d = detail(id); decisions(d.Runs[0]) != "matched,stopped" || count("ops") != 1 {
		t.Fatalf("filtered: %+v", d.Runs)
	}
	// A critical payment pages night, and Stop keeps All Payments out.
	id = send(`{"kind":"payment.failed","title":"Card declined","level":"critical"}`)
	work()
	if d = detail(id); len(d.Runs) != 1 || d.Runs[0].RouteID != pager.ID || count("night") != 1 || count("ops") != 1 {
		t.Fatalf("payment: %+v", d.Runs)
	}
	// A warning one falls through to All Payments.
	send(`{"kind":"payment.failed","title":"Retrying","level":"warning"}`)
	work()
	if count("night") != 1 || count("ops") != 2 {
		t.Fatalf("warning payment: night %d ops %d", count("night"), count("ops"))
	}
	// The Deliveries page lists route sends with their event.
	var list alerts.DeliveryList
	h.api("GET", "/api/alert-deliveries?state=sent", nil, 200, &list)
	if len(list.Deliveries) != 3 || list.Deliveries[0].EventID == 0 || list.Deliveries[0].AlertID != 0 || list.Deliveries[0].AlertTitle != "Retrying" {
		t.Fatalf("deliveries %+v", list.Deliveries)
	}
	// Routes count their sends and name their Channels; events count the
	// routes that took them and their deliveries sent.
	var routes []Route
	h.api("GET", "/api/notify/routes", nil, 200, &routes)
	if routes[0].ID != orders.ID || routes[0].Sent7d != 1 || len(routes[0].Channels) != 2 || routes[0].Channels[ops].Name != "ops" || routes[0].Channels[ops].Kind != "webhook" {
		t.Fatalf("route counts %+v", routes[0])
	}
	var page EventPage
	h.api("GET", "/api/notify/events?source="+src.Source.ID, nil, 200, &page)
	if c := page.Counts[strconv.FormatInt(page.Events[0].ID, 10)]; c.Routes != 1 || c.Sent != 1 {
		t.Fatalf("event counts %+v", page.Counts)
	}
	if c := page.Counts[strconv.FormatInt(id, 10)]; c.Routes != 1 || c.Sent != 1 {
		t.Fatalf("critical payment counts %+v", c)
	}

	// Delay with Cancel If Resolved: a resolution during the wait ends the run.
	route(RouteInput{Name: "Disks", Match: Match{Types: []string{"shop.disk.*"}, Actions: []string{"open"}},
		Steps: []Step{{Kind: "delay", Seconds: 60, CancelIfResolved: true}, {Kind: "send", Channels: []string{ops}}}})
	flap := send(`{"kind":"disk.full","title":"Disk full","level":"warning","key":"disk-1"}`)
	stays := send(`{"kind":"disk.full","title":"Disk still full","level":"warning","key":"disk-2"}`)
	work()
	if d = detail(flap); d.Runs[0].State != "waiting" || d.Runs[0].ResumeAt == nil {
		t.Fatalf("waiting: %+v", d.Runs)
	}
	send(`{"kind":"disk.full","title":"Disk fine","level":"warning","key":"disk-1","state":"ok"}`)
	h.now = h.now.Add(61 * time.Second)
	work()
	if d = detail(flap); d.Runs[0].State != "cancelled" || decisions(d.Runs[0]) != "matched,waiting,cancelled" {
		t.Fatalf("flap: %+v", d.Runs)
	}
	if d = detail(stays); d.Runs[0].State != "done" || decisions(d.Runs[0]) != "matched,waiting,passed,sent" || count("ops") != 3 {
		t.Fatalf("stays: %+v ops %d", d.Runs, count("ops"))
	}

	// Throttle: two logins per 10 minutes go through.
	route(RouteInput{Name: "Logins", Match: Match{Types: []string{"shop.login.*"}},
		Steps: []Step{{Kind: "throttle", Limit: 2, WindowSeconds: 600}, {Kind: "send", Channels: []string{ops}}}})
	var last int64
	for range 3 {
		last = send(`{"kind":"login.failed","title":"Login failed","level":"warning"}`)
		work()
	}
	if d = detail(last); decisions(d.Runs[0]) != "matched,throttled" || count("ops") != 5 {
		t.Fatalf("throttle: %+v ops %d", d.Runs, count("ops"))
	}

	// Quiet hours hold warnings until they end; critical events pass.
	clock := func(t time.Time) string { return t.UTC().Format("15:04") }
	route(RouteInput{Name: "Night", Match: Match{Types: []string{"shop.night.*"}},
		Steps: []Step{{Kind: "quiet_hours", Timezone: "UTC", Start: clock(h.now.Add(-time.Hour)), End: clock(h.now.Add(time.Hour))}, {Kind: "send", Channels: []string{night}}}})
	held := send(`{"kind":"night.backup","title":"Backup slow","level":"warning"}`)
	send(`{"kind":"night.backup","title":"Backup failed","level":"critical"}`)
	work()
	if d = detail(held); d.Runs[0].State != "waiting" || decisions(d.Runs[0]) != "matched,held" || count("night") != 2 {
		t.Fatalf("held: %+v night %d", d.Runs, count("night"))
	}
	h.now = h.now.Add(2 * time.Hour)
	work()
	if d = detail(held); d.Runs[0].State != "done" || count("night") != 3 {
		t.Fatalf("after quiet hours: %+v night %d", d.Runs, count("night"))
	}

	// Simulation sends nothing: a critical payment stops at Critical Payments.
	var sim Simulation
	h.api("POST", "/api/notify/routes/simulate", SimulateInput{Event: &Event{Type: "shop.payment.failed", Severity: "critical", SourceID: src.Source.ID}}, 200, &sim)
	if len(sim.Routes) != 2 || sim.Routes[0].Matched || !strings.Contains(sim.Routes[0].Reason, "shop.payment.failed is not selected") ||
		!sim.Routes[1].Matched || !sim.Routes[1].Stopped || sim.Routes[1].Trace[1].Decision != "would-send" || count("night") != 3 {
		t.Fatalf("simulation %+v", sim.Routes)
	}
	// An unsaved route, on a recorded event, notes its waits.
	h.api("POST", "/api/notify/routes/simulate", SimulateInput{EventID: stays, Route: &RouteInput{Name: "Draft", Match: Match{Types: []string{"shop.*"}},
		Steps: []Step{{Kind: "delay", Seconds: 300}, {Kind: "send", Channels: []string{off}}}}}, 200, &sim)
	if len(sim.Routes) != 1 || sim.Routes[0].State != "done" || sim.Routes[0].Trace[1].Decision != "would-wait" || sim.Routes[0].Trace[2].Decision != "skipped" {
		t.Fatalf("draft simulation %+v", sim.Routes)
	}

	// A waiting run can be cancelled once; one in a changed route is
	// cancelled when it resumes.
	waiting := send(`{"kind":"disk.full","title":"Disk 3","level":"warning","key":"disk-3"}`)
	other := send(`{"kind":"disk.full","title":"Disk 4","level":"warning","key":"disk-4"}`)
	work()
	run := detail(waiting).Runs[0]
	var cancelled Run
	h.api("POST", "/api/notify/runs/"+strconv.FormatInt(run.ID, 10)+"/cancel", nil, 200, &cancelled)
	h.api("POST", "/api/notify/runs/"+strconv.FormatInt(run.ID, 10)+"/cancel", nil, 409, nil)
	if cancelled.State != "cancelled" {
		t.Fatalf("cancelled %+v", cancelled)
	}
	var disks Route
	h.api("GET", "/api/notify/routes/"+detail(other).Runs[0].RouteID, nil, 200, &disks)
	h.api("PUT", "/api/notify/routes/"+disks.ID, RouteInput{Name: "Disks", Match: disks.Match, Steps: disks.Steps[1:], Version: disks.Version}, 200, nil)
	h.now = h.now.Add(2 * time.Minute)
	work()
	if d = detail(other); d.Runs[0].State != "cancelled" || !strings.Contains(d.Runs[0].Trace[len(d.Runs[0].Trace)-1].Detail, "changed") {
		t.Fatalf("changed route: %+v", d.Runs)
	}

	// Order and Trash.
	var ordered []Route
	h.api("POST", "/api/notify/routes/order", RouteOrder{IDs: []string{pager.ID, orders.ID}}, 200, &ordered)
	if ordered[0].ID != pager.ID || ordered[0].Priority != 10 || ordered[1].Channels == nil {
		t.Fatalf("ordered %+v", ordered[0])
	}
	h.api("DELETE", "/api/notify/routes/"+orders.ID, nil, 200, nil)
	send(`{"kind":"order.created","title":"Order 9","level":"info","total":"9"}`)
	work()
	if count("ops") != 5 {
		t.Fatalf("trashed route still sent: ops %d", count("ops"))
	}
	var trash []Route
	h.api("GET", "/api/notify/routes?trash=true", nil, 200, &trash)
	if len(trash) != 1 {
		t.Fatalf("trash %+v", trash)
	}
	// Restore brings a route back disabled, so it takes nothing until
	// someone turns it on.
	h.api("POST", "/api/notify/routes/"+orders.ID+"/restore", nil, 200, nil)
	var restored Route
	h.api("GET", "/api/notify/routes/"+orders.ID, nil, 200, &restored)
	if restored.Enabled || restored.DeletedAt != nil {
		t.Fatalf("restored %+v", restored)
	}
	h.api("DELETE", "/api/notify/routes/"+orders.ID, nil, 200, nil)

	// Bad routes are refused with what to fix.
	for _, in := range []RouteInput{
		{Name: ""},
		{Name: "x", Match: Match{Types: []string{"bad type"}}},
		{Name: "x", Match: Match{MinLevel: "loud"}},
		{Name: "x", Match: Match{Actions: []string{"explode"}}},
		{Name: "x", Steps: []Step{{Kind: "teleport"}}},
		{Name: "x", Steps: []Step{{Kind: "delay", Seconds: 1}}},
		{Name: "x", Steps: []Step{{Kind: "send"}}},
		{Name: "x", Steps: []Step{{Kind: "quiet_hours", Start: "25:00", End: "07:00"}}},
		{Name: "x", Steps: []Step{{Kind: "filter", Expression: `{{define "x"}}{{end}}`}}},
		{Name: "x", Steps: []Step{{Kind: "throttle", Limit: 1, WindowSeconds: 5}}},
	} {
		h.api("POST", "/api/notify/routes", in, 400, nil)
	}
}

func TestQuietUntil(t *testing.T) {
	s := Step{Timezone: "UTC", Days: []int{0, 1, 2, 3, 4, 5, 6}, Start: "22:00", End: "07:00"}
	at := func(v string) time.Time { x, _ := time.Parse(time.RFC3339, v); return x }
	for _, c := range []struct {
		now   string
		quiet bool
		until string
	}{
		{"2026-11-16T23:30:00Z", true, "2026-11-17T07:00:00Z"},
		{"2026-11-16T03:00:00Z", true, "2026-11-16T07:00:00Z"},
		{"2026-11-16T12:00:00Z", false, ""},
	} {
		quiet, until := quietUntil(s, at(c.now))
		if quiet != c.quiet || (quiet && !until.Equal(at(c.until))) {
			t.Errorf("%s: %v %v", c.now, quiet, until)
		}
	}
	// Weekdays only: Sunday night (day 0) is not quiet, so Monday 03:00 is not either.
	s.Days = []int{1, 2, 3, 4, 5}
	if quiet, _ := quietUntil(s, at("2026-11-16T03:00:00Z")); quiet {
		t.Error("Monday morning after a Sunday outside the schedule")
	}
}
