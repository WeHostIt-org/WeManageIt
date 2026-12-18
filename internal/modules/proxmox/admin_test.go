package proxmox

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// TestSignInParsing reads journalctl lines from pvedaemon and pveproxy as
// hostile input: unparsable addresses and stray lines are dropped.
func TestSignInParsing(t *testing.T) {
	out := strings.Join([]string{
		"1766040000.123 pve1 pvedaemon[1234]: authentication failure; rhost=::ffff:10.0.0.9 user=root@pam msg=Authentication failure",
		"1766040060.000 pve1 pvedaemon[1234]: <root@pam> successful auth for user 'admin@pve'",
		"1766040070.000 pve1 pvedaemon[1234]: authentication failure; rhost=not-an-address user=root@pam msg=x",
		"garbage",
		"1766040080.000 pve1 pveproxy[1]: something else",
	}, "\n")
	got := parseSignIns(out, "pve1", "srv1")
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if got[0].OK || got[0].Address != "10.0.0.9" || got[0].User != "root@pam" || got[0].Node != "pve1" || got[0].Server != "srv1" {
		t.Errorf("failure %+v", got[0])
	}
	if !got[1].OK || got[1].User != "admin@pve" || !got[1].At.Equal(time.Unix(1766040060, 0)) {
		t.Errorf("success %+v", got[1])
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
