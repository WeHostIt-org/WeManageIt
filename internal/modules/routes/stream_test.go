package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// noResponse is a Flow without a Respond to Webhook node.
type noResponse struct{ FlowTriggers }

func (noResponse) Response(context.Context, string) (*Response, bool) { return nil, false }

// TestStreamsSendTheLastOutput ends a run, with its last output, just as a
// stream asks whether it ended: what the run wrote comes before the result.
func TestStreamsSendTheLastOutput(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "routes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = root.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	queue, err := jobs.New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	// run is a new execution and a module that finds it ended, first thing.
	run := func() (*Module, string) {
		id := platform.ID()
		if _, err := db.Exec(ctx, `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,state) VALUES($1,'test',$3,'Test',$2,'tester','','running')`, id, platform.ID(), id); err != nil {
			t.Fatal(err)
		}
		return &Module{DB: db, Vault: vault, Jobs: queue, Flows: noResponse{}, Outcome: func(context.Context, string) (string, string, json.RawMessage) {
			out := "WMI_EVENT {\"type\":\"tool\",\"tool\":\"add\",\"state\":\"done\"}\nlast words\n"
			if _, err := db.Exec(ctx, `UPDATE jobs SET state='succeeded',output=$2 WHERE id=$1`, id, vault.Seal(out)); err != nil {
				t.Error(err)
			}
			return "succeeded", "", json.RawMessage(`{"output":"5"}`)
		}}, id
	}
	inOrder := func(what, body string, want ...string) {
		t.Helper()
		at := 0
		for _, w := range want {
			i := strings.Index(body[at:], w)
			if i < 0 {
				t.Fatalf("%s: no %q where it belongs in:\n%s", what, w, body)
			}
			at += i
		}
	}

	m, id := run()
	w := httptest.NewRecorder()
	m.stream(w, httptest.NewRequest("GET", "/", nil), "job:"+id)
	inOrder("a run", w.Body.String(), "event: output", "last words", "event: event", `"tool":"add"`, "event: result")

	m, id = run()
	w = httptest.NewRecorder()
	m.chatStream(w, httptest.NewRequest("GET", "/", nil), Route{Auth: "user", TimeoutSeconds: 30}, id, "flow:"+id, false)
	inOrder("a chat", w.Body.String(), "event: tool", `"tool":"add"`, "event: done", `"output":"5"`)
}
