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

// TestCanonicalNames: however a registry is spelled, the name that rules are
// matched against is the same.
func TestCanonicalNames(t *testing.T) {
	for _, x := range []struct{ name, want string }{
		{"postgres", "docker.io/library/postgres"},
		{"docker.io/postgres", "docker.io/library/postgres"},
		{"docker.io/library/postgres", "docker.io/library/postgres"},
		{"Docker.IO/postgres", "docker.io/library/postgres"},
		{"docker.io:443/postgres", "docker.io/library/postgres"},
		{"index.docker.io/team/web", "docker.io/team/web"},
		{"registry-1.docker.io/team/web", "docker.io/team/web"},
		{"registry.hub.docker.com/team/web", "docker.io/team/web"},
		{"team/web", "docker.io/team/web"},
		{"REGISTRY.example.com/team/web", "registry.example.com/team/web"},
		{"registry.example.com:443/team/web", "registry.example.com/team/web"},
		{"registry.example.com:0443/team/web", "registry.example.com/team/web"},
		{"registry.example.com./team/web", "registry.example.com/team/web"},
		{"registry.example.com:5000/team/web", "registry.example.com:5000/team/web"},
		{"registry.example.com:05000/team/web", "registry.example.com:5000/team/web"},
		{"REGISTRY/web", "registry/web"},
		{"localhost/web", "localhost/web"},
	} {
		if got := Full(x.name); got != x.want {
			t.Errorf("%s is %s, not %s", x.name, got, x.want)
		}
	}
	for _, x := range []struct {
		pattern, name string
		want          bool
	}{
		{"registry.example.com/team/*", "Registry.Example.com:443/team/web", true},
		{"Registry.example.com:443/team/*", "registry.example.com/team/web", true},
		{"docker.io/library/*", "index.docker.io/postgres", true},
		{"index.docker.io/team/*", "team/web", true},
		{"postgres", "registry-1.docker.io/library/postgres", true},
		{"team/*", "docker.io:443/team/web", true},
		{"t*b", "docker.io/team/web", true},
		{"*.example.com/*", "Registry.EXAMPLE.com:443/x", true},
		{"registry.example.com/team/*", "registry.example.com:5000/team/web", false},
		{"registry.example.com/team/*", "registry.example.com.evil.example/team/web", false},
		{"postgres", "registry.example.com/postgres", false},
	} {
		if got := Match(x.pattern, x.name); got != x.want {
			t.Errorf("%s matches %s: %v", x.pattern, x.name, got)
		}
	}
}
