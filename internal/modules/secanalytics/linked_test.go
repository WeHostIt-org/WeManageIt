package secanalytics

import (
	"fmt"
	"net/netip"
	"testing"
	"time"

	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

// TestLinked finds the Cases, hits and file changes about an address or a
// Server, and only those the reader may open.
func TestLinked(t *testing.T) {
	c := newCaseFixture(t)
	onA := c.open(c.admin, CaseInput{Title: "On web-1", Severity: "high", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	onB := c.open(c.admin, CaseInput{Title: "On db-1", Severity: "low", Indicators: []Indicator{{Type: "server", Value: c.envB}}})
	for _, cs := range []Case{onA, onB} {
		if code, _ := c.item(c.admin, cs, ItemInput{Kind: "indicator", Type: "ip", Value: "203.0.113.77"}); code != 200 {
			t.Fatal("indicator", code)
		}
	}
	at := c.now.Add(-time.Hour)
	for _, env := range []string{c.envA, c.envB} {
		if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO sec_detections(rule_id,rule_version,source,severity,group_key,group_values,environment_id,first_at,last_at,detected_at,updated_at,count,open)
 SELECT id,1,'events','high',$1::text,'{"src_ip":"203.0.113.77"}',$1::uuid,$2,$2,$2,$2,3,true FROM sec_rules ORDER BY name LIMIT 1`, env, at); err != nil {
			t.Fatal(err)
		}
		if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO fim_changes(environment_id,path,kind,change,category,detected_at) VALUES($1,'/etc/x','file','modified','config',$2)`, env, at); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(user string, q firewall.LinkedQuery) string {
		t.Helper()
		q.Since, q.Until, q.Limit = c.now.Add(-24*time.Hour), c.now.Add(time.Minute), 50
		l, err := c.m.Linked(c.ctx, platform.User{ID: user, Role: c.as(user)}, q)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(len(l.Cases), len(l.Detections), len(l.FileChanges))
	}
	address := func(s string) firewall.LinkedQuery { return firewall.LinkedQuery{Address: netip.MustParsePrefix(s)} }
	for _, q := range []struct {
		who, user string
		query     firewall.LinkedQuery
		want      string
	}{
		{"admin", c.admin, address("203.0.113.77/32"), "2 2 0"},
		{"worker", c.worker, address("203.0.113.77/32"), "1 1 0"},
		{"outsider", c.outsider, address("203.0.113.77/32"), "0 0 0"},
		{"another address", c.admin, address("203.0.113.7/32"), "0 0 0"},
		{"a range", c.admin, address("203.0.113.0/24"), "2 0 0"},
		{"a Server", c.worker, firewall.LinkedQuery{EnvironmentID: c.envA}, "1 1 1"},
		{"a Server they may not read", c.worker, firewall.LinkedQuery{EnvironmentID: c.envB}, "0 0 0"},
	} {
		if got := ask(q.user, q.query); got != q.want {
			t.Errorf("%s: cases, detections, files %s, want %s", q.who, got, q.want)
		}
	}
}
