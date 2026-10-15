package cli

import (
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

func TestEgressDescription(t *testing.T) {
	m := &pluginkit.Manifest{Egress: []string{"api.example.com", "{url} via {server}", "{url} pin {fp}", "{url} pin {fp} via {server}"}}
	got := strings.Join(egress(m), "\n")
	want := strings.Join([]string{
		"api.example.com",
		"the address in setup field url through the server in setup field server",
		"the address in setup field url, pinned to the certificate in setup field fp",
		"the address in setup field url, pinned to the certificate in setup field fp, or through the server in setup field server",
	}, "\n")
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
