package proxmox

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestGitCopyRedaction (PX5 review): the Git copy takes only allow-listed
// files and blanks secret values in them.
func TestGitCopyRedaction(t *testing.T) {
	for name, want := range map[string]bool{
		"etc/network/interfaces": true, "etc/pve/storage.cfg": true, "etc/pve/nodes/pve1/qemu-server/100.conf": true,
		"etc/pve/priv/token.cfg": false, "etc/pve/priv/authkey.key": false, "etc/ssh/ssh_host_rsa_key": false,
		"etc/pve/.members": false, "etc/shadow": false, "etc/pve/local/pve-ssl.key": false, "etc/random/file": false,
	} {
		if gitSafe(name) != want {
			t.Errorf("gitSafe(%s) = %v", name, !want)
		}
	}
	in := strings.Join([]string{
		"auto vmbr0",
		"    wpa-psk hunter2",
		"cipassword: $5$abc",
		"client-key: secret-key",
		"http_proxy: http://user:pass@proxy.example.com:3128",
		"Environment=TOKEN=abc",
		"password = s3cret",
		"address 10.0.0.2/24",
	}, "\n")
	out := string(redact([]byte(in)))
	for _, leak := range []string{"hunter2", "$5$abc", "secret-key", "user:pass", "TOKEN=abc", "s3cret"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q left in:\n%s", leak, out)
		}
	}
	if !strings.Contains(out, "auto vmbr0") || !strings.Contains(out, "address 10.0.0.2/24") || !strings.Contains(out, "proxy.example.com:3128") {
		t.Errorf("too much redacted:\n%s", out)
	}
	draft := rebuildDraft("pve1", "cap-1", map[string]string{"etc/network/interfaces": strings.Repeat("a", 64)}, map[string][]byte{"etc/network/interfaces": []byte("auto lo\niface lo inet loopback\n")})
	for _, s := range draft.Steps {
		if strings.Contains(s.Body, "iface lo") {
			t.Errorf("runbook copies the file: %s", s.Body)
		}
	}
}

// TestCaptureLeavesOut (PX5 review): captures skip /etc/pve's virtual dot
// files, and the auth key, token secrets and root CA key unless opted in.
func TestCaptureLeavesOut(t *testing.T) {
	s := captureScript(nil, false)
	for _, want := range []string{`! -path 'etc/pve/.*'`, `--exclude='etc/pve/.*'`, `--exclude='etc/pve/priv/authkey.key'`, `--exclude='etc/pve/priv/token.cfg'`, `--exclude='etc/pve/priv/pve-root-ca.key'`} {
		if !strings.Contains(s, want) {
			t.Errorf("capture script lacks %s", want)
		}
	}
	if s := captureScript(nil, true); strings.Contains(s, "token.cfg") || !strings.Contains(s, `--exclude='etc/pve/.*'`) {
		t.Errorf("opted-in script %s", s)
	}
}

// TestACLPathsAndWideGrants (PX5 review): paths are compared canonical;
// a role holding a modify privilege on / or /access is wide; WeManageIt's
// own rows are protected.
func TestACLPathsAndWideGrants(t *testing.T) {
	for in, want := range map[string]string{"/": "/", "//": "/", "/access/": "/access", "/vms//100/": "/vms/100", "/a/../access": "/access", "vms": "", "/x\\y": ""} {
		if got := canonicalACLPath(in); got != want {
			t.Errorf("canonical(%q) = %q, want %q", in, got, want)
		}
	}
	f := accessFacts{ownUser: "wemanageit@pve", ownToken: "wemanageit@pve!ops", ownGroups: []string{"automation"},
		wideRole: map[string]bool{"Administrator": true, "UserManager": true}, groupACL: map[string][]ACLEntry{"admins": {{Path: "/access", Role: "UserManager"}}, "viewers": {{Path: "/", Role: "PVEAuditor"}}}}
	if !f.wideGrant("UserManager", "/access/groups") || !f.wideGrant("Administrator", "/") || f.wideGrant("Administrator", "/vms/100") || f.wideGrant("PVEAuditor", "/") {
		t.Error("wideGrant")
	}
	if !f.wideGroup("admins") || f.wideGroup("viewers") {
		t.Error("wideGroup")
	}
	if !f.ownACL("token", "wemanageit@pve!ops") || !f.ownACL("user", "wemanageit@pve") || !f.ownACL("group", "automation") || f.ownACL("group", "admins") {
		t.Error("ownACL")
	}
	if g := splitGroups("b,a,bad group"); strings.Join(g, ",") != "a,b" {
		t.Errorf("groups %v", g)
	}
}

// TestUpgradeDryRun (PX5 review): an upgrade that removes a Proxmox
// package or changes the suite is refused.
func TestUpgradeDryRun(t *testing.T) {
	head := "VERSION_CODENAME=bookworm\nWMI-SOURCES\ndeb http://deb.debian.org/debian bookworm main\nWMI-DRYRUN\n"
	if s, err := checkDryRun(head + "Inst libc6 [2.36-9] (2.36-9+deb12u9 Debian:12.9/stable [amd64])\nInst pve-manager [8.3.0] (8.3.1 Proxmox [amd64])\n"); err != nil || !strings.Contains(s, "2 packages") {
		t.Errorf("plain upgrade: %s %v", s, err)
	}
	if _, err := checkDryRun(head + "Remv proxmox-ve [8.3.0]\nInst foo [1] (2 x)\n"); err == nil || !strings.Contains(err.Error(), "proxmox-ve") {
		t.Errorf("removal: %v", err)
	}
	if _, err := checkDryRun("VERSION_CODENAME=bookworm\nWMI-SOURCES\ndeb http://deb.debian.org/debian trixie main\nWMI-DRYRUN\n"); err == nil {
		t.Error("suite change in the sources was taken")
	}
	if _, err := checkDryRun(head + "Inst base-files [12.4] (13.0 Debian [amd64])\n"); err == nil {
		t.Error("base-files release change was taken")
	}
	if _, err := checkDryRun("WMI-SOURCES\nWMI-DRYRUN\n"); err == nil {
		t.Error("no release was taken")
	}
	if s := upgradeUnit("abc12345"); !strings.Contains(s, "systemd-run --unit=wmi-upgrade-abc12345") || !strings.Contains(s, "WMI-STARTED") {
		t.Errorf("unit %s", s)
	}
}

// TestWebhookSlotsAndOptions (PX5 review): each cluster's webhook has its
// own limit; datacenter options are checked per key; proxy credentials
// are never answered; backup jobs keep options the form lacks.
func TestWebhookSlotsAndOptions(t *testing.T) {
	p := &hookPool{per: map[string]int{}}
	rel := []func(){}
	for range pveHookPerID {
		r, ok := p.take("a")
		if !ok {
			t.Fatal("slot refused")
		}
		rel = append(rel, r)
	}
	if _, ok := p.take("a"); ok {
		t.Error("over the per-hook limit")
	}
	if r, ok := p.take("b"); !ok {
		t.Error("another hook was starved")
	} else {
		r()
	}
	rel[0]()
	if _, ok := p.take("a"); !ok {
		t.Error("slot not given back")
	}
	for k, v := range map[string]string{"migration": "type=secure,network=10.0.0.0/24", "console": "xtermjs", "http_proxy": "http://proxy.example.com:3128", "max_workers": "4"} {
		if !clusterOptionChecks[k].MatchString(v) {
			t.Errorf("%s=%s refused", k, v)
		}
	}
	for k, v := range map[string]string{"migration": "type=insecure;rm", "console": "vnc", "http_proxy": "http://user:pw@proxy.example.com", "max_workers": "999", "mac_prefix": "zz"} {
		if clusterOptionChecks[k].MatchString(v) {
			t.Errorf("%s=%s taken", k, v)
		}
	}
	if s := shownOption("http_proxy", "http://user:pw@proxy.example.com:3128"); strings.Contains(s, "pw") || !strings.Contains(s, "proxy.example.com") {
		t.Errorf("proxy shown %s", s)
	}
	o := otherOptions(map[string]any{"id": "x", "schedule": "02:00", "bwlimit": float64(1000), "fleecing": "enabled=1", "script": "/root/hook.sh", "Bad Key": "x"})
	if len(o) != 2 || o["bwlimit"] != "1000" || o["fleecing"] != "enabled=1" {
		t.Errorf("other options %v", o)
	}
}

// TestCaptureRetryPacing (PX5 review): a node whose scheduled capture
// failed waits an hour before the next try; other nodes are not held up.
func TestCaptureRetryPacing(t *testing.T) {
	a := &attemptLog{at: map[string]time.Time{}}
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	a.failed("c/pve1", now)
	if a.due("c/pve1", now.Add(30*time.Minute)) || !a.due("c/pve2", now) || !a.due("c/pve1", now.Add(time.Hour)) {
		t.Error("pacing")
	}
}

// TestSignInsSkipCore: a failed sign-in naming Core's own address or a
// front proxy set for the cluster makes no event; an address inside Core's
// trusted proxy ranges still does (PX6 review: those ranges can cover a
// whole private network).
func TestSignInsSkipCore(t *testing.T) {
	line := func(addr string) string {
		b, _ := json.Marshal(map[string]string{"MESSAGE": "authentication failure; rhost=" + addr + " user=root@pam msg=no such user", "_SYSTEMD_UNIT": "pvedaemon.service",
			"SYSLOG_IDENTIFIER": "pvedaemon", "__REALTIME_TIMESTAMP": "1766052000000000", "__CURSOR": "s=1;i=1"})
		return string(b)
	}
	m := &Module{CoreAddresses: func(context.Context) []netip.Addr { return []netip.Addr{netip.MustParseAddr("10.0.0.5")} }}
	own := map[netip.Addr]bool{netip.MustParseAddr("10.0.0.200"): true} // a front proxy
	for _, a := range m.CoreAddresses(context.Background()) {
		own[a] = true
	}
	_, private, _ := net.ParseCIDR("10.0.0.0/8")
	platform.SetTrustedProxies([]*net.IPNet{private})
	t.Cleanup(func() { platform.SetTrustedProxies(nil) })
	got := parseSignIns(line("10.0.0.5")+"\n"+line("::ffff:10.0.0.5")+"\n"+line("10.0.0.200")+"\n"+line("10.0.0.77"), "pve1", "srv", own)
	if len(got) != 1 || got[0].Address != "10.0.0.77" {
		t.Fatalf("events %+v", got)
	}
}

// TestFrontProxiesSingleAddresses: front proxies are single addresses;
// ranges and the unspecified address are refused.
func TestFrontProxiesSingleAddresses(t *testing.T) {
	for _, bad := range []string{"10.0.0.0/24", "0.0.0.0", "::", "proxy.example.com"} {
		s := defaultAdminSettings()
		s.FrontProxies = []string{bad}
		if checkAdminSettings(&s) == nil {
			t.Errorf("%s taken", bad)
		}
	}
	s := defaultAdminSettings()
	s.FrontProxies = []string{" ::ffff:10.0.0.9 ", "2001:db8::1"}
	if err := checkAdminSettings(&s); err != nil || s.FrontProxies[0] != "10.0.0.9" {
		t.Errorf("%v %v", err, s.FrontProxies)
	}
}
