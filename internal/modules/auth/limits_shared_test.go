package auth

import (
	"testing"
	"time"

	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/valkey"
	"wemanageit/internal/platform/valkey/valkeytest"
)

// With the Valkey add-on in use, two Cores share one count; without it, or
// once it is unreachable, each Core counts alone as before.
func TestLimitsShared(t *testing.T) {
	t.Cleanup(func() { shared.Set(nil) })
	a, b := &Module{}, &Module{}
	// No shared store: each Core allows its own ten attempts.
	shared.Set(nil)
	for i := 0; i < 10; i++ {
		if a.limited("1.2.3.4") || b.limited("1.2.3.4") {
			t.Fatalf("attempt %d limited without Valkey", i)
		}
	}
	if !a.limited("1.2.3.4") {
		t.Fatal("the local limit no longer applies")
	}

	srv := valkeytest.Start(t, "secret-0123456789")
	shared.Set(&valkey.Store{Client: valkey.New(valkey.Options{Address: srv.Addr, Password: srv.Password}), Prefix: "wmi:test:"})
	a, b = &Module{}, &Module{}
	for i := 0; i < 5; i++ {
		if a.limited("5.6.7.8") || b.limited("5.6.7.8") {
			t.Fatalf("attempt %d limited early", i)
		}
	}
	if !a.limited("5.6.7.8") || !b.limited("5.6.7.8") {
		t.Fatal("the shared count did not limit the eleventh attempt")
	}

	// Valkey goes away: limits fall back to each Core's own count, quickly.
	srv.Close()
	c := &Module{}
	started := time.Now()
	for i := 0; i < 10; i++ {
		if c.limited("9.9.9.9") {
			t.Fatalf("attempt %d limited with Valkey unreachable", i)
		}
	}
	if !c.limited("9.9.9.9") {
		t.Fatal("the local limit did not apply with Valkey unreachable")
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("falling back took %s", took)
	}
}
