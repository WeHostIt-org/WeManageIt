package actions

import (
	"strings"
	"testing"

	"wemanageit/internal/sandbox"
)

func mustRuntime(t *testing.T, id string) Runtime {
	t.Helper()
	rt, ok := RuntimeByID(id)
	if !ok {
		t.Fatalf("no runtime %s", id)
	}
	return rt
}

// Settings saved before placements existed keep their behaviour.
func TestPlacementMigration(t *testing.T) {
	python, deno, sql, ssh := mustRuntime(t, "python"), mustRuntime(t, "deno"), mustRuntime(t, "sql"), mustRuntime(t, "ssh")
	for _, c := range []struct {
		name string
		rt   Runtime
		s    Settings
		want string
	}{
		{"server", python, Settings{EnvironmentID: "e1"}, PlacementContainer},
		{"server and tag", python, Settings{EnvironmentID: "e1", Tag: "gpu"}, PlacementContainer},
		{"worker tag", python, Settings{Tag: "gpu"}, PlacementCore},
		{"nothing", python, Settings{}, PlacementCore},
		{"explicit core with a stale server", python, Settings{Placement: PlacementCore, EnvironmentID: "e1"}, PlacementCore},
		{"explicit container", python, Settings{Placement: PlacementContainer}, PlacementContainer},
		{"host", python, Settings{Placement: PlacementHost}, PlacementHost},
		{"unknown falls back", python, Settings{Placement: "moon", EnvironmentID: "e1"}, PlacementContainer},
		{"deno", deno, Settings{EnvironmentID: "e1", Placement: PlacementContainer}, PlacementCore},
		{"sql", sql, Settings{}, PlacementCore},
		{"ssh", ssh, Settings{}, PlacementCore},
	} {
		if got := c.s.Where(c.rt); got != c.want {
			t.Errorf("%s: Where = %q, want %q", c.name, got, c.want)
		}
	}
	ids := containerRuntimeIDs()
	for _, id := range []string{"python", "bash", "sh", "perl", "lua", "container", "browser"} {
		if !strings.Contains(" "+strings.Join(ids, " ")+" ", " "+id+" ") {
			t.Errorf("migration leaves out %s", id)
		}
	}
	for _, id := range []string{"deno", "sql", "ssh"} {
		if strings.Contains(" "+strings.Join(ids, " ")+" ", " "+id+" ") {
			t.Errorf("migration includes %s", id)
		}
	}
}

// A run goes to the runner tag, the Action's own tag, the default Docker
// server, or fails saying what to set up.
func TestChooseRoute(t *testing.T) {
	python, browser, any, deno := mustRuntime(t, "python"), mustRuntime(t, "browser"), mustRuntime(t, "container"), mustRuntime(t, "deno")
	core := Settings{Placement: PlacementCore}
	for _, c := range []struct {
		name     string
		rt       Runtime
		s        Settings
		runner   bool
		fallback string
		want     Route
		err      string
	}{
		{"runner takes it", python, core, true, "def", Route{Tag: RunnerTag, Runner: true}, ""},
		{"fallback server", python, core, false, "def", Route{EnvironmentID: "def"}, ""},
		{"nothing", python, core, false, "", Route{}, "No runner offers Python"},
		{"own tag wins", python, Settings{Placement: PlacementCore, Tag: "gpu"}, true, "def", Route{Tag: "gpu"}, ""},
		{"browser needs a container", browser, core, true, "def", Route{EnvironmentID: "def"}, ""},
		{"browser without a server", browser, core, true, "", Route{}, "needs a real container"},
		{"any image without a server", any, core, true, "", Route{}, "Default Docker Server for Container Runtimes"},
		{"container sandbox skips the runner", python, Settings{Placement: PlacementCore, Sandbox: &sandbox.Profile{Mode: "container"}}, true, "def", Route{EnvironmentID: "def"}, ""},
		{"container placement", python, Settings{Placement: PlacementContainer, EnvironmentID: "e1"}, true, "def", Route{EnvironmentID: "e1"}, ""},
		{"legacy server", python, Settings{EnvironmentID: "e1"}, true, "def", Route{EnvironmentID: "e1"}, ""},
		{"host runs are not routed", python, Settings{Placement: PlacementHost}, true, "def", Route{}, "not in a container"},
		{"deno keeps its tag", deno, Settings{Tag: "gpu"}, true, "def", Route{Tag: "gpu"}, ""},
	} {
		got, err := chooseRoute(c.rt, c.s, c.runner, c.fallback)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: error %v, want %q", c.name, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}
	// The error says how to fix it.
	_, err := chooseRoute(python, core, false, "")
	for _, want := range []string{"wmi-runner", "Default Docker Server for Container Runtimes", "Container on a Server"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

// The Default Docker Server is no way around Server permissions: only an
// administrator's own run, or an actor with execute on it, may use it.
func TestDefaultServerAccess(t *testing.T) {
	asked := false
	if err := defaultServerAccess(false, func() bool { asked = true; return false }); err != nil || asked {
		t.Fatalf("administrator: %v (asked %v)", err, asked)
	}
	if err := defaultServerAccess(true, func() bool { return true }); err != nil {
		t.Fatalf("permitted actor: %v", err)
	}
	err := defaultServerAccess(true, func() bool { return false })
	if err == nil || !strings.Contains(err.Error(), "no execute access") {
		t.Fatalf("unpermitted actor: %v", err)
	}
	// Without a permission checker nobody delegated gets through.
	m := &Module{}
	if m.Permits != nil {
		t.Fatal("unexpected checker")
	}
	if got := defaultServerAccess(true, func() bool { return m.Permits != nil }); got == nil {
		t.Fatal("no checker let a delegated run through")
	}
}

// Scripts with dependencies are recognised so they skip the runner.
func TestHasDependencies(t *testing.T) {
	if hasDependencies(nil) || hasDependencies(&Manifest{}) {
		t.Fatal("no dependencies reported as some")
	}
	if !hasDependencies(&Manifest{Deps: []Dep{{}}}) {
		t.Fatal("dependencies not seen")
	}
	if !strings.Contains(errDependenciesNeedServer.Error(), "Default Docker Server for Container Runtimes") {
		t.Fatal("error does not say what to set")
	}
}
