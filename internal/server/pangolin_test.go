package server

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/modules/pangolin/pangolintest"
)

type pangolinTest struct {
	OK      bool
	Org     string
	Warning string
	Checks  []struct{ Name, State, Detail string }
}

// TestPangolinConnections adds Pangolin connections with organization and
// root keys, tests them without changing anything, and keeps keys out of
// answers, errors and the audit log.
func TestPangolinConnections(t *testing.T) {
	f := newBackupFixture(t)
	p := pangolintest.New()
	defer p.Close()
	p.Contract(t)
	p.Keys["limited"] = pangolintest.Key{Org: "acme", Actions: map[string]bool{"getOrg": true}}
	p.Keys["root-key"] = pangolintest.Key{Root: true}
	p.Orgs["other"] = "Other"

	base := map[string]any{"name": "Edge", "url": p.API(), "orgId": "acme", "apiKey": "org-key", "caPem": p.CA(), "dashboardUrl": "https://pangolin.example.com/"}
	with := func(changes map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	for _, bad := range []map[string]any{
		with(map[string]any{"url": strings.Replace(p.API(), "https://", "http://", 1)}),
		with(map[string]any{"orgId": "acme/../x"}),
		with(map[string]any{"keyKind": "root", "apiKey": "root-key"}),
		with(map[string]any{"serverWide": true}),
		with(map[string]any{"apiKey": ""}),
		with(map[string]any{"caPem": "not a certificate"}),
		with(map[string]any{"dashboardUrl": "http://pangolin.example.com"}),
	} {
		f.call("POST", "/api/pangolin/connections", bad, 400)
	}
	id := idFrom(f.call("POST", "/api/pangolin/connections", base, 200))
	f.call("POST", "/api/pangolin/connections", with(map[string]any{"url": p.Server.URL}), 409)

	raw := f.call("GET", "/api/pangolin/connections", nil, 200)
	if strings.Contains(string(raw), "org-key") || strings.Contains(string(raw), "BEGIN CERTIFICATE") {
		t.Fatalf("connection list shows the key or CA: %s", raw)
	}
	var conns []struct {
		ID, URL, DashboardURL, KeyKind string
		KeySaved, PrivateCA            bool
		Version                        int
	}
	json.Unmarshal(raw, &conns)
	if len(conns) != 1 || conns[0].URL != p.API() || conns[0].DashboardURL != "https://pangolin.example.com" || conns[0].KeyKind != "org" || !conns[0].KeySaved || !conns[0].PrivateCA {
		t.Fatalf("connections %+v", conns)
	}

	before := len(p.Requests)
	var result pangolinTest
	json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+id+"/test", nil, 200), &result)
	if !result.OK || result.Org != "Acme" || len(result.Checks) != 3 || result.Warning != "" {
		t.Fatalf("test %+v", result)
	}
	// The test only reads.
	for _, req := range p.Requests[before:] {
		if !strings.HasPrefix(req, "GET ") {
			t.Fatalf("connection test changed something: %s", req)
		}
	}

	update := func(changes map[string]any) pangolinTest {
		var c []struct{ Version int }
		json.Unmarshal(f.call("GET", "/api/pangolin/connections", nil, 200), &c)
		changes["version"] = c[0].Version
		f.call("PUT", "/api/pangolin/connections/"+id, with(changes), 200)
		var r pangolinTest
		json.Unmarshal(f.call("POST", "/api/pangolin/connections/"+id+"/test", nil, 200), &r)
		return r
	}
	// A key without permission to list is denied at that check.
	r := update(map[string]any{"apiKey": "limited"})
	if r.OK || r.Checks[0].State != "ok" || r.Checks[1].State != "denied" || r.Checks[2].State != "denied" {
		t.Fatalf("limited key %+v", r)
	}
	// Another organization's key is refused; a wrong key too, without
	// repeating it even when Pangolin does.
	p.EchoKey = true
	r = update(map[string]any{"apiKey": "wrong-secret-key"})
	if r.OK || r.Checks[0].State != "denied" || strings.Contains(r.Checks[0].Detail, "wrong-secret-key") {
		t.Fatalf("wrong key %+v", r)
	}
	r = update(map[string]any{"apiKey": "org-key", "orgId": "other"})
	if r.OK || r.Checks[0].State != "denied" {
		t.Fatalf("other organization %+v", r)
	}
	p.EchoKey = false
	// An empty key keeps the saved one.
	if r = update(map[string]any{"apiKey": ""}); !r.OK {
		t.Fatalf("kept key %+v", r)
	}
	// A root key declared as an organization key is flagged; as a root key
	// with server-wide operations allowed, it is accepted.
	if r = update(map[string]any{"apiKey": "root-key"}); !r.OK || !strings.Contains(r.Warning, "every organization") {
		t.Fatalf("root as org %+v", r)
	}
	if r = update(map[string]any{"apiKey": "root-key", "keyKind": "root", "serverWide": true}); !r.OK || r.Warning != "" {
		t.Fatalf("root %+v", r)
	}
	// The key can come from a shared value instead.
	f.call("PUT", "/api/stack-values/PANGOLIN_KEY", map[string]any{"value": "org-key", "secret": true}, 200)
	f.call("PUT", "/api/pangolin/connections/"+id, with(map[string]any{"apiKey": "x", "keyValue": "PANGOLIN_KEY", "version": 99}), 400)
	f.call("PUT", "/api/pangolin/connections/"+id, with(map[string]any{"apiKey": "", "keyValue": "MISSING", "version": 99}), 400)
	if r = update(map[string]any{"apiKey": "", "keyValue": "PANGOLIN_KEY"}); !r.OK {
		t.Fatalf("shared value key %+v", r)
	}
	var sealed string
	f.db.QueryRow(f.ctx, `SELECT api_key FROM pangolin_connections`).Scan(&sealed)
	if sealed != "" {
		t.Fatal("a saved key remained after choosing a shared value")
	}
	// An empty CA keeps the pinned one; clearing it trusts public
	// certificates, which the stand-in's is not.
	if r = update(map[string]any{"apiKey": "", "keyValue": "PANGOLIN_KEY", "caPem": ""}); !r.OK {
		t.Fatalf("kept CA %+v", r)
	}
	if r = update(map[string]any{"apiKey": "", "keyValue": "PANGOLIN_KEY", "caPem": "", "clearCa": true}); r.OK || !strings.Contains(r.Checks[0].Detail, "certificate") {
		t.Fatalf("cleared CA %+v", r)
	}
	// Stale versions are refused.
	f.call("PUT", "/api/pangolin/connections/"+id, with(map[string]any{"version": 1}), 409)

	var leaked int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action LIKE 'pangolin.%' AND (resource LIKE '%key%' OR outcome LIKE '%key%')`).Scan(&leaked)
	var audits int
	f.db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action IN ('pangolin.connection.save','pangolin.connection.test')`).Scan(&audits)
	if leaked != 0 || audits < 10 {
		t.Fatalf("audit leaked %d, recorded %d", leaked, audits)
	}
	var stored string
	f.db.QueryRow(f.ctx, `SELECT coalesce(test::text,'')||last_error FROM pangolin_connections`).Scan(&stored)
	if strings.Contains(stored, "wrong-secret-key") || strings.Contains(stored, "org-key") {
		t.Fatalf("stored result has a key: %s", stored)
	}

	f.call("DELETE", "/api/pangolin/connections/"+id, nil, 200)
	f.call("DELETE", "/api/pangolin/connections/"+id, nil, 404)
}
