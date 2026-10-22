package platform

import (
	"context"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestLead elects one of two Cores sharing a database; the other waits as
// a standby and takes over within a retry once the first steps down.
func TestLead(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root, err := OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "lead_" + strings.ReplaceAll(ID(), "-", "")
	root.Exec(ctx, "CREATE SCHEMA "+schema)
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var role atomic.Value
	var active atomic.Int32
	var leads atomic.Int32
	first, stopFirst := context.WithCancel(ctx)
	firstLed := make(chan struct{})
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		Lead(first, db, 50*time.Millisecond, func(string) {}, func(lctx context.Context) {
			active.Add(1)
			leads.Add(1)
			close(firstLed)
			<-lctx.Done()
			active.Add(-1)
		})
	}()
	<-firstLed
	secondLed := make(chan struct{})
	second, stopSecond := context.WithCancel(ctx)
	defer stopSecond()
	go Lead(second, db, 50*time.Millisecond, func(r string) { role.Store(r) }, func(lctx context.Context) {
		if active.Add(1) != 1 {
			t.Error("two active Cores")
		}
		leads.Add(1)
		close(secondLed)
		<-lctx.Done()
		active.Add(-1)
	})
	time.Sleep(300 * time.Millisecond)
	if leads.Load() != 1 {
		t.Fatal("the standby took over while the active Core held the lock")
	}
	stopFirst()
	<-firstDone
	select {
	case <-secondLed:
	case <-time.After(5 * time.Second):
		t.Fatal("the standby did not take over")
	}
	if role.Load() != RoleActive {
		t.Fatalf("role %v", role.Load())
	}
}
