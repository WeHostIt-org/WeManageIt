package hostinfo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPrivatePaths: a folder for software is never a key or credential
// store, a runtime's socket, the agent's own files or everyone's folder.
func TestPrivatePaths(t *testing.T) {
	Protect("/opt/agent/state")
	for _, p := range []string{"/", "/etc", "/etc/wireguard", "/root/.docker", "/home/sam/.ssh", "/home/sam/.config/gcloud", "/run", "/var/run/containerd",
		"/run/podman/podman.sock", "/var/lib/docker/volumes/x", "/var/lib/containers/storage", "/etc/containerd", "/etc/ssl/private", "/etc/letsencrypt/live",
		"/etc/kubernetes/pki", "/var/lib/kubelet", "/etc/shadow", "/etc/sudoers.d", "/etc/wemanageit", "/var/lib/wemanageit-agent", "/opt/agent/state", "/etc/cron.d", "/proc/1", "/srv/app/.aws"} {
		if CheckFolder(p) == nil {
			t.Errorf("%s may be a plugin's folder", p)
		}
	}
	for _, p := range []string{"/etc/traefik", "/srv/proxy/dynamic", "/opt/stacks/traefik", "/home/sam/proxy", "/etc/wireguards"} {
		if err := CheckFolder(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

// TestFolderLinks: folder operations check where a folder really is and
// never follow a link to a file, also one swapped in after it was listed.
func TestFolderLinks(t *testing.T) {
	root := t.TempDir()
	put := func(p, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(p))
		os.Remove(full)
		if err := os.Symlink(filepath.FromSlash(target), full); err != nil {
			t.Skip("links unavailable:", err)
		}
	}
	put("etc/wireguard/wg.yml", "private key")
	put("srv/proxy/real/a.yml", "ours")
	put("srv/other/b.yml", "theirs")
	refused := func(what string, err error) {
		t.Helper()
		var h *Error
		if !errors.As(err, &h) || h.Status < 400 || h.Status > 409 {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if f, err := ReadFolderFile(root, "/srv/proxy/real/a.yml"); err != nil || string(f.Content) != "ours" {
		t.Fatalf("%v %v", f, err)
	}
	if e, err := WriteFolderFile(root, "/srv/proxy/real/new.yml", Change{Create: true}, strings.NewReader("x")); err != nil || e.Name != "new.yml" {
		t.Fatalf("%v %v", e, err)
	}
	_, err := ReadFolderFile(root, "/etc/wireguard/wg.yml")
	refused("a key store", err)

	// The administrator's own link to a folder is resolved and checked.
	link("real", "srv/proxy/current")
	if f, err := ReadFolderFile(root, "/srv/proxy/current/a.yml"); err != nil || string(f.Content) != "ours" {
		t.Fatalf("a folder reached by a link: %v %v", f, err)
	}
	link("../../etc/wireguard", "srv/proxy/current")
	_, err = ReadFolderFile(root, "/srv/proxy/current/wg.yml")
	refused("a link to a key store", err)
	_, err = ListFolder(root, "/srv/proxy/current")
	refused("listing a link to a key store", err)
	_, err = WriteFolderFile(root, "/srv/proxy/current/new.yml", Change{Create: true}, strings.NewReader("x"))
	refused("writing through a link to a key store", err)

	// A file listed as plain and then swapped for a link.
	if l, err := ListFolder(root, "/srv/proxy/real"); err != nil || len(l.Entries) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	link("../../other/b.yml", "srv/proxy/real/a.yml")
	_, err = ReadFolderFile(root, "/srv/proxy/real/a.yml")
	refused("a file swapped for a link", err)
	_, err = WriteFolderFile(root, "/srv/proxy/real/a.yml", Change{}, strings.NewReader("x"))
	refused("writing over a link", err)
	if b, _ := os.ReadFile(filepath.Join(root, "srv", "other", "b.yml")); string(b) != "theirs" {
		t.Fatalf("the link was followed: %q", b)
	}

	// A folder swapped for a link between the check and the open.
	r, err := os.OpenRoot(filepath.Join(root, "srv", "proxy"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := step(r, "current"); !errors.Is(err, errSwapped) {
		t.Fatalf("a swapped folder: %v", err)
	}
}
