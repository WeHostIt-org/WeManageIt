package origin

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSettings(t *testing.T) {
	defer func(was string) { Settings = was }(Settings)
	if Settings != "" {
		t.Fatalf("the source names an origin: %q", Settings)
	}
	if Images()+Feed()+Plugins()+Image("agent", "1.2.3") != "" {
		t.Error("an address without a setting")
	}
	Settings = "images=registry.example.com/wemanageit/, feed=https://git.example.com/api/v4/projects/g%2Fp/releases/permalink/latest,plugins=https://git.example.com/v3/index.json"
	if Image("agent", "1.2.3") != "registry.example.com/wemanageit/agent:1.2.3" || Feed() != "https://git.example.com/api/v4/projects/g%2Fp/releases/permalink/latest" || Plugins() != "https://git.example.com/v3/index.json" {
		t.Errorf("%q %q %q", Images(), Feed(), Plugins())
	}
	for _, bad := range []string{"feed=http://git.example.com/x", "feed=https://a:b@git.example.com", "feed=https://git.example.com/';DROP", "feed=nonsense", "images=Bad Image"} {
		Settings = bad
		if Feed()+Images() != "" {
			t.Errorf("accepted %q", bad)
		}
	}
}

// What a person installs, builds or runs names no real registry, forge or
// collector: addresses are settings, and examples use example.com. The
// changelog and past reviews are history and not covered. Only the README and
// the guides say where WeManageIt itself is public: its repository on GitHub
// and the registry of its images.
func TestNoRealHosts(t *testing.T) {
	root := filepath.Join("..", "..")
	list, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skip("not a Git checkout")
	}
	// Written in parts, so this file does not match itself.
	host := regexp.MustCompile(`(?i)(git|registry|telemetry|status|www)\.we` + `hostit\.(org|dev)|we` + `hostit_(staff|public)`)
	skip := regexp.MustCompile(`^CHANGELOG\.md$|^docs/VERIFICATION\.md$|^docs/security/|(^|/)_discard/|\.(png|ico|woff2?|gz|wasm|icns)$`)
	// The maker's name is in nothing shipped but the identities that
	// installed systems know: changing one would leave the old service or app
	// beside the new one.
	name := regexp.MustCompile(`(?i)we` + `hostit`)
	service := "org.we" + "hostit.wemanageit"
	keep := map[string]string{
		"deploy/native/macos/" + service + ".plist": service,
		"docs/NATIVE.md":                                   service,
		"scripts/package-server.sh":                        service,
		"cmd/server/native_test.go":                        service,
		"desktop/packaging/macos/Info.plist":               service + ".desktop",
		"desktop/packaging/windows/wemanageit-desktop.wxs": "Software\\We" + "HostIt\\WeManageIt Desktop",
	}
	// The name of the audit format that WeManageIt and WeStreamIt share
	// (docs/AUDIT.md): log systems search both products by this exact value.
	format := []byte("we" + "hostit.audit/1")
	public := regexp.MustCompile(`(github\.com|raw\.githubusercontent\.com)/We` + `HostIt-org/WeManageIt\b|registry\.we` + `hostit\.org(/we` + `hostit_staff/wemanageit\b|` + "`)")
	guide := regexp.MustCompile(`^README\.md$|^docs/[A-Z0-9-]+\.md$`)
	// Every address and name above holds this word. Looking for it first keeps
	// the expressions, slow under the race detector, off most of the files.
	word := []byte("we" + "hostit")
	n := 0
	for _, f := range strings.Split(string(list), "\x00") {
		if f == "" || skip.MatchString(f) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		n++
		if !bytes.Contains(bytes.ToLower(b), word) {
			continue
		}
		for i, line := range bytes.Split(b, []byte("\n")) {
			if !bytes.Contains(bytes.ToLower(line), word) {
				continue
			}
			if guide.MatchString(f) {
				line = public.ReplaceAll(line, nil)
			}
			if m := host.Find(line); m != nil {
				t.Errorf("%s:%d names %s: use a setting, or example.com", f, i+1, m)
			}
			if known := keep[f]; known != "" {
				line = bytes.ReplaceAll(line, []byte(known), nil)
			}
			line = bytes.ReplaceAll(line, format, nil)
			if name.Match(line) {
				t.Errorf("%s:%d names the maker's hosting project: say the WeManageIt project, or make it a setting", f, i+1)
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d files read", n)
	}
}
