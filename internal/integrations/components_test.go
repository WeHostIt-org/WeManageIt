package integrations

import (
	"os"
	"os/exec"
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
	const odd = `a "b" $(echo no) ; c`
	for name, x := range map[string]struct {
		env  map[string]string
		want string
	}{
		"deploy": {map[string]string{"WMI_IN_STACK": odd, "WMI_IN_SERVICES": ""}, "stacks|deploy|" + odd + "|"},
		"policy-check": {map[string]string{"WMI_IN_FILES": "a.yaml b.yaml", "WMI_IN_FAIL_ON": "block", "WMI_IN_NAME": odd},
			"policy|check|a.yaml|b.yaml|--fail-on|block|--name|" + odd + "|"},
		"run":  {map[string]string{"WMI_IN_KIND": "action", "WMI_IN_NAME": odd, "WMI_IN_ARGUMENTS": `{"day": "monday"}`}, "actions|run|" + odd + `|--args|{"day": "monday"}|`},
		"wait": {map[string]string{"WMI_IN_EXECUTION": "e1"}, "jobs|wait|e1|"},
		"change": {map[string]string{"WMI_IN_TITLE": odd, "WMI_IN_DURATION": "30", "WMI_IN_DESCRIPTION": "d", "WMI_IN_STACKS": "shop,web app", "WMI_IN_SERVERS": ""},
			"changes|announce|" + odd + "|--minutes|30|--description|d|--stack|shop|--stack|web app|"},
		"restore-test": {map[string]string{"WMI_IN_REPOSITORY": odd, "WMI_IN_SNAPSHOT": "latest", "WMI_IN_PATH": "/srv"},
			"repositories|test-restore|" + odd + "|--snapshot|latest|--path|/srv|"},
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
