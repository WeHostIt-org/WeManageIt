package imageref

import "testing"

func TestGlob(t *testing.T) {
	for _, x := range []struct {
		pattern, s string
		want       bool
	}{
		{"", "", true}, {"", "a", false}, {"a", "a", true}, {"a", "ab", false}, {"*", "", true}, {"*", "a/b", true},
		{"a*", "abc", true}, {"*c", "abc", true}, {"a*c", "abc", true}, {"a*c", "ab", false}, {"a*b*c", "a-b-b-c", true}, {"a*b*c", "a-c-b", false},
		{"ab*ba", "aba", false}, {"a.c", "abc", false}, {"a**c", "ac", true}, {"*a*", "bab", true}, {"*a*a", "a", false},
	} {
		if got := Glob(x.pattern, x.s); got != x.want {
			t.Errorf("%q %q: %v", x.pattern, x.s, got)
		}
	}
}
