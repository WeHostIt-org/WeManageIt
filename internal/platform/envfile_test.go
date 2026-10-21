package platform

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestLoadEnvFile reads KEY=VALUE lines with comments, export and quotes,
// lets variables already set win, and names bad lines.
func TestLoadEnvFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "core.env")
	os.WriteFile(p, []byte("\xEF\xBB\xBF# Core\nWMI_T_URL=postgres://wmi@localhost/wemanageit?sslmode=disable\n\nexport WMI_T_TLS=off\nWMI_T_QUOTED=\"a b=c\"\nWMI_T_SINGLE='x'\nWMI_T_KEEP=file\n"), 0o600)
	t.Setenv("WMI_T_KEEP", "env")
	for _, k := range []string{"WMI_T_URL", "WMI_T_TLS", "WMI_T_QUOTED", "WMI_T_SINGLE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	set, err := LoadEnvFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("WMI_T_URL") != "postgres://wmi@localhost/wemanageit?sslmode=disable" || os.Getenv("WMI_T_TLS") != "off" || os.Getenv("WMI_T_QUOTED") != "a b=c" ||
		os.Getenv("WMI_T_SINGLE") != "x" || os.Getenv("WMI_T_KEEP") != "env" || slices.Contains(set, "WMI_T_KEEP") || len(set) != 4 {
		t.Fatalf("set %v", set)
	}
	os.WriteFile(p, []byte("GOOD=1\nnot a pair\n"), 0o600)
	if _, err = LoadEnvFile(p); err == nil || err.Error() != p+":2: expected KEY=VALUE" {
		t.Fatalf("bad line: %v", err)
	}
	if EnvFileArg([]string{"x", "--env-file", "a.env"}) != "a.env" || EnvFileArg([]string{"--env-file=b.env"}) != "b.env" {
		t.Fatal("argument")
	}
	t.Setenv("WMI_ENV_FILE", "c.env")
	if EnvFileArg(nil) != "c.env" {
		t.Fatal("environment")
	}
}
