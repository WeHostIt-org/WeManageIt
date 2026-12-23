package stacks

import (
	"context"
	"errors"
	"testing"

	"wemanageit/internal/sharedvalues"
)

// TestReferences: a Stack's env file and commands name secrets as its
// bindings do, and are checked like them.
func TestReferences(t *testing.T) {
	const ref = "bao://default/kv/app#token"
	c := Configuration{EnvFile: "A=1\nTOKEN=\"" + ref + "\"\n", Commands: map[string]StackCommand{"migrate": {Env: map[string]string{"T": ref, "PLAIN": "x"}}}}
	c.Bindings = map[string]string{"DB": "DB_PASSWORD"}
	got := c.References()
	if len(got) != 3 || got["DB"] != "DB_PASSWORD" || got["env TOKEN"] != ref || got["command migrate T"] != ref {
		t.Fatal(got)
	}
	n := 0
	sharedvalues.SetHandover(func(context.Context, sharedvalues.Consumer, []string) error { n++; return errors.New("not agreed") })
	t.Cleanup(func() { sharedvalues.SetHandover(nil) })
	ctx := sharedvalues.WithConsumer(context.Background(), sharedvalues.Consumer{Kind: "gitops"})
	c.Bindings = nil
	if _, err := (&Module{}).resolve(ctx, c); err == nil || err.Error() != "not agreed" {
		t.Fatal(err)
	}
	if _, err := (&Module{}).resolveCommandEnv(ctx, c.Commands["migrate"]); err == nil || err.Error() != "not agreed" || n != 2 {
		t.Fatal(err, n)
	}
}
