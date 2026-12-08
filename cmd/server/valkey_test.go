package main

import (
	"net"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/valkey"
)

// TestValkeyRequired covers Core's start: without Valkey configured, or
// with a Valkey that does not answer, it refuses with a clear message.
func TestValkeyRequired(t *testing.T) {
	for _, v := range []string{"VALKEY_URL", "VALKEY_ADDR", "VALKEY_PASSWORD", "VALKEY_PASSWORD_FILE", "VALKEY_TLS", "VALKEY_TLS_CA_FILE", "VALKEY_DB", "VALKEY_USERNAME"} {
		t.Setenv(v, "")
	}
	if _, err := valkeyOptions(); err == nil || !strings.Contains(err.Error(), "requires Valkey") {
		t.Fatalf("no Valkey configured: %v", err)
	}
	t.Setenv("VALKEY_ADDR", "valkey")
	if _, err := valkeyOptions(); err == nil || !strings.Contains(err.Error(), "host:port") {
		t.Fatalf("address without a port: %v", err)
	}
	t.Setenv("VALKEY_ADDR", "")
	t.Setenv("VALKEY_URL", "valkeys://:s3cret@cache.example:6380/2")
	o, err := valkeyOptions()
	if err != nil || o.Address != "cache.example:6380" || o.Password != "s3cret" || o.Database != 2 || o.TLS == nil {
		t.Fatalf("URL: %+v %v", o, err)
	}

	// Down at start: nothing listens on the address.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	start := time.Now()
	err = connectValkey(valkey.Options{Address: addr, Timeout: time.Second}, 0)
	if err == nil || !strings.Contains(err.Error(), "could not use Valkey at "+addr) {
		t.Fatalf("down at start: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("down at start took %s", time.Since(start))
	}
}
