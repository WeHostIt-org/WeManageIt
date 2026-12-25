package sharedvalues

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// Forms are secrets with the forms they take in output: escaped for
// JSON, escaped for URLs, and encoded in base64 (standard and URL-safe,
// padded or not, and from each of the three positions a value can start
// at inside a longer encoding).
func Forms(secrets []string) []string {
	out := []string{}
	add := func(s string) {
		if len(s) >= 4 && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, s := range secrets {
		if len(strings.TrimSpace(s)) < 4 {
			continue
		}
		add(s)
		if b, err := json.Marshal(s); err == nil {
			add(string(b[1 : len(b)-1]))
		}
		add(url.QueryEscape(s))
		add(url.PathEscape(s))
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			add(strings.TrimRight(enc.EncodeToString([]byte(s)), "="))
			for k := 1; k <= 2; k++ {
				// With k bytes before it, the value's own groups start at
				// character 4; a last partial group depends on what follows.
				full := enc.EncodeToString(append(make([]byte, k), s...))
				end := (k + len(s)) / 3 * 4
				if end-4 >= 8 {
					add(full[4:end])
				}
			}
		}
	}
	return out
}
