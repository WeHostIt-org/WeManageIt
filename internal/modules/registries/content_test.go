package registries

import (
	"context"
	"testing"
)

// What Content is asked for reaches a registry's address, so it is strict.
func TestContentReferences(t *testing.T) {
	m := &Module{}
	good := "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	for _, x := range [][3]string{
		{"registry.example.com/a", "manifests", ""}, {"registry.example.com/a", "manifests", "a/b"}, {"registry.example.com/a", "manifests", "a?b=c"}, {"registry.example.com/a", "manifests", "sha256:zz"},
		{"registry.example.com/a", "blobs", "latest"}, {"registry.example.com/a", "referrers", "latest"}, {"registry.example.com/a", "tags", good}, {"not an image", "blobs", good},
	} {
		if _, err := m.Content(context.Background(), "", x[0], x[1], x[2], 10); err == nil {
			t.Errorf("asked for %v", x)
		}
	}
}
