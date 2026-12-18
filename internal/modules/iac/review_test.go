package iac

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/platform"
)

// TestFingerprintCoversWhereItRuns: the fingerprint an apply is checked
// against covers the runner, network, proxy, limits, Credential and the
// project's repository and branch, so changing any of them after the plan
// stops the apply.
func TestFingerprintCoversWhereItRuns(t *testing.T) {
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	m := &Module{Vault: vault}
	base := loaded{Image: "img@sha256:" + strings.Repeat("a", 64),
		Project: Project{Path: ".", RepositoryID: "repo-1", Branch: "main"},
		Environment: Environment{Backend: "builtin", RunnerKind: "server", RunnerID: "runner-1", Network: "none", CPUs: 1, MemoryMB: 1024,
			DiskMB: 2048, Pids: 512, TimeoutMinutes: 30, CredentialID: "cred-1"}}
	env := map[string]string{"TF_VAR_x": "1"}
	want := m.fingerprint(env, base)
	for name, change := range map[string]func(*loaded){
		"runner kind": func(l *loaded) { l.Environment.RunnerKind = "builder" },
		"runner":      func(l *loaded) { l.Environment.RunnerID = "runner-2" },
		"network":     func(l *loaded) { l.Environment.Network = "egress" },
		"proxy":       func(l *loaded) { l.Environment.ProxyURL = "http://proxy.example.com:3128" },
		"cpus":        func(l *loaded) { l.Environment.CPUs = 2 },
		"memory":      func(l *loaded) { l.Environment.MemoryMB = 2048 },
		"disk":        func(l *loaded) { l.Environment.DiskMB = 4096 },
		"pids":        func(l *loaded) { l.Environment.Pids = 1024 },
		"timeout":     func(l *loaded) { l.Environment.TimeoutMinutes = 60 },
		"disk quota":  func(l *loaded) { l.Environment.DiskQuota = true },
		"credential":  func(l *loaded) { l.Environment.CredentialID = "cred-2" },
		"workspace":   func(l *loaded) { l.Environment.WorkspaceName = "blue" },
		"backend":     func(l *loaded) { l.Environment.Backend = "repository" },
		"repository":  func(l *loaded) { l.Project.RepositoryID = "repo-2" },
		"branch":      func(l *loaded) { l.Project.Branch = "release" },
		"folder":      func(l *loaded) { l.Project.Path = "infra" },
	} {
		l := base
		change(&l)
		if m.fingerprint(env, l) == want {
			t.Errorf("a changed %s keeps the fingerprint", name)
		}
	}
}

// TestCheckNext: a state follows the newest version only in its lineage
// (an empty lineage too, once there is a version), never with an older
// serial, and with the same serial only when the content is the same,
// which stores nothing; replace never allows the same serial with other
// content.
func TestCheckNext(t *testing.T) {
	latestBody := []byte(`{"version":4,"serial":5,"lineage":"l1"}`)
	latest := StateVersion{Serial: 5, Lineage: "l1"}
	empty := StateVersion{Serial: 1, Lineage: ""}
	for _, c := range []struct {
		name    string
		latest  StateVersion
		body    string
		replace bool
		same    bool
		err     error
	}{
		{"next", latest, `{"version":4,"serial":6,"lineage":"l1"}`, false, false, nil},
		{"same content", latest, string(latestBody), false, true, nil},
		{"same serial, other content", latest, `{"version":4,"serial":5,"lineage":"l1","resources":[1]}`, false, false, errStateSame},
		{"same serial, other content, replace", latest, `{"version":4,"serial":5,"lineage":"l1","resources":[1]}`, true, false, errStateSame},
		{"older", latest, `{"version":4,"serial":4,"lineage":"l1"}`, false, false, errStateSerial},
		{"older, replace", latest, `{"version":4,"serial":4,"lineage":"l1"}`, true, false, nil},
		{"other lineage", latest, `{"version":4,"serial":6,"lineage":"l2"}`, false, false, errStateLineage},
		{"no lineage after one", latest, `{"version":4,"serial":6}`, false, false, errStateLineage},
		{"after an empty lineage", empty, `{"version":4,"serial":2,"lineage":"l9"}`, false, false, errStateLineage},
	} {
		lb := latestBody
		if c.latest.Lineage == "" {
			lb = []byte(`{"version":4,"serial":1}`)
		}
		same, err := checkNext(c.latest, lb, true, []byte(c.body), c.replace)
		if same != c.same || !errors.Is(err, c.err) {
			t.Errorf("%s: same %v, %v", c.name, same, err)
		}
	}
	if same, err := checkNext(StateVersion{}, nil, false, []byte(`{"version":4,"serial":0}`), false); same || err != nil {
		t.Errorf("first write: %v %v", same, err)
	}
}

// TestStricterPolicy: the approval rule an apply was asked under governs
// it, unless today's is stricter.
func TestStricterPolicy(t *testing.T) {
	asked := approvalPolicy{needed: 2, safe: false, groups: []string{"ops", "net"}}
	got, err := stricter(asked, approvalPolicy{needed: 1, safe: true, groups: []string{}})
	if err != nil || got.needed != 2 || got.safe || len(got.groups) != 2 {
		t.Fatalf("weakened later: %+v %v", got, err)
	}
	got, err = stricter(approvalPolicy{needed: 1, safe: true}, approvalPolicy{needed: 2, safe: true, groups: []string{"ops"}})
	if err != nil || got.needed != 2 || !got.safe || len(got.groups) != 1 {
		t.Fatalf("stricter later: %+v %v", got, err)
	}
	if got, err = stricter(asked, approvalPolicy{needed: 2, groups: []string{"net", "dba"}}); err != nil || len(got.groups) != 1 || got.groups[0] != "net" {
		t.Fatalf("groups narrow: %+v %v", got, err)
	}
	if _, err = stricter(asked, approvalPolicy{needed: 2, groups: []string{"dba"}}); err == nil {
		t.Fatal("groups with none in common were accepted")
	}
}

// TestSafeTargetChanged: where and how a Safe environment applies is
// watched; its limits are not.
func TestSafeTargetChanged(t *testing.T) {
	before := Environment{Name: "staging", RunnerKind: "server", RunnerID: "r1", Network: "none", Backend: "builtin", CredentialID: "c1", MemoryMB: 1024}
	in := EnvironmentInput{Name: "staging", RunnerKind: "server", RunnerID: "r1", Network: "none", Backend: "builtin", CredentialID: "c1", MemoryMB: 2048}
	if safeTargetChanged(before, in) {
		t.Fatal("a limit change counts as a target change")
	}
	for name, change := range map[string]func(*EnvironmentInput){
		"name":       func(i *EnvironmentInput) { i.Name = "production" },
		"credential": func(i *EnvironmentInput) { i.CredentialID = "c2" },
		"runner":     func(i *EnvironmentInput) { i.RunnerID = "r2" },
		"network":    func(i *EnvironmentInput) { i.Network = "egress" },
		"proxy":      func(i *EnvironmentInput) { i.ProxyURL = "http://proxy.example.com" },
		"backend":    func(i *EnvironmentInput) { i.Backend = "repository" },
		"workspace":  func(i *EnvironmentInput) { i.WorkspaceName = "blue" },
	} {
		c := in
		change(&c)
		if !safeTargetChanged(before, c) {
			t.Errorf("a changed %s keeps Safe", name)
		}
	}
}

// TestHolderName: a lock's holder is told by name, an apply's never with
// its run or lock ID.
func TestHolderName(t *testing.T) {
	if got := holderName("run:0f5c-1:abc"); strings.Contains(got, "0f5c") || strings.Contains(got, "run:") {
		t.Fatalf("%q", got)
	}
	if holderName("token:ci") != "token:ci" {
		t.Fatal("a client's holder name changed")
	}
}

// TestInterruptedApplyReadsBack: an apply stopped at its time limit, or
// by a cancelled context, still has its state read back from the stopped
// container; a missing file is told apart; a file over the limit fails
// loudly instead of being cut.
func TestInterruptedApplyReadsBack(t *testing.T) {
	engine := iactest.New()
	defer engine.Close()
	state := []byte(`{"version":4,"serial":7,"lineage":"l1"}`)
	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Logs: "applying\n", Hang: true, Files: map[string][]byte{"/work/.wmi-state/terraform.tfstate": state}}
	}
	hang := spec(t, nil).withApply()
	hang.Timeout = 300 * time.Millisecond
	res, err := runContainer(context.Background(), engine.Client(), nil, hang, nil, nil, &bytes.Buffer{})
	if err == nil || !res.Started || res.Exited || string(res.Files["/work/.wmi-state/terraform.tfstate"]) != string(state) {
		t.Fatalf("time limit: %v %+v", err, res)
	}
	if !errors.Is(res.ReadErrors["/work/.wmi-out/outputs.json"], errNoFile) {
		t.Fatalf("a missing file: %v", res.ReadErrors)
	}
	ctx, cancel := context.WithCancel(context.Background())
	hang.Timeout = time.Minute
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	res, err = runContainer(ctx, engine.Client(), nil, hang, nil, nil, &bytes.Buffer{})
	if err == nil || string(res.Files["/work/.wmi-state/terraform.tfstate"]) != string(state) {
		t.Fatalf("cancelled: %v %+v", err, res)
	}
	big := bytes.Repeat([]byte("x"), maxStateFile+1)
	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Files: map[string][]byte{"/work/.wmi-state/terraform.tfstate": big}}
	}
	res, _ = runContainer(context.Background(), engine.Client(), nil, spec(t, nil).withApply(), nil, nil, &bytes.Buffer{})
	if _, kept := res.Files["/work/.wmi-state/terraform.tfstate"]; kept || res.ReadErrors["/work/.wmi-state/terraform.tfstate"] == nil ||
		!strings.Contains(res.ReadErrors["/work/.wmi-state/terraform.tfstate"].Error(), "larger") {
		t.Fatalf("over the limit: %v", res.ReadErrors)
	}
}
