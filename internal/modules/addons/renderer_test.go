package addons

import (
	"context"
	"testing"
)

// Core drives a Renderer only when its unauthenticated DevTools port
// listens on loopback or a private address.
func TestPrivateListen(t *testing.T) {
	ctx := context.Background()
	for _, ok := range []string{"127.0.0.1", "localhost", "::1", "[::1]", "10.0.0.5", "172.16.3.4", "192.168.1.20", "fd00::12", "169.254.10.1"} {
		if !privateListen(ctx, ok) {
			t.Errorf("%s refused", ok)
		}
	}
	for _, bad := range []string{"", " ", "0.0.0.0", "::", "203.0.113.7", "8.8.8.8", "2001:db8::1", "100.64.0.1"} {
		if privateListen(ctx, bad) {
			t.Errorf("%s allowed", bad)
		}
	}
}
