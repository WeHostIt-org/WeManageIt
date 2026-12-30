package secanalytics

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/firewall"
)

// TestFIMDifferences keeps what changed inside a configuration file only
// when both switches are on, shows it only to people who may change the
// Server, and deletes the texts kept when either switch goes off.
func TestFIMDifferences(t *testing.T) {
	f, queue, _ := fimFixture(t)
	asked := false
	scan := f.m.FIMScan
	f.m.FIMScan = func(ctx context.Context, agent string, in agentprotocol.FIMScanRequest) (agentprotocol.FIMScan, error) {
		asked = in.Texts
		return scan(ctx, agent, in)
	}
	const sshd = "/etc/ssh/sshd_config"
	at := func(sha, text string) agentprotocol.FIMScan {
		return agentprotocol.FIMScan{Entries: []agentprotocol.FIMEntry{file(sshd, sha, 0o644, 1), file("/srv/app/data", sha, 0o644, 1)}, Complete: true,
			Texts: []agentprotocol.FIMText{{Path: sshd, SHA256: sha, Text: text}, {Path: "/srv/app/data", SHA256: sha, Text: "not on the list"}}}
	}
	kept := func() (n int) {
		if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM fim_texts`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Off: nothing asked for, and nothing kept even when an agent sends it.
	f.scan(queue, at("a", "Port 22\n"))
	if asked || kept() != 0 {
		t.Fatalf("differences are off: asked %v, kept %d", asked, kept())
	}
	// On for the Server only: the installation does not allow it.
	var c FIMConfig
	f.admin("GET", "/api/environments/"+f.envA+"/fim", nil, &c)
	c.Diffs = true
	f.admin("PUT", "/api/environments/"+f.envA+"/fim", c, &c)
	f.scan(queue, at("a", "Port 22\n"))
	if asked || kept() != 0 {
		t.Fatalf("not allowed for the installation: asked %v, kept %d", asked, kept())
	}
	var s FIMSettings
	f.admin("GET", "/api/fim/settings", nil, &s)
	s.Diffs = true
	f.admin("PUT", "/api/fim/settings", s, &s)
	f.scan(queue, at("a", "Port 22\nPasswordAuthentication no\n"))
	if !asked || kept() != 1 {
		t.Fatalf("on: asked %v, kept %d", asked, kept())
	}
	f.advance(time.Hour)
	f.scan(queue, at("b", "Port 22\nPasswordAuthentication yes\n"))
	f.advance(time.Hour)
	f.scan(queue, at("c", "Port 22\nPasswordAuthentication yes\n"))
	list := f.changes("admin-1", "admin", "")
	byHash := map[string]FIMChange{}
	for _, x := range list {
		if x.Path == sshd {
			byHash[x.After.SHA256] = x
		} else if x.Diff {
			t.Fatalf("a difference of a file not on the list: %+v", x)
		}
	}
	diff := func(user, role string, id int64) (int, FIMDiff) {
		code, b := f.call(user, role, "GET", "/api/fim/changes/"+itoa64(id)+"/diff", nil)
		var d FIMDiff
		if code == 200 {
			if err := json.Unmarshal(b, &d); err != nil {
				t.Fatal(err)
			}
		}
		return code, d
	}
	code, d := diff("admin-1", "admin", byHash["b"].ID)
	if code != 200 || !byHash["b"].Diff || len(d.Lines) != 3 || d.Lines[1].Op+d.Lines[1].Text != "-PasswordAuthentication no" || d.Lines[2].Op+d.Lines[2].Text != "+PasswordAuthentication yes" {
		t.Fatalf("diff %d %+v", code, d)
	}
	// Only what is masked changed.
	if code, d = diff("op-1", "operator", byHash["c"].ID); code != 200 && code != 404 {
		t.Fatalf("operator %d", code)
	}
	if code, d = diff("admin-1", "admin", byHash["c"].ID); code != 200 || !d.OnlyMasked || len(d.Lines) != 0 {
		t.Fatalf("masked only %d %+v", code, d)
	}
	// Reading a Server is not enough; another Server's reader finds nothing.
	if code, _ = diff("reader-a", "viewer", byHash["b"].ID); code != 403 {
		t.Fatalf("reader %d", code)
	}
	if code, _ = diff("someone", "viewer", byHash["b"].ID); code != 404 {
		t.Fatalf("someone else %d", code)
	}
	s.Diffs = false
	f.admin("PUT", "/api/fim/settings", s, &s)
	if kept() != 0 {
		t.Fatal("turning differences off keeps texts")
	}
	s.Diffs = true
	f.admin("PUT", "/api/fim/settings", s, &s)
	f.scan(queue, at("d", "Port 2222\n"))
	if kept() != 1 {
		t.Fatal("on again")
	}
	f.admin("GET", "/api/environments/"+f.envA+"/fim", nil, &c)
	c.Diffs = false
	f.admin("PUT", "/api/environments/"+f.envA+"/fim", c, &c)
	if kept() != 0 {
		t.Fatal("turning a Server's differences off keeps texts")
	}
}

func itoa64(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestDiffTexts(t *testing.T) {
	long := strings.Repeat("same\n", 20)
	d := diffTexts(long+"a\n"+long, long+"b\n"+long)
	if len(d.Lines) != 10 || d.Lines[0].Op != "@" || d.Lines[0].Text != "17" || d.Lines[9].Text != "17" {
		t.Fatalf("%+v", d)
	}
	var a, b strings.Builder
	for i := range 600 {
		a.WriteString("a" + itoa64(int64(i)) + "\n")
		b.WriteString("b" + itoa64(int64(i)) + "\n")
	}
	if d = diffTexts(a.String(), b.String()); len(d.Lines) != fimDiffLines || !d.Truncated {
		t.Fatalf("%d lines, truncated %v", len(d.Lines), d.Truncated)
	}
}

// TestFIMGroups chooses for a group: its Servers follow, except one with a
// choice of its own, until they leave it.
func TestFIMGroups(t *testing.T) {
	f := newFixture(t)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true),($2,true)`, f.envA, f.envB); err != nil {
		t.Fatal(err)
	}
	const id = "11111111-1111-4111-8111-111111111111"
	groups := []firewall.HostGroup{{ID: id, Name: "Web", Servers: []string{f.envA, f.envB}}}
	f.m.HostGroups = func(context.Context) ([]firewall.HostGroup, error) { return groups, nil }
	read := func(env string) (c FIMConfig) {
		f.admin("GET", "/api/environments/"+env+"/fim", nil, &c)
		return c
	}
	own := read(f.envB)
	own.Enabled, own.EveryMinutes = true, 30
	f.admin("PUT", "/api/environments/"+f.envB+"/fim", own, &own)
	g := defaultFIM("")
	g.Enabled, g.EveryMinutes = true, 120
	// The right alone is not enough: every Server in the group must be the
	// caller's to change.
	f.rights["reader-a1|"+FIMRight] = true
	if code, _ := f.call("reader-a1", "operator", "PUT", "/api/fim/groups/"+id, g); code != 403 {
		t.Fatalf("reader %d", code)
	}
	f.rights["op-1|"+FIMRight] = true
	if code, b := f.call("op-1", "operator", "PUT", "/api/fim/groups/"+id, g); code != 200 {
		t.Fatalf("operator %d %s", code, b)
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/fim/groups/"+id, g); code != 409 {
		t.Fatalf("an old version %d", code)
	}
	if a, b := read(f.envA), read(f.envB); !a.Enabled || a.EveryMinutes != 120 || a.GroupID != id || b.EveryMinutes != 30 || b.GroupID != "" {
		t.Fatalf("a %+v b %+v", a, b)
	}
	var list []FIMGroup
	f.admin("GET", "/api/fim/groups", nil, &list)
	if len(list) != 1 || list[0].Servers != 2 || list[0].Own != 1 || list[0].Config == nil || list[0].Config.EveryMinutes != 120 {
		t.Fatalf("groups %+v", list)
	}
	// Nothing changes while nothing changed.
	v := read(f.envA).Version
	if err := f.m.syncFIMGroups(f.ctx); err != nil || read(f.envA).Version != v {
		t.Fatal("a quiet sync wrote", err)
	}
	// web-2 gives up its own choice and follows.
	var b FIMConfig
	f.admin("DELETE", "/api/environments/"+f.envB+"/fim?version="+itoa64(int64(own.Version)), nil, &b)
	if b.GroupID != id || b.EveryMinutes != 120 {
		t.Fatalf("follows %+v", b)
	}
	// web-1 leaves the group: nothing is watched there any more.
	groups[0].Servers = []string{f.envB}
	if err := f.m.syncFIMGroups(f.ctx); err != nil {
		t.Fatal(err)
	}
	if a := read(f.envA); a.Enabled || a.Version != 0 {
		t.Fatalf("left %+v", a)
	}
	groups = nil
	if err := f.m.syncFIMGroups(f.ctx); err != nil {
		t.Fatal(err)
	}
	if b := read(f.envB); b.Enabled {
		t.Fatalf("group deleted %+v", b)
	}
}
