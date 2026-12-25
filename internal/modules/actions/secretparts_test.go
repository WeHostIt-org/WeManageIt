package actions

import (
	"slices"
	"testing"
)

// TestSecretParts: a connection is used without the space around it, so an
// error can repeat it that way.
func TestSecretParts(t *testing.T) {
	got := SecretParts(" postgres://app:p%40ss@db.example.com/shop\n")
	for _, want := range []string{" postgres://app:p%40ss@db.example.com/shop\n", "postgres://app:p%40ss@db.example.com/shop", "p@ss", "p%40ss"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is not hidden", want)
		}
	}
	if got = SecretParts("plain"); !slices.Equal(got, []string{"plain"}) {
		t.Error(got)
	}
}
