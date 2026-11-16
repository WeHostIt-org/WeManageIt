package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestInstallComposeQuoting (Security 18, L-10): --method docker writes its
// values into compose.yaml as quoted data. They were glued onto printf's
// format, so every compose file was invalid and % or \n in a value was
// interpreted, which allowed YAML injection.
func TestInstallComposeQuoting(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	fn := regexp.MustCompile(`(?m)^yaml\(\) \{.*\}$`).Find(installScript)
	if fn == nil {
		t.Fatal("yaml() not found in install.sh")
	}
	// A file, not sh -c: Windows command lines mangle the backslashes.
	script := filepath.Join(t.TempDir(), "yaml.sh")
	body := string(fn) + "\n" + `printf 'services:\n  agent:\n    command:\n      - %s\n' "$(yaml "$1")"` + "\n"
	os.WriteFile(script, []byte(body), 0644)
	for _, value := range []string{
		"-core=https://core.example.org",
		"registry.example.org/wemanageit/agent:1.22.0",
		`-name=web "quoted" back\slash 100%s %d`,
		"-name=web\n    privileged: true",
		`-name=a\nb`,
	} {
		out, err := exec.Command("sh", filepath.ToSlash(script), value).Output()
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		var doc struct {
			Services map[string]map[string]any
		}
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatalf("%q: invalid YAML %v\n%s", value, err, out)
		}
		agent := doc.Services["agent"]
		if len(agent) != 1 {
			t.Fatalf("%q injected keys: %v", value, agent)
		}
		cmd, _ := agent["command"].([]any)
		want := regexp.MustCompile(`[\x00-\x1f]`).ReplaceAllString(value, "")
		if len(cmd) != 1 || cmd[0] != want {
			t.Fatalf("%q came out as %v (%T) from %q", value, cmd, agent["command"], out)
		}
	}
}
