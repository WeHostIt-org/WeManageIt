package imageref

import "strings"

// Glob matches * with anything, slashes included.
func Glob(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	s, ok := strings.CutPrefix(s, parts[0])
	if !ok {
		return false
	}
	for _, p := range parts[1 : len(parts)-1] {
		if _, s, ok = strings.Cut(s, p); !ok {
			return false
		}
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

// Full writes an image's name with its registry, one way for every spelling
// that pulls the same image: postgres is docker.io/library/postgres, and
// Registry.example.com:443/web is registry.example.com/web.
func Full(name string) string {
	host := Host(name)
	if first, rest, ok := strings.Cut(name, "/"); ok && isHost(first) {
		name = rest
	}
	if host == "docker.io" && !strings.Contains(name, "/") {
		name = "library/" + name
	}
	return host + "/" + name
}

// Match matches an image's name against a pattern. However either is
// spelled, the name is compared in full (see Full) and as Docker Hub's short
// form.
func Match(pattern, name string) bool {
	full, pattern := Full(name), strings.ToLower(pattern)
	short := strings.TrimPrefix(strings.TrimPrefix(full, "docker.io/"), "library/")
	if !strings.HasPrefix(full, "docker.io/") {
		short = full
	}
	return Glob(pattern, full) || Glob(pattern, short) || Glob(Full(pattern), full)
}
