package integrations

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The components' scripts hand each input over as one argument, whatever
// it holds.
func TestComponentScripts(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("needs sh")
	}
	const odd = `--a "b" $(echo no) ; c *`
	for name, x := range map[string]struct {
		env  map[string]string
		want string
	}{
		"deploy": {map[string]string{"WMI_IN_STACK": odd, "WMI_IN_SERVICES": ""}, "stacks|deploy|--|" + odd + "|"},
		"policy-check": {map[string]string{"WMI_IN_FILES": "a file.yaml, --fail-on=x,*.yaml,", "WMI_IN_FAIL_ON": "block", "WMI_IN_NAME": odd},
			"policy|check|--fail-on|block|--name|" + odd + "|--|a file.yaml|--fail-on=x|*.yaml|"},
		"run":  {map[string]string{"WMI_IN_KIND": "action", "WMI_IN_NAME": odd, "WMI_IN_ARGUMENTS": `{"day": "monday"}`}, `actions|run|--args|{"day": "monday"}|--|` + odd + "|"},
		"wait": {map[string]string{"WMI_IN_EXECUTION": "e1"}, "jobs|wait|--|e1|"},
		"change": {map[string]string{"WMI_IN_TITLE": odd, "WMI_IN_DURATION": "30", "WMI_IN_DESCRIPTION": "d", "WMI_IN_STACKS": "shop,web app", "WMI_IN_SERVERS": ""},
			"changes|announce|--minutes|30|--description|d|--stack|shop|--stack|web app|--|" + odd + "|"},
		"restore-test": {map[string]string{"WMI_IN_REPOSITORY": odd, "WMI_IN_SNAPSHOT": "latest", "WMI_IN_PATH": "/srv"},
			"repositories|test-restore|--snapshot|latest|--path|/srv|--|" + odd + "|"},
	} {
		b, err := os.ReadFile("../../integrations/gitlab/templates/" + name + ".yml")
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n---\n")
		var jobs map[string]struct {
			Script []string `yaml:"script"`
		}
		if err := yaml.Unmarshal([]byte(body), &jobs); err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			cmd := exec.Command(sh)
			cmd.Stdin = strings.NewReader("wmi() { for a in \"$@\"; do printf '%s|' \"$a\"; done; }\n" + strings.Join(j.Script, "\n"))
			cmd.Env = append(os.Environ(), "MSYS_NO_PATHCONV=1", "MSYS2_ENV_CONV_EXCL=*")
			for k, v := range x.env {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
			if out, err := cmd.CombinedOutput(); err != nil || string(out) != x.want {
				t.Errorf("%s: %v\n got %s\nwant %s", name, err, out, x.want)
			}
		}
	}
}

// What is published names no one's own servers.
func TestIntegrationsNameNoRealHost(t *testing.T) {
	address := regexp.MustCompile(`(?:https?|ssh|git)://([A-Za-z0-9.-]+)`)
	example := regexp.MustCompile(`^(www\.gnu\.org|localhost|127\.0\.0\.1|([a-z0-9-]+\.)*example(\.(com|org|net))?)\.?$`)
	err := filepath.WalkDir("../../integrations", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, x := range address.FindAllStringSubmatch(string(b), -1) {
			if !example.MatchString(x[1]) {
				t.Errorf("%s names %s", path, x[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
