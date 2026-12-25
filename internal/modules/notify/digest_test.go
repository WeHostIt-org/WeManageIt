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

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/platform"
)

// fakeIncidents records escalations instead of opening incidents.
type fakeIncidents struct {
	asked    []incidents.Escalation
	open     map[string]incidents.EscalationResult
	resolved []int64
}

func (f *fakeIncidents) result(in incidents.Escalation) (incidents.EscalationResult, bool) {
	r, ok := f.open[in.Key]
	if ok {
		r.Joined = true
	}
	return r, ok
}

func (f *fakeIncidents) EscalateEvent(_ context.Context, _ pgx.Tx, in incidents.Escalation) (incidents.EscalationResult, error) {
	f.asked = append(f.asked, in)
	if r, ok := f.result(in); ok {
		return r, nil
	}
	r := incidents.EscalationResult{ID: platform.ID(), Number: int64(41 + len(f.open) + 1), Severity: 3, State: "triggered", Policy: "Platform On Call", OnCall: []string{"Alex Moreno"}}
	f.open[in.Key] = r
	return r, nil
}

func (f *fakeIncidents) EscalationPreview(_ context.Context, in incidents.Escalation) (incidents.EscalationResult, error) {
	if r, ok := f.result(in); ok {
		return r, nil
	}
	return incidents.EscalationResult{Severity: 3, Policy: "Platform On Call", OnCall: []string{"Alex Moreno"}}, nil
}

func (f *fakeIncidents) NotifyEventsResolved(_ context.Context, _ pgx.Tx, events []int64) error {
	f.resolved = append(f.resolved, events...)
	return nil
}

func TestDigestAndEscalate(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	h.nm.Channels = h.am
	h.am.Register(h.mux)
	inc := &fakeIncidents{open: map[string]incidents.EscalationResult{}}
	h.nm.Incidents = inc

	var mu sync.Mutex
	got := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[strings.Trim(r.URL.Path, "/")] = append(got[strings.Trim(r.URL.Path, "/")], string(b))
		mu.Unlock()
	}))
	defer srv.Close()
	channel := func(name string) string {
		id := platform.ID()
		dest, _ := json.Marshal(alerts.Destination{URL: srv.URL + "/" + name})
		if _, err := h.nm.DB.Exec(ctx, `INSERT INTO alerters(id,name,kind,enabled,destination,types,min_level,allow,block,send_resolved) VALUES($1,$2,'webhook',true,$3,'{ai_usage}','info','[]','[]',false)`,
			id, name, h.am.Vault.SealFor(alerts.DestinationPurpose, id, string(dest))); err != nil {
			t.Fatal(err)
		}
		return id
	}
	sales, ops := channel("sales"), channel("ops")
	messages := func(name string) []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, got[name]...)
	}

	v := Verification{Method: "token"}
	mp := Mapping{Type: `shop.{{.body.kind}}`, Title: `{{.body.title}}`, Severity: `{{.body.level}}`, DedupKey: `{{.body.key}}`,
		ResolveWhen: `{{eq (.body.state | default "") "ok"}}`}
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

	// Validation: one Digest per route, from the offered windows.
	digest := Step{Kind: "digest", WindowSeconds: 3600, GroupBy: `{{.source.name}}`, CancelIfResolved: true}
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Two", Steps: []Step{digest, digest, {Kind: "send", Channels: []string{sales}}}}, 400, nil)
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Odd", Steps: []Step{{Kind: "digest", WindowSeconds: 600}}}, 400, nil)
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Sev", Steps: []Step{{Kind: "escalate", Severity: 5}}}, 400, nil)

	var orders Route
	h.api("POST", "/api/notify/routes", RouteInput{Name: "New Orders", Match: Match{Types: []string{"shop.order.*"}},
		Steps: []Step{digest, {Kind: "send", Channels: []string{sales}}}}, 201, &orders)
	if s := orders.Steps[0]; s.CriticalOverrides == nil || !*s.CriticalOverrides {
		t.Fatalf("digest step %+v", s)
	}

	// Three orders and one that resolves go into one digest; a critical
	// one goes at once.
	a := send(`{"kind":"order.created","title":"Order 1","level":"info"}`)
	send(`{"kind":"order.created","title":"Order 2","level":"warning"}`)
	send(`{"kind":"order.created","title":"Order 3","level":"info","key":"o3"}`)
	send(`{"kind":"order.created","title":"Order 4","level":"info"}`)
	send(`{"kind":"order.created","title":"Order 3","level":"info","key":"o3","state":"ok"}`)
	urgent := send(`{"kind":"order.created","title":"Order 5","level":"critical"}`)
	work()
	if m := messages("sales"); len(m) != 1 || !strings.Contains(m[0], "Order 5") {
		t.Fatalf("critical: %v", m)
	}
	if d := detail(urgent); decisions(d.Runs[0]) != "matched,passed,sent" {
		t.Fatalf("critical run %s", decisions(d.Runs[0]))
	}
	d := detail(a)
	if len(d.Runs) != 1 || decisions(d.Runs[0]) != "matched,digested" || d.Runs[0].DigestID == nil || d.Runs[0].State != "done" {
		t.Fatalf("collected %+v", d.Runs)
	}
	var page EventPage
	h.api("GET", "/api/notify/events", nil, 200, &page)
	if c := page.Counts[strconv.FormatInt(a, 10)]; c.State != "digest" || c.Until == nil {
		t.Fatalf("list state %+v", c)
	}
	// Simulating says what the step would do.
	var sim Simulation
	h.api("POST", "/api/notify/routes/"+orders.ID+"/simulate", SimulateInput{EventID: a}, 200, &sim)
	if tr := sim.Routes[0].Trace; len(tr) < 2 || tr[1].Decision != "would-hold" {
		t.Fatalf("simulate %+v", sim.Routes)
	}

	// After the window, one message lists the orders not resolved meanwhile.
	h.now = h.now.Add(61 * time.Minute)
	work()
	m := messages("sales")
	if len(m) != 2 || !strings.Contains(m[1], "New Orders · 3 events in the last hour") || !strings.Contains(m[1], "Order 4") || strings.Contains(m[1], "Order 3") {
		t.Fatalf("digest: %v", m)
	}
	if !strings.Contains(m[1], `"level":"warning"`) && !strings.Contains(m[1], "warning") {
		t.Fatalf("digest level: %s", m[1])
	}
	d = detail(a)
	if decisions(d.Runs[0]) != "matched,digested,passed" || !strings.Contains(d.Runs[0].Trace[2].Detail, "with 2 others") {
		t.Fatalf("collected run after: %+v", d.Runs[0].Trace)
	}
	if d.Runs = nil; len(detail(a).Deliveries) != 1 {
		t.Fatalf("the digest's delivery is on the first event")
	}
	h.api("GET", "/api/notify/events?digest="+strconv.FormatInt(*detail(a).Runs[0].DigestID, 10), nil, 200, &page)
	if len(page.Events) != 3 {
		t.Fatalf("digest filter %d", len(page.Events))
	}

	// Escalate: open an incident, wait for it to be acknowledged, then
	// tell ops who has it.
	var down Route
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Servers Down", Match: Match{Types: []string{"shop.server.*"}},
		Steps: []Step{{Kind: "escalate", PolicyID: platform.ID(), ResolveWithEvent: true, WaitForAck: true, Title: `Down: {{.title}}`},
			{Kind: "send", Channels: []string{ops}, Subject: "Taken", Body: "Someone has {{.title}}"}}}, 201, &down)
	if s := down.Steps[0]; s.JoinMinutes == nil || *s.JoinMinutes != 60 {
		t.Fatalf("escalate defaults %+v", s)
	}
	h.api("POST", "/api/notify/routes/"+down.ID+"/simulate", SimulateInput{Event: &Event{Type: "shop.server.down", Title: "db-01", Severity: "warning"}}, 200, &sim)
	if tr := sim.Routes[0].Trace; tr[1].Decision != "would-escalate" || tr[1].Detail != "Would open a SEV3 incident with Platform On Call (on call: Alex Moreno)" {
		t.Fatalf("simulate escalate %+v", tr)
	}
	first := send(`{"kind":"server.down","title":"db-01","level":"warning","key":"db-01"}`)
	work()
	d = detail(first)
	run := d.Runs[0]
	if decisions(run) != "matched,escalated,waiting-ack" || run.State != "waiting" || run.IncidentID == "" || len(messages("ops")) != 0 {
		t.Fatalf("escalated %+v", run)
	}
	if len(inc.asked) != 1 || inc.asked[0].Title != "Down: db-01" || !inc.asked[0].AutoResolve || inc.asked[0].JoinMinutes != 60 {
		t.Fatalf("asked %+v", inc.asked)
	}
	h.api("GET", "/api/notify/events", nil, 200, &page)
	if c := page.Counts[strconv.FormatInt(first, 10)]; c.State != "waiting-ack" {
		t.Fatalf("waiting state %+v", c)
	}
	// The same server again joins the incident.
	again := send(`{"kind":"server.down","title":"db-01","level":"warning","key":"db-01"}`)
	work()
	if tr := detail(again).Runs[0].Trace; !strings.HasPrefix(tr[1].Detail, "Joined incident #42") {
		t.Fatalf("joined %+v", tr)
	}
	// Acknowledging the incident acknowledges both runs and lets them go on.
	h.nm.IncidentChanged(ctx, run.IncidentID, "incident.acknowledged", "alex")
	work()
	run = detail(first).Runs[0]
	if run.State != "done" || run.AcknowledgedBy != "alex" || decisions(run) != "matched,escalated,waiting-ack,acknowledged,passed,templated,sent" || len(messages("ops")) != 2 {
		t.Fatalf("acknowledged %s %+v, ops %d", decisions(run), run, len(messages("ops")))
	}
	h.api("GET", "/api/notify/events", nil, 200, &page)
	if c := page.Counts[strconv.FormatInt(first, 10)]; c.State != "acknowledged" {
		t.Fatalf("acknowledged state %+v", c)
	}
	// Resolving the server tells Incidents its events resolved.
	send(`{"kind":"server.down","title":"db-01","level":"warning","key":"db-01","state":"ok"}`)
	work()
	if len(inc.resolved) != 2 {
		t.Fatalf("resolved %v", inc.resolved)
	}
	// An incident resolved before anyone acknowledged it ends the wait.
	other := send(`{"kind":"server.down","title":"web-01","level":"warning","key":"web-01"}`)
	work()
	run = detail(other).Runs[0]
	h.nm.IncidentChanged(ctx, run.IncidentID, "incident.resolved", "")
	work()
	if run = detail(other).Runs[0]; run.State != "done" || decisions(run) != "matched,escalated,waiting-ack,stopped" {
		t.Fatalf("resolved first %s", decisions(run))
	}
}

func TestPerSubscriberDigest(t *testing.T) {
	rt := Route{Steps: []Step{{Kind: "digest", WindowSeconds: 900, PerSubscriber: true}, {Kind: "send", Channels: []string{"c"}, Audiences: []string{"a"}}}}
	e := Event{Severity: "info"}
	if ch, au, w := perSubscriber(rt, 1, e, nil); !ch || au || w != 15*time.Minute {
		t.Fatalf("one event: %v %v %v", ch, au, w)
	}
	if ch, au, _ := perSubscriber(rt, 1, e, &flushing{}); ch || !au {
		t.Fatalf("the digest's run: %v %v", ch, au)
	}
	if ch, au, w := perSubscriber(rt, 1, Event{Severity: "critical"}, nil); ch || au || w != 0 {
		t.Fatalf("critical: %v %v %v", ch, au, w)
	}
	rt.Steps[0].PerSubscriber = false
	if ch, au, w := perSubscriber(rt, 1, e, nil); ch || au || w != 0 {
		t.Fatalf("route digest: %v %v %v", ch, au, w)
	}
	if !channelsAfter(rt, 0) || channelsAfter(Route{Steps: []Step{{Kind: "digest"}, {Kind: "send", Audiences: []string{"a"}}}}, 0) {
		t.Fatal("channelsAfter")
	}
	if windowWords(3600) != "hour" || windowWords(14400) != "4 hours" || windowWords(900) != "15 minutes" {
		t.Fatal("windowWords")
	}
}

// Incidents' own alerts never open incidents, or an incident nobody could
// be paged for would open another about itself.
func TestEscalateSkipsIncidentAlerts(t *testing.T) {
	for _, c := range []struct {
		e    Event
		want bool
	}{
		{Event{SourceID: InternalSource, Type: "alert.incident_unrouted"}, true},
		{Event{SourceID: InternalSource, Type: "alert.incident"}, true},
		{Event{SourceID: InternalSource, Type: "alert.backup_failed"}, false},
		{Event{SourceID: "9d039984-fffb-492e-958e-b55b004ca5a1", Type: "alert.incident"}, false},
	} {
		if got := fromIncidents(c.e); got != c.want {
			t.Errorf("%s from %s: %v", c.e.Type, c.e.SourceID, got)
		}
	}
}
