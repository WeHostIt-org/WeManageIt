package tenancy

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
)

func TestCleanWebhookURL(t *testing.T) {
	if got, problem := cleanWebhookURL(" https://billing.example.com/hooks/wmi?x=1 "); problem != "" || got != "https://billing.example.com/hooks/wmi?x=1" {
		t.Fatalf("%q %q", got, problem)
	}
	if got, problem := cleanWebhookURL(""); got != "" || problem != "" {
		t.Fatalf("empty: %q %q", got, problem)
	}
	for _, bad := range []string{"http://billing.example.com/", "https://user:pw@billing.example.com/", "https:///path", "ftp://x", "https://billing.example.com/#frag", "javascript:alert(1)", "https://" + strings.Repeat("a", 500) + ".com"} {
		if _, problem := cleanWebhookURL(bad); problem == "" {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

func TestWebhookBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{1: 15 * time.Minute, 2: 30 * time.Minute, 3: time.Hour, 5: 4 * time.Hour, 6: 6 * time.Hour, 9: 6 * time.Hour} {
		if got := webhookBackoff(n); got != want {
			t.Fatalf("after %d: %v, want %v", n, got, want)
		}
	}
}

// TestBillingWebhooks: the cancelled signal is treated as overdue and
// queues a signed billing.status event; a closed month queues a
// usage.period event once; failures back off and are given up; the guard
// refuses loopback addresses; the source allow-list refuses other
// addresses.
func TestBillingWebhooks(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	const hookSecret = "wmiws_test-hook-secret"
	var mu sync.Mutex
	var got []map[string]any
	answer := 204
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ts, _ := strconv.ParseInt(r.Header.Get(TimestampHeader), 10, 64)
		if r.Header.Get(SignatureHeader) != SignBilling(hookSecret, ts, body) {
			t.Errorf("an event with a wrong signature: %s", body)
		}
		var e map[string]any
		_ = json.Unmarshal(body, &e)
		if r.Header.Get(EventHeader) != e["id"] {
			t.Errorf("event header %q for %v", r.Header.Get(EventHeader), e["id"])
		}
		mu.Lock()
		got = append(got, e)
		code := answer
		mu.Unlock()
		w.WriteHeader(code)
	}))
	defer srv.Close()
	guarded := webhookClient
	webhookClient = srv.Client()
	defer func() { webhookClient = guarded }()
	received := func(n int) []map[string]any {
		t.Helper()
		for i := 0; i < 100; i++ {
			mu.Lock()
			c := len(got)
			mu.Unlock()
			if c >= n {
				break
			}
			if err := m.DeliverEvents(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(got) != n {
			t.Fatalf("%d events received, want %d: %v", len(got), n, got)
		}
		return append([]map[string]any(nil), got...)
	}

	// Off: a signal queues nothing.
	if code, out := m.testSignal(t, signal("evt_w_000001", acmeLink, "cus_2", "", "overdue", time.Now()), signalCall{}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("%d %+v", code, out)
	}
	if n := count(t, db, `SELECT count(*) FROM tenant_billing_events`); n != 0 {
		t.Fatalf("%d events while the webhook is off", n)
	}
	exec(`UPDATE tenant_billing_settings SET webhook_on=true,webhook_url=$1,webhook_secret='sealed:`+hookSecret+`',webhook_period='2026-11'`, srv.URL)

	// Cancelled after overdue: the grace period keeps running from when
	// it began, and one signed event says so.
	_, before, _, _ := linkState(t, db, 2)
	if code, out := m.testSignal(t, signal("evt_w_000002", acmeLink, "cus_2", "", "cancelled", time.Now()), signalCall{}); code != 200 || out.Outcome != "applied" || out.Status != "cancelled" {
		t.Fatalf("%d %+v", code, out)
	}
	status, since, _, _ := linkState(t, db, 2)
	if status != "cancelled" || since == nil || before == nil || !since.Equal(*before) {
		t.Fatalf("cancelled: %s since %v (was %v)", status, since, before)
	}
	events := received(1)
	if e := events[0]; e["type"] != "billing.status" || e["billingStatus"] != "cancelled" || e["tenantId"] != float64(2) || e["customerRef"] != "cus_2" || e["cause"] != "signal" {
		t.Fatalf("event %v", e)
	}
	// Cancelled is suspended like overdue once the grace period passes.
	exec(`UPDATE tenant_billing_settings SET auto_suspend=true`)
	exec(`UPDATE tenant_billing_links SET overdue_since=now()-interval '30 days' WHERE tenant_id=2`)
	exec(`UPDATE tenant_billing_settings SET auto_since=now()-interval '30 days'`)
	if err := m.BillingOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, _, bs, ts := linkState(t, db, 2)
	if !bs || ts != "suspended" {
		t.Fatalf("cancelled after the grace period: billing suspended %v, tenant %s", bs, ts)
	}
	var reason string
	if err := db.QueryRow(ctx, `SELECT status_reason FROM tenants WHERE id=2`).Scan(&reason); err != nil || !strings.HasPrefix(reason, "Subscription cancelled") {
		t.Fatalf("reason %q %v", reason, err)
	}
	events = received(2)
	if e := events[1]; e["tenantStatus"] != "suspended" || e["billingSuspended"] != true || e["cause"] != "automatic" {
		t.Fatalf("suspension event %v", e)
	}
	// Nothing deleted.
	if n := count(t, db, `SELECT count(*) FROM tenants WHERE id=2`); n != 1 {
		t.Fatal("the tenant is gone")
	}

	// A closed month: one usage.period event per tenant with usage, once.
	exec(`INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT 3,d::date,'servers',2 FROM generate_series('2026-11-01'::date,'2026-11-30'::date,'1 day') d`)
	exec(`UPDATE tenant_billing_settings SET webhook_period='2026-10'`)
	december := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for range 2 {
		if err := m.QueuePeriods(ctx, december); err != nil {
			t.Fatal(err)
		}
	}
	events = received(3)
	e := events[2]
	tenantPart, _ := e["tenant"].(map[string]any)
	if e["type"] != "usage.period" || e["period"] != "2026-11" || e["from"] != "2026-11-01" || e["to"] != "2026-11-30" || tenantPart["tenantId"] != float64(3) || tenantPart["subscriptionRef"] != "sub_3" {
		t.Fatalf("period event %v", e)
	}
	if strings.Contains(mustJSON(t, e), "Globex") {
		t.Fatalf("a name in the period event: %v", e)
	}

	// The receiver failing: tries back off and end after webhookAttempts.
	mu.Lock()
	answer = 500
	mu.Unlock()
	exec(`UPDATE tenants SET status='active' WHERE id=3`)
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := queueStatus(ctx, tx, 3, "staff"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.DeliverEvents(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var next time.Time
	var lastError string
	if err := db.QueryRow(ctx, `SELECT attempts,next_at,last_error FROM tenant_billing_events WHERE tenant_id=3 AND kind='billing.status'`).Scan(&attempts, &next, &lastError); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || time.Until(next) < 10*time.Minute || lastError != "The receiver answered 500" {
		t.Fatalf("after a failure: %d attempts, next in %v, %q", attempts, time.Until(next), lastError)
	}
	exec(`UPDATE tenant_billing_events SET attempts=$1,next_at=now() WHERE tenant_id=3 AND kind='billing.status'`, webhookAttempts-1)
	for i := 0; i < 50 && count(t, db, `SELECT count(*) FROM tenant_billing_events WHERE failed_at IS NOT NULL`) == 0; i++ {
		if err := m.DeliverEvents(ctx, time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := count(t, db, `SELECT count(*) FROM tenant_billing_events WHERE failed_at IS NOT NULL`); n != 1 {
		t.Fatalf("%d events given up, want 1", n)
	}
	state, err := webhookState(ctx, db)
	if err != nil || state.Failed != 1 || state.Pending != 0 || !state.On || !state.SecretSet {
		t.Fatalf("state %+v %v", state, err)
	}

	// The guard: Core never sends to a loopback address.
	webhookClient = guarded
	if _, problem := sendEvent(ctx, srv.URL, hookSecret, "wmibe_1", []byte(`{}`)); !strings.Contains(problem, "blocked") {
		t.Fatalf("loopback was not refused: %q", problem)
	}

	// The signal source allow-list.
	exec(`UPDATE tenant_billing_settings SET signal_sources='{198.51.100.0/24}'`)
	if code, out := m.testSignal(t, signal("evt_w_000003", globexLink, "cus_3", "sub_3", "overdue", time.Now()), signalCall{}); code != 403 || out.Error != "This address may not send billing signals" {
		t.Fatalf("from outside the allow-list: %d %+v", code, out)
	}
	if code, out := m.testSignal(t, signal("evt_w_000004", globexLink, "cus_3", "sub_3", "overdue", time.Now()), signalCall{from: "198.51.100.7:4000"}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("from the allow-list: %d %+v", code, out)
	}
	var reasonRefused string
	if err := db.QueryRow(ctx, `SELECT last_refused_reason FROM tenant_billing_settings`).Scan(&reasonRefused); err != nil || reasonRefused != "source" {
		t.Fatalf("refused reason %q %v", reasonRefused, err)
	}

	// A full queue: a closed month whose event is dropped is not marked
	// sent, and platform staff are told; once there is room it is sent.
	var notices []string
	m.Notify = func(_ context.Context, key, level, title, message string, _ map[string]string) error {
		notices = append(notices, key+" "+title)
		return nil
	}
	exec(`UPDATE tenant_billing_events SET failed_at=NULL,delivered_at=NULL`)
	full := int64(count(t, db, `SELECT count(*) FROM tenant_billing_events`))
	savedMax := webhookQueueMax
	webhookQueueMax = full
	defer func() { webhookQueueMax = savedMax }()
	exec(`UPDATE tenant_billing_settings SET webhook_period='2026-10'`)
	if err := m.QueuePeriods(ctx, december); err != nil {
		t.Fatal(err)
	}
	var period string
	if err := db.QueryRow(ctx, `SELECT webhook_period FROM tenant_billing_settings`).Scan(&period); err != nil || period != "2026-10" {
		t.Fatalf("a month with a dropped event was marked sent: %q %v", period, err)
	}
	if n := int64(count(t, db, `SELECT count(*) FROM tenant_billing_events`)); n != full {
		t.Fatalf("%d events queued past the limit of %d", n, full)
	}
	if len(notices) != 1 || notices[0] != "tenant-billing:webhook-full Billing Webhook Queue Full" {
		t.Fatalf("staff not told about the dropped event: %v", notices)
	}
	webhookQueueMax = full + 10
	if err := m.QueuePeriods(ctx, december); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT webhook_period FROM tenant_billing_settings`).Scan(&period); err != nil || period != "2026-11" {
		t.Fatalf("the month was not sent once there was room: %q %v", period, err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
