package versions

import "testing"

// TestServerImage: the in-app upgrade resolves Core's image by its
// edition's key, and by "server" (the full edition's) when none is set.
func TestServerImage(t *testing.T) {
	if got := (&Module{}).serverImage(); got != "server" {
		t.Fatalf("default %q", got)
	}
	if got := (&Module{ImageKey: "wemonitorit"}).serverImage(); got != "wemonitorit" {
		t.Fatalf("edition %q", got)
	}
}
