package agent

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/idsrules"
)

// symlinkOrSkip makes a symlink, skipping where the system does not let
// the test (Windows without the right).
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
}

const hostileAlert = `{"timestamp":"2026-12-10T10:01:00.000000+0000","event_type":"alert","src_ip":"198.51.100.9","dest_ip":"203.0.113.7","proto":"TCP","alert":{"signature_id":9,"signature":"LEAKED","severity":1}}`

func idsHost(root string, now time.Time) idsSources {
	return idsSources{root: root, now: func() time.Time { return now }, local: nil}
}

// TestIDSLogLinksNeverFollowed: someone who writes in the add-ons' log
// directories cannot make the root agent read or delete a file elsewhere
// through a symlinked file, a symlinked rotated/ directory, a symlinked log
// directory or a hard link.
func TestIDSLogLinksNeverFollowed(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	old := now.Add(-72 * time.Hour)
	eveDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSSuricataLogDir))
	zeekDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSZeekLogDir))
	if err := os.MkdirAll(eveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(zeekDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Files elsewhere on the host that look like the agent's own.
	outside := t.TempDir()
	victimLog := filepath.Join(outside, "auth.2026-12-01-00-00-00.log")
	writeLines(t, victimLog, "secret")
	_ = os.Chtimes(victimLog, old, old)
	victimEve := filepath.Join(outside, "eve-20261201-00.json")
	writeLines(t, victimEve, hostileAlert)
	_ = os.Chtimes(victimEve, old, old)

	// rotated/ swapped for a link to that directory.
	symlinkOrSkip(t, outside, filepath.Join(zeekDir, "rotated"))
	// An old rotated eve file that is a link to the victim.
	symlinkOrSkip(t, victimEve, filepath.Join(eveDir, "eve-20261201-00.json"))
	// The current file, a link to a file of alerts elsewhere.
	cur := filepath.Join(eveDir, "eve-20261210-10.json")
	symlinkOrSkip(t, victimEve, cur)
	// Zeek's dns.log a link too.
	symlinkOrSkip(t, victimEve, filepath.Join(zeekDir, "dns.log"))

	in := agentprotocol.IDSReadRequest{Records: true, Cursors: map[string]string{"suricata": "eve||0|0", "zeek.dns": "zeek|dns.log|0|0"}}
	r := readIDS(context.Background(), idsHost(root, now), in)
	if len(r.Alerts) != 0 || len(r.Records) != 0 || r.Lines != 0 {
		t.Fatalf("read through a link: %+v", r)
	}
	for _, p := range []string{victimLog, victimEve} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s was removed through a link: %v", p, err)
		}
	}
	if r.Pruned != 0 {
		t.Fatalf("pruned %d", r.Pruned)
	}

	// A hard link to a file elsewhere is neither read nor removed.
	if err := os.Remove(cur); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(outside, "hard.json")
	writeLines(t, hard, hostileAlert)
	if err := os.Link(hard, cur); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	r = readIDS(context.Background(), idsHost(root, now), in)
	if len(r.Alerts) != 0 {
		t.Fatalf("read a hard link: %+v", r.Alerts)
	}

	// The log directory itself a link: treated as missing.
	if err := os.RemoveAll(eveDir); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	writeLines(t, filepath.Join(other, "eve-20261210-10.json"), hostileAlert)
	symlinkOrSkip(t, other, eveDir)
	r = readIDS(context.Background(), idsHost(root, now), in)
	if len(r.Alerts) != 0 {
		t.Fatalf("read through a linked log directory: %+v", r.Alerts)
	}
}

// TestIDSHostileCursorAndLines: a negative offset from Core starts at the
// beginning, and hostile lines (huge, deeply nested, invalid UTF-8,
// control characters) are bounded and kept as data.
func TestIDSHostileCursorAndLines(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	eveDir := filepath.Join(root, filepath.FromSlash(agentprotocol.IDSSuricataLogDir))
	cur := filepath.Join(eveDir, "eve-20261210-10.json")
	huge := `{"timestamp":"2026-12-10T10:01:00.000000+0000","event_type":"alert","x":"` + strings.Repeat("A", 2<<20) + `"}`
	deep := strings.Repeat("[", 20000) + strings.Repeat("]", 20000)
	ctrl := `{"timestamp":"2026-12-10T10:01:00.000000+0000","event_type":"alert","src_ip":"198.51.100.9","dest_ip":"203.0.113.7","proto":"TCP\u0000",` +
		`"alert":{"signature_id":9,"signature":"bad\u001b[31m\nline‮` + "\xff\xfe" + `","severity":9,"category":"` + strings.Repeat("c", 5000) + `"}}`
	writeLines(t, cur, "{}")
	first := readIDS(context.Background(), idsHost(root, now), agentprotocol.IDSReadRequest{})
	parts := strings.Split(first.Cursors["suricata"], "|")
	if len(parts) != 4 {
		t.Fatalf("cursor %q", first.Cursors["suricata"])
	}
	writeLines(t, cur, huge, deep, ctrl)
	st, _ := os.Stat(cur)
	// The same file at a negative offset: read from its start.
	in := agentprotocol.IDSReadRequest{Cursors: map[string]string{"suricata": strings.Join(parts[:3], "|") + "|-50"}}
	r := readIDS(context.Background(), idsHost(root, now), in)
	if r.Unparsed != 3 || len(r.Alerts) != 1 || r.Lines != 4 {
		t.Fatalf("unparsed %d alerts %d", r.Unparsed, len(r.Alerts))
	}
	a := r.Alerts[0]
	if strings.ContainsAny(a.Signature, "\x1b\n‮") || len(a.Category) > 120 || a.Severity != 3 || a.Proto != "tcp" {
		t.Fatalf("hostile alert kept as is: %+v", a)
	}
	if !strings.HasSuffix(r.Cursors["suricata"], "|"+strconv.FormatInt(st.Size(), 10)) {
		t.Fatalf("cursor %s, size %d", r.Cursors["suricata"], st.Size())
	}
}

// TestIDSRuleFilesNoLinks: the merged rule file and WeManageIt's rule
// files are never read or written through a link, so the container cannot
// make the agent copy a host file into its backup and back into a place
// the container reads.
func TestIDSRuleFilesNoLinks(t *testing.T) {
	root := t.TempDir()
	e := hostIDS{root: root}
	rulesDir := filepath.Join(root, filepath.FromSlash(path.Dir(idsrules.RulesFile)))
	if err := os.MkdirAll(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "shadow")
	if err := os.WriteFile(secret, []byte("root:hash"), 0o600); err != nil {
		t.Fatal(err)
	}
	rules := filepath.Join(rulesDir, path.Base(idsrules.RulesFile))
	symlinkOrSkip(t, secret, rules)
	if b, had, err := e.ReadRules(); err == nil || had || len(b) != 0 {
		t.Fatalf("read the merged rules through a link: %q %v %v", b, had, err)
	}
	// Writing replaces the link, never the file it points to.
	if err := e.WriteRules([]byte("alert ip any any -> any any (sid:1;)\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(secret); string(b) != "root:hash" {
		t.Fatalf("wrote through a link: %q", b)
	}
	if fi, err := os.Lstat(rules); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("the rule file is not a plain file now: %v", err)
	}
	// WeManageIt's own files: a link in place of one is refused on read and
	// replaced on write.
	hostDir := filepath.Join(root, filepath.FromSlash(idsrules.HostDir))
	if err := os.MkdirAll(hostDir, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, secret, filepath.Join(hostDir, idsrules.FileCustom))
	if _, err := e.ReadFiles(); err == nil {
		t.Fatal("read a rule file through a link")
	}
	if err := e.WriteFiles(idsrules.Render(idsrules.Empty())); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(secret); string(b) != "root:hash" {
		t.Fatalf("wrote through a link: %q", b)
	}
	// The rule directory itself a link: refused.
	if err := os.RemoveAll(rulesDir); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Dir(secret), rulesDir)
	if _, _, err := e.ReadRules(); err == nil {
		t.Fatal("read through a linked rule directory")
	}
	if err := e.WriteRules([]byte("x")); err == nil {
		t.Fatal("wrote through a linked rule directory")
	}
}

// TestSuricataModeOfAny: a second, inline Suricata on the host makes the
// host inline, whichever container is found first.
func TestSuricataModeOfAny(t *testing.T) {
	list := []idsContainer{
		{ID: "a", Image: "jasonish/suricata:8.0.8", State: "running", Command: "/docker-entrypoint.sh -i eth0"},
		{ID: "b", Image: "jasonish/suricata:8.0.8", State: "running", Command: "/docker-entrypoint.sh -q 0"},
	}
	if ct, _ := engineOf(list, agentprotocol.IDSSuricata); ct.ID != "a" || suricataModeOf(list) != agentprotocol.IDSModeInline {
		t.Fatalf("mode %s", suricataModeOf(list))
	}
	list[1].State = "exited"
	if suricataModeOf(list) != agentprotocol.IDSModeIDS {
		t.Fatal("a stopped inline container counted")
	}
}
