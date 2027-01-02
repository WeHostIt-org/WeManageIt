package compliance

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func file(mode string) map[string]any {
	return map[string]any{"exists": true, "mode": mode, "uid": 0, "gid": 0}
}

// hardened is a server that passes every assessment check.
func hardened() map[string]any {
	return integers(map[string]any{
		"os": map[string]any{"id": "debian", "version": "12"},
		"sshd": map[string]any{"ciphers": "chacha20-poly1305@openssh.com,aes256-gcm@openssh.com,aes128-ctr", "macs": "hmac-sha2-512-etm@openssh.com,hmac-sha2-256",
			"kexalgorithms": "sntrup761x25519-sha512@openssh.com,curve25519-sha256", "logingracetime": "60", "clientaliveinterval": "300", "permituserenvironment": "no",
			"hostbasedauthentication": "no", "ignorerhosts": "yes", "loglevel": "VERBOSE", "maxsessions": "10", "passwordauthentication": "no", "permitrootlogin": "no",
			"permitemptypasswords": "no", "maxauthtries": "4", "x11forwarding": "no"},
		"files": map[string]any{"/etc/ssh/ssh_host_ed25519_key": file("0600"), "/etc/ssh/ssh_host_rsa_key": file("0600"), "/etc/sudoers": file("0440"),
			"/etc/sudoers.d": file("0750"), "/etc/group": file("0644"), "/etc/gshadow": file("0640"), "/etc/crontab": file("0600"), "/etc/cron.d": file("0700"),
			"/boot/grub/grub.cfg": file("0400"), "/etc/shadow": file("0640"), "/etc/passwd": file("0644")},
		"sysctl": map[string]any{"kernel.kptr_restrict": "2", "kernel.dmesg_restrict": "1", "fs.protected_hardlinks": "1", "fs.protected_symlinks": "1",
			"net.ipv4.conf.all.accept_source_route": "0", "net.ipv4.conf.all.rp_filter": "1", "net.ipv4.conf.all.log_martians": "1",
			"net.ipv4.icmp_echo_ignore_broadcasts": "1", "net.ipv4.conf.all.send_redirects": "0", "kernel.unprivileged_bpf_disabled": "2",
			"kernel.randomize_va_space": "2", "net.ipv4.tcp_syncookies": "1", "net.ipv4.ip_forward": "0"},
		"sudoers": []any{map[string]any{"who": "%sudo", "runas": "ALL", "commands": "ALL", "nopasswd": false}},
		"time":    map[string]any{"ntp": true, "ntpSynchronized": true},
		"units":   map[string]any{"enabled": []any{"ssh.service", "chrony.service", "auditd.service"}, "active": []any{"chrony.service", "auditd.service"}},
		"audit": map[string]any{"present": true, "files": 2, "immutable": true, "truncated": false, "refused": []any{},
			"watches": []any{map[string]any{"path": "/etc/passwd", "perms": "wa"}, map[string]any{"path": "/etc/group", "perms": "wa"}, map[string]any{"path": "/etc/shadow", "perms": "wa"},
				map[string]any{"path": "/etc/gshadow", "perms": "wa"}, map[string]any{"path": "/etc/sudoers", "perms": "wa"}, map[string]any{"path": "/etc/sudoers.d", "perms": ""},
				map[string]any{"path": "/var/log/wtmp", "perms": "wa"}},
			"syscalls": []any{"adjtimex", "delete_module", "finit_module", "init_module", "settimeofday"},
			"conf":     map[string]any{"space_left_action": "email", "disk_full_action": "halt", "max_log_file_action": "keep_logs"}},
		"docker": map[string]any{"installed": false},
	}).(map[string]any)
}

func runPacks(t *testing.T, f map[string]any, errs map[string]string) map[string]Result {
	t.Helper()
	m := newTestModule()
	out := map[string]Result{}
	for _, id := range AssessmentPacks {
		if id == "sca-windows" {
			continue // these are the facts of Linux; see TestWindowsChecks
		}
		b, ok := lookupBenchmark(id)
		if !ok {
			t.Fatalf("pack %s missing", id)
		}
		for _, r := range m.runBenchmark(context.Background(), b, f, errs, nil, AssetInfo{Key: "server:1", Kind: "server"}) {
			out[r.Check] = r
		}
	}
	return out
}

// TestPacks: every pack is a built-in server benchmark with checks, each
// with advice on fixing it and mapped to a framework control.
func TestPacks(t *testing.T) {
	packs := Packs()
	if len(packs) != len(AssessmentPacks) {
		t.Fatalf("%d packs", len(packs))
	}
	for _, p := range packs {
		if p.Checks == 0 || strings.HasPrefix(p.Name, "Assessment: ") {
			t.Errorf("%+v", p)
		}
		b, _ := lookupBenchmark(p.ID)
		for _, id := range b.Checks {
			ch, ok := builtin.Checks[id]
			if !ok {
				t.Errorf("%s: unknown check %s", p.ID, id)
				continue
			}
			if ch.Fix.Text == "" || len(ch.Controls) == 0 {
				t.Errorf("%s has no fix text or controls", id)
			}
		}
	}
}

// TestPackChecks: a hardened server passes every pack check; a weak one
// fails the ones it should, and nothing errors.
func TestPackChecks(t *testing.T) {
	for id, r := range runPacks(t, hardened(), map[string]string{}) {
		if r.Status != "pass" && r.Status != "na" {
			t.Errorf("hardened %s = %s %v", id, r.Status, r.Evidence)
		}
		if strings.HasPrefix(id, "linux.audit.") && r.Status != "pass" {
			t.Errorf("hardened %s = %s", id, r.Status)
		}
	}
	f := hardened()
	sshd := f["sshd"].(map[string]any)
	sshd["ciphers"], sshd["macs"], sshd["kexalgorithms"] = "aes128-cbc,aes128-ctr", "hmac-sha1,hmac-sha2-256", "diffie-hellman-group14-sha1"
	sshd["logingracetime"], sshd["clientaliveinterval"], sshd["permituserenvironment"], sshd["loglevel"], sshd["maxsessions"] = int64(120), int64(0), "yes", "QUIET", int64(64)
	files := f["files"].(map[string]any)
	files["/etc/ssh/ssh_host_ed25519_key"], files["/etc/sudoers"], files["/etc/cron.d"], files["/boot/grub/grub.cfg"] = file("0644"), file("0666"), file("0777"), file("0644")
	sysctl := f["sysctl"].(map[string]any)
	sysctl["kernel.kptr_restrict"], sysctl["net.ipv4.conf.all.rp_filter"], sysctl["net.ipv4.conf.all.send_redirects"] = "0", "0", "1"
	f["sudoers"] = []any{map[string]any{"who": "ALL", "runas": "ALL", "commands": "ALL", "nopasswd": true}}
	f["time"] = map[string]any{"ntp": false}
	f["units"] = map[string]any{"enabled": []any{}, "active": []any{}}
	audit := f["audit"].(map[string]any)
	audit["immutable"], audit["watches"], audit["syscalls"] = false, []any{}, []any{}
	audit["conf"] = map[string]any{"space_left_action": "ignore", "disk_full_action": "ignore", "max_log_file_action": "rotate"}
	got := runPacks(t, f, map[string]string{})
	for _, id := range []string{"linux.ssh.ciphers", "linux.ssh.macs", "linux.ssh.kex", "linux.ssh.login-grace", "linux.ssh.client-alive", "linux.ssh.user-environment",
		"linux.ssh.log-level", "linux.ssh.max-sessions", "linux.ssh.host-key-permissions", "linux.sysctl.kptr-restrict", "linux.sysctl.rp-filter",
		"linux.sysctl.send-redirects", "linux.sudo.sudoers-permissions", "linux.sudo.everyone", "linux.files.cron-dirs", "linux.files.bootloader",
		"linux.time.ntp-enabled", "linux.time.service", "linux.audit.identity", "linux.audit.sudoers", "linux.audit.time", "linux.audit.modules",
		"linux.audit.logins", "linux.audit.immutable", "linux.audit.disk-full", "linux.audit.keep-logs"} {
		if got[id].Status != "fail" {
			t.Errorf("weak %s = %s %v", id, got[id].Status, got[id].Evidence)
		}
	}
	for id, r := range got {
		if r.Status == "error" {
			t.Errorf("%s errored: %v", id, r.Evidence)
		}
	}
	// No audit rules at all: the audit checks do not apply.
	f["audit"] = map[string]any{"present": false, "files": 0, "watches": []any{}, "syscalls": []any{}, "conf": map[string]any{}, "immutable": false}
	for id, r := range runPacks(t, f, map[string]string{}) {
		if strings.HasPrefix(id, "linux.audit.") && id != "linux.audit.auditd" && r.Status != "na" {
			t.Errorf("no rules %s = %s", id, r.Status)
		}
	}
}

// TestOldAgent: an agent that does not know a fact family says so, with
// the way out.
func TestOldAgent(t *testing.T) {
	f := hardened()
	delete(f, "audit")
	got := runPacks(t, f, map[string]string{"audit": "unknown fact family"})
	r := got["linux.audit.identity"]
	if r.Status != "error" || !strings.Contains(fmt.Sprint(r.Evidence), "too old to collect audit; upgrade it") {
		t.Fatalf("%s %v", r.Status, r.Evidence)
	}
	if got["linux.ssh.ciphers"].Status != "pass" {
		t.Fatal("other families still evaluate")
	}
	if !slices.Contains(families([]Benchmark{mustPack(t, "sca-audit")}), "audit") {
		t.Fatal("the audit pack asks for the audit family")
	}
}

func mustPack(t *testing.T, id string) Benchmark {
	b, ok := lookupBenchmark(id)
	if !ok {
		t.Fatal(id)
	}
	return b
}
