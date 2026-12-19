package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/tenancy"
)

// tenantBilling is the part of TestTenancyOpenModules for TN7: a tenant's
// own billing status, read-only. Owners, Admins and Billing members read
// it; operators, viewers, API keys and support access do not; it never
// shows references, links or another tenant; it stays readable while the
// tenant is suspended; and every platform billing route answers 404 inside
// a tenant, to every role and key.
func (f tenancyFixture) tenantBilling(cover func(...string), clean func(string, string, []byte), alphaID, bravoID int64, ann, otto, vera, ben *http.Client, annKey, bravoKey string) {
	t := f.t
	db := f.app.Auth.DB
	cover("GET /api/tenant/billing")
	bearer := func(key string) map[string]string { return map[string]string{"Authorization": "Bearer " + key} }

	// Platform staff, in the platform tenant.
	staff := anonymous()
	f.expect(staff, "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, nil, 200, "")
	f.expect(staff, "POST", "/api/tenancy/switch", map[string]string{"tenant": "platform"}, nil, 200, "")

	// Before a link: status none, lists of nothing.
	var own tenancy.OwnBilling
	f.decode(f.expect(ann, "GET", "/api/tenant/billing", nil, nil, 200, ""), &own)
	if own.Status != "none" || own.SuspendedForBilling {
		t.Fatalf("alpha before a link: %+v", own)
	}

	// A Billing member of alpha.
	var inv struct{ Token string }
	f.decode(f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "billing"}, nil, 201, ""), &inv)
	f.accept(inv.Token, "bea")
	bea := f.login("bea", "", 200)
	// Billing members also read the tenant's logs and metrics (stage 8),
	// and change nothing on its servers.
	f.expect(bea, "GET", "/api/tenant/logs?from=now-1h", nil, nil, 200, "")
	f.expect(bea, "GET", "/api/tenant/metrics?query=up", nil, nil, 200, "")
	f.expect(bea, "POST", "/api/tenant/servers/1/containers/web/stop", nil, nil, 403, "")
	for _, s := range []string{"tenant/logs", "tenant/usage", "tenant/billing"} {
		var view struct{ Sections []string }
		if f.decode(f.expect(bea, "GET", "/api/tenant", nil, nil, 200, ""), &view); !slices.Contains(view.Sections, s) {
			t.Fatalf("a billing member does not see %s: %v", s, view.Sections)
		}
	}

	// Both tenants linked; bravo's references carry the marker. Alpha is
	// overdue.
	f.expect(staff, "PUT", fmt.Sprintf("/api/tenants/%d/billing", alphaID), map[string]any{"customerRef": "cus_alpha_ref", "version": 0}, nil, 200, "")
	f.expect(staff, "PUT", fmt.Sprintf("/api/tenants/%d/billing", bravoID), map[string]any{"customerRef": "cus_bravo-secret", "subscriptionRef": "sub_bravo-secret", "version": 0}, nil, 200, "")
	if _, err := db.Exec(f.ctx, `UPDATE tenant_billing_links SET status='overdue',overdue_since=now()-interval '3 days' WHERE tenant_id=$1`, alphaID); err != nil {
		t.Fatal(err)
	}
	for who, c := range map[string]*http.Client{"ann": ann, "bea": bea} {
		body := f.expect(c, "GET", "/api/tenant/billing", nil, nil, 200, "")
		clean(who, "GET /api/tenant/billing", body)
		for _, s := range []string{"cus_", "wmibl_", "customer", "subscription", "link"} {
			if strings.Contains(string(body), s) {
				t.Fatalf("%s reads %q in its billing status: %s", who, s, body)
			}
		}
		f.decode(body, &own)
		if own.Status != "overdue" || own.OverdueSince == nil {
			t.Fatalf("%s reads %+v", who, own)
		}
	}
	// Operators, viewers and API keys (at most operators) do not read it.
	f.expect(otto, "GET", "/api/tenant/billing", nil, nil, 403, "")
	f.expect(vera, "GET", "/api/tenant/billing", nil, nil, 403, "")
	f.expect(anonymous(), "GET", "/api/tenant/billing", nil, bearer(annKey), 403, "")
	// Bravo reads its own, which is current, never alpha's.
	body := f.expect(ben, "GET", "/api/tenant/billing", nil, nil, 200, "")
	if f.decode(body, &own); own.Status != "current" || strings.Contains(string(body), "alpha") || strings.Contains(string(body), "cus_") {
		t.Fatalf("bravo reads %s", body)
	}

	// Every platform billing route is 404 inside a tenant: to the owner, a
	// billing member, an API key of either tenant, by alpha's ID, bravo's,
	// the platform's and one that does not exist.
	type call struct {
		method, path string
		body         any
	}
	var calls []call
	for _, id := range []int64{alphaID, bravoID, 1, 987654} {
		calls = append(calls,
			call{"GET", fmt.Sprintf("/api/tenants/%d/billing", id), nil},
			call{"PUT", fmt.Sprintf("/api/tenants/%d/billing", id), map[string]any{"customerRef": "cus_hijack", "version": 1}},
			call{"POST", fmt.Sprintf("/api/tenants/%d/billing/override", id), map[string]any{"action": "current", "reason": "We paid, honestly"}})
	}
	calls = append(calls, call{"GET", "/api/tenancy/billing", nil}, call{"PUT", "/api/tenancy/billing", map[string]any{"signals": false, "autoSuspend": false, "graceDays": 90, "version": 1}},
		call{"POST", "/api/tenancy/billing/secret", nil}, call{"GET", "/api/tenancy/billing/links", nil},
		call{"PUT", "/api/tenancy/billing/webhook", map[string]any{"on": false, "url": "", "version": 1}}, call{"POST", "/api/tenancy/billing/webhook/secret", nil}, call{"GET", "/api/tenancy/billing/usage", nil},
		call{"GET", "/api/tenancy/billing/usage?tenant=" + strconv.FormatInt(bravoID, 10), nil})
	for _, c := range calls {
		for who, cl := range map[string]struct {
			c *http.Client
			h map[string]string
		}{"ann": {ann, nil}, "bea": {bea, nil}, "alpha's key": {anonymous(), bearer(annKey)}, "bravo's key": {anonymous(), bearer(bravoKey)}} {
			code, data := f.do(cl.c, c.method, c.path, c.body, cl.h)
			if code != 404 {
				t.Errorf("%s: %s %s answered %d %s", who, c.method, c.path, code, data)
			}
		}
	}
	var link tenancy.TenantBilling
	f.decode(f.expect(staff, "GET", fmt.Sprintf("/api/tenants/%d/billing", alphaID), nil, nil, 200, ""), &link)
	if link.CustomerRef != "cus_alpha_ref" || link.Status != "overdue" {
		t.Fatalf("a tenant changed its own link: %+v", link.BillingLink)
	}

	// Suspended: still readable, and it says so.
	f.expect(staff, "POST", fmt.Sprintf("/api/tenants/%d/suspend", alphaID), map[string]string{"reason": "Checking billing reads"}, nil, 200, "")
	f.decode(f.expect(bea, "GET", "/api/tenant/billing", nil, nil, 200, ""), &own)
	if own.SuspendedForBilling {
		t.Fatal("a suspension staff made reads as billing's")
	}
	f.expect(staff, "POST", fmt.Sprintf("/api/tenants/%d/resume", alphaID), nil, nil, 200, "")

	// Support access is a viewer: no billing.
	var grant struct{ ID string }
	f.decode(f.expect(staff, "POST", fmt.Sprintf("/api/tenants/%d/support", alphaID), map[string]any{"reason": "Ticket 91: billing", "minutes": 15}, nil, 201, ""), &grant)
	f.expect(staff, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	f.expect(staff, "GET", "/api/tenant/billing", nil, nil, 403, "")
	f.expect(staff, "GET", fmt.Sprintf("/api/tenants/%d/billing", alphaID), nil, nil, 404, "")
	f.expect(staff, "POST", "/api/tenancy/support/"+grant.ID+"/end", nil, nil, 200, "")

	// Withheld by the platform: gone for everyone in alpha.
	f.expect(staff, "POST", "/api/tenancy/switch", map[string]string{"tenant": "platform"}, nil, 200, "")
	var sections struct{ Withheld []string }
	f.decode(f.expect(staff, "GET", fmt.Sprintf("/api/tenants/%d/sections", alphaID), nil, nil, 200, ""), &sections)
	f.expect(staff, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alphaID), map[string]any{"withheld": append(append([]string{}, sections.Withheld...), "tenant/billing")}, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/billing", nil, nil, 404, "")
	f.expect(ben, "GET", "/api/tenant/billing", nil, nil, 200, "")
	if sections.Withheld == nil {
		sections.Withheld = []string{}
	}
	f.expect(staff, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alphaID), map[string]any{"withheld": sections.Withheld}, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/billing", nil, nil, 200, "")
	// Leave alpha as it was for the rest of the suite.
	if _, err := db.Exec(f.ctx, `UPDATE tenant_billing_links SET status='current',overdue_since=NULL WHERE tenant_id=$1`, alphaID); err != nil {
		t.Fatal(err)
	}
}

// signalSender posts billing signals with exact bodies.
type signalSender struct {
	f      tenancyFixture
	secret string
	// from is the X-Forwarded-For address, when set.
	from string
}

func (s signalSender) post(body []byte, ts int64, sig string) (int, tenancy.SignalResult, http.Header) {
	s.f.t.Helper()
	if ts == 0 {
		ts = time.Now().Unix()
	}
	if sig == "" {
		sig = tenancy.SignBilling(s.secret, ts, body)
	}
	req, _ := http.NewRequestWithContext(s.f.ctx, "POST", s.f.srv.URL+"/api/tenancy/billing/signal", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set(tenancy.TimestampHeader, strconv.FormatInt(ts, 10))
	req.Header.Set(tenancy.SignatureHeader, sig)
	if s.from != "" {
		req.Header.Set("X-Forwarded-For", s.from)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.f.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	var out tenancy.SignalResult
	_ = json.Unmarshal(data, &out)
	return res.StatusCode, out, res.Header
}

func signalBody(id, link, customer, subscription, status string, at time.Time) []byte {
	b, _ := json.Marshal(tenancy.SignalBody{ID: id, Link: link, Customer: customer, Subscription: subscription, Status: status, OccurredAt: at.UTC()})
	return b
}

// TestTenancyBilling covers phase TN7 from the platform's side
// (docs/TENANCY.md "What TN7 puts in place", docs/BILLING-INTEGRATION.md):
// the tenants.billing right, settings and the signing secret as browser
// session changes, links bound to references only staff set, signals over
// HTTP (signature, timestamp, replay, size, unknown and foreign references,
// attempts to change a reference, a flood), automatic suspension (off by
// default, grace period, once per overdue period, manual override, audit),
// and the usage export against tenant_usage_daily.
func TestTenancyBilling(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenancybilling", nil)}
	db := f.app.Auth.DB
	ctx := f.ctx
	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")
	alpha := f.createTenant("alpha")
	bravo := f.createTenant("bravo")
	f.accept(alpha.Invitation.Token, "ann")
	ann := f.login("ann", "", 200)
	alphaPath := fmt.Sprintf("/api/tenants/%d/billing", alpha.Tenant.ID)
	bravoPath := fmt.Sprintf("/api/tenants/%d/billing", bravo.Tenant.ID)
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}

	// The right: platform staff without it are refused; lists are [] or
	// every tenant; nothing is on by default.
	opal := f.user("opal", "operator")
	for _, p := range []string{"/api/tenancy/billing", "/api/tenancy/billing/links", "/api/tenancy/billing/usage", alphaPath} {
		f.expect(opal, "GET", p, nil, nil, 403, "")
	}
	var bs tenancy.BillingSettings
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/billing", nil, nil, 200, ""), &bs)
	if bs.Signals || bs.AutoSuspend || bs.GraceDays != 14 || bs.SecretSet || bs.Endpoint != "/api/tenancy/billing/signal" {
		t.Fatalf("defaults %+v", bs)
	}
	var links []tenancy.BillingLink
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/billing/links", nil, nil, 200, ""), &links)
	if len(links) != 2 || links[0].Linked || links[0].Status != "none" {
		t.Fatalf("links %+v", links)
	}
	if body := strings.TrimSpace(string(f.expect(f.admin, "GET", "/api/tenancy/billing/usage?month=2020-01", nil, nil, 200, ""))); !strings.Contains(body, `"tenants":[]`) {
		t.Fatalf("an empty export: %s", body)
	}
	f.expect(f.admin, "GET", "/api/tenancy/billing/usage?month=2020-13", nil, nil, 400, "")
	f.expect(f.admin, "GET", "/api/tenancy/billing/usage?tenant=1", nil, nil, 400, "")
	f.expect(f.admin, "GET", "/api/tenancy/billing/usage?from=2020-01-01&to=2022-01-01", nil, nil, 400, "")
	for _, q := range []string{"limit=0", "limit=201", "limit=x", "after=-1", "after=x"} {
		f.expect(f.admin, "GET", "/api/tenancy/billing/usage?month=2020-01&"+q, nil, nil, 400, "")
	}

	// Settings and the secret: browser session only, versioned, checked.
	var staffKey struct{ Key string }
	f.decode(f.expect(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "billing system", "role": "admin", "days": 1}, nil, 201, ""), &staffKey)
	key := map[string]string{"Authorization": "Bearer " + staffKey.Key}
	f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": false, "graceDays": 14, "version": bs.Version}, nil, 409, "Create the signing secret before turning signals on")
	if code, _ := f.do(anonymous(), "POST", "/api/tenancy/billing/secret", nil, key); code == 201 || code == 200 {
		t.Fatal("an API key made the signing secret")
	}
	if code, _ := f.do(anonymous(), "PUT", "/api/tenancy/billing", map[string]any{"signals": false, "autoSuspend": true, "graceDays": 14, "version": bs.Version}, key); code == 200 {
		t.Fatal("an API key turned automatic suspension on")
	}
	for _, bad := range []map[string]any{
		{"signals": false, "autoSuspend": false, "graceDays": 0, "version": bs.Version},
		{"signals": false, "autoSuspend": false, "graceDays": 91, "version": bs.Version},
		{"signals": false, "autoSuspend": false, "graceDays": 14, "version": bs.Version, "secret": "mine"},
	} {
		f.expect(f.admin, "PUT", "/api/tenancy/billing", bad, nil, 400, "")
	}
	code, data := f.do(f.admin, "POST", "/api/tenancy/billing/secret", nil, nil)
	var made tenancy.NewSecret
	if f.decode(data, &made); code != 201 || !strings.HasPrefix(made.Secret, "wmibs_") || len(made.Secret) < 40 || !made.Settings.SecretSet {
		t.Fatalf("secret: %d", code)
	}
	secret := made.Secret
	if count(`SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%'`, secret) != 0 {
		t.Fatal("the signing secret reached the audit trail")
	}
	if count(`SELECT count(*) FROM tenant_billing_settings WHERE secret LIKE '%'||$1||'%'`, secret) != 0 {
		t.Fatal("the signing secret is stored as it is")
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": false, "graceDays": 14, "version": made.Settings.Version}, nil, 200, ""), &bs)
	f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": false, "graceDays": 14, "version": made.Settings.Version}, nil, 409, "")

	// The brake and the signal source allow-list (stage 8): checked,
	// normalised, kept when left out.
	if bs.BrakeLimit != 10 || len(bs.SignalSources) != 0 {
		t.Fatalf("brake and sources by default: %+v", bs)
	}
	for _, bad := range []map[string]any{
		{"signals": true, "autoSuspend": false, "graceDays": 14, "brakeLimit": 0, "version": bs.Version},
		{"signals": true, "autoSuspend": false, "graceDays": 14, "brakeLimit": 1001, "version": bs.Version},
		{"signals": true, "autoSuspend": false, "graceDays": 14, "signalSources": []string{"billing.example.com"}, "version": bs.Version},
	} {
		f.expect(f.admin, "PUT", "/api/tenancy/billing", bad, nil, 400, "")
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": false, "graceDays": 14, "brakeLimit": 3, "signalSources": []string{"192.0.2.9/24", "2001:db8::1"}, "version": bs.Version}, nil, 200, ""), &bs)
	if bs.BrakeLimit != 3 || strings.Join(bs.SignalSources, ",") != "192.0.2.0/24,2001:db8::1/128" {
		t.Fatalf("brake and sources: %+v", bs)
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": false, "graceDays": 14, "version": bs.Version}, nil, 200, ""), &bs)
	if bs.BrakeLimit != 3 || len(bs.SignalSources) != 2 {
		t.Fatalf("left out, kept: %+v", bs)
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": false, "graceDays": 14, "brakeLimit": 10, "signalSources": []string{}, "version": bs.Version}, nil, 200, ""), &bs)

	// The outbound webhook (stage 8): browser session only, its own secret
	// shown once and sealed, https only, the audit trail holding the host
	// only.
	f.expect(f.admin, "PUT", "/api/tenancy/billing/webhook", map[string]any{"on": true, "url": "https://billing.example.com/hook", "version": bs.Version}, nil, 409, "Make the webhook secret before turning the webhook on")
	for _, u := range []string{"http://billing.example.com/hook", "https://me:pw@billing.example.com/hook", "ftp://billing.example.com"} {
		f.expect(f.admin, "PUT", "/api/tenancy/billing/webhook", map[string]any{"on": false, "url": u, "version": bs.Version}, nil, 400, "")
	}
	if code, _ := f.do(anonymous(), "POST", "/api/tenancy/billing/webhook/secret", nil, key); code == 201 {
		t.Fatal("an API key made the webhook secret")
	}
	var hook tenancy.NewSecret
	code, data = f.do(f.admin, "POST", "/api/tenancy/billing/webhook/secret", nil, nil)
	if f.decode(data, &hook); code != 201 || !strings.HasPrefix(hook.Secret, "wmiws_") || !hook.Settings.Webhook.SecretSet {
		t.Fatalf("webhook secret: %d %s", code, data)
	}
	if count(`SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%'`, hook.Secret) != 0 || count(`SELECT count(*) FROM tenant_billing_settings WHERE webhook_secret LIKE '%'||$1||'%'`, hook.Secret) != 0 {
		t.Fatal("the webhook secret is stored or audited as it is")
	}
	if code, _ := f.do(anonymous(), "PUT", "/api/tenancy/billing/webhook", map[string]any{"on": true, "url": "https://billing.example.com/hook", "version": hook.Settings.Version}, key); code == 200 {
		t.Fatal("an API key turned the webhook on")
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing/webhook", map[string]any{"on": true, "url": "https://billing.example.com/hook?token=hook-token-marker", "version": hook.Settings.Version}, nil, 200, ""), &bs)
	if !bs.Webhook.On || bs.Webhook.URL != "https://billing.example.com/hook?token=hook-token-marker" {
		t.Fatalf("webhook %+v", bs.Webhook)
	}
	if count(`SELECT count(*) FROM audit WHERE details::text LIKE '%hook-token-marker%'`) != 0 || count(`SELECT count(*) FROM audit WHERE action='tenancy.billing.webhook'`) != 1 {
		t.Fatal("the webhook address's query reached the audit trail")
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing/webhook", map[string]any{"on": false, "url": "https://billing.example.com/hook", "version": bs.Version}, nil, 200, ""), &bs)

	// Links: references only, unique, versioned; the platform tenant and
	// IDs that do not exist answer alike; the tenant's trail has no
	// references.
	for _, bad := range []map[string]any{
		{"customerRef": "Ann Smith", "version": 0},
		{"customerRef": "ann@example.com", "version": 0},
		{"customerRef": "", "subscriptionRef": "sub_1", "version": 0},
		{"customerRef": strings.Repeat("x", 101), "version": 0},
		{"customerRef": "cus_a", "version": 0, "link": "wmibl_aaaaaaaaaaaaaaaaaaaaaaaaaa"},
	} {
		f.expect(f.admin, "PUT", alphaPath, bad, nil, 400, "")
	}
	// The platform tenant and a missing one get the same answer.
	f.expect(f.admin, "GET", "/api/tenants/987654/billing", nil, nil, 404, "Tenant not found")
	f.expect(f.admin, "GET", "/api/tenants/1/billing", nil, nil, 404, "Tenant not found")
	f.expect(f.admin, "PUT", "/api/tenants/987654/billing", map[string]any{"customerRef": "cus_x", "version": 0}, nil, 404, "")
	var alphaLink tenancy.TenantBilling
	f.decode(f.expect(f.admin, "PUT", alphaPath, map[string]any{"customerRef": "cus_alpha", "version": 0}, nil, 200, ""), &alphaLink)
	if !strings.HasPrefix(alphaLink.Link, "wmibl_") || len(alphaLink.Link) != 32 || alphaLink.Status != "current" || alphaLink.Signals == nil {
		t.Fatalf("alpha's link %+v", alphaLink)
	}
	f.expect(f.admin, "PUT", alphaPath, map[string]any{"customerRef": "cus_alpha2", "version": 0}, nil, 409, "")
	f.expect(f.admin, "PUT", bravoPath, map[string]any{"customerRef": "cus_alpha", "version": 0}, nil, 409, "Another tenant has these references")
	// A staff API key may set references (the billing system's own sync).
	var bravoLink tenancy.TenantBilling
	f.decode(f.expect(anonymous(), "PUT", bravoPath, map[string]any{"customerRef": "cus_bravo", "subscriptionRef": "sub_bravo", "version": 0}, key, 200, ""), &bravoLink)
	if bravoLink.Link == alphaLink.Link {
		t.Fatal("two tenants share a link")
	}
	if n := count(`SELECT count(*) FROM audit WHERE action='tenancy.billing.link' AND tenant_id=$1 AND details::text LIKE '%cus_%'`, alpha.Tenant.ID); n != 0 {
		t.Fatal("alpha's trail shows its references")
	}
	if a, p := count(`SELECT count(*) FROM audit WHERE action='tenancy.billing.link' AND tenant_id=$1`, alpha.Tenant.ID), count(`SELECT count(*) FROM audit WHERE action='tenancy.billing.link' AND tenant_id=1`); a != 1 || p != 2 {
		t.Fatalf("link audit entries: %d in alpha's trail, %d in the platform's (alpha and bravo)", a, p)
	}

	// Signals over HTTP.
	sender := signalSender{f: f, secret: secret}
	now := time.Now()
	good := signalBody("evt_http_0001", alphaLink.Link, "cus_alpha", "", "overdue", now)
	if code, out, _ := sender.post(good, 0, "v1="+strings.Repeat("ab", 32)); code != 401 || out.Outcome != "" {
		t.Fatalf("a bad signature: %d %+v", code, out)
	}
	if code, _, _ := sender.post(good, now.Add(-10*time.Minute).Unix(), ""); code != 401 {
		t.Fatalf("a stale timestamp: %d", code)
	}
	if code, _, _ := (signalSender{f: f, secret: "wmibs_guess"}).post(good, 0, ""); code != 401 {
		t.Fatalf("a guessed secret: %d", code)
	}
	if code, _, _ := sender.post(bytes.Repeat([]byte("x"), 9<<10), 0, ""); code != 413 {
		t.Fatalf("an oversized body: %d", code)
	}
	// Another tenant's references, an unknown link, a tenant ID, and a body
	// that tries to change a reference.
	for name, b := range map[string][]byte{
		"bravo's customer on alpha's link": signalBody("evt_http_0002", alphaLink.Link, "cus_bravo", "sub_bravo", "overdue", now),
		"alpha's customer on bravo's link": signalBody("evt_http_0003", bravoLink.Link, "cus_alpha", "", "overdue", now),
		"an unknown link":                  signalBody("evt_http_0004", "wmibl_zzzzzzzzzzzzzzzzzzzzzzzzzz", "cus_alpha", "", "overdue", now),
		"a tenant ID as link":              signalBody("evt_http_0005", strconv.FormatInt(alpha.Tenant.ID, 10), "cus_alpha", "", "overdue", now),
	} {
		if code, out, _ := sender.post(b, 0, ""); code != 404 || out.Error != "Unknown billing reference" {
			t.Errorf("%s: %d %+v", name, code, out)
		}
	}
	change := []byte(`{"id":"evt_http_0006","link":"` + alphaLink.Link + `","customer":"cus_alpha","subscription":"","status":"current","occurredAt":"` + now.UTC().Format(time.RFC3339) + `","customerRef":"cus_bravo"}`)
	if code, _, _ := sender.post(change, 0, ""); code != 400 {
		t.Fatalf("a signal changing a reference: %d", code)
	}
	f.decode(f.expect(f.admin, "GET", bravoPath, nil, nil, 200, ""), &bravoLink)
	if bravoLink.Status != "current" || bravoLink.CustomerRef != "cus_bravo" {
		t.Fatalf("bravo after foreign signals %+v", bravoLink.BillingLink)
	}
	code, out, _ := sender.post(good, 0, "")
	if code != 200 || out.Outcome != "applied" {
		t.Fatalf("a good signal: %d %+v", code, out)
	}
	if code, out, _ = sender.post(good, 0, ""); code != 200 || out.Outcome != "duplicate" {
		t.Fatalf("a replay: %d %+v", code, out)
	}
	f.decode(f.expect(f.admin, "GET", alphaPath, nil, nil, 200, ""), &alphaLink)
	// Its signals list the applied one only: refusals belong to no tenant.
	if alphaLink.Status != "overdue" || alphaLink.OverdueSince == nil || alphaLink.SuspendsAt != nil || len(alphaLink.Signals) != 1 {
		t.Fatalf("alpha after overdue: %+v", alphaLink.BillingLink)
	}
	var own tenancy.OwnBilling
	f.decode(f.expect(ann, "GET", "/api/tenant/billing", nil, nil, 200, ""), &own)
	if own.Status != "overdue" || own.ReadOnlyFrom != nil {
		t.Fatalf("ann reads %+v", own)
	}

	// Automatic suspension: off, nothing happens however long overdue.
	tm := f.app.Tenancy
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_links SET overdue_since=now()-interval '30 days' WHERE tenant_id=$1`, alpha.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	if err := tm.BillingOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, "")
	// On, with a hold: still nothing.
	f.expect(f.admin, "POST", alphaPath+"/override", map[string]any{"action": "hold", "days": 0, "reason": "Talking to them"}, nil, 400, "")
	f.expect(f.admin, "POST", alphaPath+"/override", map[string]any{"action": "delete", "reason": "Talking to them"}, nil, 400, "")
	f.expect(f.admin, "POST", alphaPath+"/override", map[string]any{"action": "hold", "days": 7, "reason": "x"}, nil, 400, "")
	if code, _ := f.do(anonymous(), "POST", alphaPath+"/override", map[string]any{"action": "current", "reason": "From the billing key"}, key); code == 200 {
		t.Fatal("an API key overrode billing")
	}
	f.expect(f.admin, "POST", "/api/tenants/987654/billing/override", map[string]any{"action": "hold", "days": 7, "reason": "Talking to them"}, nil, 404, "")
	f.expect(f.admin, "POST", alphaPath+"/override", map[string]any{"action": "hold", "days": 7, "reason": "Talking to them"}, nil, 200, "")
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": true, "graceDays": 14, "version": bs.Version}, nil, 200, ""), &bs)
	if err := tm.BillingOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, "")
	// Turning it on restarted the grace period: alpha, overdue for 30 days,
	// is not suspended when the hold is released, and suspendsAt says so.
	f.expect(f.admin, "POST", alphaPath+"/override", map[string]any{"action": "release", "reason": "No answer from them"}, nil, 200, "")
	if err := tm.BillingOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, "")
	f.decode(f.expect(f.admin, "GET", alphaPath, nil, nil, 200, ""), &alphaLink)
	if alphaLink.SuspendsAt == nil || time.Until(*alphaLink.SuspendsAt) < 13*24*time.Hour {
		t.Fatalf("suspendsAt after turning automatic suspension on: %v", alphaLink.SuspendsAt)
	}
	// As if it had been on for 15 days.
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_settings SET auto_since=now()-interval '15 days'`); err != nil {
		t.Fatal(err)
	}
	// The grace period passed: suspended, once, read-only, with the reason.
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := tm.BillingOnce(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); !raceEnabled && took > 3*time.Second {
		t.Fatalf("three billing rounds took %v", took)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 403, "")
	f.decode(f.expect(ann, "GET", "/api/tenant/billing", nil, nil, 200, ""), &own)
	if !own.SuspendedForBilling {
		t.Fatalf("ann reads %+v", own)
	}
	if n := count(`SELECT count(*) FROM audit WHERE action='tenancy.billing.suspend' AND tenant_id IN (1,$1)`, alpha.Tenant.ID); n != 2 {
		t.Fatalf("%d suspension entries, want one per trail", n)
	}
	var reason, by string
	if err := db.QueryRow(ctx, `SELECT status_reason,status_changed_by FROM tenants WHERE id=$1`, alpha.Tenant.ID).Scan(&reason, &by); err != nil || !strings.HasPrefix(reason, "Payment overdue since ") || by != "Billing (automatic)" {
		t.Fatalf("reason %q by %q (%v)", reason, by, err)
	}
	// Bravo is untouched.
	var bravoStatus string
	if err := db.QueryRow(ctx, `SELECT status FROM tenants WHERE id=$1`, bravo.Tenant.ID).Scan(&bravoStatus); err != nil || bravoStatus != "active" {
		t.Fatalf("bravo is %s", bravoStatus)
	}
	// A manual resume is the override for this overdue period.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", alpha.Tenant.ID), nil, nil, 200, "")
	if err := tm.BillingOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, "")
	f.decode(f.expect(f.admin, "GET", alphaPath, nil, nil, 200, ""), &alphaLink)
	if alphaLink.BillingSuspended || alphaLink.Status != "overdue" {
		t.Fatalf("after a manual resume %+v", alphaLink.BillingLink)
	}
	// Mark Current ends the overdue period; a signed current would too.
	f.expect(f.admin, "POST", alphaPath+"/override", map[string]any{"action": "current", "reason": "Paid by bank transfer"}, nil, 200, "")
	alphaLink = tenancy.TenantBilling{}
	f.decode(f.expect(f.admin, "GET", alphaPath, nil, nil, 200, ""), &alphaLink)
	if alphaLink.Status != "current" || alphaLink.OverdueSince != nil {
		t.Fatalf("after Mark Current %+v", alphaLink.BillingLink)
	}
	if n := count(`SELECT count(*) FROM audit WHERE action='tenancy.billing.override' AND tenant_id IN (1,$1) AND outcome<>'denied'`, alpha.Tenant.ID); n != 6 {
		t.Fatalf("%d override entries, want three in each trail", n)
	}

	// The usage export: the figures are tenant_usage_daily's.
	if _, err := db.Exec(ctx, `INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT t,d::date,'servers',t*10+extract(day FROM d)::int%3 FROM generate_series('2026-10-01'::date,'2026-10-31'::date,'1 day') d, unnest($1::bigint[]) t
 ON CONFLICT DO NOTHING`, []int64{alpha.Tenant.ID, bravo.Tenant.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO tenant_usage_daily(tenant_id,day,kind,value) SELECT $1,d::date,'flow_runs',extract(day FROM d)::int FROM generate_series('2026-10-01'::date,'2026-10-31'::date,'1 day') d ON CONFLICT DO NOTHING`, alpha.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	var export tenancy.UsageExport
	start = time.Now()
	f.decode(f.expect(anonymous(), "GET", "/api/tenancy/billing/usage?month=2026-10", nil, key, 200, ""), &export)
	if took := time.Since(start); !raceEnabled && took > 2*time.Second {
		t.Fatalf("the export took %v", took)
	}
	if len(export.Tenants) != 2 || export.From != "2026-10-01" || export.To != "2026-10-31" {
		t.Fatalf("export %+v", export)
	}
	for _, et := range export.Tenants {
		for _, k := range et.Usage {
			var days, max, sum int64
			if err := db.QueryRow(ctx, `SELECT count(*),max(value),sum(value)::bigint FROM tenant_usage_daily WHERE tenant_id=$1 AND kind=$2 AND day BETWEEN '2026-10-01' AND '2026-10-31'`, et.TenantID, k.Kind).Scan(&days, &max, &sum); err != nil {
				t.Fatal(err)
			}
			if k.Days != days || k.Max != max || k.DaySum != sum {
				t.Errorf("tenant %d %s: %+v, usage_daily days %d max %d sum %d", et.TenantID, k.Kind, k, days, max, sum)
			}
			if k.Kind == "flow_runs" && (k.Total == nil || *k.Total != sum) {
				t.Errorf("flow runs total %v, want %d", k.Total, sum)
			}
		}
		if et.TenantID == alpha.Tenant.ID && (et.Link != alphaLink.Link || et.CustomerRef != "cus_alpha" || et.BillingStatus != "current") {
			t.Errorf("alpha's ids %+v", et)
		}
	}
	// IDs and numbers only: no slug, name or person, and only bravo.
	raw := f.expect(f.admin, "GET", fmt.Sprintf("/api/tenancy/billing/usage?month=2026-10&tenant=%d", bravo.Tenant.ID), nil, nil, 200, "")
	for _, s := range []string{"alpha", "Alpha", "Bravo Ltd", `"bravo"`, "ann", "infra-admin"} {
		if strings.Contains(string(raw), s) {
			t.Fatalf("bravo's export names %q: %s", s, raw)
		}
	}

	// A signed current resumes only what billing suspended.
	if _, err := db.Exec(ctx, `UPDATE tenant_billing_links SET status='overdue',overdue_since=now()-interval '20 days',acted_for=NULL WHERE tenant_id=$1`, alpha.Tenant.ID); err != nil {
		t.Fatal(err)
	}
	if err := tm.BillingOnce(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 403, "")
	if code, out, _ = sender.post(signalBody("evt_http_0010", alphaLink.Link, "cus_alpha", "", "current", time.Now()), 0, ""); code != 200 || out.Outcome != "applied" {
		t.Fatalf("payment: %d %+v", code, out)
	}
	f.expect(ann, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, "")

	// Signals off: the route answers as if it did not exist.
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": false, "autoSuspend": true, "graceDays": 14, "version": bs.Version}, nil, 200, ""), &bs)
	if code, _, _ = sender.post(signalBody("evt_http_0011", alphaLink.Link, "cus_alpha", "", "overdue", time.Now()), 0, ""); code != 404 {
		t.Fatalf("signals off: %d", code)
	}
	f.decode(f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": true, "autoSuspend": true, "graceDays": 14, "version": bs.Version}, nil, 200, ""), &bs)

	// A rotation keeps the secret before for 24 hours while signals are on;
	// turning signals off ends that overlap, and a secret made while they
	// are off replaces the one before at once (a leaked secret is cut off).
	setSignals := func(on bool) {
		t.Helper()
		var cur tenancy.BillingSettings
		f.decode(f.expect(f.admin, "GET", "/api/tenancy/billing", nil, nil, 200, ""), &cur)
		f.expect(f.admin, "PUT", "/api/tenancy/billing", map[string]any{"signals": on, "autoSuspend": cur.AutoSuspend, "graceDays": cur.GraceDays, "version": cur.Version}, nil, 200, "")
	}
	rotate := func() string {
		t.Helper()
		var s tenancy.NewSecret
		f.decode(f.expect(f.admin, "POST", "/api/tenancy/billing/secret", nil, nil, 201, ""), &s)
		return s.Secret
	}
	n := 0
	verifies := func(secret string) bool {
		t.Helper()
		n++
		code, _, _ := (signalSender{f: f, secret: secret}).post(signalBody(fmt.Sprintf("evt_rotate_%04d", n), "wmibl_yyyyyyyyyyyyyyyyyyyyyyyyyy", "cus_x", "", "overdue", time.Now()), 0, "")
		return code == 404 // past the signature: an unknown link
	}
	second := rotate()
	if !verifies(secret) || !verifies(second) {
		t.Fatal("within the overlap both secrets verify")
	}
	setSignals(false)
	setSignals(true)
	if verifies(secret) || !verifies(second) {
		t.Fatal("turning signals off did not end the overlap")
	}
	setSignals(false)
	third := rotate()
	setSignals(true)
	if verifies(second) || !verifies(third) {
		t.Fatal("a secret made while signals were off kept the one before")
	}
	sender.secret = third

	// A flood: past the per-address limit every request is refused before
	// it is read or recorded.
	before := count(`SELECT count(*) FROM tenant_billing_signals`)
	var refusedBefore int64
	if err := db.QueryRow(ctx, `SELECT refused FROM tenant_billing_settings`).Scan(&refusedBefore); err != nil {
		t.Fatal(err)
	}
	limited, passed := 0, 0
	var retry string
	for i := 0; i < 90; i++ {
		code, _, h := sender.post(signalBody(fmt.Sprintf("evt_flood_%04d", i), "wmibl_zzzzzzzzzzzzzzzzzzzzzzzzzz", "cus_x", "", "overdue", time.Now()), 0, "")
		switch code {
		case 429:
			limited++
			retry = h.Get("Retry-After")
		case 404:
			passed++
		default:
			t.Fatalf("flood signal %d: %d", i, code)
		}
	}
	if limited == 0 || retry == "" {
		t.Fatalf("90 signals from one address: %d limited", limited)
	}
	if got := count(`SELECT count(*) FROM tenant_billing_signals`) - before; got != passed {
		t.Fatalf("%d flood signals recorded, %d passed the limit", got, passed)
	}
	var refusedAfter int64
	if err := db.QueryRow(ctx, `SELECT refused FROM tenant_billing_settings`).Scan(&refusedAfter); err != nil || refusedAfter != refusedBefore {
		t.Fatalf("a flood counted as refused signatures: %d to %d", refusedBefore, refusedAfter)
	}
}
