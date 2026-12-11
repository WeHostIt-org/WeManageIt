package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeAuditFile(t *testing.T, root, host, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(host, "/")))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAuditFacts reads watches, system calls, the lock and allow-listed
// auditd.conf settings, and nothing else of the files.
func TestAuditFacts(t *testing.T) {
	root := t.TempDir()
	writeAuditFile(t, root, "/etc/audit/rules.d/10-identity.rules", "# identity\n-w /etc/passwd -p wa -k identity\n-w /etc/shadow -p wa -k identity\n-w /etc/passwd -p r\n")
	writeAuditFile(t, root, "/etc/audit/rules.d/20-time.rules", "-a always,exit -F arch=b64 -S adjtimex,settimeofday -k time-change\n-a always,exit -F path=/usr/bin/sudo -F perm=x -k priv\n")
	writeAuditFile(t, root, "/etc/audit/rules.d/99-finalize.rules", "-e 2\n")
	writeAuditFile(t, root, "/etc/audit/rules.d/notes.txt", "-w /ignored -p wa\n")
	writeAuditFile(t, root, "/etc/audit/auditd.conf", "space_left_action = EMAIL\nadmin_space_left_action = HALT\nmax_log_file_action=keep_logs\naction_mail_acct = root@example.org\n# disk_full_action = suspend\n")
	f := readAuditFacts(root, time.Now)
	if f["present"] != true || f["files"] != 3 || f["immutable"] != true || f["truncated"] != false {
		t.Fatalf("%v", f)
	}
	watches := f["watches"].([]any)
	got := []string{}
	for _, w := range watches {
		m := w.(map[string]any)
		got = append(got, m["path"].(string)+":"+m["perms"].(string))
	}
	if strings.Join(got, ",") != "/etc/passwd:war,/etc/shadow:wa,/usr/bin/sudo:x" {
		t.Fatalf("watches %v", got)
	}
	calls := f["syscalls"].([]any)
	if len(calls) != 2 || calls[0] != "adjtimex" || calls[1] != "settimeofday" {
		t.Fatalf("syscalls %v", calls)
	}
	conf := f["conf"].(map[string]any)
	if conf["space_left_action"] != "email" || conf["admin_space_left_action"] != "halt" || conf["max_log_file_action"] != "keep_logs" || len(conf) != 3 {
		t.Fatalf("conf %v", conf)
	}
	// No rule keys, comments or other settings leave the agent.
	for _, s := range []string{"identity", "time-change", "root@example.org", "ignored"} {
		if strings.Contains(strings.ToLower(toString(f)), s) {
			t.Fatalf("%q leaked: %v", s, f)
		}
	}
	// Nothing there: present is false.
	if f := readAuditFacts(t.TempDir(), time.Now); f["present"] != false || f["files"] != 0 {
		t.Fatalf("empty %v", f)
	}
}

func toString(v any) string {
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				b.WriteString(k + " ")
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case string:
			b.WriteString(x + " ")
		}
	}
	walk(v)
	return b.String()
}

// TestAuditCaps: rule files are read up to the size and count limits, and
// the budget stops the reading.
func TestAuditCaps(t *testing.T) {
	root := t.TempDir()
	big := strings.Repeat("-w /etc/hosts -p wa\n", (auditMaxFile/20)+10)
	writeAuditFile(t, root, "/etc/audit/audit.rules", big)
	f := readAuditFacts(root, time.Now)
	if f["truncated"] != true || f["files"] != 1 {
		t.Fatalf("large file %v", f["truncated"])
	}
	root = t.TempDir()
	for i := 0; i < auditMaxFiles+3; i++ {
		writeAuditFile(t, root, "/etc/audit/rules.d/r"+strings.Repeat("x", 3)+string(rune('a'+i/26))+string(rune('a'+i%26))+".rules", "-w /etc/hosts -p wa\n")
	}
	f = readAuditFacts(root, time.Now)
	if f["truncated"] != true || f["files"] != auditMaxFiles {
		t.Fatalf("many files %v %v", f["truncated"], f["files"])
	}
	// A clock past the budget reads nothing.
	calls := 0
	clock := func() time.Time {
		calls++
		if calls == 1 {
			return time.Now()
		}
		return time.Now().Add(time.Hour)
	}
	f = readAuditFacts(root, clock)
	if f["truncated"] != true || f["files"] != 0 {
		t.Fatalf("budget %v %v", f["truncated"], f["files"])
	}
}

// TestAuditSymlinks: a rule file that resolves outside /etc/audit, or to a
// file that may hold a secret, is refused and never opened.
func TestAuditSymlinks(t *testing.T) {
	root := t.TempDir()
	writeAuditFile(t, root, "/etc/shadow", "root:$6$secret:19000:0:99999:7:::\n-w /leak -p wa\n")
	writeAuditFile(t, root, "/etc/audit/audit.rules", "-w /etc/sudoers -p wa\n")
	if err := os.MkdirAll(filepath.Join(root, "etc", "audit", "rules.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/shadow", filepath.Join(root, "etc", "audit", "rules.d", "evil.rules")); err != nil {
		t.Skip("symlinks unavailable here:", err)
	}
	f := readAuditFacts(root, time.Now)
	if f["files"] != 1 || strings.Contains(toString(f), "/leak") || strings.Contains(toString(f), "secret") {
		t.Fatalf("followed the link: %v", f)
	}
	refused := f["refused"].([]any)
	if len(refused) != 1 || refused[0].(map[string]any)["reason"] != "outside /etc/audit" {
		t.Fatalf("refused %v", refused)
	}
}
