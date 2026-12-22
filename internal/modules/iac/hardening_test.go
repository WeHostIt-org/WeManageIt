package iac

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/iac/iactest"
	"wemanageit/internal/sharedvalues"
)

// TestSourceCheckParses covers the review's bypasses of the source check:
// escapes in native syntax and JSON, names that resolve to inside
// addresses, provider sources, configuration files too large to check and
// implied provider mirrors.
func TestSourceCheckParses(t *testing.T) {
	resolve := func(host string) []net.IP {
		if strings.HasSuffix(host, ".nip.io") {
			return []net.IP{net.ParseIP(strings.TrimSuffix(host, ".nip.io"))}
		}
		return []net.IP{net.ParseIP("203.0.113.10")}
	}
	refused := []struct{ file, body string }{
		{"main.tf", "module \"m\" {\n  source = \"\\u002e\\u002e/\\u002e\\u002e/etc\"\n}\n"},
		{"main.tf", "module \"m\" {\n  source = \"git::https:\\u002f\\u002f169.254.169.254/x.git\"\n}\n"},
		{"main.tf", "module \"m\" {\n  source = \"git::https://169.254.169.254.nip.io/x.git\"\n}\n"},
		{"main.tf", "module \"m\" {\n  source = \"git::ssh://git@10.0.0.5/x.git\"\n}\n"},
		{"main.tf", "module \"m\" {\n  source = \"${var.where}/x\"\n}\n"},
		{"main.tf.json", `{"module":{"m":{"source":"../../../etc"}}}`},
		{"main.tf.json", `{"module":[{"m":{"source":"file:///etc"}}]}`},
		{"versions.tf", "terraform {\n  required_providers {\n    evil = { source = \"169.254.169.254/x/y\" }\n  }\n}\n"},
		{"versions.tf.json", `{"terraform":{"required_providers":{"evil":{"source":"localhost/x/y"}}}}`},
		{"broken.tf", "module \"m\" {\n  source = \n"},
	}
	for _, c := range refused {
		if _, err := checkSources(c.file, []byte(c.body), resolve); err == nil {
			t.Errorf("%s was accepted: %q", c.file, c.body)
		}
	}
	accepted := []struct{ file, body string }{
		{"main.tf", "module \"m\" {\n  source = \"./modules/m\"\n}\nmodule \"r\" {\n  source = \"registry.example.com/net/vpc/aws\"\n  version = \"1.0.0\"\n}\n"},
		{"versions.tf", "terraform {\n  required_providers {\n    aws = { source = \"hashicorp/aws\" }\n  }\n}\n"},
		{"main.tf.json", `{"module":{"m":{"source":"./child"}}}`},
	}
	for _, c := range accepted {
		if n, err := checkSources(c.file, []byte(c.body), resolve); err != nil || n == 0 {
			t.Errorf("%s refused (%d): %v", c.file, n, err)
		}
	}

	// A configuration file past the size every file is checked at is
	// refused, not skipped.
	big := "module \"m\" {\n  source = \"git::https://169.254.169.254/x.git\"\n}\n" + strings.Repeat("#", 5<<20) + "\n"
	var out bytes.Buffer
	if _, err := prepareSource(archive(t, file(".terraform.lock.hcl", ""), file("main.tf", big)), &out, ".", limits{MaxBytes: 64 << 20, MaxFile: 16 << 20, MaxFiles: 100}); err == nil {
		t.Error("a configuration file too large to check was copied")
	}
	// Plugin folders, an implied provider mirror, never reach the run.
	out.Reset()
	c, err := prepareSource(archive(t, file(".terraform.lock.hcl", ""), file("main.tf", ""), file("terraform.d/plugins/example.com/x/y/1.0.0/linux_amd64/terraform-provider-y", "binary")), &out, ".", lim)
	if err != nil || len(c.Dropped) != 1 || strings.Contains(out.String(), "terraform-provider-y") {
		t.Fatalf("plugin folder: %v %v", err, c.Dropped)
	}
	// The resolver is consulted through prepareSource too.
	out.Reset()
	l := lim
	l.Resolve = resolve
	if _, err := prepareSource(archive(t, file(".terraform.lock.hcl", ""), file("main.tf", "module \"m\" {\n source = \"git::https://10.1.2.3.nip.io/x.git\"\n}\n")), &out, ".", l); err == nil {
		t.Error("a name for an inside address was accepted")
	}
	if !strings.Contains(cliConfig, "direct {}") {
		t.Error("the CLI configuration leaves implied provider mirrors on")
	}
}

// TestRunScript: the time limit applies inside the container too, and a
// missing workspace is never created.
func TestRunScript(t *testing.T) {
	if strings.Contains(runScript, "-or-create") || !strings.Contains(runScript, "does not exist in the backend") {
		t.Error("the script may create a workspace")
	}
	if !strings.Contains(runScript, `sleep "$WMI_TIMEOUT"`) || !strings.Contains(runScript, "kill -KILL -1") {
		t.Error("the script has no time limit of its own")
	}
	if !strings.Contains(exitError(11).Error(), "never create") {
		t.Error("exit 11 does not say the workspace is missing")
	}
}

// TestMaskForms: secrets are masked escaped, URL-encoded and in base64 at
// any position, in keys, addresses and names, and values marked not
// secret are not masked.
func TestMaskForms(t *testing.T) {
	const s = `pa"ss\word-example-1234`
	forms := maskForms([]string{s, "ab"})
	text := "json " + strings.Trim(mustJSON(s), `"`) + " b64 " + base64.StdEncoding.EncodeToString([]byte("x"+s)) + " url " + base64.URLEncoding.EncodeToString([]byte("yz"+s+"q"))
	masked := maskText(text, forms)
	if strings.Contains(masked, strings.Trim(mustJSON(s), `"`)) {
		t.Errorf("escaped form shown: %s", masked)
	}
	for _, f := range forms {
		if f == "ab" {
			t.Error("a short value was kept for masking")
		}
	}
	plan := `{"resource_changes":[{"address":"x.` + "tok-example-9999" + `","type":"x","name":"tok-example-9999","change":{"actions":["create"],"after":{"tok-example-9999":"v","note":"` +
		base64.StdEncoding.EncodeToString([]byte("tok-example-9999")) + `"}}}],"output_changes":{"tok-example-9999":{"actions":["create"],"after":"x"}},
		"configuration":{"big":[` + strings.Repeat(`{"a":1},`, 1000) + `{"a":1}]}}`
	d, err := parsePlan([]byte(plan), []string{"tok-example-9999"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "tok-example-9999") || strings.Contains(string(b), base64.StdEncoding.EncodeToString([]byte("tok-example-9999"))) {
		t.Fatalf("secret in keys, addresses or names: %s", b)
	}
	plain := notSecret("AWS_REGION, ARM_LOCATION\nbad-name")
	if !plain["AWS_REGION"] || !plain["ARM_LOCATION"] || len(plain) != 2 {
		t.Fatalf("not secret %v", plain)
	}
}

func mustJSON(s string) string { b, _ := json.Marshal(s); return string(b) }

// TestStreamLogsInterleaved: a secret split across frames, with the other
// stream's frames between its parts, is still masked.
func TestStreamLogsInterleaved(t *testing.T) {
	const s = "split-secret-example-4321"
	var raw bytes.Buffer
	for _, f := range []iactest.Frame{{Stream: 1, Data: "token=split-"}, {Stream: 2, Data: "warning\n"}, {Stream: 1, Data: "secret-exa"}, {Stream: 2, Data: "more "}, {Stream: 1, Data: "mple-4321\n"}} {
		h := make([]byte, 8)
		h[0] = f.Stream
		binary.BigEndian.PutUint32(h[4:], uint32(len(f.Data)))
		raw.Write(append(h, f.Data...))
	}
	var out bytes.Buffer
	redact := sharedvalues.NewRedactor(&out, maskForms([]string{s}))
	if err := streamLogs(&raw, redact); err != nil {
		t.Fatal(err)
	}
	var err error
	redact.Finish(&err)
	if strings.Contains(out.String(), s) || !strings.Contains(out.String(), "warning") {
		t.Fatalf("output %q", out.String())
	}
}

// TestWatchDisk: a run past its disk limit is stopped; where use cannot be
// read and there is no quota, an untrusted run is stopped and a trusted
// one warned.
func TestWatchDisk(t *testing.T) {
	old := diskPoll
	diskPoll = 20 * time.Millisecond
	defer func() { diskPoll = old }()
	engine := iactest.New()
	defer engine.Close()
	engine.Tool = func(map[string][]byte) iactest.Outcome {
		return iactest.Outcome{Logs: "writing\n", Hang: true, DiskBytes: 3 << 30}
	}
	s := spec(t, nil)
	if _, err := runContainer(context.Background(), engine.Client(), nil, s, nil, nil, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "disk limit") {
		t.Fatalf("err %v", err)
	}
	engine.NoSize = true
	s = spec(t, nil)
	s.Untrusted = true
	if _, err := runContainer(context.Background(), engine.Client(), nil, s, nil, nil, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "untrusted") {
		t.Fatalf("err %v", err)
	}
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		o := iactest.FakeProvider(files)
		o.Delay = 300 * time.Millisecond
		return o
	}
	var out bytes.Buffer
	if _, err := runContainer(context.Background(), engine.Client(), nil, spec(t, map[string]string{"WMI_PATH": "."}), nil, nil, &out); err != nil || !strings.Contains(out.String(), "did not report") {
		t.Fatalf("err %v %s", err, out.String())
	}
	if engine.Running() != 0 {
		t.Fatalf("%d containers left", engine.Running())
	}
}

// slowWriter notices a write that starts before the last one ended.
type slowWriter struct {
	busy    atomic.Bool
	overlap atomic.Bool
	writes  atomic.Int32
}

func (w *slowWriter) Write(p []byte) (int, error) {
	if !w.busy.CompareAndSwap(false, true) {
		w.overlap.Store(true)
		return len(p), nil
	}
	time.Sleep(100 * time.Millisecond)
	w.writes.Add(1)
	w.busy.Store(false)
	return len(p), nil
}

// TestOutputOneWriteAtATime: the disk warning and the streamed log share
// the masking writer, which is not safe for two writes at once.
func TestOutputOneWriteAtATime(t *testing.T) {
	engine := iactest.New()
	defer engine.Close()
	engine.NoSize = true
	engine.Tool = func(files map[string][]byte) iactest.Outcome {
		o := iactest.FakeProvider(files)
		o.Logs = strings.Repeat("a line\n", 5)
		return o
	}
	var out slowWriter
	if _, err := runContainer(context.Background(), engine.Client(), nil, spec(t, map[string]string{"WMI_PATH": "."}), nil, nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.overlap.Load() || out.writes.Load() < 6 {
		t.Fatalf("overlapping writes %v, %d writes", out.overlap.Load(), out.writes.Load())
	}
}

// TestNetworksAndLabels: networks of stacks and the host are refused, and
// containers left with a run's label are found by it.
func TestNetworksAndLabels(t *testing.T) {
	engine := iactest.New()
	defer engine.Close()
	ctx := context.Background()
	if err := describeNetwork(ctx, engine.Client(), "stack-net"); err == nil {
		t.Error("a stack's network was allowed")
	}
	if err := describeNetwork(ctx, engine.Client(), "host"); err == nil {
		t.Error("the host network was allowed")
	}
	if err := describeNetwork(ctx, engine.Client(), "iac-egress"); err != nil {
		t.Error(err)
	}
	s := spec(t, nil)
	s.Network = "stack-net"
	if _, err := runContainer(ctx, engine.Client(), nil, s, nil, nil, &bytes.Buffer{}); err == nil {
		t.Error("a run joined a stack's network")
	}
	cfg := containerConfig(spec(t, nil))
	if cfg["Labels"].(map[string]string)[runLabel] == "" {
		t.Error("the container carries no run label")
	}
}

// TestParsePlanStreamBounds: the plan's configuration and state are
// skipped, and JSON that is not a plan is refused.
func TestParsePlanStreamBounds(t *testing.T) {
	big := `{"prior_state":{"values":"` + strings.Repeat("x", 2<<20) + `"},"resource_changes":null,"output_changes":{}}`
	if _, err := parsePlanStream(strings.NewReader(big), nil); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`[]`, `{"resource_changes":{}}`, `{"a":`} {
		if _, err := parsePlanStream(strings.NewReader(bad), nil); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
