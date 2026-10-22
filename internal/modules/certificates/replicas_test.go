package certificates

import (
	"bytes"
	"context"
	"sync"
	"testing"
)

// TestSharedCertificate starts two Cores on one database at once: both
// serve the one certificate stored, and a standby picks up the active
// Core's new one.
func TestSharedCertificate(t *testing.T) {
	a, open := testDB(t)
	b := open(a.Options)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, m := range []*Module{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = m.Start(ctx) }()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("start: %v %v", errs[0], errs[1])
	}
	leaf := func(m *Module) []byte {
		m.mu.RLock()
		defer m.mu.RUnlock()
		return m.leaf.Raw
	}
	if !bytes.Equal(leaf(a), leaf(b)) {
		// The one that lost the race may still serve its own until it
		// refreshes; then they agree.
		if err := a.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if err := b.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(leaf(a), leaf(b)) || !b.Own(ctx, leaf(a)) {
		t.Fatal("the Cores serve different certificates")
	}
	if _, err := a.generate(ctx, Generate{Hostnames: []string{"wmi.test"}, Days: 30}, "system"); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(leaf(a), leaf(b)) {
		t.Fatal("no new certificate")
	}
	if !b.Own(ctx, leaf(a)) || !bytes.Equal(leaf(a), leaf(b)) {
		t.Fatal("the standby did not load the new certificate")
	}
	if b.Own(ctx, []byte("other")) {
		t.Fatal("trusted another certificate")
	}
}
