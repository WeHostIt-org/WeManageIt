package hostinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectedPathsAreNeverChanged(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"etc/systemd/system", "etc/cron.d", "var/lib/wemanageit-agent", "etc/wemanageit", "srv", "etc/nginx", "var/spool/cron", "usr/local/bin", "etc/apt/apt.conf.d"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "var/lib/wemanageit-agent/identity.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: allowed", name)
		}
		if code(t, err) != 403 {
			t.Fatalf("%s: %v", name, err)
		}
	}
	w := func(p string) error {
		_, err := Write(root, p, Change{}, strings.NewReader("x"))
		return err
	}
	refused("unit", w("/etc/systemd/system/evil.service"))
	refused("drop-in", w("/etc/systemd/system/wemanageit-agent.service.d/x.conf"))
	refused("cron.d", w("/etc/cron.d/evil"))
	refused("crontab", w("/etc/crontab"))
	refused("spool", w("/var/spool/cron/root"))
	refused("identity", w("/var/lib/wemanageit-agent/identity.json"))
	refused("agent env", w("/etc/wemanageit/agent.env"))
	refused("binary", w("/usr/local/bin/wemanageit-agent"))
	refused("apt hook", w("/etc/apt/apt.conf.d/99evil"))
	refused("preload", w("/etc/ld.so.preload"))
	_, err := Mkdir(root, "/etc/cron.hourly", Change{})
	refused("mkdir", err)
	_, err = Chmod(root, "/var/lib/wemanageit-agent", Change{Mode: "0777"})
	refused("chmod", err)
	refused("delete identity", Delete(root, "/var/lib/wemanageit-agent/identity.json", Change{}))
	// A folder that contains a protected one cannot be moved or removed.
	refused("delete /etc", Delete(root, "/etc", Change{Recursive: true}))
	_, err = Rename(root, "/etc", Change{Target: "/srv/etc"})
	refused("rename /etc", err)
	// Nor can anything be moved into a protected folder.
	if _, err = Write(root, "/srv/evil.service", Change{}, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	_, err = Rename(root, "/srv/evil.service", Change{Target: "/etc/systemd/system/evil.service"})
	refused("rename into systemd", err)
	// Lookalike names and other configuration are fine.
	for _, p := range []string{"/etc/nginx/site.conf", "/etc/cron.dx", "/srv/systemd.txt", "/etc/wemanageit-other"} {
		if err := w(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/systemd/system/evil.service")); !os.IsNotExist(err) {
		t.Fatal("a unit was written")
	}
}

func TestProtectedPathsThroughLinks(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"etc/systemd/system", "etc/cron.d", "srv"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("..", "etc", "systemd", "system"), filepath.Join(root, "srv", "units")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if err := os.Symlink(filepath.Join("..", "etc"), filepath.Join(root, "srv", "etc")); err != nil {
		t.Fatal(err)
	}
	// An absolute link is read as the host would: from the host root.
	if err := os.Symlink("/etc/cron.d", filepath.Join(root, "srv", "abs")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/srv/units/evil.service", "/srv/etc/cron.d/evil", "/srv/./etc/../units/x", "/srv/abs/evil"} {
		_, err := Write(root, p, Change{}, strings.NewReader("x"))
		if err == nil || code(t, err) != 403 {
			t.Fatalf("%s: %v", p, err)
		}
	}
	_, err := Mkdir(root, "/srv/etc/cron.daily", Change{})
	if err == nil || code(t, err) != 403 {
		t.Fatalf("mkdir through a link: %v", err)
	}
	// Removing the link itself is fine: its target stays.
	if err := Delete(root, "/srv/etc", Change{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "cron.d")); err != nil {
		t.Fatal(err)
	}
}

func TestProtectAddsPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "opt", "agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	Protect("/opt/agent/identity.json", "relative/ignored")
	_, err := Write(root, "/opt/agent/identity.json", Change{}, strings.NewReader("x"))
	if err == nil || code(t, err) != 403 {
		t.Fatalf("extra path: %v", err)
	}
	if _, err := Write(root, "/opt/agent/notes.txt", Change{}, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
}
