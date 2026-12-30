package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestSignBilling checks the worked example in docs/BILLING-INTEGRATION.md:
// the same secret, timestamp and body give the documented signature.
func TestSignBilling(t *testing.T) {
	body := `{"id":"evt_0001","link":"wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa","customer":"cus_42","subscription":"","status":"overdue","occurredAt":"2026-12-01T09:00:00Z"}`
	got := SignBilling("wmibs_example-secret-do-not-use", 1796115600, []byte(body))
	const want = "v1=" + docSignature
	if got != want {
		t.Fatalf("signature %s, the documentation says %s", got, want)
	}
	if SignBilling("wmibs_example-secret-do-not-use", 1796115601, []byte(body)) == got {
		t.Fatal("the timestamp is not signed")
	}
}

// docSignature is the worked example's signature, as the integration guide
// prints it.
const docSignature = "39b13545cd556bc54889e7396d9eccc2ab9e653cb4e877058e001f3f0d5f2450"

// TestSignalLimiter: 60 a minute from one address, 300 from all, and a new
// minute starts again.
func TestSignalLimiter(t *testing.T) {
	var l signalLimiter
	now := time.Unix(1764579600, 0)
	for i := 0; i < signalPerSource; i++ {
		if !l.allow("a", now) {
			t.Fatalf("signal %d refused", i+1)
		}
	}
	if l.allow("a", now) {
		t.Fatal("the 61st signal from one address passed")
	}
	n := 0
	for i := 0; i < 1000; i++ {
		if l.allow(strconv.Itoa(i), now) {
			n++
		}
	}
	if total := n + signalPerSource; total != signalPerCore-1 {
		// One more was counted for "a" (refused) within the 300.
		t.Fatalf("%d signals passed in a minute, want %d", total, signalPerCore-1)
	}
	if !l.allow("a", now.Add(time.Minute)) {
		t.Fatal("a new minute did not start again")
	}
}

// TestBillingRouteRoles: the allow-list says who reads a tenant's usage
// and billing status, the same rule as the handlers (Owners, Admins and
// Billing members), so the gate refuses Operators and Viewers itself and
// the isolation tests assert the real rule.
func TestBillingRouteRoles(t *testing.T) {
	for _, pattern := range []string{"GET /api/tenant/usage", "GET /api/tenant/billing"} {
		r := httptest.NewRequest("GET", strings.TrimPrefix(pattern, "GET "), nil)
		route, open := openRoute(r)
		if !open || route.min != "billing" {
			t.Fatalf("%s: open %v, min %q", pattern, open, route.min)
		}
		for _, role := range append(Roles, "", "platform") {
			if roleAllows(role, route.min) != seesUsage(role) {
				t.Errorf("%s: the gate and the handler disagree on %q", pattern, role)
			}
		}
	}
	if roleAllows("operator", "billing") || roleAllows("viewer", "billing") || !roleAllows("billing", "viewer") || roleAllows("billing", "operator") {
		t.Fatal("roleAllows")
	}
}

const testSecret = "wmibs_test-secret"

// billingModule is a tenancy schema with tenants 2 (acme) and 3 (globex),
// each with a billing link, signals on and a signing secret.
func billingModule(t *testing.T) (*Module, *pgxpool.Pool) {
	t.Helper()
	db := testDB(t)
	ctx := context.Background()
	if _, err := Adopt(ctx, db); err != nil {
		t.Fatal(err)
	}
	m := &Module{DB: db,
		Seal: func(s string) string { return "sealed:" + s },
		Open: func(s string) (string, error) {
			if !strings.HasPrefix(s, "sealed:") {
				return "", errors.New("not sealed")
			}
			return strings.TrimPrefix(s, "sealed:"), nil
		}}
	for _, sql := range []string{
		`INSERT INTO tenants(id,slug,name) VALUES(2,'acme','Acme'),(3,'globex','Globex')`,
		`UPDATE tenant_billing_settings SET signals=true,secret='sealed:` + testSecret + `',secret_set_at=now()`,
		`INSERT INTO tenant_billing_links(tenant_id,link,customer_ref) VALUES(2,'wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa','cus_2')`,
		`INSERT INTO tenant_billing_links(tenant_id,link,customer_ref,subscription_ref) VALUES(3,'wmibl_bbbbbbbbbbbbbbbbbbbbbbbbbb','cus_3','sub_3')`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	return m, db
}

type signalCall struct {
	secret string
	ts     int64
	sig    string
	from   string
	// header, when set, replaces the timestamp and signature headers as
	// they are, several values included.
	header map[string][]string
}

func (m *Module) testSignal(t *testing.T, body string, c signalCall) (int, SignalResult) {
	t.Helper()
	if c.secret == "" {
		c.secret = testSecret
	}
	if c.ts == 0 {
		c.ts = time.Now().Unix()
	}
	if c.sig == "" {
		c.sig = SignBilling(c.secret, c.ts, []byte(body))
	}
	r := httptest.NewRequest("POST", SignalPath, strings.NewReader(body))
	if c.from != "" {
		r.RemoteAddr = c.from
	}
	r.Header.Set(TimestampHeader, strconv.FormatInt(c.ts, 10))
	r.Header.Set(SignatureHeader, c.sig)
	if c.header != nil {
		r.Header.Del(TimestampHeader)
		r.Header.Del(SignatureHeader)
		for k, v := range c.header {
			r.Header[http.CanonicalHeaderKey(k)] = v
		}
	}
	w := httptest.NewRecorder()
	m.BillingSignal(w, r)
	var out SignalResult
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Error == "" {
		var e struct{ Error string }
		_ = json.Unmarshal(w.Body.Bytes(), &e)
		out.Error = e.Error
	}
	return w.Code, out
}

func signal(id, link, customer, subscription, status string, at time.Time) string {
	b, _ := json.Marshal(SignalBody{ID: id, Link: link, Customer: customer, Subscription: subscription, Status: status, OccurredAt: at.UTC()})
	return string(b)
}

const (
	acmeLink   = "wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	globexLink = "wmibl_bbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func linkState(t *testing.T, db *pgxpool.Pool, id int) (status string, since *time.Time, billingSuspended bool, tenantStatus string) {
	t.Helper()
	if err := db.QueryRow(context.Background(), `SELECT l.status,l.overdue_since,l.billing_suspended,t.status FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id WHERE l.tenant_id=$1`, id).Scan(&status, &since, &billingSuspended, &tenantStatus); err != nil {
		t.Fatal(err)
	}
	return
}

// TestBillingSignals tries every way a signal can be wrong, and the ways
// it is right exactly once.
func TestBillingSignals(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	now := time.Now()
	good := signal("evt_good_0001", acmeLink, "cus_2", "", "overdue", now.Add(-time.Hour))
	refusedCount := func() int64 {
		var n int64
		if err := db.QueryRow(ctx, `SELECT refused FROM tenant_billing_settings`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	signals := func() int {
		return count(t, db, `SELECT count(*) FROM tenant_billing_signals`)
	}

	// Refused before the signature counts: nothing is recorded but a count.
	for name, c := range map[string]signalCall{
		"bad signature":     {sig: "v1=" + strings.Repeat("0", 64)},
		"other secret":      {secret: "wmibs_guessed"},
		"no signature":      {sig: " "},
		"stale timestamp":   {ts: now.Add(-6 * time.Minute).Unix()},
		"future timestamp":  {ts: now.Add(6 * time.Minute).Unix()},
		"signed for a past": {ts: now.Add(-6 * time.Minute).Unix(), secret: testSecret},
	} {
		if code, out := m.testSignal(t, good, c); code != 401 {
			t.Errorf("%s: %d %+v", name, code, out)
		}
	}
	if n := refusedCount(); n != 6 || signals() != 0 {
		t.Fatalf("refused %d, recorded %d", n, signals())
	}
	// A signature over another body (the body changed in transit).
	ts := now.Unix()
	if code, _ := m.testSignal(t, strings.Replace(good, "overdue", "current", 1), signalCall{ts: ts, sig: SignBilling(testSecret, ts, []byte(good))}); code != 401 {
		t.Fatalf("a changed body: %d", code)
	}
	// Oversized.
	big := `{"id":"evt_big_00001","pad":"` + strings.Repeat("x", 9000) + `"}`
	if code, _ := m.testSignal(t, big, signalCall{}); code != 413 {
		t.Fatalf("an oversized body: %d", code)
	}
	// Signed but malformed: unknown fields (a try at changing the
	// reference), duplicate keys, bad values.
	for name, body := range map[string]string{
		"new reference field": `{"id":"evt_bad_00001","link":"` + acmeLink + `","customer":"cus_2","subscription":"","status":"current","occurredAt":"` + now.UTC().Format(time.RFC3339) + `","customerRef":"cus_3"}`,
		"tenant field":        `{"id":"evt_bad_00002","link":"` + acmeLink + `","customer":"cus_2","subscription":"","status":"current","occurredAt":"` + now.UTC().Format(time.RFC3339) + `","tenant":3}`,
		"duplicate key":       `{"id":"evt_bad_00003","link":"` + acmeLink + `","link":"` + globexLink + `","customer":"cus_2","subscription":"","status":"current","occurredAt":"` + now.UTC().Format(time.RFC3339) + `"}`,
		"bad status":          signal("evt_bad_00004", acmeLink, "cus_2", "", "deleted", now),
		"short id":            signal("e1", acmeLink, "cus_2", "", "overdue", now),
		"future occurrence":   signal("evt_bad_00005", acmeLink, "cus_2", "", "overdue", now.Add(time.Hour)),
		"no occurrence":       `{"id":"evt_bad_00006","link":"` + acmeLink + `","customer":"cus_2","subscription":"","status":"overdue"}`,
		"two documents":       good + good,
	} {
		if code, out := m.testSignal(t, body, signalCall{}); code != 400 {
			t.Errorf("%s: %d %+v", name, code, out)
		}
	}
	if signals() != 0 {
		t.Fatal("a malformed signal was recorded")
	}

	// Unknown references, and references of another tenant, get one answer
	// and change nothing.
	for name, body := range map[string]string{
		"unknown link":               signal("evt_ref_00001", "wmibl_cccccccccccccccccccccccccc", "cus_2", "", "overdue", now),
		"acme's link, globex's ref":  signal("evt_ref_00002", acmeLink, "cus_3", "sub_3", "overdue", now),
		"globex's link, acme's ref":  signal("evt_ref_00003", globexLink, "cus_2", "", "overdue", now),
		"globex without its sub":     signal("evt_ref_00004", globexLink, "cus_3", "", "overdue", now),
		"acme with a sub":            signal("evt_ref_00005", acmeLink, "cus_2", "sub_3", "overdue", now),
		"a tenant id as link":        signal("evt_ref_00006", "2", "cus_2", "", "overdue", now),
		"a slug as link":             signal("evt_ref_00007", "acme", "cus_2", "", "overdue", now),
		"case changed customer ref":  signal("evt_ref_00008", acmeLink, "CUS_2", "", "overdue", now),
		"empty reference everywhere": signal("evt_ref_00009", "", "", "", "overdue", now),
	} {
		code, out := m.testSignal(t, body, signalCall{})
		if code != 404 || out.Error != unknownReference {
			t.Errorf("%s: %d %+v", name, code, out)
		}
	}
	for _, id := range []int{2, 3} {
		if status, _, _, _ := linkState(t, db, id); status != "current" {
			t.Fatalf("tenant %d is %s after refused signals", id, status)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM tenant_billing_signals WHERE outcome='refused' AND tenant_id IS NULL`); n != 9 {
		t.Fatalf("%d refused signals recorded, want 9", n)
	}
	if n := count(t, db, `SELECT count(*) FROM audit WHERE action='tenancy.billing.signal' AND tenant_id<>1`); n != 0 {
		t.Fatalf("a refused signal reached a tenant's trail: %d", n)
	}

	// The good signal: applied once. The grace period starts now, whatever
	// occurredAt says.
	code, out := m.testSignal(t, good, signalCall{})
	if code != 200 || out.Outcome != "applied" || out.Status != "overdue" {
		t.Fatalf("good signal: %d %+v", code, out)
	}
	status, since, _, _ := linkState(t, db, 2)
	if status != "overdue" || since == nil || time.Since(*since) > time.Minute {
		t.Fatalf("acme %s since %v", status, since)
	}
	first := *since
	// Replayed: the same answer, nothing changes.
	for i := 0; i < 3; i++ {
		code, out = m.testSignal(t, good, signalCall{})
		if code != 200 || out.Outcome != "duplicate" || out.Original != "applied" {
			t.Fatalf("replay: %d %+v", code, out)
		}
	}
	if _, since, _, _ = linkState(t, db, 2); !since.Equal(first) {
		t.Fatal("a replay moved the grace period")
	}
	// The same ID with another body.
	if code, out = m.testSignal(t, signal("evt_good_0001", acmeLink, "cus_2", "", "current", now), signalCall{}); code != 409 {
		t.Fatalf("an ID reused for another signal: %d %+v", code, out)
	}
	// Overdue again: unchanged, the grace period stays.
	if code, out = m.testSignal(t, signal("evt_good_0002", acmeLink, "cus_2", "", "overdue", now), signalCall{}); code != 200 || out.Outcome != "unchanged" {
		t.Fatalf("overdue twice: %d %+v", code, out)
	}
	// An older signal than one applied is ignored.
	if code, out = m.testSignal(t, signal("evt_old_00001", acmeLink, "cus_2", "", "current", now.Add(-48*time.Hour)), signalCall{}); code != 200 || out.Outcome != "ignored" {
		t.Fatalf("an older signal: %d %+v", code, out)
	}
	if status, _, _, _ = linkState(t, db, 2); status != "overdue" {
		t.Fatal("an older signal was applied")
	}
	// Globex is untouched by everything acme got.
	if status, _, _, _ = linkState(t, db, 3); status != "current" {
		t.Fatal("acme's signal reached globex")
	}
	// Audit: the platform's trail has every signal that passed the
	// signature; acme's trail has the one that changed its status, without
	// the signal's references.
	if n := count(t, db, `SELECT count(*) FROM audit WHERE action='tenancy.billing.signal' AND tenant_id=1`); n != 9+3 {
		t.Fatalf("platform trail: %d signal entries, want 12", n)
	}
	var detail string
	if err := db.QueryRow(ctx, `SELECT details::text FROM audit WHERE action='tenancy.billing.signal' AND tenant_id=2`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail, "cus_") || strings.Contains(detail, "wmibl_") || strings.Contains(detail, "evt_") {
		t.Fatalf("acme's trail shows references: %s", detail)
	}
	if n := count(t, db, `SELECT count(*) FROM audit WHERE tenant_id=3`); n != 0 {
		t.Fatalf("globex's trail has %d entries", n)
	}

	// Rotation: the secret before is accepted for its overlap only.
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_settings SET previous_secret=secret,previous_until=now()+interval '1 hour',secret='sealed:wmibs_new'`); err != nil {
		t.Fatal(err)
	}
	if code, out = m.testSignal(t, signal("evt_rot_00001", globexLink, "cus_3", "sub_3", "overdue", now), signalCall{}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("the secret before, within its overlap: %d %+v", code, out)
	}
	if code, out = m.testSignal(t, signal("evt_rot_00002", globexLink, "cus_3", "sub_3", "overdue", now), signalCall{secret: "wmibs_new"}); code != 200 {
		t.Fatalf("the new secret: %d %+v", code, out)
	}
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_settings SET previous_until=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if code, _ = m.testSignal(t, signal("evt_rot_00003", globexLink, "cus_3", "sub_3", "overdue", now), signalCall{}); code != 401 {
		t.Fatalf("the secret before, after its overlap: %d", code)
	}

	// Signals off: the route answers as if it did not exist.
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_settings SET signals=false`); err != nil {
		t.Fatal(err)
	}
	if code, _ = m.testSignal(t, signal("evt_off_00001", acmeLink, "cus_2", "", "current", now), signalCall{secret: "wmibs_new"}); code != 404 {
		t.Fatalf("signals off: %d", code)
	}
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_settings SET signals=true`); err != nil {
		t.Fatal(err)
	}

	// A flood from one address: 60 a minute pass the limiter, the rest are
	// refused before the body is read, and nothing is recorded for them.
	m.signals = signalLimiter{}
	before := signals()
	limited := 0
	for i := 0; i < 100; i++ {
		code, _ := m.testSignal(t, signal(fmt.Sprintf("evt_flood_%04d", i), "wmibl_dddddddddddddddddddddddddd", "cus_x", "", "overdue", now), signalCall{secret: "wmibs_new", from: "198.51.100.7:4000"})
		if code == 429 {
			limited++
		}
	}
	// The minute may roll over during the loop; at least the excess of one
	// minute is refused.
	if limited < 100-2*signalPerSource || limited > 100-signalPerSource {
		t.Fatalf("%d of 100 limited", limited)
	}
	if got := signals() - before; got != 100-limited {
		t.Fatalf("%d flood signals recorded, %d passed the limiter", got, 100-limited)
	}
}

// TestSignalHeaders: the timestamp and the signature are read from exactly
// one header each, in exactly one form. A sign, a space, a fraction, a
// leading zero, a second header or a list of signatures is refused before
// anything is recorded, even when one of the values would verify; the hex
// digest may be in either case.
func TestSignalHeaders(t *testing.T) {
	m, db := billingModule(t)
	now := time.Now()
	ts := now.Unix()
	tss := strconv.FormatInt(ts, 10)
	body := signal("evt_hdr_0001", acmeLink, "cus_2", "", "overdue", now)
	sig := SignBilling(testSecret, ts, []byte(body))
	other := SignBilling("wmibs_other", ts, []byte(body))
	h := func(ts []string, sig []string) map[string][]string {
		out := map[string][]string{}
		if ts != nil {
			out[TimestampHeader] = ts
		}
		if sig != nil {
			out[SignatureHeader] = sig
		}
		return out
	}
	for name, hdr := range map[string]map[string][]string{
		"no timestamp":            h(nil, []string{sig}),
		"two timestamps":          h([]string{tss, tss}, []string{sig}),
		"plus sign":               h([]string{"+" + tss}, []string{sig}),
		"leading zero":            h([]string{"0" + tss}, []string{sig}),
		"spaces":                  h([]string{" " + tss + " "}, []string{sig}),
		"fraction":                h([]string{tss + ".0"}, []string{sig}),
		"exponent":                h([]string{"1.7e9"}, []string{sig}),
		"huge":                    h([]string{"99999999999999999999"}, []string{sig}),
		"negative":                h([]string{"-" + tss}, []string{sig}),
		"no signature":            h([]string{tss}, nil),
		"two signatures":          h([]string{tss}, []string{sig, other}),
		"a list of signatures":    h([]string{tss}, []string{other + "," + sig}),
		"no version":              h([]string{tss}, []string{strings.TrimPrefix(sig, "v1=")}),
		"another version":         h([]string{tss}, []string{"v2=" + strings.TrimPrefix(sig, "v1=")}),
		"spaces around signature": h([]string{tss}, []string{" " + sig}),
		"short signature":         h([]string{tss}, []string{sig[:len(sig)-2]}),
		"long signature":          h([]string{tss}, []string{sig + "00"}),
		"not hex":                 h([]string{tss}, []string{sig[:len(sig)-1] + "g"}),
	} {
		if code, out := m.testSignal(t, body, signalCall{header: hdr}); code != 401 {
			t.Errorf("%s: %d %+v", name, code, out)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM tenant_billing_signals`); n != 0 {
		t.Fatalf("%d signals recorded from refused headers", n)
	}
	if n := count(t, db, `SELECT count(*) FROM audit`); n != 0 {
		t.Fatalf("%d audit entries from refused headers", n)
	}
	// The one right form, in upper-case hex too.
	if code, out := m.testSignal(t, body, signalCall{header: h([]string{tss}, []string{"v1=" + strings.ToUpper(strings.TrimPrefix(sig, "v1="))})}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("upper-case hex: %d %+v", code, out)
	}
}

// TestBillingSuspension: automatic suspension is off by default, waits for
// the grace period, acts once per overdue period, gives way to a hold and to
// a manual resume, is undone by a current signal only when billing made it,
// and is audited.
func TestBillingSuspension(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	once := func() {
		t.Helper()
		if err := m.BillingOnce(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_settings SET auto_suspend=DEFAULT,grace_days=DEFAULT`); err != nil {
		t.Fatal(err)
	}
	var auto bool
	var grace int
	if err := db.QueryRow(ctx, `SELECT auto_suspend,grace_days FROM tenant_billing_settings`).Scan(&auto, &grace); err != nil || auto || grace != 14 {
		t.Fatalf("defaults: automatic suspension %v, grace %d (%v)", auto, grace, err)
	}
	// Overdue for a year: still nothing while automatic suspension is off.
	if code, out := m.testSignal(t, signal("evt_s_000001", acmeLink, "cus_2", "", "overdue", time.Now()), signalCall{}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("%d %+v", code, out)
	}
	exec(`UPDATE tenant_billing_links SET overdue_since=now()-interval '365 days' WHERE tenant_id=2`)
	once()
	if _, _, _, ts := linkState(t, db, 2); ts != "active" {
		t.Fatal("suspended while automatic suspension is off")
	}
	// On, with 14 days' grace: 13 days overdue is not yet, 15 is.
	exec(`UPDATE tenant_billing_settings SET auto_suspend=true`)
	exec(`UPDATE tenant_billing_links SET overdue_since=now()-interval '13 days' WHERE tenant_id=2`)
	once()
	if _, _, _, ts := linkState(t, db, 2); ts != "active" {
		t.Fatal("suspended within the grace period")
	}
	exec(`UPDATE tenant_billing_links SET overdue_since=now()-interval '15 days' WHERE tenant_id=2`)
	once()
	once()
	_, _, bs, ts := linkState(t, db, 2)
	if ts != "suspended" || !bs {
		t.Fatalf("after the grace period: tenant %s, billing suspended %v", ts, bs)
	}
	if n := count(t, db, `SELECT count(*) FROM audit WHERE action='tenancy.billing.suspend'`); n != 2 {
		t.Fatalf("%d suspension entries, want one in each trail", n)
	}
	var reason, by string
	if err := db.QueryRow(ctx, `SELECT status_reason,status_changed_by FROM tenants WHERE id=2`).Scan(&reason, &by); err != nil || !strings.HasPrefix(reason, "Payment overdue since ") || by != autoActor {
		t.Fatalf("reason %q by %q (%v)", reason, by, err)
	}
	// Nothing was deleted: the tenant, its link and its rows stay.
	if n := count(t, db, `SELECT count(*) FROM tenants WHERE id=2`); n != 1 {
		t.Fatal("the tenant is gone")
	}
	if status, _, _, _ := linkState(t, db, 3); status != "current" {
		t.Fatal("globex changed")
	}

	// A manual resume overrides it for this overdue period.
	exec(`UPDATE tenants SET status='active' WHERE id=2`)
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := clearBillingSuspension(ctx, tx, 2); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	once()
	if _, _, _, ts := linkState(t, db, 2); ts != "active" {
		t.Fatal("suspended again in the same overdue period after a manual resume")
	}
	// Paid, then overdue again: a new period, suspended again after grace.
	if code, out := m.testSignal(t, signal("evt_s_000002", acmeLink, "cus_2", "", "current", time.Now()), signalCall{}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("%d %+v", code, out)
	}
	if code, out := m.testSignal(t, signal("evt_s_000003", acmeLink, "cus_2", "", "overdue", time.Now()), signalCall{}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("%d %+v", code, out)
	}
	exec(`UPDATE tenant_billing_links SET overdue_since=now()-interval '20 days' WHERE tenant_id=2`)
	// A hold postpones it.
	exec(`UPDATE tenant_billing_links SET hold_until=now()+interval '7 days' WHERE tenant_id=2`)
	once()
	if _, _, _, ts := linkState(t, db, 2); ts != "active" {
		t.Fatal("suspended during a hold")
	}
	exec(`UPDATE tenant_billing_links SET hold_until=now()-interval '1 second' WHERE tenant_id=2`)
	once()
	if _, _, bs, ts := linkState(t, db, 2); ts != "suspended" || !bs {
		t.Fatal("not suspended once the hold ended")
	}
	// Payment resumes what billing suspended.
	code, out := m.testSignal(t, signal("evt_s_000004", acmeLink, "cus_2", "", "current", time.Now()), signalCall{})
	if code != 200 || out.Outcome != "applied" || out.Status != "current" {
		t.Fatalf("%d %+v", code, out)
	}
	if _, _, bs, ts := linkState(t, db, 2); ts != "active" || bs {
		t.Fatalf("after payment: %s, billing suspended %v", ts, bs)
	}
	// A suspension platform staff made is never lifted by a signal.
	exec(`UPDATE tenants SET status='suspended',status_reason='Abuse report',status_changed_by='staff' WHERE id=3`)
	if code, out := m.testSignal(t, signal("evt_s_000005", globexLink, "cus_3", "sub_3", "overdue", time.Now()), signalCall{}); code != 200 {
		t.Fatalf("%d %+v", code, out)
	}
	if code, out := m.testSignal(t, signal("evt_s_000006", globexLink, "cus_3", "sub_3", "current", time.Now()), signalCall{}); code != 200 || out.Outcome != "applied" {
		t.Fatalf("%d %+v", code, out)
	}
	if _, _, _, ts := linkState(t, db, 3); ts != "suspended" {
		t.Fatal("a payment signal lifted a suspension staff made")
	}
	// An archived tenant ignores signals.
	exec(`UPDATE tenants SET status='archived' WHERE id=3`)
	if code, out := m.testSignal(t, signal("evt_s_000007", globexLink, "cus_3", "sub_3", "overdue", time.Now()), signalCall{}); code != 200 || out.Outcome != "ignored" {
		t.Fatalf("archived: %d %+v", code, out)
	}
}

// TestBillingSuspensionBrakes: turning automatic suspension on restarts the
// grace period instead of suspending long-overdue tenants at once, and no
// more than defaultBrake tenants are suspended automatically in 24
// hours, whatever the billing system says, with one alert to platform
// staff.
func TestBillingSuspensionBrakes(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var alerts []string
	m.Notify = func(_ context.Context, key, level, title, message string, _ map[string]string) error {
		alerts = append(alerts, key+" "+level)
		return nil
	}
	once := func(at time.Time) {
		t.Helper()
		if err := m.BillingOnce(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	suspended := func() int {
		return count(t, db, `SELECT count(*) FROM tenants WHERE status='suspended'`)
	}
	// Twenty more tenants; all 22 overdue for a year.
	exec(`INSERT INTO tenants(id,slug,name) SELECT i,'t'||i,'T'||i FROM generate_series(10,29) i`)
	exec(`INSERT INTO tenant_billing_links(tenant_id,link,customer_ref) SELECT i,'wmibl_'||lpad(chr(87+i),26,'z'),'cus_'||i FROM generate_series(10,29) i`)
	exec(`UPDATE tenant_billing_links SET status='overdue',overdue_since=now()-interval '365 days'`)

	// Turned on now (as PutBillingSettings does): the grace period restarts,
	// so nobody is suspended today, and suspendsAt says when they would be.
	exec(`UPDATE tenant_billing_settings SET auto_suspend=true,grace_days=14,auto_since=now()`)
	once(time.Now())
	if n := suspended(); n != 0 {
		t.Fatalf("%d tenants suspended the moment automatic suspension was turned on", n)
	}
	l, err := m.linkOf(ctx, db, 2)
	if err != nil || l.SuspendsAt == nil || time.Until(*l.SuspendsAt) < 13*24*time.Hour {
		t.Fatalf("suspendsAt %v (%v), want 14 days from now", l.SuspendsAt, err)
	}
	once(time.Now().Add(13 * 24 * time.Hour))
	if n := suspended(); n != 0 {
		t.Fatalf("%d tenants suspended within the restarted grace period", n)
	}

	// Past it: the brake lets ten through, the longest overdue first, and
	// tells staff once.
	exec(`UPDATE tenant_billing_links SET overdue_since=overdue_since+make_interval(secs=>tenant_id)`)
	later := time.Now().Add(15 * 24 * time.Hour)
	once(later)
	if n := suspended(); n != defaultBrake {
		t.Fatalf("%d tenants suspended in one round, want the cap of %d", n, defaultBrake)
	}
	if n := count(t, db, `SELECT count(*) FROM tenants WHERE status='suspended' AND id IN (2,3)`); n != 2 {
		t.Fatal("the brake did not suspend the longest overdue first")
	}
	if len(alerts) != 11 || alerts[10] != "tenant-billing:brake critical" {
		t.Fatalf("alerts %v, want ten suspensions and one brake", alerts)
	}
	once(later.Add(time.Hour))
	once(later.Add(2 * time.Hour))
	if n := suspended(); n != defaultBrake || len(alerts) != 11 {
		t.Fatalf("within the day: %d suspended, %d alerts", suspended(), len(alerts))
	}
	// A day later the next ten.
	once(later.Add(25 * time.Hour))
	if n := suspended(); n != 2*defaultBrake {
		t.Fatalf("a day later %d suspended, want %d", n, 2*defaultBrake)
	}
	// The reminder to decide comes review_days after each suspension, once,
	// and changes nothing itself.
	alerts = nil
	exec(`UPDATE tenant_billing_settings SET auto_suspend=false`)
	day := 24 * time.Hour
	once(later.Add(40 * day))
	reviews := func() (n int) {
		for _, a := range alerts {
			if strings.HasPrefix(a, "tenant-billing-review:") {
				n++
			}
		}
		return n
	}
	if reviews() != 0 {
		t.Fatalf("reminded while the reminder is off: %v", alerts)
	}
	exec(`UPDATE tenant_billing_settings SET review_days=30`)
	if l, err := m.linkOf(ctx, db, 2); err != nil || l.ReviewAt == nil || l.ReviewAt.Sub(later.Add(30*day)).Abs() > time.Second {
		t.Fatalf("reviewAt %v (%v), want 30 days after the suspension", l.ReviewAt, err)
	}
	before := suspended()
	once(later.Add(29 * day))
	if reviews() != 0 {
		t.Fatal("reminded a day early")
	}
	exec(`UPDATE tenants SET status='active' WHERE id=3`)
	exec(`UPDATE tenant_billing_links SET billing_suspended=false WHERE tenant_id=3`)
	once(later.Add(30*day + time.Hour))
	once(later.Add(30*day + 2*time.Hour))
	if n := reviews(); n != defaultBrake-1 {
		t.Fatalf("%d reminders, want one for each of the %d still suspended", n, defaultBrake-1)
	}
	if n := count(t, db, `SELECT count(*) FROM tenants WHERE status='archived'`); n != 0 || before == 0 {
		t.Fatal("a reminder archived a tenant")
	}
	exec(`UPDATE tenants SET status='suspended' WHERE id=3`)
	exec(`UPDATE tenant_billing_links SET billing_suspended=true,acted_for=overdue_since`)
	// Turned off: nothing more, however long.
	exec(`UPDATE tenant_billing_settings SET auto_suspend=false`)
	once(later.Add(60 * 24 * time.Hour))
	if n := suspended(); n != 2*defaultBrake {
		t.Fatalf("off: %d suspended", n)
	}
}

// TestUsageExport: the export's figures are tenant_usage_daily's, summed as
// documented, for the period asked and the tenants asked; ids and numbers
// only.
func TestUsageExport(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// Acme: servers 2 to 5 over November and early December; Flow runs per
	// day; AI tokens month to date. Globex: one day of servers. The
	// platform: rows that must never show.
	exec(`INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT 2,d::date,'servers',2+(extract(day FROM d)::int % 4) FROM generate_series('2026-11-01'::date,'2026-12-05'::date,'1 day') d`)
	exec(`INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT 2,d::date,'flow_runs',extract(day FROM d)::int FROM generate_series('2026-11-01'::date,'2026-12-05'::date,'1 day') d`)
	exec(`INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT 2,d::date,'ai_tokens',100*extract(day FROM d)::int FROM generate_series('2026-11-01'::date,'2026-12-05'::date,'1 day') d`)
	exec(`INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) VALUES(3,'2026-11-15','servers',7),(1,'2026-11-15','servers',99)`)
	exec(`INSERT INTO tenant_plans(id,name,limits) VALUES(5,'Small','{}')`)
	exec(`INSERT INTO tenant_quotas(tenant_id,plan_id) VALUES(2,5)`)

	run := func(from, to string, only int64) UsageExport {
		t.Helper()
		f, _ := time.Parse(time.DateOnly, from)
		to2, _ := time.Parse(time.DateOnly, to)
		out, err := m.usageExport(context.Background(), f, to2, only, 0, exportPage)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := func(from, to string, tenantID int64, kind string) (days, max, last, sum int64, monthMax int64) {
		t.Helper()
		if err := db.QueryRow(ctx, `SELECT count(*),COALESCE(max(value),0),COALESCE((array_agg(value ORDER BY day DESC))[1],0),COALESCE(sum(value),0)::bigint
 FROM tenant_usage_daily WHERE tenant_id=$1 AND kind=$2 AND day BETWEEN $3::date AND $4::date`, tenantID, kind, from, to).Scan(&days, &max, &last, &sum); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx, `SELECT COALESCE(sum(m),0)::bigint FROM (SELECT max(value) m FROM tenant_usage_daily WHERE tenant_id=$1 AND kind=$2 AND day BETWEEN $3::date AND $4::date GROUP BY date_trunc('month',day)) x`,
			tenantID, kind, from, to).Scan(&monthMax); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, period := range [][2]string{{"2026-11-01", "2026-11-30"}, {"2026-11-10", "2026-12-03"}, {"2026-12-01", "2026-12-31"}} {
		out := run(period[0], period[1], 0)
		if out.From != period[0] || out.To != period[1] {
			t.Fatalf("period %v: %s to %s", period, out.From, out.To)
		}
		for _, et := range out.Tenants {
			if et.TenantID == 1 {
				t.Fatal("the platform is in the export")
			}
			for _, k := range et.Usage {
				days, max, last, sum, monthMax := want(period[0], period[1], et.TenantID, k.Kind)
				if k.Days != days || k.Max != max || k.Last != last || k.DaySum != sum {
					t.Errorf("%v tenant %d %s: %+v, usage_daily says days %d max %d last %d sum %d", period, et.TenantID, k.Kind, k, days, max, last, sum)
				}
				switch k.Kind {
				case "flow_runs":
					if k.Total == nil || *k.Total != sum {
						t.Errorf("%v flow runs total %v, want %d", period, k.Total, sum)
					}
				case "ai_tokens":
					if k.Total == nil || *k.Total != monthMax {
						t.Errorf("%v AI tokens total %v, want %d", period, k.Total, monthMax)
					}
				default:
					if k.Total != nil {
						t.Errorf("%s has a total", k.Kind)
					}
				}
			}
			if et.TenantID == 2 && (et.Link != acmeLink || et.CustomerRef != "cus_2" || et.PlanID == nil || *et.PlanID != 5 || et.BillingStatus != "current") {
				t.Errorf("acme's ids %+v", et)
			}
		}
	}
	if out := run("2026-11-01", "2026-11-30", 0); len(out.Tenants) != 2 {
		t.Fatalf("November has %d tenants, want 2", len(out.Tenants))
	}
	if out := run("2026-12-01", "2026-12-31", 0); len(out.Tenants) != 1 || out.Tenants[0].TenantID != 2 {
		t.Fatalf("December: %+v", out.Tenants)
	}
	if out := run("2026-11-01", "2026-11-30", 3); len(out.Tenants) != 1 || out.Tenants[0].TenantID != 3 || out.Tenants[0].Usage[0].Max != 7 {
		t.Fatalf("globex alone: %+v", out.Tenants)
	}
	if out := run("2025-01-01", "2025-01-31", 0); out.Tenants == nil || len(out.Tenants) != 0 {
		t.Fatalf("an empty period: %+v", out.Tenants)
	}
	// Pages: by tenant ID, a page at a time, next null on the last page.
	page := func(after int64, limit int) UsageExport {
		t.Helper()
		f, _ := time.Parse(time.DateOnly, "2026-11-01")
		to, _ := time.Parse(time.DateOnly, "2026-11-30")
		out, err := m.usageExport(context.Background(), f, to, 0, after, limit)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if p := page(0, 1); len(p.Tenants) != 1 || p.Tenants[0].TenantID != 2 || p.Next == nil || *p.Next != 2 {
		t.Fatalf("page 1: %+v", p)
	}
	if p := page(2, 1); len(p.Tenants) != 1 || p.Tenants[0].TenantID != 3 || p.Next == nil || *p.Next != 3 {
		t.Fatalf("page 2: %+v", p)
	}
	if p := page(3, 1); len(p.Tenants) != 0 || p.Next != nil {
		t.Fatalf("page 3: %+v", p)
	}
	if p := page(0, exportPage); len(p.Tenants) != 2 || p.Next != nil {
		t.Fatalf("one page: %+v", p)
	}
	// IDs and numbers only: no slug, no name.
	b, _ := json.Marshal(run("2026-11-01", "2026-12-31", 0))
	for _, s := range []string{"acme", "Acme", "globex", "Globex", "Small"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("the export names %q: %s", s, b)
		}
	}
}
