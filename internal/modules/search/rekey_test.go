package search

import (
	"bytes"
	"context"
	"testing"

	"wemanageit/internal/platform"
)

// TestSearchIndexMovesToANewMasterKey: words are found under both keys while
// the master key is being replaced, and none is left under the old one.
func TestSearchIndexMovesToANewMasterKey(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	first, second := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	vault, _ := platform.NewVault(first)
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.read.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS actions(id uuid PRIMARY KEY,name text NOT NULL,script text NOT NULL,updated_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"restart nginx", "restart the mail server"} {
		if _, err = db.Exec(ctx, `INSERT INTO actions(id,name,script) VALUES($1,$2,$3)`, platform.ID(), text, vault.Seal(text)); err != nil {
			t.Fatal(err)
		}
	}
	m.reindexBlind(ctx, false)
	found := func(when string, words ...string) {
		t.Helper()
		b := &sqlBuilder{}
		where := m.blindMatch(b, words)
		n := 0
		if err := db.QueryRow(ctx, `SELECT count(*) FROM search_blind b WHERE `+where, b.args...).Scan(&n); err != nil || n != 2/len(words) {
			t.Fatalf("%s: %d %v", when, n, err)
		}
	}
	rekey := func(dry bool, want int) {
		t.Helper()
		if n, err := m.Rekey(ctx, dry); err != nil || n != want {
			t.Fatalf("left %d, not %d: %v", n, want, err)
		}
	}
	found("before", "restart")
	found("before", "restart", "nginx")
	rekey(true, 0)
	if err = vault.SetKeys(platform.Keys{Master: second, Data: first, Partner: first}); err != nil {
		t.Fatal(err)
	}
	found("started", "restart", "nginx")
	rekey(true, 2)
	rekey(false, 0)
	rekey(true, 0)
	if err = vault.SetKeys(platform.Keys{Master: second, Data: first, Retired: [][]byte{first}}); err != nil {
		t.Fatal(err)
	}
	found("committed", "restart")
	found("committed", "restart", "nginx")
	old, _ := platform.NewVault(first)
	n := 0
	if err = db.QueryRow(ctx, `SELECT count(*) FROM search_blind WHERE $1=ANY(tokens)`, blindHash(old.Derive("search-blind-v1"), "restart")).Scan(&n); err != nil || n != 0 {
		t.Fatal("a word is still hashed with the old key", n, err)
	}
}
