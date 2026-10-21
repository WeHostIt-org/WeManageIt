package actions

import (
	"encoding/json"
	"errors"
	"testing"

	"wemanageit/internal/sandbox"
)

// TestChooseIsolation covers audit H3: a run by someone who is not an
// instance administrator never runs unsandboxed, even on an instance that
// never configured isolation.
func TestChooseIsolation(t *testing.T) {
	deno, _ := RuntimeByID("deno")
	python, _ := RuntimeByID("python")
	process := sandbox.Profile{Mode: "process", Network: "none"}
	container := sandbox.Profile{Mode: "container", Network: "none"}

	// Never configured: administrators run unsandboxed, delegated runs are
	// refused with how to fix it.
	if p, err := chooseIsolation(Isolation{}, Settings{}, deno, false); err != nil || p.Active() {
		t.Fatalf("admin, unconfigured: %+v %v", p, err)
	}
	for _, rt := range []Runtime{deno, python} {
		_, err := chooseIsolation(Isolation{}, Settings{}, rt, true)
		if !errors.Is(err, errDelegatedIsolation) {
			t.Fatalf("delegated %s, unconfigured: %v", rt.ID, err)
		}
	}
	// Required not set does not let a delegated run go unsandboxed.
	if _, err := chooseIsolation(Isolation{Required: false, AllowRun: true}, Settings{}, deno, true); !errors.Is(err, errDelegatedIsolation) {
		t.Fatalf("delegated, not required: %v", err)
	}
	// The Action's own sandbox, or the default, serves delegated runs.
	if p, err := chooseIsolation(Isolation{}, Settings{Sandbox: &process}, deno, true); err != nil || p.Mode != "process" {
		t.Fatalf("delegated, own sandbox: %+v %v", p, err)
	}
	if p, err := chooseIsolation(Isolation{Default: container}, Settings{}, python, true); err != nil || p.Mode != "container" {
		t.Fatalf("delegated, default: %+v %v", p, err)
	}
	// Run access: administrators' unsandboxed runs keep it by default,
	// including settings saved before allowRun existed; delegated and
	// sandboxed runs never have it.
	old := Isolation{AllowRun: true}
	if err := json.Unmarshal([]byte(`{"required":false,"default":{}}`), &old); err != nil || !old.AllowRun {
		t.Fatalf("settings without allowRun: %+v %v", old, err)
	}
	off := Isolation{AllowRun: true}
	if err := json.Unmarshal([]byte(`{"allowRun":false}`), &off); err != nil || off.AllowRun {
		t.Fatalf("allowRun off: %+v %v", off, err)
	}
	if !runAccess(old, sandbox.Profile{}, false) || runAccess(off, sandbox.Profile{}, false) ||
		runAccess(old, sandbox.Profile{}, true) || runAccess(old, process, false) {
		t.Fatal("run access")
	}
	// Required still applies to administrators.
	if _, err := chooseIsolation(Isolation{Required: true}, Settings{}, deno, false); err == nil || errors.Is(err, errDelegatedIsolation) {
		t.Fatalf("admin, required: %v", err)
	}
}
