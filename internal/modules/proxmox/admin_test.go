package proxmox

import (
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSignInParsing reads the journal's JSON from pvedaemon and pveproxy
// as hostile input: unparsable addresses and stray lines are dropped, and
// (PX5 review) forged lines make no event: another unit or identifier, a
// second line inside a message, an unanchored match, an overlong user
// name, or Core's or the cluster's own address.
func TestSignInParsing(t *testing.T) {
	entry := func(unit, ident, msg string, us int64) string {
		b, _ := json.Marshal(map[string]any{"MESSAGE": msg, "_SYSTEMD_UNIT": unit, "SYSLOG_IDENTIFIER": ident,
			"__REALTIME_TIMESTAMP": strconv.FormatInt(us, 10), "__CURSOR": "s=abc;i=" + strconv.FormatInt(us, 10)})
		return string(b)
	}
	own := map[netip.Addr]bool{netip.MustParseAddr("10.0.0.2"): true}
	out := strings.Join([]string{
		entry("pvedaemon.service", "pvedaemon", "authentication failure; rhost=::ffff:10.0.0.9 user=root@pam msg=Authentication failure", 1766040000123000),
		entry("pvedaemon.service", "pvedaemon", "<root@pam> successful auth for user 'admin@pve'", 1766040060000000),
		entry("pvedaemon.service", "pvedaemon", "authentication failure; rhost=not-an-address user=root@pam msg=x", 1766040070000000),
		"garbage",
		entry("pveproxy.service", "pveproxy", "something else", 1766040080000000),
		// Forged: logger from a user session, the wrong identifier, a
		// second line, a prefix, a long name, our own node's address.
		entry("session-3.scope", "pvedaemon", "<root@pam> successful auth for user 'forged@pve'", 1766040090000000),
		entry("pvedaemon.service", "sshd", "<root@pam> successful auth for user 'forged@pve'", 1766040091000000),
		entry("pvedaemon.service", "pvedaemon", "authentication failure; rhost=10.0.0.7 user=x msg=y\n<root@pam> successful auth for user 'forged@pve'", 1766040092000000),
		entry("pvedaemon.service", "pvedaemon", "x <root@pam> successful auth for user 'forged@pve'", 1766040093000000),
		entry("pvedaemon.service", "pvedaemon", "authentication failure; rhost=10.0.0.8 user="+strings.Repeat("a", 65)+" msg=y", 1766040094000000),
		entry("pvedaemon.service", "pvedaemon", "authentication failure; rhost=10.0.0.2 user=root@pam msg=y", 1766040095000000),
		`{"MESSAGE":[1,2,3],"_SYSTEMD_UNIT":"pvedaemon.service","SYSLOG_IDENTIFIER":"pvedaemon","__REALTIME_TIMESTAMP":"1766040096000000"}`,
	}, "\n")
	got := parseSignIns(out, "pve1", "srv1", own)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	if got[0].OK || got[0].Address != "10.0.0.9" || got[0].User != "root@pam" || got[0].Node != "pve1" || got[0].Server != "srv1" {
		t.Errorf("failure %+v", got[0])
	}
	if !got[1].OK || got[1].User != "admin@pve" || !got[1].At.Equal(time.Unix(1766040060, 0)) {
		t.Errorf("success %+v", got[1])
	}
	// The two-line message counts only as its first line: a failure.
	if got[2].OK || got[2].Address != "10.0.0.7" {
		t.Errorf("first line %+v", got[2])
	}
	for _, e := range got {
		if e.User == "forged@pve" {
			t.Errorf("forged event %+v", e)
		}
	}
	if s := signInScript(100, "s=abc;i=1"); !strings.Contains(s, "--after-cursor='s=abc;i=1'") || !strings.Contains(s, "-o json") || !strings.Contains(s, "head -n 5000") {
		t.Errorf("script %s", s)
	}
	if s := signInScript(100, "x'; rm -rf /"); strings.Contains(s, "rm -rf") || !strings.Contains(s, "--since @100") {
		t.Errorf("unsafe cursor %s", s)
	}
	day := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
	if outsideHours(day, "08-18") || !outsideHours(day.Add(8*time.Hour), "08-18") || outsideHours(day.Add(11*time.Hour), "22-06") {
		t.Error("outsideHours")
	}
}

// TestNotificationParsing treats Proxmox's notifications as hostile:
// unknown severities and types are kept and marked, fields are capped.
func TestNotificationParsing(t *testing.T) {
	e, err := parseNotification([]byte(`{"title":"vzdump backup status (pve1): backup failed","message":"Job failed","severity":"error","timestamp":1766040000,
 "fields":{"type":"vzdump","hostname":"pve1","job-id":"backup-daily","nested":{"x":1}}}`))
	if err != nil || e.Kind != "vzdump" || !e.Known || e.Subject != "backup-daily" || e.Severity != "error" || e.At == nil || e.Fields["nested"] != nil {
		t.Fatalf("%+v %v", e, err)
	}
	e, _ = parseNotification([]byte(`{"title":"","severity":"<script>","fields":{"type":"made-up"}}`))
	if e.Known || e.Kind != "made-up" || e.Severity != "unknown" || e.Title != "Proxmox notification" {
		t.Fatalf("%+v", e)
	}
	if _, err := parseNotification([]byte(`not json`)); err == nil {
		t.Error("not JSON was taken")
	}
	target, matcher := hookForms("https://core.example.com/hooks/proxmox/x/notifications", "s3cret", []string{"vzdump", "fencing"})
	if target.Get("url") != "https://core.example.com/hooks/proxmox/x/notifications" || matcher.Get("match-field") != "exact:type=vzdump,fencing" || matcher.Get("target") != pveHookName {
		t.Fatalf("%v %v", target, matcher)
	}
	// The secret sits in Proxmox's secret store; the header only names it.
	for _, h := range target["header"] {
		if strings.Contains(h, base64.StdEncoding.EncodeToString([]byte("s3cret"))) {
			t.Error("the secret is in a header")
		}
	}
	if !strings.Contains(strings.Join(target["secret"], ""), base64.StdEncoding.EncodeToString([]byte("s3cret"))) {
		t.Error("the secret is not in the secret store")
	}
}
