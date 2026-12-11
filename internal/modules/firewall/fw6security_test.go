package firewall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestFeedFetchRefusesInternal: a feed's download never reaches loopback,
// private or metadata addresses, however the address is written; the check
// runs on the address dialled, so DNS rebinding and decimal or mapped forms
// are caught too.
func TestFeedFetchRefusesInternal(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("198.51.100.1\n")) }))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	for _, u := range []string{srv.URL + "/list", "https://localhost" + port + "/list", "https://[::ffff:127.0.0.1]" + port + "/list", "https://2130706433" + port + "/list"} {
		if _, err := feedFetch(ctx, u, nil); err == nil {
			t.Errorf("%s was downloaded", u)
		}
	}
	for _, bad := range []string{"https://[::ffff:127.0.0.1]/list", "https://[fd00:ec2::254]/latest", "https://100.64.0.1/x", "https://[::1]/x", "file:///etc/passwd", "https://u@example.com/x"} {
		if checkFeedURL(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// TestSpoofWarnings: a rule that forgeable sources alone can trigger says
// so; one that needs a second, connection-based source does not.
func TestSpoofWarnings(t *testing.T) {
	has := func(w []string) bool { return strings.Contains(strings.Join(w, " "), "forged") }
	if !has(spoofWarnings(ResponseSpec{Sources: []string{"host_fw"}, MinSources: 1})) {
		t.Error("a host firewall only rule has no warning")
	}
	if !has(spoofWarnings(ResponseSpec{MinSources: 1})) {
		t.Error("a rule on every source has no warning")
	}
	if !has(spoofWarnings(ResponseSpec{Sources: []string{"host_fw", "ids", "fail2ban"}, MinSources: 2})) {
		t.Error("two forgeable sources meet a minimum of two")
	}
	if has(spoofWarnings(ResponseSpec{Sources: []string{"host_fw", "fail2ban"}, MinSources: 2})) {
		t.Error("a rule needing Fail2ban as well warned")
	}
	if has(spoofWarnings(ResponseSpec{Sources: []string{"host_fw"}, MinSources: 1, Feeds: []string{platform.ID()}})) {
		t.Error("a rule needing a feed warned")
	}
	if !strings.Contains(strings.Join(spoofWarnings(ResponseSpec{Sources: []string{"traefik"}, MinSources: 1}), " "), "X-Forwarded-For") {
		t.Error("no forwarded header warning for Traefik")
	}
}

// TestResponseScopeAndProtection: a rule counts, for someone who is not an
// administrator, only the events of its own Servers, so its preview and
// responses show nothing from Servers they may not read; responses are
// shown to who may read the Servers whose events made them; Cloudflare's
// edge, the Servers' own addresses and the addresses administrators and
// operators sign in from are never banned; a rule whose feed was removed
// says so.
func TestResponseScopeAndProtection(t *testing.T) {
	f := newResponseFixture(t)
	m := f.m
	f.settings(func(s *Settings) { s.ActiveResponse = true; s.ResponseApproval = "never" })
	other := platform.ID()
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'db-1','agent://agent-2')`, other); err != nil {
		t.Fatal(err)
	}
	at := func(env, addr string, n int, sources ...string) {
		t.Helper()
		for i := 0; i < n; i++ {
			if _, err := m.DB.Exec(f.ctx, `INSERT INTO sec_events(at,source,action,src_ip,environment_id) VALUES($1,$2,'block',$3::inet,$4::uuid)`,
				m.now().Add(-time.Minute), sources[i%len(sources)], addr, env); err != nil {
				t.Fatal(err)
			}
		}
	}
	// web-1's own public address, as its agent reports it.
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO fw_exposure_hosts(environment_id,state,addresses,checked_at,ok_at) VALUES($1,'ok',$2,$3,$3)`,
		f.env, `[{"interface":"eth0","address":"93.184.216.40"}]`, m.now()); err != nil {
		t.Fatal(err)
	}
	// An operator signed in from 93.184.216.50.
	admin := platform.User{ID: platform.ID(), Username: "ada", Role: "admin"}
	if _, err := m.DB.Exec(f.ctx, `ALTER TABLE sessions ADD COLUMN IF NOT EXISTS address text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS last_seen timestamptz NOT NULL DEFAULT now();
INSERT INTO users(id,username,password_hash,role) VALUES('`+f.operator.ID+`','olga','x','operator'),('`+admin.ID+`','ada','x','admin')`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO sessions(token_hash,user_id,expires_at,address,last_seen) VALUES('h1',$1::uuid,$2,'93.184.216.50',$3)`, f.operator.ID, m.now().Add(time.Hour), m.now()); err != nil {
		t.Fatal(err)
	}
	m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		switch id {
		case f.operator.ID:
			return f.operator, true
		case admin.ID:
			return admin, true
		}
		return platform.User{}, false
	}

	at(other, "93.184.216.34", 25, "traefik", "fail2ban") // seen only on db-1
	at(f.env, "104.16.1.1", 25, "traefik", "fail2ban")    // Cloudflare's edge
	at(f.env, "93.184.216.40", 25, "traefik", "fail2ban") // web-1 itself
	at(f.env, "93.184.216.50", 25, "traefik", "fail2ban") // the operator
	at(f.env, "93.184.216.60", 25, "traefik", "fail2ban") // an attacker
	at(f.env, "93.184.216.70", 25, "host_fw")             // forgeable only
	in := ResponseRuleInput{Name: "Web Refusals", Spec: ResponseSpec{Threshold: 20, WindowMinutes: 10, MinSources: 2, Engines: []string{"crowdsec"},
		Servers: []string{f.env}, DurationMinutes: 60}}
	code, body := f.as(f.operator, "POST", "/api/firewall/response/rules", in)
	if code != 201 {
		t.Fatalf("create %d %s", code, body)
	}
	var rule ResponseRule
	_ = json.Unmarshal(body, &rule)

	preview := func(u platform.User) map[string]Candidate {
		t.Helper()
		code, body := f.as(u, "POST", "/api/firewall/response/rules/"+rule.ID+"/preview", nil)
		if code != 200 {
			t.Fatalf("preview %d %s", code, body)
		}
		var p RulePreview
		_ = json.Unmarshal(body, &p)
		out := map[string]Candidate{}
		for _, c := range p.Candidates {
			out[c.Address] = c
		}
		return out
	}
	op := preview(f.operator)
	if _, ok := op["93.184.216.34"]; ok {
		t.Fatalf("the operator's preview counted db-1's events: %v", op)
	}
	for _, a := range []string{"104.16.1.1", "93.184.216.40", "93.184.216.50"} {
		if c, ok := op[a]; !ok || !c.Protected {
			t.Errorf("%s not protected: %+v", a, c)
		}
	}
	if c := op["93.184.216.60"]; c.Protected {
		t.Error("the attacker is protected")
	}
	m.CanExecute = func(context.Context, string, string, string) bool { return true }
	if ad := preview(admin); ad["93.184.216.34"].Address == "" {
		t.Fatalf("an administrator's preview missed db-1's events: %v", ad)
	}

	// The dry run follows whoever last changed the rule: the operator.
	m.runResponses(f.ctx, true)
	st := f.states()
	if st["93.184.216.60"] != "dry_run" || st["93.184.216.34"] != "" || st["104.16.1.1"] != "protected" {
		t.Fatalf("dry run %v", st)
	}

	// An administrator's rule counts every Server's events; its response is
	// shown only to who may read db-1 as well.
	in.Name, in.Spec.Servers = "Everywhere", []string{f.env}
	code, body = f.as(admin, "POST", "/api/firewall/response/rules", in)
	if code != 201 {
		t.Fatalf("admin create %d %s", code, body)
	}
	m.runResponses(f.ctx, true)
	var envs []string
	if err := m.DB.QueryRow(f.ctx, `SELECT environment_ids::text[] FROM fw_active_responses WHERE rule_name='Everywhere' AND address='93.184.216.34'`).Scan(&envs); err != nil {
		t.Fatalf("no response for db-1's address: %v", err)
	}
	if len(envs) != 2 {
		t.Fatalf("response Servers %v, want web-1 and db-1", envs)
	}
	m.CanRead = func(_ context.Context, _, _, id string) bool { return id == f.env }
	_, body = f.as(f.viewer, "GET", "/api/firewall/response", nil)
	if strings.Contains(string(body), "93.184.216.34") {
		t.Fatal("a viewer of web-1 saw an address seen only on db-1")
	}

	// A rule whose feed is gone says so in its preview and when it runs.
	feed := platform.ID()
	if _, err := m.DB.Exec(f.ctx, `INSERT INTO fw_threat_feeds(id,kind,name,enabled,action,confidence,sync_minutes,expiry_hours,created_at,updated_at) VALUES($1,'list','Mine',true,'block',80,60,24,$2,$2)`, feed, m.now()); err != nil {
		t.Fatal(err)
	}
	in.Name, in.Spec.Feeds = "With Feed", []string{feed}
	code, body = f.as(f.operator, "POST", "/api/firewall/response/rules", in)
	if code != 201 {
		t.Fatalf("feed rule %d %s", code, body)
	}
	var withFeed ResponseRule
	_ = json.Unmarshal(body, &withFeed)
	if _, err := m.DB.Exec(f.ctx, `DELETE FROM fw_threat_feeds WHERE id=$1`, feed); err != nil {
		t.Fatal(err)
	}
	code, body = f.as(f.operator, "POST", "/api/firewall/response/rules/"+withFeed.ID+"/preview", nil)
	if code != 200 || !strings.Contains(string(body), "matches nothing") {
		t.Fatalf("no warning for a removed feed: %d %s", code, body)
	}
	m.runResponses(f.ctx, true)
	if got := f.rule(withFeed.ID); !strings.Contains(got.Message, "matches nothing") {
		t.Fatalf("rule message %q", got.Message)
	}
}
