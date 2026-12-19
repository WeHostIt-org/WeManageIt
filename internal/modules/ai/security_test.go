package ai

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

// TestLimitHoldSerialisesCalls: while a personal limit applies, a person's
// second call waits for the first to be recorded, so calls running
// together cannot all pass the check and overrun the limit.
func TestLimitHoldSerialisesCalls(t *testing.T) {
	m := &Module{}
	release, err := m.hold(context.Background(), 1, "u1")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.hold(ctx, 1, "u1"); err == nil {
		t.Fatal("a second call went while the first still held the limit")
	}
	if r, err := m.hold(context.Background(), 1, "u2"); err != nil {
		t.Fatal("another person is not held up")
	} else {
		r()
	}
	if r, err := m.hold(context.Background(), 2, "u1"); err != nil {
		t.Fatal("another tenant is not held up")
	} else {
		r()
	}
	release()
	release() // safe twice
	r, err := m.hold(context.Background(), 1, "u1")
	if err != nil {
		t.Fatalf("released, the next call goes: %v", err)
	}
	r()
	// A call waiting too long is refused with a reason.
	old := holdWait
	holdWait = 20 * time.Millisecond
	defer func() { holdWait = old }()
	r, _ = m.hold(context.Background(), 1, "u1")
	defer r()
	if _, err := m.hold(context.Background(), 1, "u1"); err == nil {
		t.Fatal("waiting past holdWait is refused")
	}
}

// TestModelListWidening: clearing or adding to a model allow-list loosens
// the policy, so it needs step-up; narrowing does not.
func TestModelListWidening(t *testing.T) {
	for _, c := range []struct {
		before, after []string
		want          bool
	}{
		{nil, nil, false},
		{nil, []string{"a"}, false},
		{[]string{"a", "b"}, []string{"a"}, false},
		{[]string{"a"}, nil, true},
		{[]string{"a"}, []string{"a", "b"}, true},
		{[]string{"a"}, []string{"b"}, true},
	} {
		if got := widensModels(c.before, c.after); got != c.want {
			t.Errorf("widensModels(%v, %v) = %v", c.before, c.after, got)
		}
	}
}

// TestLocalAddresses: a local provider reaches private and loopback
// addresses only, never link-local ones (cloud metadata services and
// auto-configured neighbours live there), whatever their exact address.
func TestLocalAddresses(t *testing.T) {
	for addr, want := range map[string]bool{
		"10.0.0.5":        true,
		"192.168.1.20":    true,
		"127.0.0.1":       true,
		"169.254.169.254": false,
		"169.254.10.10":   false,
		"fe80::1":         false,
		"203.0.113.9":     false,
	} {
		if got := localAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("localAddr(%s) = %v", addr, got)
		}
		if err := checkAddr(netip.MustParseAddr(addr), true); (err == nil) != want {
			t.Errorf("checkAddr(%s, local) = %v", addr, err)
		}
	}
}
