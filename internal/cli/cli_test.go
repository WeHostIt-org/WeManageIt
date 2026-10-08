package cli

import (
	"flag"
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
