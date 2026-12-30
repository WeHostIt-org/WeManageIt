package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func fimWrite(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestFIMPaths(t *testing.T) {
	for p, ok := range map[string]bool{"/etc": true, "/etc/ssh": true, "/home/*/.ssh": true, "/home/alice/.ssh": true, "/usr/local/bin": true,
		"/var/lib/docker": false, "/home/alice": false, "/proc": false, "/etc/../root": false, "etc": false, "/etc/": false, "/home/a*/.ssh": false,
		"/etc/x y": false, "/": false, "/root": false, "/root/.ssh": true} {
		if agentprotocol.ValidFIMPath(p) != ok {
			t.Errorf("ValidFIMPath(%q) = %v", p, !ok)
		}
	}
	for p, secret := range map[string]bool{"/etc/shadow": true, "/etc/gshadow-": true, "/etc/ssh/ssh_host_ed25519_key": true, "/etc/ssh/ssh_host_ed25519_key.pub": false,
		"/root/.ssh/id_rsa": true, "/root/.ssh/id_rsa.pub": false, "/root/.ssh/authorized_keys": false, "/etc/ssl/private/site.key": true,
		"/srv/app/.env": true, "/opt/app/secrets/db": true, "/etc/passwd": false, "/etc/hosts": false, "/etc/wireguard/wg0.conf": true,
		"/opt/app/config/db_password.txt": true, "/etc/environment": false,
		// Private keys a user named anything, in an .ssh directory; only the
		// known public files there are hashed.
		"/home/bob/.ssh/github": true, "/home/bob/.ssh/deploy_key": true, "/root/.ssh/backup.ppk": true, "/root/.ssh/work_ed25519": true,
		"/root/.ssh/environment": true, "/home/bob/.ssh/known_hosts": false, "/home/bob/.ssh/authorized_keys2": false, "/home/bob/.ssh/config": false,
		"/home/bob/.ssh/github.pub": false,
		// Short passwords next to guessable text.
		"/etc/postfix/sasl_passwd": true, "/srv/www/.htpasswd": true, "/etc/mysql/debian.cnf": true, "/etc/krb5.keytab": true,
		"/etc/NetworkManager/system-connections/home.nmconnection": true, "/etc/wpa_supplicant/wpa_supplicant.conf": true,
		"/srv/www/wp-config.php": true, "/etc/rancher/k3s/k3s.yaml": true, "/etc/ceph/ceph.client.admin.keyring": true,
		"/etc/sudoers": false, "/etc/ssh/sshd_config": false, "/usr/bin/passwd": false} {
		if agentprotocol.FIMSecret(p) != secret {
			t.Errorf("FIMSecret(%q) = %v", p, !secret)
		}
	}
	if !agentprotocol.FIMExcluded("/etc/app/cache/x", []string{"/etc/app/cache"}) || !agentprotocol.FIMExcluded("/etc/a.swp", []string{"*.swp"}) ||
		agentprotocol.FIMExcluded("/etc/hosts", []string{"*.swp", "/opt"}) {
		t.Fatal("exclusions")
	}
}

// fimRecorder records the files a scan opens for reading.
type fimRecorder struct {
	fimFS
	opened []string
}

func (r *fimRecorder) Open(p string) (*os.File, error) {
	r.opened = append(r.opened, p)
	return r.fimFS.Open(p)
}

// fakeLinks resolves against a fixed set of symlinks; every other path
// exists and is not a link.
func fakeLinks(links map[string]string) func(string) (string, bool, error) {
	return func(p string) (string, bool, error) {
		if p == "/missing" {
			return "", false, fs.ErrNotExist
		}
		t, ok := links[p]
		return t, ok, nil
	}
}

func TestFIMResolveRefusesSymlinksOutOfRoots(t *testing.T) {
	links := fakeLinks(map[string]string{"/etc/app": "/var/secret", "/opt/conf": "../etc", "/srv/up": "../../../var/lib/docker", "/loop": "/loop",
		"/usr/local/bin/tool": "../../../tmp/x"})
	for in, want := range map[string]string{"/etc/app/x": "/var/secret/x", "/opt/conf/ssh": "/etc/ssh", "/srv/up": "/var/lib/docker", "/etc/../../etc": "/etc",
		"/usr/local/bin/tool": "/tmp/x"} {
		got, err := fimResolve(in, links)
		if err != nil || got != want {
			t.Fatalf("resolve %s = %q, %v; want %s", in, got, err, want)
		}
	}
	for _, out := range []string{"/var/secret/x", "/var/lib/docker", "/tmp/x"} {
		if agentprotocol.FIMAllowed(out) {
			t.Fatalf("%s is allowed", out)
		}
	}
	if _, err := fimResolve("/loop", links); err == nil {
		t.Fatal("a symlink loop resolved")
	}
	if _, err := fimResolve("/missing", links); err == nil {
		t.Fatal("a missing path resolved")
	}
}

func TestFIMScanRefusesRealSymlinkOutOfRoots(t *testing.T) {
	root := t.TempDir()
	fimWrite(t, root, "var/secret/data", "secret")
	fimWrite(t, root, "etc/hosts", "127.0.0.1 localhost\n")
	if err := os.MkdirAll(filepath.Join(root, "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/var/secret", filepath.Join(root, "srv", "app")); err != nil {
		t.Skip("symlinks are not available here:", err)
	}
	if err := os.Symlink("/var/secret/data", filepath.Join(root, "etc", "leak")); err != nil {
		t.Fatal(err)
	}
	s := newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/srv/app", "/etc"}})
	res := s.scan(context.Background())
	if len(res.Refused) != 1 || res.Refused[0].Path != "/srv/app" || !strings.Contains(res.Refused[0].Reason, "outside") {
		t.Fatalf("refused = %+v", res.Refused)
	}
	for _, e := range res.Entries {
		if strings.HasPrefix(e.Path, "/var") || e.SHA256 == sum("secret") {
			t.Fatalf("read outside the allowed paths: %+v", e)
		}
		if e.Path == "/etc/leak" && (e.Kind != agentprotocol.FIMLink || e.Target != "/var/secret/data" || e.SHA256 != "") {
			t.Fatalf("a symlink inside was followed: %+v", e)
		}
	}
}

func TestFIMScanHashesMetadataNeverSecrets(t *testing.T) {
	root := t.TempDir()
	fimWrite(t, root, "etc/hosts", "127.0.0.1 localhost\n")
	fimWrite(t, root, "etc/shadow", "root:$6$hash:19000::::::\n")
	fimWrite(t, root, "etc/ssh/ssh_host_ed25519_key", "PRIVATE")
	fimWrite(t, root, "etc/ssh/ssh_host_ed25519_key.pub", "ssh-ed25519 AAAA")
	fimWrite(t, root, "etc/app/.env", "TOKEN=1")
	fimWrite(t, root, "etc/app/x.swp", "swap")
	fimWrite(t, root, "etc/skip/a", "a")
	s := newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/etc", "/root/.ssh"}, Exclude: []string{"*.swp", "/etc/skip"}})
	rec := &fimRecorder{fimFS: s.fs}
	s.fs = rec
	res := s.scan(context.Background())
	opened := rec.opened
	if !res.Complete || res.Stopped != "" || len(res.Refused) != 1 || res.Refused[0].Path != "/root/.ssh" {
		t.Fatalf("scan = complete %v stopped %q refused %+v", res.Complete, res.Stopped, res.Refused)
	}
	got := map[string]agentprotocol.FIMEntry{}
	for _, e := range res.Entries {
		got[e.Path] = e
	}
	if e := got["/etc/hosts"]; e.Kind != agentprotocol.FIMFile || e.SHA256 != sum("127.0.0.1 localhost\n") || e.Size != 20 || e.MTime == 0 {
		t.Fatalf("hosts = %+v", e)
	}
	if got["/etc/ssh/ssh_host_ed25519_key.pub"].SHA256 != sum("ssh-ed25519 AAAA") {
		t.Fatal("public key not hashed")
	}
	for _, p := range []string{"/etc/shadow", "/etc/ssh/ssh_host_ed25519_key", "/etc/app/.env"} {
		if e := got[p]; e.SHA256 != "" || e.Skipped != agentprotocol.FIMSkipSecret || e.Size == 0 {
			t.Fatalf("%s = %+v", p, e)
		}
	}
	for _, p := range opened {
		if strings.HasSuffix(p, "/shadow") || strings.HasSuffix(p, "_key") || strings.HasSuffix(p, ".env") {
			t.Fatalf("a secret was opened: %s", p)
		}
	}
	if _, ok := got["/etc/app/x.swp"]; ok {
		t.Fatal("excluded name read")
	}
	if _, ok := got["/etc/skip/a"]; ok {
		t.Fatal("excluded path read")
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "$6$hash") || strings.Contains(string(b), "PRIVATE") || strings.Contains(string(b), "TOKEN=1") {
		t.Fatal("a secret's contents are in the answer")
	}
}

func TestFIMScanCaps(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		fimWrite(t, root, "etc/"+n, strings.Repeat(n, 700<<10))
	}
	s := newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/etc"}, MaxFiles: 3})
	res := s.scan(context.Background())
	if res.Complete || res.Stopped != "files" || len(res.Entries) != 3 {
		t.Fatalf("files cap: complete %v stopped %q entries %d", res.Complete, res.Stopped, len(res.Entries))
	}
	s = newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/etc"}, MaxMB: 1})
	res = s.scan(context.Background())
	budget := 0
	for _, e := range res.Entries {
		if e.Skipped == agentprotocol.FIMSkipBudget {
			budget++
		}
	}
	if !res.Complete || budget != 4 || res.HashedBytes != 700<<10 {
		t.Fatalf("bytes cap: budget %d hashed %d", budget, res.HashedBytes)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res = newFIMScanner(root, agentprotocol.FIMScanRequest{Paths: []string{"/etc"}}).scan(ctx); res.Complete || res.Stopped != "time" {
		t.Fatal("time cap")
	}
	// The hard caps hold whatever Core asks.
	r := agentprotocol.FIMScanRequest{MaxFiles: 1 << 30, MaxMB: 1 << 30, MaxFileMB: 1 << 30, CPUPercent: 100}
	r.Clamp()
	if r.MaxFiles != agentprotocol.FIMMaxFiles || r.MaxMB != agentprotocol.FIMMaxMB || r.MaxFileMB != agentprotocol.FIMMaxFileMB || r.CPUPercent != agentprotocol.FIMMaxCPUPercent {
		t.Fatalf("clamp = %+v", r)
	}
}

func TestFIMThrottle(t *testing.T) {
	start := time.Unix(1000, 0)
	s := newFIMScanner(t.TempDir(), agentprotocol.FIMScanRequest{CPUPercent: 20})
	var slept time.Duration
	s.start, s.now, s.sleep = start, func() time.Time { return start.Add(time.Second) }, func(d time.Duration) { slept += d }
	// One second busy at 20 % wants five seconds; one has passed, and a pause
	// is at most two.
	s.throttle(time.Second)
	if slept != 2*time.Second {
		t.Fatalf("slept %v", slept)
	}
}

func TestFIMSensorsNeverReadPasswords(t *testing.T) {
	users := parsePasswd("root:x:0:0:root:/root:/bin/bash\nalice:$6$secret:1001:1001:Alice:/home/alice:/bin/bash\n# comment\n")
	if len(users) != 2 || users[1].Name != "alice" || users[1].Detail != "uid=1001 gid=1001 home=/home/alice shell=/bin/bash" {
		t.Fatalf("users = %+v", users)
	}
	groups := parseGroup("sudo:x:27:bob,alice\ndocker:$secret:998:\n")
	if len(groups) != 2 || groups[0].Detail != "gid=27 members=alice,bob" || strings.Contains(groups[1].Detail, "secret") {
		t.Fatalf("groups = %+v", groups)
	}
	if m := parseModules(strings.NewReader("nf_tables 1 0 - Live 0x0\nvfat 2 0 - Live 0x0\n")); len(m) != 2 || m[1] != "vfat" {
		t.Fatalf("modules = %v", m)
	}
}

func TestFIMTaskValidation(t *testing.T) {
	c := &Client{}
	body, _ := json.Marshal(agentprotocol.FIMScanRequest{Paths: []string{"/var/lib/docker"}})
	if res := c.fimScan(context.Background(), agentprotocol.Task{Kind: agentprotocol.FIMScanTask, Body: body}); res.State != agentprotocol.FirewallError {
		t.Fatalf("a path outside the allowed roots was accepted: %+v", res)
	}
	body, _ = json.Marshal(agentprotocol.FIMScanRequest{Paths: []string{"/etc"}})
	if res := c.fimScan(context.Background(), agentprotocol.Task{Kind: agentprotocol.FIMScanTask, Body: body}); res.State != agentprotocol.FirewallUnavailable {
		t.Fatalf("without a host root: %+v", res)
	}
}

// TestFIMTexts sends the text of the configuration files on the fixed list
// only when asked to, with its secrets masked on the Server, and never of
// another file, a secret one, a large one or one that is not text.
func TestFIMTexts(t *testing.T) {
	root := t.TempDir()
	sshd := "Port 22\nPasswordAuthentication no\n"
	compose := "services:\n  db:\n    environment:\n      POSTGRES_PASSWORD: hunter2\n"
	fimWrite(t, root, "etc/ssh/sshd_config", sshd)
	fimWrite(t, root, "srv/shop/compose.yaml", compose)
	fimWrite(t, root, "srv/shop/notes.txt", "private words")
	fimWrite(t, root, "srv/secrets/compose.yaml", "a: b\n")
	fimWrite(t, root, "etc/cron.d/big", strings.Repeat("# line\n", agentprotocol.FIMMaxTextBytes/7+1))
	fimWrite(t, root, "etc/cron.d/binary", "a\x00b")
	req := agentprotocol.FIMScanRequest{Paths: []string{"/etc", "/srv"}, CPUPercent: 50}
	if res := newFIMScanner(root, req).scan(context.Background()); len(res.Texts) != 0 {
		t.Fatalf("texts nobody asked for: %+v", res.Texts)
	}
	req.Texts = true
	res := newFIMScanner(root, req).scan(context.Background())
	got := map[string]agentprotocol.FIMText{}
	for _, x := range res.Texts {
		got[x.Path] = x
	}
	if len(got) != 2 || got["/etc/ssh/sshd_config"].Text != sshd || got["/etc/ssh/sshd_config"].SHA256 != sum(sshd) {
		t.Fatalf("texts = %+v", got)
	}
	if c := got["/srv/shop/compose.yaml"]; c.SHA256 != sum(compose) || strings.Contains(c.Text, "hunter2") || !strings.Contains(c.Text, "POSTGRES_PASSWORD: [redacted]") {
		t.Fatalf("compose = %+v", c)
	}
	for p, ok := range map[string]bool{"/etc/shadow": false, "/etc/ssh/ssh_host_rsa_key": false, "/etc/sudoers.d/ops": true, "/srv/a/.env": false,
		"/srv/a/b/docker-compose.yml": true, "/etc/ssh/../shadow": false, "/etc/nginx/a/b.conf": false, "/etc/systemd/system/x.service": true} {
		if agentprotocol.FIMTextPath(p) != ok {
			t.Errorf("FIMTextPath(%q) = %v", p, !ok)
		}
	}
}
