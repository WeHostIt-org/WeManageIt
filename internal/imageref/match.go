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

// Full writes an image's name with its registry: postgres is
// docker.io/library/postgres.
func Full(name string) string {
	if Host(name) != "docker.io" {
		return name
	}
	if first, rest, ok := strings.Cut(name, "/"); ok && strings.HasSuffix(first, "docker.io") {
		name = rest
	}
	if !strings.Contains(name, "/") {
		name = "library/" + name
	}
	return "docker.io/" + name
}

// Match matches an image's name against a pattern, as the name is written
// and in full. A full name also matches a pattern of its short form.
func Match(pattern, name string) bool {
	full := Full(name)
	return Glob(pattern, name) || Glob(pattern, full) || (full == name && Glob(Full(pattern), full))
}
