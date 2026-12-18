package iac

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/platform"
)

// TestBuiltinStateOverrides: with built-in state, an override file that
// sets a backend or cloud block is refused (it could send the state
// elsewhere); other override files, and backends in ordinary files (which
// Core's override replaces), are kept.
func TestBuiltinStateOverrides(t *testing.T) {
	builtin := lim
	builtin.BuiltinState = true
	cases := []struct {
		name, body string
		refused    bool
	}{
		{"backend_override.tf", "terraform {\n  backend \"s3\" {\n    bucket = \"x\"\n  }\n}\n", true},
		{"override.tf", "terraform {\n  cloud {\n    organization = \"example\"\n  }\n}\n", true},
		{"net_override.tf.json", `{"terraform":{"backend":{"http":{"address":"https://state.example.com"}}}}`, true},
		{"vars_override.tf", "variable \"region\" {\n  default = \"eu\"\n}\n", false},
		{"main.tf", "terraform {\n  backend \"s3\" {\n    bucket = \"x\"\n  }\n}\n", false},
	}
	for _, c := range cases {
		_, err := prepareSource(archive(t, file(".terraform.lock.hcl", "# lock"), file(c.name, c.body)), &bytes.Buffer{}, ".", builtin)
		if (err != nil) != c.refused {
			t.Errorf("%s: refused=%v (%v), want %v", c.name, err != nil, err, c.refused)
		}
		if _, err := prepareSource(archive(t, file(".terraform.lock.hcl", "# lock"), file(c.name, c.body)), &bytes.Buffer{}, ".", lim); err != nil {
			t.Errorf("%s refused without built-in state: %v", c.name, err)
		}
	}
	// Core's folders for state and the plan file never come from the
	// repository.
	for _, name := range []string{".wmi-state/terraform.tfstate", ".wmi-in/plan.bin"} {
		if !dropped(name) {
			t.Errorf("%s is copied from the repository", name)
		}
	}
}

// TestApplyScript: the script applies exactly the saved plan file in apply
// mode, and reports a failed apply apart from failures before it.
func TestApplyScript(t *testing.T) {
	for _, want := range []string{`"${WMI_MODE:-plan}" = "apply"`, `apply -input=false -no-color -lock-timeout=120s /work/.wmi-in/plan.bin`, "exit 14", "output -json"} {
		if !strings.Contains(runScript, want) {
			t.Errorf("the script lacks %q", want)
		}
	}
	if strings.Contains(runScript, "-auto-approve") || strings.Contains(runScript, "workspace new") {
		t.Error("the script may apply without a plan file or create a workspace")
	}
	files, err := runFiles(map[string]string{"WMI_MODE": "apply"}, extraFile{Name: "work/.wmi-in/plan.bin", Mode: 0o400, Body: []byte("PLANFILE:x")})
	if err != nil || !bytes.Contains(files, []byte("PLANFILE:x")) {
		t.Fatalf("the plan file is not copied in: %v", err)
	}
}

// TestStateHead: only version 4 state files with a serial are kept.
func TestStateHead(t *testing.T) {
	if s, l, err := stateHead([]byte(`{"version":4,"serial":3,"lineage":"abc"}`)); err != nil || s != 3 || l != "abc" {
		t.Fatalf("%d %q %v", s, l, err)
	}
	for _, bad := range []string{`{"version":3,"serial":1}`, `{"serial":1}`, `not json`, `{"version":4}`, `{"version":4,"serial":-1}`} {
		if _, _, err := stateHead([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if _, _, err := stateHead(make([]byte, maxStateFile+1)); err == nil {
		t.Error("an oversized state was accepted")
	}
}

// TestOutputValues: sensitive outputs are kept without their value.
func TestOutputValues(t *testing.T) {
	values := readOutputValues([]byte(`{"endpoint":{"sensitive":false,"value":"db.example.com"},"pw":{"sensitive":true,"value":"` + testSecret + `"},"bad name":{"value":1}}`))
	b, _ := json.Marshal(values)
	if strings.Contains(string(b), testSecret) || !strings.Contains(string(b), "db.example.com") || len(values) != 2 {
		t.Fatalf("%s", b)
	}
}

// TestApplicable: only trusted plans with changes and a kept plan file are
// applied, and destroys need the environment's name.
func TestApplicable(t *testing.T) {
	e := Environment{Name: "production"}
	ok := Run{Kind: "plan", State: "planned", PlanFile: true}
	if err := applicable(ok, e, ""); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Run{
		"apply":      {Kind: "apply", State: "planned", PlanFile: true},
		"no changes": {Kind: "plan", State: "no_changes", PlanFile: true},
		"untrusted":  {Kind: "plan", State: "planned", PlanFile: true, Untrusted: true},
		"expired":    {Kind: "plan", State: "planned"},
	} {
		if applicable(r, e, "") == nil {
			t.Errorf("%s was applicable", name)
		}
	}
	destroys := ok
	destroys.Summary.Destroy = 2
	if applicable(destroys, e, "") == nil || applicable(destroys, e, "Production") == nil {
		t.Error("a destroy was applicable without the exact name")
	}
	if err := applicable(destroys, e, "production"); err != nil {
		t.Errorf("a confirmed destroy: %v", err)
	}
}

// TestFingerprint: any value, the image, the backend or the folder changes
// the fingerprint; the fingerprint does not hold the values.
func TestFingerprint(t *testing.T) {
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m := &Module{Vault: vault}
	l := loaded{Image: "img@sha256:" + strings.Repeat("a", 64), Project: Project{Path: "."}, Environment: Environment{Backend: "builtin"}}
	base := m.fingerprint(map[string]string{"TF_VAR_x": testSecret}, l)
	if strings.Contains(base, testSecret) || base != m.fingerprint(map[string]string{"TF_VAR_x": testSecret}, l) {
		t.Fatal("the fingerprint is not stable, or holds the value")
	}
	other := l
	other.Image = "img@sha256:" + strings.Repeat("b", 64)
	moved := l
	moved.Project.Path = "infra"
	for name, got := range map[string]string{
		"value":  m.fingerprint(map[string]string{"TF_VAR_x": testSecret + "1"}, l),
		"added":  m.fingerprint(map[string]string{"TF_VAR_x": testSecret, "TF_VAR_y": ""}, l),
		"image":  m.fingerprint(map[string]string{"TF_VAR_x": testSecret}, other),
		"folder": m.fingerprint(map[string]string{"TF_VAR_x": testSecret}, moved),
		"split":  m.fingerprint(map[string]string{"TF_VAR_x=" + testSecret: ""}, l),
	} {
		if got == base {
			t.Errorf("a changed %s keeps the fingerprint", name)
		}
	}
}

// TestRequestComment: a merge request comment holds counts, never values.
func TestRequestComment(t *testing.T) {
	l := loaded{Project: Project{Name: "network"}, Environment: Environment{Name: "staging"}}
	r := Run{State: "planned", Commit: strings.Repeat("c", 40), Untrusted: true, Summary: Summary{Add: 1, Destroy: 2}}
	got := requestComment(l, r)
	if !strings.Contains(got, "1 to add") || !strings.Contains(got, "2 to destroy") || !strings.Contains(got, strings.Repeat("c", 12)) || strings.Contains(got, strings.Repeat("c", 13)) || !strings.Contains(got, "without Credentials") {
		t.Fatalf("%q", got)
	}
}

// TestRunContainerApply: an apply reads back its state and outputs; one
// that failed partway still reads its state; one that never exits is seen
// as started and not exited (outcome unknown); a failure before the
// container starts is neither.
func TestRunContainerApply(t *testing.T) {
	engine := iactest.New()
	defer engine.Close()
	engine.Tool = iactest.FakeProvider
	s := spec(t, map[string]string{"WMI_MODE": "apply"})
	s.Files, _ = runFiles(map[string]string{"WMI_MODE": "apply"}, extraFile{Name: "work/.wmi-in/plan.bin", Mode: 0o400, Body: []byte("PLANFILE:x")},
		extraFile{Name: "work/wmi_backend_override.tf", Mode: 0o444, Body: []byte(backendOverride)},
		extraFile{Name: "work/.wmi-state/terraform.tfstate", Mode: 0o600, Body: []byte(`{"version":4,"serial":4,"lineage":"l1"}`)})
	s.Apply, s.ReadBack = true, []string{"/work/.wmi-out/outputs.json", "/work/.wmi-state/terraform.tfstate"}
	res, err := runContainer(context.Background(), engine.Client(), nil, s, nil, nil, &bytes.Buffer{})
	if err != nil || !res.Started || !res.Exited {
		t.Fatalf("apply: %v %+v", err, res)
	}
	if serial, lineage, err := stateHead(res.Files["/work/.wmi-state/terraform.tfstate"]); err != nil || serial != 5 || lineage != "l1" {
		t.Fatalf("state %d %q %v", serial, lineage, err)
	}
	if len(readOutputValues(res.Files["/work/.wmi-out/outputs.json"])) != 2 {
		t.Fatal("outputs were not read back")
	}

	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Exit: 14, Files: map[string][]byte{"/work/.wmi-state/terraform.tfstate": []byte(`{"version":4,"serial":6,"lineage":"l1"}`)}}
	}
	res, err = runContainer(context.Background(), engine.Client(), nil, spec(t, nil).withApply(), nil, nil, &bytes.Buffer{})
	if err == nil || !res.Exited || res.ExitCode != 14 || res.Files["/work/.wmi-state/terraform.tfstate"] == nil {
		t.Fatalf("partway: %v %+v", err, res)
	}

	engine.Tool = func(map[string][]byte) iactest.Outcome { return iactest.Outcome{Logs: "applying\n", Hang: true} }
	hang := spec(t, nil).withApply()
	hang.Timeout = 300 * time.Millisecond
	res, err = runContainer(context.Background(), engine.Client(), nil, hang, nil, nil, &bytes.Buffer{})
	if err == nil || !res.Started || res.Exited {
		t.Fatalf("interrupted: %v %+v", err, res)
	}

	missing := spec(t, nil).withApply()
	missing.Network = "no-such-network"
	res, err = runContainer(context.Background(), engine.Client(), nil, missing, nil, nil, &bytes.Buffer{})
	if err == nil || res.Started {
		t.Fatalf("before start: %v %+v", err, res)
	}
}

func (s containerSpec) withApply() containerSpec {
	s.Apply, s.ReadBack = true, []string{"/work/.wmi-out/outputs.json", "/work/.wmi-state/terraform.tfstate"}
	return s
}
