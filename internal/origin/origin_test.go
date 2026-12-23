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
// changelog, the project's own README and PRODUCT pages and names of
// published packages are about the project itself and are not covered.
func TestNoRealHosts(t *testing.T) {
	root := filepath.Join("..", "..")
	list, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skip("not a Git checkout")
	}
	// Written in parts, so this file does not match itself.
	host := regexp.MustCompile(`(?i)(git|registry|telemetry|status|www)\.we` + `hostit\.(org|dev)|we` + `hostit_(staff|public)`)
	skip := regexp.MustCompile(`^(CHANGELOG|README|PRODUCT)\.md$|^docs/(VERIFICATION\.md|readme/)|^docs/security/|\.(png|ico|woff2?|gz|wasm|icns)$`)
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
		for i, line := range bytes.Split(b, []byte("\n")) {
			if m := host.Find(line); m != nil {
				t.Errorf("%s:%d names %s: use a setting, or example.com", f, i+1, m)
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d files read", n)
	}
}
