package alerts

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/probe"
)

// A guarded SMTP dialer is used for the connection, so a server name that
// now resolves to a private address is refused when it is dialed (audit
// 2026-11 L-12).
func TestSMTPDialerFromContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Write([]byte("554 no\r\n"))
			c.Close()
		}
	}()
	d := Destination{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "a@example.org", To: []string{"b@example.org"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	m := &Module{}
	err = m.email(WithSMTPDialer(ctx, probe.GuardedDialer(false, 5*time.Second)), d, "s", "b")
	if err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("guarded dial: %v", err)
	}
	// Allowed private (an administrator's server): the connection is made
	// and the server's refusal comes back instead.
	err = m.email(WithSMTPDialer(ctx, probe.GuardedDialer(true, 5*time.Second)), d, "s", "b")
	if err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("allowed dial: %v", err)
	}
}
