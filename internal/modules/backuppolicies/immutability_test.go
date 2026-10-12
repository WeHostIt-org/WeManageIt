package backuppolicies

import (
	"strings"
	"testing"
)

func TestImmutability(t *testing.T) {
	rest := func(appendOnly bool) destination {
		d, err := resolveDestination("rest", map[string]any{"url": "https://vault.example.org/", "appendOnly": appendOnly}, "")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, c := range []struct {
		chosen string
		d      destination
		want   string
	}{
		{"", rest(true), "append-only"},
		{"", rest(false), ""},
		{"object-lock", rest(false), "object-lock"},
		{"object-lock", rest(true), "object-lock"},
	} {
		if got := effectiveImmutability(c.chosen, c.d); got != c.want {
			t.Errorf("%q appendOnly=%v: %q, want %q", c.chosen, c.d.appendOnly, got, c.want)
		}
	}
	if immutableError("vault", "") != nil {
		t.Fatal("a mutable repository is refused")
	}
	for _, i := range []string{"append-only", "object-lock"} {
		if err := immutableError("vault", i); err == nil || !strings.Contains(err.Error(), "never forgets or prunes") {
			t.Fatalf("%s: %v", i, err)
		}
	}
}

func TestAbsolute(t *testing.T) {
	for p, want := range map[string]bool{
		"/srv/app": true, `C:\Users\Kim`: true, "d:/Data": true, `C:\`: true,
		"srv": false, "/srv/../etc": false, `C:\Users\..\Windows`: false, "C:": false, "1:/x": false,
	} {
		if absolute(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}
