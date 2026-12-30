package proxmox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// builtinScript renders one built-in step with values for a guest.
func builtinScript(t *testing.T, id, role string, adopt bool, values ...Variable) string {
	t.Helper()
	steps := map[string]Step{}
	for _, s := range builtinSteps {
		steps[s.ID] = s
	}
	snap := ProfileSnapshot{Root: "p", Steps: steps, Profiles: map[string]Profile{"p": {ID: "p", Name: "base", Steps: []ProfileStep{{Step: id, Values: values}}}}}
	m := &Module{Vault: testVault(t)}
	res, err := m.resolveSnapshot(context.Background(), snap, GuestVars{Name: "web-1", VMID: 101, Role: role}, nil)
	if err != nil {
		t.Fatal(err)
	}
	script, _, missing := m.script(res, bootstrapOptions{CoreURL: "https://wmi.example.org", Token: "tok", Adopt: adopt}, false)
	if len(missing) > 0 {
		t.Fatalf("%s lacks %v", id, missing)
	}
	return script
}

// TestBuiltinSteps: each passes the step rules and is marked as part of
// WeManageIt.
func TestBuiltinSteps(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range builtinSteps {
		c := s
		if err := checkStep(&c); err != nil {
			t.Errorf("%s: %v", s.Name, err)
		}
		if !s.BuiltIn || !isBuiltin(s.ID) || seen[s.ID] {
			t.Errorf("%s: %+v", s.Name, s.ID)
		}
		seen[s.ID] = true
	}
	own := Step{Name: "builtin:setup-update", Kind: "typed", Apply: "true"}
	if checkStep(&own) == nil {
		t.Error("a step took a built-in's name")
	}
}

// TestInstallPackages asks apt for what was ticked and typed, leaves the
// guest agent out of containers, leaves a Docker that is there alone, and
// refuses what is not a package name before it runs anything.
func TestInstallPackages(t *testing.T) {
	run := func(t *testing.T, role string, fakes map[string]string, values ...Variable) (string, string, error) {
		dir := t.TempDir()
		all := map[string]string{"apt-get": `echo "$@" >> apt.log`, "dpkg-query": `grep -qw -- "$3" apt.log 2>/dev/null && printf 'install ok installed'`, "systemctl": "exit 0", "curl": "exit 0"}
		for k, v := range fakes {
			all[k] = v
		}
		tools(t, dir, all)
		if err := os.WriteFile(filepath.Join(dir, "s.sh"), []byte(builtinScript(t, builtinPrefix+"install-packages", role, false, values...)), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := runShell(t, dir, "bin", "sh ./s.sh")
		log, _ := os.ReadFile(filepath.Join(dir, "apt.log"))
		return out, string(log), err
	}
	ticked := []Variable{{Name: "docker", Value: "yes"}, {Name: "guestAgent", Value: "yes"}, {Name: "essentials", Value: "sudo git"}, {Name: "more", Value: "ncdu, zsh"}}
	docker := map[string]string{"docker": "exit 0"}

	out, log, err := run(t, "qemu", docker, ticked...)
	if err != nil || !strings.Contains(log, "install --no-remove sudo git ncdu zsh qemu-guest-agent") {
		t.Fatalf("%v\n%s\n%s", err, out, log)
	}
	if strings.Contains(log, "docker-ce") {
		t.Fatalf("replaced a Docker that was there:\n%s", log)
	}
	if out, log, err = run(t, "lxc", docker, ticked...); err != nil || strings.Contains(log, "qemu-guest-agent") {
		t.Fatalf("container: %v\n%s\n%s", err, out, log)
	}
	if out, log, err = run(t, "qemu", nil); err != nil || log != "" {
		t.Fatalf("nothing ticked: %v\n%s\n%s", err, out, log)
	}
	for _, bad := range []string{"$(id)", "-o", "a;b", "*"} {
		if out, log, err = run(t, "qemu", nil, Variable{Name: "more", Value: "ncdu " + bad}); err == nil || log != "" || !strings.Contains(out, "not a Debian package name") {
			t.Fatalf("%q: %v\n%s\n%s", bad, err, out, log)
		}
	}
}

// TestSetupUpdateRestarts: only a guest being created is restarted, after
// the final report, and never when the option is off.
func TestSetupUpdateRestarts(t *testing.T) {
	id := builtinPrefix + "setup-update"
	script := builtinScript(t, id, "qemu", false)
	if strings.Contains(script, "WMI_ADOPT=1") || !strings.Contains(script, "elif [ 'yes' != yes ]") {
		t.Fatalf("a new guest:\n%s", script)
	}
	if last, end := strings.Index(script, "wmi_report 0 finished"), strings.Index(script, "shutdown -r +1"); last < 0 || end < last {
		t.Fatalf("restart at %d, last report at %d", end, last)
	}
	if !strings.Contains(builtinScript(t, id, "qemu", true), "\nWMI_ADOPT=1\n") {
		t.Fatal("an existing guest may be restarted")
	}
	if !strings.Contains(builtinScript(t, id, "qemu", false, Variable{Name: "restart", Value: "no"}), "elif [ 'no' != yes ]") {
		t.Fatal("the restart option is ignored")
	}
	if strings.Contains(builtinScript(t, builtinPrefix+"install-packages", "qemu", false), "shutdown") {
		t.Fatal("a step without updates restarts the guest")
	}
}
