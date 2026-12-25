package demo

import (
	_ "embed"
	"strings"
)

//go:embed reads.txt
var reads string

type class struct {
	allow bool
	path  string
}

// classes are reads.txt's lines. A line that is not "allow path" or
// "refuse path" stops the program: nothing is guessed.
func classes() []class {
	var out []class
	for _, l := range strings.Split(reads, "\n") {
		f := strings.Fields(l)
		switch {
		case len(f) == 0 || strings.HasPrefix(f[0], "#"):
		case len(f) == 2 && (f[0] == "allow" || f[0] == "refuse"):
			out = append(out, class{f[0] == "allow", f[1]})
		default:
			panic("internal/demo/reads.txt: " + l)
		}
	}
	return out
}

// allowed are the reads of the API contract a demo answers.
var allowed = func() map[string]bool {
	out := map[string]bool{}
	for _, c := range classes() {
		if c.allow {
			out[c.path] = true
		}
	}
	return out
}()
