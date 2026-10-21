package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigFile reads a worker's configuration file, with the token in a
// file of its own, refuses unknown keys and two tokens, and lets flags and
// the environment win over it.
func TestConfigFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "token"), []byte("wmw_secret\n"), 0o600)
	write := func(body string) string {
		p := filepath.Join(dir, "worker.yaml")
		os.WriteFile(p, []byte(body), 0o600)
		return p
	}
	c, err := LoadConfig(write("url: https://core.example\ntokenFile: " + filepath.ToSlash(filepath.Join(dir, "token")) + "\nname: gpu-1\ndir: /var/lib/w\ninsecure: true\n"))
	if err != nil || c.Token != "wmw_secret" || c.Name != "gpu-1" {
		t.Fatalf("%+v %v", c, err)
	}
	o := Options{Name: "from-flag", URL: "https://env.example"}
	c.Fill(&o, map[string]bool{"name": true})
	if o.Name != "from-flag" || o.URL != "https://env.example" || o.Token != "wmw_secret" || o.Dir != "/var/lib/w" || !o.Insecure {
		t.Fatalf("filled %+v", o)
	}
	if _, err = LoadConfig(write("url: x\ntoken: a\ntokenFile: b\n")); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("two tokens: %v", err)
	}
	if _, err = LoadConfig(write("url: x\ntokn: a\n")); err == nil || !strings.Contains(err.Error(), "tokn") {
		t.Fatalf("unknown key: %v", err)
	}
}
