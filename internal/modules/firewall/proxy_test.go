package firewall

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

func proxyAnswer(at time.Time, pangolin bool) agentprotocol.ProxyLog {
	minute := at.Truncate(time.Minute)
	return agentprotocol.ProxyLog{State: agentprotocol.ProxyOK, Source: "container:traefik", Format: "json", Pangolin: pangolin, Cursor: "container|t1|1", Lines: 120,
		Minutes: []agentprotocol.ProxyMinute{
			{Minute: minute, Router: "app@http", Requests: 100, S2xx: 90, S4xx: 8, S5xx: 2, Denied: 3, AuthFailed: 4, RateLimited: 1, Bytes: 10000, DurationMs: 1000},
			{Minute: minute, Router: "admin@http", Requests: 20, S2xx: 20},
		},
		Top: []agentprotocol.ProxyTop{{Minute: minute, Kind: "path", Key: "/login?token=x", Count: 30}, {Minute: minute, Kind: "agent", Key: "curl/8", Count: 9}, {Minute: minute, Kind: "client", Key: "198.51.100.20", Count: 7}},
		Events: []agentprotocol.ProxyRequest{
			{At: at.Add(-30 * time.Second), Kind: "auth_failed", Client: "198.51.100.20", Host: "app.example.com", Method: "POST", Path: "/login?x=1", Status: 401, Router: "app@http", UserAgent: "curl/8"},
			{At: at.Add(-20 * time.Second), Kind: "denied", Client: "198.51.100.21", Path: "/admin", Status: 403, Router: "app@http"},
		}}
}

// TestProxyReadAndView reads a Server's proxy log through its agent,
// keeps counts and refused requests (as Pangolin's when Pangolin runs
// there), adds counts that arrive in two reads, and serves the view only
// to people who may read the Server.
func TestProxyReadAndView(t *testing.T) {
	f := newFixture(t)
	var asked []agentprotocol.ProxyLogRequest
	answer := proxyAnswer(f.m.now(), true)
	f.m.ProxyLog = func(_ context.Context, agent string, in agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error) {
		asked = append(asked, in)
		return answer, nil
	}
	f.m.readProxyDue(f.ctx)
	if len(asked) != 1 || asked[0].Cursor != "" {
		t.Fatalf("asked %+v", asked)
	}
	// Not due again within the background interval.
	f.m.readProxyDue(f.ctx)
	if len(asked) != 1 {
		t.Fatal("read again before it was due")
	}
	f.advance(2 * time.Minute)
	f.m.readProxyDue(f.ctx)
	if len(asked) != 2 || asked[1].Cursor != "container|t1|1" {
		t.Fatalf("second read %+v", asked)
	}
	code, body := f.call("viewer", "GET", "/api/firewall/proxy?hours=24", nil)
	var v ProxyView
	json.Unmarshal(body, &v)
	if code != 200 || len(v.Servers) != 1 || !v.Servers[0].Pangolin || v.Totals.Requests != 240 || v.Totals.AuthFailed != 8 || len(v.Routers) != 2 {
		t.Fatalf("view %d %s", code, body)
	}
	if len(v.TopPaths) != 1 || v.TopPaths[0].Key != "/login" || v.TopPaths[0].Count != 60 || len(v.TopClients) != 1 {
		t.Fatalf("top %+v %+v", v.TopPaths, v.TopClients)
	}
	// Refused requests are Pangolin's events, without query strings, kept once.
	if len(v.Recent) != 2 || v.Recent[0].Source != "pangolin" || v.Recent[1].Path != "/login" || v.Recent[1].Status != 401 || v.Recent[1].Action != "auth_failed" {
		t.Fatalf("recent %+v", v.Recent)
	}
	// An agent that does not know the task is told to upgrade.
	f.m.ProxyLog = func(context.Context, string, agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error) {
		return agentprotocol.ProxyLog{}, errUnknownOp
	}
	f.advance(2 * time.Minute)
	f.m.readProxyDue(f.ctx)
	_, body = f.call("admin", "GET", "/api/firewall/proxy", nil)
	json.Unmarshal(body, &v)
	if v.Servers[0].State != agentprotocol.ProxyUnavailable || !strings.Contains(v.Servers[0].Message, "upgrade") {
		t.Fatalf("old agent %+v", v.Servers[0])
	}
	f.m.CanRead = func(context.Context, string, string, string) bool { return false }
	_, body = f.call("viewer", "GET", "/api/firewall/proxy", nil)
	json.Unmarshal(body, &v)
	if len(v.Servers) != 0 || v.Totals.Requests != 0 || len(v.Recent) != 0 {
		t.Fatalf("hidden %s", body)
	}
}

type unknownOp struct{}

func (unknownOp) Error() string { return "Unknown agent operation" }

var errUnknownOp error = unknownOp{}

// TestCollectSettings needs the right, checks the access log path, refuses
// a stale version, audits, and stops reading a Server turned off.
func TestCollectSettings(t *testing.T) {
	f := newFixture(t)
	path := "/api/environments/" + f.env + "/firewall/collect"
	code, body := f.call("viewer", "GET", path, nil)
	var c Collect
	json.Unmarshal(body, &c)
	if code != 200 || !c.ProxyLog || c.Traffic || c.Version != 0 {
		t.Fatalf("defaults %d %s", code, body)
	}
	if code, _ = f.call("operator", "PUT", path, Collect{ProxyLog: false}); code != 403 {
		t.Fatalf("without the right %d", code)
	}
	f.m.HasRight = func(_ context.Context, _ string, right string) bool { return right == CollectRight }
	for _, bad := range []string{"/etc/shadow", "/var/log/../etc/x.log", "/var/log/a;b.log"} {
		if code, _ = f.call("operator", "PUT", path, Collect{ProxyLog: true, ProxyPath: bad}); code != 400 {
			t.Fatalf("path %q: %d", bad, code)
		}
	}
	code, body = f.call("operator", "PUT", path, Collect{ProxyLog: false, ProxyPath: "/var/log/traefik/access.log"})
	json.Unmarshal(body, &c)
	if code != 200 || c.Version != 1 || c.ProxyLog {
		t.Fatalf("save %d %s", code, body)
	}
	if code, _ = f.call("operator", "PUT", path, Collect{ProxyLog: true}); code != 409 {
		t.Fatalf("stale version %d", code)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='firewall.collect'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("audits %d", audits)
	}
	reads := 0
	f.m.ProxyLog = func(context.Context, string, agentprotocol.ProxyLogRequest) (agentprotocol.ProxyLog, error) {
		reads++
		return proxyAnswer(f.m.now(), false), nil
	}
	f.m.readProxyDue(f.ctx)
	if reads != 0 {
		t.Fatal("read a Server whose proxy log is turned off")
	}
}

// fakeCloudflare answers the calls WeManageIt makes, checking the token.
func fakeCloudflare(t *testing.T, events func() []map[string]any) (*httptest.Server, *[]string) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer cf-token-1" {
			w.WriteHeader(403)
			io.WriteString(w, `{"success":false,"errors":[{"code":9109,"message":"Invalid access token"}]}`)
			return
		}
		switch {
		case r.URL.Path == "/zones":
			io.WriteString(w, `{"success":true,"errors":[],"result":[{"id":"0123456789abcdef0123456789abcdef","name":"example.com","status":"active","paused":false,"plan":{"name":"Free Website"}}]}`)
		case strings.HasSuffix(r.URL.Path, "/dns_records") && (r.URL.Query().Get("type") == "A" || r.URL.Query().Get("type") == ""):
			io.WriteString(w, `{"success":true,"errors":[],"result":[{"id":"rec1","name":"www.example.com","type":"A","content":"100.24.0.10","proxied":true},{"id":"rec2","name":"origin.example.com","type":"A","content":"100.24.0.10","proxied":false},{"id":"rec3","name":"bad","type":"A","content":"nope","proxied":false}]}`)
		case strings.HasSuffix(r.URL.Path, "/dns_records"):
			io.WriteString(w, `{"success":true,"errors":[],"result":[]}`)
		case strings.HasSuffix(r.URL.Path, "/settings/security_level"):
			io.WriteString(w, `{"success":true,"errors":[],"result":{"id":"security_level","value":"medium"}}`)
		case strings.HasSuffix(r.URL.Path, "/dnssec"):
			io.WriteString(w, `{"success":true,"errors":[],"result":{"status":"disabled"}}`)
		case r.URL.Path == "/graphql":
			var q struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			json.NewDecoder(r.Body).Decode(&q)
			if strings.Contains(q.Query, "botScore") {
				io.WriteString(w, `{"data":{"viewer":{"zones":[{"httpRequestsAdaptiveGroups":[{"count":50,"dimensions":{"botScore":1,"botScoreSrcName":"Heuristics"}},{"count":20,"dimensions":{"botScore":12,"botScoreSrcName":"Machine Learning"}},
{"count":900,"dimensions":{"botScore":"95","botScoreSrcName":"Machine Learning"}},{"count":30,"dimensions":{"botScore":1,"botScoreSrcName":"Verified Bot"}},{"count":7,"dimensions":{"botScore":0,"botScoreSrcName":"Not Computed"}}]}]}},"errors":null}`)
				return
			}
			if !strings.Contains(q.Query, "firewallEventsAdaptive") || q.Variables["zoneTag"] != "0123456789abcdef0123456789abcdef" {
				t.Errorf("query %+v", q)
			}
			b, _ := json.Marshal(map[string]any{"data": map[string]any{"viewer": map[string]any{"zones": []any{map[string]any{"firewallEventsAdaptive": events()}}}}, "errors": nil})
			w.Write(b)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// TestCloudflare adds a connection with a sealed token that is never
// returned or audited, reads zones and security events into the event
// store once, and shows them to administrators only.
func TestCloudflare(t *testing.T) {
	f := newFixture(t)
	vault, err := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	f.m.Vault = vault
	at := f.m.now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	srv, calls := fakeCloudflare(t, func() []map[string]any {
		return []map[string]any{
			{"action": "block", "clientAsn": "64496", "clientCountryName": "NL", "clientIP": "203.0.113.50", "clientRequestHTTPHost": "example.com", "clientRequestPath": "/wp-login.php", "datetime": at, "rayName": "8a1b2c3d4e5f6a7b", "ruleId": "abc", "source": "firewallManaged", "userAgent": "bot"},
			{"action": "managed_challenge", "clientAsn": "64497", "clientCountryName": "US", "clientIP": "2001:db8::5", "clientRequestHTTPHost": "example.com", "clientRequestPath": "/", "datetime": at, "rayName": "8a1b2c3d4e5f6a7c", "ruleId": "", "source": "securitylevel", "userAgent": "x"},
			{"action": "block", "clientAsn": "64498", "clientCountryName": "DE", "clientIP": "192.0.2.9", "clientRequestHTTPHost": "example.com", "clientRequestPath": "/api", "datetime": at, "rayName": "8a1b2c3d4e5f6a7d", "ruleId": "rl1", "source": "ratelimit", "userAgent": "y"},
		}
	})
	f.m.CloudflareAPI, f.m.Client = srv.URL, srv.Client()
	f.m.ResolveName = func(context.Context, string) error { return nil }
	if code, _ := f.call("admin", "POST", "/api/firewall/cloudflare/connections", CloudflareInput{Name: "Main", Token: ""}); code != 400 {
		t.Fatalf("no token %d", code)
	}
	if code, _ := f.call("operator", "POST", "/api/firewall/cloudflare/connections", CloudflareInput{Name: "Main", Token: "cf-token-1"}); code != 403 {
		t.Fatalf("operator added a connection: %d", code)
	}
	code, body := f.call("admin", "POST", "/api/firewall/cloudflare/connections", CloudflareInput{Name: "Main", Token: "cf-token-1"})
	var c CloudflareConnection
	json.Unmarshal(body, &c)
	if code != 201 || strings.Contains(string(body), "cf-token-1") {
		t.Fatalf("add %d %s", code, body)
	}
	if err := f.m.readCloudflare(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.m.readCloudflare(f.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	_, body = f.call("admin", "GET", "/api/firewall/cloudflare", nil)
	var v CloudflareView
	json.Unmarshal(body, &v)
	if len(v.Connections) != 1 || v.Connections[0].State != "ok" || len(v.Connections[0].Zones) != 1 || v.Connections[0].Zones[0].SecurityLevel != "medium" || v.Connections[0].Zones[0].Plan != "Free Website" {
		t.Fatalf("connections %s", body)
	}
	if v.Actions["block"] != 1 || v.Actions["challenge"] != 1 || v.Actions["rate_limited"] != 1 || len(v.Recent) != 3 {
		t.Fatalf("events counted twice or mapped wrong: %+v %d", v.Actions, len(v.Recent))
	}
	if len(v.TopCountries) != 3 || v.Recent[0].Host != "example.com" {
		t.Fatalf("view %s", body)
	}
	// FW4: the zone's A and AAAA records are kept for the exposure map.
	var records int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fw_cloudflare_dns`).Scan(&records)
	if records != 2 {
		t.Fatalf("records %d", records)
	}
	// Bot scores and the audit of the zone's records, read once an hour.
	z := v.Connections[0].Zones[0]
	if z.Bots == nil || z.Bots.Message != "" || z.Bots.Automated != 50 || z.Bots.LikelyAutomated != 20 || z.Bots.LikelyHuman != 900 || z.Bots.Verified != 30 || z.Bots.NotScored != 7 || z.Bots.Sources[0].Key != "Machine Learning" {
		t.Fatalf("bots %+v", z.Bots)
	}
	if z.DNS == nil || z.DNS.Message != "" || z.DNS.DNSSEC != "disabled" || !slices.ContainsFunc(z.DNS.Findings, func(d DNSFinding) bool {
		return d.Kind == "origin_exposed" && d.Name == "origin.example.com"
	}) {
		t.Fatalf("dns audit %+v", z.DNS)
	}
	if n := len(slices.DeleteFunc(slices.Clone(*calls), func(c string) bool { return !strings.HasSuffix(c, "/dnssec") })); n != 1 {
		t.Fatalf("audited %d times within an hour", n)
	}
	for _, e := range v.Recent {
		if e.Source != "cloudflare" || e.ASN == 0 {
			t.Fatalf("event %+v", e)
		}
	}
	if strings.Contains(string(body), "cf-token-1") {
		t.Fatal("token in the view")
	}
	// The token is sealed in the database and never audited.
	var sealed string
	f.m.DB.QueryRow(f.ctx, `SELECT token FROM fw_cloudflare`).Scan(&sealed)
	var audited string
	f.m.DB.QueryRow(f.ctx, `SELECT COALESCE(string_agg(COALESCE(details::text,''),' '),'') FROM audit WHERE action LIKE 'firewall.cloudflare%'`).Scan(&audited)
	if sealed == "" || strings.Contains(sealed, "cf-token-1") || strings.Contains(audited, "cf-token-1") {
		t.Fatalf("token stored or audited in the clear")
	}
	// Viewers see neither the tab nor Cloudflare's events.
	if code, _ = f.call("viewer", "GET", "/api/firewall/cloudflare", nil); code != 403 {
		t.Fatalf("viewer %d", code)
	}
	f.m.CanRead = func(context.Context, string, string, string) bool { return true }
	_, body = f.call("viewer", "GET", "/api/firewall/events?source=cloudflare", nil)
	if string(bytes.TrimSpace(body)) != "[]" {
		t.Fatalf("viewer events %s", body)
	}
	// A refused token is shown as an error, without the token.
	code, _ = f.call("admin", "PUT", "/api/firewall/cloudflare/connections/"+c.ID, CloudflareInput{Name: "Main", Token: "wrong", Revision: 1})
	if code != 200 {
		t.Fatalf("change %d", code)
	}
	f.m.readCloudflare(f.ctx, c.ID)
	_, body = f.call("admin", "GET", "/api/firewall/cloudflare/connections", nil)
	var list []CloudflareConnection
	json.Unmarshal(body, &list)
	if list[0].State != "error" || !strings.Contains(list[0].Message, "refused the token") || strings.Contains(string(body), "wrong") {
		t.Fatalf("refused %s", body)
	}
	if code, _ = f.call("admin", "PUT", "/api/firewall/cloudflare/connections/"+c.ID, CloudflareInput{Name: "Main", Revision: 1}); code != 409 {
		t.Fatalf("stale revision %d", code)
	}
	if code, _ = f.call("admin", "DELETE", "/api/firewall/cloudflare/connections/"+c.ID, nil); code != 204 {
		t.Fatalf("remove %d", code)
	}
	if len(*calls) == 0 {
		t.Fatal("no calls")
	}
}

// TestCloudflareMapping normalises actions and keeps rate limits apart.
func TestCloudflareMapping(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"block", "firewallCustom"}: "block", {"block", "ratelimit"}: "rate_limited", {"managed_challenge", "bic"}: "challenge",
		{"jschallenge", "waf"}: "challenge", {"skip", "firewallCustom"}: "allow", {"log", "waf"}: "log", {"connection_close", "l7ddos"}: "block",
	} {
		if got := cfAction(in[0], in[1]); got != want {
			t.Errorf("%v: %s, want %s", in, got, want)
		}
	}
	if _, ok := cfToEvent("z", cfEvent{Action: "block"}); ok {
		t.Fatal("an event without a ray name has no identity")
	}
	e, ok := cfToEvent("z", cfEvent{Action: "block", RayName: "r1", Datetime: time.Unix(100, 0), ClientIP: "::ffff:192.0.2.1", Country: "XX", ClientAsn: json.Number("13335"), Path: "/a?b=c"})
	if !ok || e.SrcIP != "192.0.2.1" || e.ASN != 13335 || e.Geo != "XX" || e.Ref != "cf:z:r1" {
		t.Fatalf("event %+v", e)
	}
}
