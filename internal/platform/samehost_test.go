package platform

import "testing"

func TestSameHost(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"https://hooks.example.com/a", "https://hooks.example.com/b?x=1", true},
		{"https://Hooks.Example.com./a", "https://hooks.example.com:443/b", true},
		{"http://h.example.com", "http://h.example.com:80/x", true},
		{"", "", true},
		{"https://hooks.example.com/a", "https://evil.example.net/a", false},
		{"https://hooks.example.com/a", "http://hooks.example.com/a", false},
		{"https://hooks.example.com/a", "https://hooks.example.com:8443/a", false},
		{"https://hooks.example.com/a", "https://user@evil.example.net/a", false},
		{"", "https://hooks.example.com", false},
		{"https://hooks.example.com", "", false},
		{"smtp.example.com", "smtp.example.com", true},
		{"smtp.example.com", "smtp.evil.net", false},
		{"https://%zz", "https://%zz", false},
	} {
		if got := SameHost(c.a, c.b); got != c.want {
			t.Errorf("SameHost(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
