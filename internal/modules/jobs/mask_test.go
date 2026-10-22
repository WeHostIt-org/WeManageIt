package jobs

import "testing"

func TestMaskWith(t *testing.T) {
	got := maskWith([]string{"secret-token-long", "secret"}, "a secret-token-long and a secret")
	if got != "a [REDACTED] and a [REDACTED]" {
		t.Fatalf("masked %q", got)
	}
	if maskWith(nil, "plain") != "plain" {
		t.Fatal("nothing to mask")
	}
}
