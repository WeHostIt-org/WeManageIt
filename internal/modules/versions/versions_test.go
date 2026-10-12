package versions

import "testing"

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"1.4.0", "1.3.9", 1, true},
		{"v1.4.0", "1.4.0", 0, true},
		{"1.4.0", "1.10.0", -1, true},
		{"2.0.0-rc.1", "1.9.9", 1, true},
		{"dev", "1.0.0", 0, false},
		{"0.0.0-git.abc123", "1.0.0", 0, false},
		{"1.4", "1.4.0", 0, false},
	} {
		if got, ok := Compare(c.a, c.b); got != c.want || ok != c.ok {
			t.Errorf("Compare(%q, %q) = %d %v", c.a, c.b, got, ok)
		}
	}
}
