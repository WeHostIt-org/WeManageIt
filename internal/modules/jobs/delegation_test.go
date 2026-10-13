package jobs

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"wemanageit/internal/platform"
)

// Executions queued through a permission or right run only while their
// actor still holds it.
func TestDelegatedExecutions(t *testing.T) {
	m, _ := fixture(t)
	ctx := context.Background()
	viewer := platform.User{ID: platform.ID(), Username: "delegated-viewer", Role: "viewer"}
	if _, err := m.DB.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'unused','viewer')`, viewer.ID, viewer.Username); err != nil {
		t.Fatal(err)
	}
	var ran atomic.Int32
	m.Handle("test", func(context.Context, json.RawMessage, io.Writer) error { ran.Add(1); return nil })
	// Without a delegation, someone who is not an administrator cannot queue.
	if _, err := m.Enqueue(ctx, viewer, "test", "a", "label", map[string]string{}); err == nil {
		t.Fatal("viewer queued without a delegation")
	}
	// A raised request queues with its grant recorded.
	raised := viewer
	raised.Role = "admin"
	dctx := platform.WithDelegation(ctx, platform.Delegation{Grant: "stack:s1:execute", Role: "viewer"})
	j, err := m.Enqueue(dctx, raised, "test", "b", "label", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	var grant string
	_ = m.DB.QueryRow(ctx, `SELECT delegation FROM jobs WHERE id=$1`, j.ID).Scan(&grant)
	if grant != "stack:s1:execute" {
		t.Fatal(grant)
	}
	holds := true
	m.Delegated = func(_ context.Context, actor, g string) bool {
		return actor == viewer.ID && g == "stack:s1:execute" && holds
	}
	if ok, err := m.Permitted(ctx, j.ID); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	holds = false
	if ok, _ := m.Permitted(ctx, j.ID); ok {
		t.Fatal("revoked delegation still permitted")
	}
	// An empty grant never permits.
	if _, err = m.Enqueue(platform.WithDelegation(ctx, platform.Delegation{Role: "viewer"}), raised, "test", "c", "label", map[string]string{}); err == nil {
		t.Fatal("empty delegation accepted")
	}
	// The worker refuses the execution once the delegation is gone.
	stop := runWorker(t, m)
	defer stop()
	got := waitJob(t, m, j.ID, "failed")
	if ran.Load() != 0 || !strings.Contains(got.Output, "authorization could not be confirmed") {
		t.Fatalf("%+v", got)
	}
}
