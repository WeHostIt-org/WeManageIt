package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestQuietTimesManifest(t *testing.T) {
	const good = `{"id":"dev.example.quiet","name":"Quiet","version":"1.0.0","publisher":"Example","summary":"Events.","category":"other","license":"MIT","api":26,
		"connection":{"fields":[{"id":"url","label":"Address","type":"url"}]},"egress":["{url}"],
		"page":{"title":"Events","tabs":[{"id":"quiet","label":"Quiet Times","sections":[{"type":"quiet"}]}]},
		"contributes":{"quietTimes":{"source":"times"}},
		"handlers":{"times":{"file":"a.ts","export":"times","mode":"read"}}}`
	check := func(from, to string) (*Manifest, string) {
		t.Helper()
		text := strings.Replace(good, from, to, 1)
		if from != "" && text == good {
			t.Fatalf("%s is not in the manifest", from)
		}
		var m Manifest
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			t.Fatal(err)
		}
		return &m, strings.Join(m.Problems(map[string]bool{"a.ts": true}), "\n")
	}
	m, problems := check("", "")
	if problems != "" || m.QuietTimes() != "times" || !slices.Contains(m.Grants(), "quiet-times") {
		t.Fatalf("%q %q %v", problems, m.QuietTimes(), m.Grants())
	}
	for name, c := range map[string][3]string{
		"older api":     {`"api":26`, `"api":25`, "needs api 26"},
		"a write":       {`"mode":"read"`, `"mode":"write"`, "contributes.quietTimes"},
		"no handler":    {`"source":"times"`, `"source":"other"`, "contributes.quietTimes"},
		"no section":    {`{"type":"quiet"}`, `{"type":"facts","source":"times","items":[{"key":"a","label":"A"}]}`, "section of type quiet"},
		"only the page": {`"contributes":{"quietTimes":{"source":"times"}},`, ``, "needs contributes.quietTimes"},
	} {
		if _, problems := check(c[0], c[1]); !strings.Contains(problems, c[2]) {
			t.Errorf("%s: %s", name, problems)
		}
	}
}
