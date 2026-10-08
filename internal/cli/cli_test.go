package cli

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"wemanageit/internal/modules/api"
)

func TestParseAcceptsInterleavedFlags(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	detach := fs.Bool("detach", false, "")
	var pairs multi
	fs.Var(&pairs, "arg", "")
	rest, err := parse(fs, []string{"run", "--arg", "a=1", "report", "--detach", "--arg=b=2"})
	if err != nil || !reflect.DeepEqual(rest, []string{"run", "report"}) || !*detach || !reflect.DeepEqual([]string(pairs), []string{"a=1", "b=2"}) {
		t.Fatalf("rest=%v detach=%v pairs=%v err=%v", rest, *detach, pairs, err)
	}
	if _, err = parse(fs, []string{"--unknown"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func TestNewOutputFollowsTruncatedTail(t *testing.T) {
	if got := newOutput("one\n", "one\ntwo\n"); got != "two\n" {
		t.Fatalf("append: %q", got)
	}
	printed := strings.Repeat("a", 1000) + "marker-line\n"
	next := "[Earlier output truncated; showing the latest 64 KiB]\n" + printed[300:] + "new\n"
	if got := newOutput(printed, next); got != "new\n" {
		t.Fatalf("truncated: %q", got)
	}
	if got := newOutput("gone", "fresh"); got != "\nfresh" {
		t.Fatalf("unrelated: %q", got)
	}
}

func TestOperationsMatchActionsClient(t *testing.T) {
	names := map[string]bool{}
	for _, op := range api.Operations() {
		if names[op.Name] {
			t.Fatalf("duplicate operation %s", op.Name)
		}
		names[op.Name] = true
		if strings.HasPrefix(op.Access, "session") || op.Access == "public" || op.Status == 101 {
			t.Fatalf("%s is not callable with an API key", op.Name)
		}
		if strings.Count(op.Path, "{") != len(op.Params) {
			t.Fatalf("%s parameters %v", op.Path, op.Params)
		}
	}
	for _, n := range []string{"listEnvironments", "runAction", "queueComposeAction", "queueProcedure", "cancelExecution"} {
		if !names[n] {
			t.Fatalf("missing %s", n)
		}
	}
}

// TestImportKomodo converts a file to Resource Sync TOML and reports what
// needs attention, without contacting any server.
func TestImportKomodo(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "komodo.toml"), filepath.Join(dir, "sync.toml")
	os.WriteFile(in, []byte("[[stack]]\nname = \"web\"\n[stack.config]\nserver = \"old\"\nfile_contents = \"services: {}\"\n\n[[procedure]]\nname = \"p\"\n"), 0600)
	var stdout, stderr bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	if code := c.Run(context.Background(), []string{"import", "komodo", in, "--map", "old=production", "--out", out}); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), `environment = "production"`) || !strings.Contains(stderr.String(), "Converted 1 stack(s)") || !strings.Contains(stderr.String(), "1 procedure resource(s)") {
		t.Fatalf("output %s\nreport %s", b, stderr.String())
	}
	if code := c.Run(context.Background(), []string{"import", "portainer", "--url", "https://p"}); code == 0 {
		t.Fatal("portainer without a token succeeded")
	}
}
