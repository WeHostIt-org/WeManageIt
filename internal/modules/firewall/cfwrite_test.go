package firewall

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/crowdsec"
	"wemanageit/internal/platform"
)

const testZone = "0123456789abcdef0123456789abcdef"

// TestSyncNarrow: the push to Cloudflare takes addresses and narrow ranges
// only.
func TestSyncNarrow(t *testing.T) {
	for s, want := range map[string]bool{"198.51.100.7/32": true, "198.51.100.0/24": true, "198.51.0.0/16": false, "2001:db8::/48": true, "2001:db8::/32": false, "2001:db8::1/128": true} {
		if got := syncNarrow(netip.MustParsePrefix(s)); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

// cfZoneFake is a fake Cloudflare zone: its access rules and security
// level. No real Cloudflare account is used.
type cfZoneFake struct {
	mu    sync.Mutex
	rules map[string]map[string]any
	level string
	calls []string
	next  int
	// refuse is a value Cloudflare refuses to add (a rule of the zone's own
	// for the same address).
	refuse string
}

func (z *cfZoneFake) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		z.mu.Lock()
		defer z.mu.Unlock()
		z.calls = append(z.calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer cf-token-1" {
			w.WriteHeader(403)
			io.WriteString(w, `{"success":false,"errors":[{"message":"Invalid access token"}]}`)
			return
		}
		ok := func(v any) {
			b, _ := json.Marshal(map[string]any{"success": true, "errors": []any{}, "result": v})
			w.Write(b)
		}
		base := "/zones/" + testZone
		switch {
		case r.URL.Path == "/zones":
			ok([]any{map[string]any{"id": testZone, "name": "example.com", "status": "active", "plan": map[string]any{"name": "Free"}}})
		case strings.HasSuffix(r.URL.Path, "/dns_records"):
			ok([]any{})
		case r.URL.Path == "/graphql":
			io.WriteString(w, `{"data":{"viewer":{"zones":[{"firewallEventsAdaptive":[]}]}},"errors":null}`)
		case r.URL.Path == base+"/settings/security_level" && r.Method == "GET":
			ok(map[string]string{"id": "security_level", "value": z.level})
		case r.URL.Path == base+"/settings/security_level" && r.Method == "PATCH":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			z.level = in["value"]
			ok(map[string]string{"value": z.level})
		case r.URL.Path == base+"/firewall/access_rules/rules" && r.Method == "POST":
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			if c, _ := in["configuration"].(map[string]any); z.refuse != "" && c["value"] == z.refuse {
				w.WriteHeader(400)
				io.WriteString(w, `{"success":false,"errors":[{"message":"firewallaccessrules.api.duplicate_of_existing"}]}`)
				return
			}
			z.next++
			id := "cfrule" + strconv.Itoa(z.next)
			in["id"] = id
			z.rules[id] = in
			ok(in)
		case strings.HasPrefix(r.URL.Path, base+"/firewall/access_rules/rules/"):
			id := strings.TrimPrefix(r.URL.Path, base+"/firewall/access_rules/rules/")
			rule, found := z.rules[id]
			if !found {
				w.WriteHeader(404)
				io.WriteString(w, `{"success":false,"errors":[{"message":"not found"}]}`)
				return
			}
			if r.Method == "DELETE" {
				delete(z.rules, id)
				ok(map[string]string{"id": id})
				return
			}
			ok(rule)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (z *cfZoneFake) count(prefix string) int {
	z.mu.Lock()
	defer z.mu.Unlock()
	n := 0
	for _, c := range z.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// TestCloudflareChanges: changes are off until both kill switches are on,
// are previewed and confirmed, refuse protected addresses, wait for an
// approval, carry WeManageIt's note and an end date, are removed only while
// the note is unchanged, restore Under Attack mode only if it is still on,
// push CrowdSec's bans, and never return or audit the token.
func TestCloudflareChanges(t *testing.T) {
	f := newResponseFixture(t)
	m := f.m
	m.Vault = testVault(t)
	z := &cfZoneFake{rules: map[string]map[string]any{}, level: "medium"}
	srv := z.server(t)
	m.CloudflareAPI, m.Client = srv.URL, srv.Client()
	m.ResolveName = func(context.Context, string) error { return nil }
	var launched []string
	cfHook = func(_ *Module, id string) { launched = append(launched, id) }
	t.Cleanup(func() { cfHook = nil })
	admin := platform.User{ID: platform.ID(), Username: "ann", Role: "admin"}

	code, body := f.as(admin, "POST", "/api/firewall/cloudflare/connections", CloudflareInput{Name: "Main", Token: "cf-token-1"})
	var conn CloudflareConnection
	_ = json.Unmarshal(body, &conn)
	if code != 201 {
		t.Fatalf("add %d %s", code, body)
	}
	if err := m.readCloudflare(f.ctx, conn.ID); err != nil {
		t.Fatal(err)
	}
	block := CloudflareActionInput{Kind: "block", Connection: conn.ID, Zones: []string{testZone}, Value: "203.0.113.50", Hours: 24}
	preview := func(in CloudflareActionInput) (int, CloudflareActionPreview, []byte) {
		code, body := f.as(admin, "POST", "/api/firewall/cloudflare/changes/preview", in)
		var p CloudflareActionPreview
		_ = json.Unmarshal(body, &p)
		return code, p, body
	}
	if code, _, _ := preview(block); code != 409 {
		t.Fatalf("previewed with Cloudflare changes off: %d", code)
	}
	f.settings(func(s *Settings) { s.CloudflareWrites = true })
	if code, _, _ := preview(block); code != 409 {
		t.Fatalf("previewed on a connection without Allow Changes: %d", code)
	}
	if code, _ := f.as(admin, "PUT", "/api/firewall/cloudflare/connections/"+conn.ID+"/writes", WritesInput{Writes: true, Confirm: "main"}); code != 400 {
		t.Fatalf("allowed changes without the name: %d", code)
	}
	if code, _ := f.as(f.operator, "PUT", "/api/firewall/cloudflare/connections/"+conn.ID+"/writes", WritesInput{Writes: true, Confirm: "Main"}); code != 403 {
		t.Fatalf("operator allowed changes: %d", code)
	}
	if code, body := f.as(admin, "PUT", "/api/firewall/cloudflare/connections/"+conn.ID+"/writes", WritesInput{Writes: true, Confirm: "Main"}); code != 204 {
		t.Fatalf("allow changes %d %s", code, body)
	}
	for _, v := range []string{"203.0.113.99", "192.0.2.1", "203.0.113.0/20"} {
		in := block
		in.Value = v
		if code, _, body := preview(in); code != 400 {
			t.Fatalf("blocked %s: %d %s", v, code, body)
		}
	}
	code, p, body := preview(block)
	if code != 200 || p.Confirm != "203.0.113.50" || !p.NeedsApproval || len(p.Lines) != 1 {
		t.Fatalf("preview %d %s", code, body)
	}
	request := func(in CloudflareActionInput, p CloudflareActionPreview, confirm string) (int, CloudflareAction) {
		in.Digest, in.Confirm = p.Digest, confirm
		code, body := f.as(admin, "POST", "/api/firewall/cloudflare/changes", in)
		var a CloudflareAction
		_ = json.Unmarshal(body, &a)
		return code, a
	}
	if code, _ := request(block, p, "203.0.113.5"); code != 400 {
		t.Fatalf("wrong confirmation %d", code)
	}
	changed := block
	changed.Hours = 48
	if code, _ := request(changed, p, "203.0.113.50"); code != 409 {
		t.Fatalf("digest of another change accepted: %d", code)
	}
	code, a := request(block, p, "203.0.113.50")
	if code != 202 || a.State != "approval" || len(launched) != 0 || f.approval == nil || f.approval.Kind != CloudflareApprovalKind {
		t.Fatalf("request %d %+v", code, a)
	}
	if ok, _ := m.CloudflareApprovalPermit(f.ctx, approvals.Approval{}, f.operator); ok {
		t.Fatal("an operator may answer a Cloudflare change")
	}
	m.CloudflareApprovalResolved(f.ctx, approvals.Approval{RunID: a.ID, State: "approved", Responder: "bob"})
	if len(launched) != 1 {
		t.Fatalf("approved change not launched %v", launched)
	}
	if err := m.runCloudflare(f.ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if len(z.rules) != 1 {
		t.Fatalf("rules %v", z.rules)
	}
	for _, r := range z.rules {
		if !strings.HasPrefix(r["notes"].(string), "WeManageIt ") || r["mode"] != "block" {
			t.Fatalf("rule %v", r)
		}
	}

	// A second rule, whose note someone edits in Cloudflare, is left alone.
	f.settings(func(s *Settings) { s.CloudflareApproval = "never" })
	second := block
	second.Value, second.Mode, second.Hours = "198.51.100.0/24", "managed_challenge", 2
	_, p2, _ := preview(second)
	if code, a2 := request(second, p2, "198.51.100.0/24"); code != 202 || a2.State != "queued" {
		t.Fatalf("second %d %+v", code, a2)
	} else if err := m.runCloudflare(f.ctx, a2.ID); err != nil {
		t.Fatal(err)
	}
	z.mu.Lock()
	for _, r := range z.rules {
		if r["mode"] == "managed_challenge" {
			r["notes"] = "kept by hand"
		}
	}
	z.mu.Unlock()
	f.advance(3 * time.Hour)
	m.expireCloudflare(f.ctx)
	rules, _ := m.cloudflareRules(f.ctx, "", false, 50)
	states := map[string]string{}
	for _, r := range rules {
		states[r.Value] = r.State
	}
	if states["198.51.100.0/24"] != "changed" || states["203.0.113.50"] != "active" || len(z.rules) != 2 {
		t.Fatalf("after the challenge ended %v %d", states, len(z.rules))
	}
	f.advance(22 * time.Hour)
	m.expireCloudflare(f.ctx)
	if len(z.rules) != 1 || z.count("DELETE") != 1 {
		t.Fatalf("the block was not removed at its end date: %v", z.rules)
	}

	// Under Attack mode within the setting's limit, restored at the end
	// only while it is still on.
	ua := CloudflareActionInput{Kind: "under_attack", Connection: conn.ID, Zones: []string{testZone}, Hours: 200}
	if code, _, _ := preview(ua); code != 400 {
		t.Fatalf("Under Attack beyond the limit: %d", code)
	}
	ua.Hours = 2
	_, pu, body := preview(ua)
	if pu.Confirm != "example.com" {
		t.Fatalf("under attack preview %s", body)
	}
	_, au := request(ua, pu, "example.com")
	if err := m.runCloudflare(f.ctx, au.ID); err != nil || z.level != "under_attack" {
		t.Fatalf("under attack %v %s", err, z.level)
	}
	f.advance(3 * time.Hour)
	m.expireCloudflare(f.ctx)
	if z.level != "medium" {
		t.Fatalf("not restored: %s", z.level)
	}
	_, pu, _ = preview(ua)
	_, au = request(ua, pu, "example.com")
	_ = m.runCloudflare(f.ctx, au.ID)
	z.mu.Lock()
	z.level = "high"
	z.mu.Unlock()
	f.advance(3 * time.Hour)
	m.expireCloudflare(f.ctx)
	if z.level != "high" {
		t.Fatalf("restored over a level set in Cloudflare: %s", z.level)
	}

	// CrowdSec's bans pushed, leaving out protected addresses and ranges
	// Cloudflare does not take; removed when CrowdSec no longer bans them.
	dec := &fakeDecisions{list: []crowdsec.Decision{{Type: "ban", Scope: "ip", Value: "203.0.113.60"}, {Type: "ban", Scope: "ip", Value: "203.0.113.99"},
		{Type: "ban", Scope: "range", Value: "203.0.112.0/22"}, {Type: "captcha", Scope: "ip", Value: "203.0.113.61"}}}
	m.SetCrowdSec(dec)
	sync := CloudflareActionInput{Kind: "sync_on", Connection: conn.ID, Zones: []string{testZone}, Max: 10}
	_, ps, body := preview(sync)
	if ps.SyncCount != 1 || ps.Confirm != "Main" {
		t.Fatalf("sync preview %s", body)
	}
	_, as := request(sync, ps, "Main")
	cfHook = nil
	if err := m.runCloudflare(f.ctx, as.ID); err != nil {
		t.Fatal(err)
	}
	cfHook = func(_ *Module, id string) { launched = append(launched, id) }
	m.syncCloudflare(f.ctx, true)
	pushed := 0
	for _, r := range z.rules {
		if c, _ := r["configuration"].(map[string]any); c["value"] == "203.0.113.60" {
			pushed++
		}
	}
	if pushed != 1 {
		t.Fatalf("pushed %v", z.rules)
	}
	dec.list = nil
	m.syncCloudflare(f.ctx, true)
	if len(z.rules) != 1 || dec.changes != 0 {
		t.Fatalf("not removed after CrowdSec lifted it, or CrowdSec was changed: %v %d", z.rules, dec.changes)
	}

	// The kill switch cancels changes waiting.
	f.settings(func(s *Settings) { s.CloudflareApproval = "always" })
	_, p3, _ := preview(block)
	_, a3 := request(block, p3, "203.0.113.50")
	m.stopCloudflare(f.ctx, "ann", "")
	list, _ := m.cloudflareActions(f.ctx, 50)
	for _, x := range list {
		if x.ID == a3.ID && x.State != "rejected" {
			t.Fatalf("waiting change not cancelled: %+v", x)
		}
	}

	// A ban Cloudflare refuses is not asked for again every pass, and does
	// not hold up the next one; wide ranges and Cloudflare's own edge are
	// never pushed.
	z.mu.Lock()
	z.refuse = "203.0.113.70"
	z.mu.Unlock()
	dec.list = []crowdsec.Decision{{Type: "ban", Scope: "ip", Value: "203.0.113.70"}, {Type: "ban", Scope: "ip", Value: "203.0.113.71"},
		{Type: "ban", Scope: "range", Value: "198.51.0.0/16"}, {Type: "ban", Scope: "ip", Value: "104.16.0.9"}}
	before := z.count("POST /zones/" + testZone + "/firewall/access_rules/rules")
	for i := 0; i < 3; i++ {
		m.syncCloudflare(f.ctx, true)
	}
	if posts := z.count("POST /zones/"+testZone+"/firewall/access_rules/rules") - before; posts != 2 {
		t.Fatalf("%d adds in three passes, want 2 (the refused one once, the next one once)", posts)
	}
	values := map[string]bool{}
	for _, r := range z.rules {
		if c, _ := r["configuration"].(map[string]any); c != nil {
			values[c["value"].(string)] = true
		}
	}
	if !values["203.0.113.71"] || values["198.51.0.0/16"] || values["104.16.0.9"] {
		t.Fatalf("pushed %v", values)
	}
	dec.list = nil
	m.syncCloudflare(f.ctx, true)

	// The token is never returned or audited.
	_, body = f.as(admin, "GET", "/api/firewall/cloudflare/changes", nil)
	_, conns := f.as(admin, "GET", "/api/firewall/cloudflare/connections", nil)
	var audited string
	_ = m.DB.QueryRow(f.ctx, `SELECT COALESCE(string_agg(a::text,' '),'') FROM audit a`).Scan(&audited)
	for _, s := range []string{string(body), string(conns), audited} {
		if strings.Contains(s, "cf-token-1") {
			t.Fatal("the Cloudflare token leaked")
		}
	}
}
