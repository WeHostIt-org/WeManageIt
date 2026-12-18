package iac

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
)

const testSecret = "s3cr3t-Pa55w0rd-example"

func spec(t *testing.T, env map[string]string) containerSpec {
	t.Helper()
	var src bytes.Buffer
	if _, err := prepareSource(archive(t, file(".terraform.lock.hcl", "# lock"), file("main.tf", "")), &src, ".", lim); err != nil {
		t.Fatal(err)
	}
	files, err := runFiles(env)
	if err != nil {
		t.Fatal(err)
	}
	return containerSpec{RunID: "7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6e", Image: "ghcr.io/opentofu/opentofu:1.9.0@sha256:" + strings.Repeat("a", 64),
		Network: "none", CPUs: 1, MemoryMB: 1024, DiskMB: 2048, Pids: 512, Timeout: time.Minute, Source: &src, Files: files}
}

// TestContainerHardening: the container never gets the host, a socket, a
// device, a capability, privileges or a secret in its configuration.
func TestContainerHardening(t *testing.T) {
	s := spec(t, map[string]string{"TF_VAR_db_password": testSecret})
	raw, _ := json.Marshal(containerConfig(s))
	cfg := string(raw)
	for _, want := range []string{`"CapDrop":["ALL"]`, `"Privileged":false`, `"no-new-privileges"`, `"NetworkMode":"none"`, `"NetworkDisabled":true`, `"Binds":[]`, `"Mounts":[]`, `"Devices":[]`, `"User":"65534:65534"`, `"PidsLimit":512`, `"Memory":1073741824`, `"IpcMode":"private"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("configuration lacks %s", want)
		}
	}
	for _, bad := range []string{testSecret, "docker.sock", "/var/run", `"PidMode"`, `"UsernsMode":"host"`, `"CapAdd":["`} {
		if strings.Contains(cfg, bad) {
			t.Errorf("configuration holds %s", bad)
		}
	}
	if strings.Contains(cfg, "StorageOpt") {
		t.Error("disk quota set without the environment asking")
	}
	s.DiskQuota = true
	raw, _ = json.Marshal(containerConfig(s))
	if !strings.Contains(string(raw), `"StorageOpt":{"size":"2048M"}`) {
		t.Error("disk quota missing")
	}
}

// TestRunContainer runs a plan against the fake engine and provider: the
// source and Core's files arrive owned by the run's user, the secret
// travels only in the environment file, and the container is removed.
func TestRunContainer(t *testing.T) {
	engine := iactest.New()
	defer engine.Close()
	s := spec(t, map[string]string{"TF_VAR_db_password": testSecret, "WMI_PATH": "."})
	var created, removed string
	var out bytes.Buffer
	var diff Diff
	s.Step = "plan"
	res, err := runContainer(context.Background(), engine.Client(), nil, s, func(id string) { created = id }, func(id string) { removed = id }, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if created == "" || removed != created || engine.Running() != 0 {
		t.Fatalf("created %q removed %q running %d", created, removed, engine.Running())
	}
	c := engine.Containers()[0]
	if strings.Contains(string(c.Raw), testSecret) {
		t.Fatal("the secret is in the container's configuration")
	}
	if iactest.Env(c.Copied)["TF_VAR_db_password"] != testSecret {
		t.Fatal("the secret did not reach the run")
	}
	for name, uid := range c.Owners {
		if uid != RunUID {
			t.Errorf("%s owned by %d", name, uid)
		}
	}
	if string(res.Plan) != "PLANFILE:"+testSecret || res.Cost != nil {
		t.Fatalf("plan %q cost %+v", res.Plan, res.Cost)
	}

	// The JSON and the estimate come from a fresh container that is given
	// the sealed plan file: what the plan's container left beside it (a
	// decoy plan.json and cost.json here) is never read.
	show := spec(t, nil)
	show.Files, err = runFiles(map[string]string{"TF_VAR_db_password": testSecret, "WMI_PATH": ".", "WMI_MODE": "show", "WMI_COST": "1"},
		extraFile{Name: "work/.wmi-in/plan.bin", Mode: 0o400, Body: res.Plan})
	if err != nil {
		t.Fatal(err)
	}
	show.Step, show.Cost = "show", true
	show.ReadPlan = func(r io.Reader) error {
		var err error
		diff, err = parsePlanStream(r, []string{testSecret})
		return err
	}
	shown, err := runContainer(context.Background(), engine.Client(), nil, show, nil, nil, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if shown.Plan != nil || shown.Cost == nil || shown.Cost.Diff != "42.50" {
		t.Fatalf("show: plan %q cost %+v", shown.Plan, shown.Cost)
	}
	if names := engine.Containers(); len(names) != 2 || !strings.HasSuffix(names[1].Name, "-show") {
		t.Fatalf("containers %d", len(names))
	}
	b, _ := json.Marshal(diff)
	if strings.Contains(string(b), testSecret) {
		t.Fatalf("the diff shows the secret: %s", b)
	}
	if diff.Summary.Add < 1 || diff.Summary.Destroy != 1 || len(diff.Changes) != 2 {
		t.Fatalf("counts %+v", diff.Summary)
	}
}

// TestRunContainerLimits: a run past its time limit is killed and
// removed, a failing step names itself, and a plan file that is a link is
// refused.
func TestRunContainerLimits(t *testing.T) {
	engine := iactest.New()
	defer engine.Close()
	engine.Tool = func(map[string][]byte) iactest.Outcome { return iactest.Outcome{Logs: "working\n", Hang: true} }
	s := spec(t, nil)
	s.Timeout = 300 * time.Millisecond
	_, err := runContainer(context.Background(), engine.Client(), nil, s, nil, nil, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "time limit") {
		t.Fatalf("err %v", err)
	}
	if c := engine.Containers()[0]; !c.Killed || !c.Removed {
		t.Fatalf("killed %v removed %v", c.Killed, c.Removed)
	}

	engine.Tool = func(map[string][]byte) iactest.Outcome { return iactest.Outcome{Exit: 10} }
	if _, err = runContainer(context.Background(), engine.Client(), nil, spec(t, nil), nil, nil, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "init") {
		t.Fatalf("err %v", err)
	}

	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Links: map[string]string{"/work/.wmi-out/plan.bin": "/etc/shadow"}}
	}
	if _, err = runContainer(context.Background(), engine.Client(), nil, spec(t, nil), nil, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("a linked plan file was read")
	}

	s = spec(t, nil)
	s.Network = "host"
	if _, err = runContainer(context.Background(), engine.Client(), nil, s, nil, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("the host network was used")
	}
	if engine.Running() != 0 {
		t.Fatalf("%d containers left behind", engine.Running())
	}
}

// TestParsePlanMasks: sensitive and secret values never reach the diff,
// and variables, configuration and prior state are dropped.
func TestParsePlanMasks(t *testing.T) {
	out := iactest.FakeProvider(map[string][]byte{"wmi/env": []byte("TF_VAR_db_password='" + testSecret + "'\nTF_VAR_region='eu-west-1'\nWMI_MODE='show'\n"),
		"work/.wmi-in/plan.bin": []byte("PLANFILE:" + testSecret)})
	diff, err := parsePlan(out.Files["/work/.wmi-out/plan.json"], []string{testSecret})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(diff)
	s := string(b)
	if strings.Contains(s, testSecret) || strings.Contains(s, "provider_config") || strings.Contains(s, "db_password\":{\"value") {
		t.Fatalf("diff %s", s)
	}
	for _, want := range []string{"(sensitive value)", "(known after apply)", "eu-west-1"} {
		if !strings.Contains(s, want) {
			t.Errorf("diff lacks %s: %s", want, s)
		}
	}
	if _, err := parsePlan([]byte("not json"), nil); err == nil {
		t.Error("bad JSON accepted")
	}
}
