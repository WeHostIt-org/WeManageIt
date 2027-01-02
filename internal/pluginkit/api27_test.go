package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestServersRead(t *testing.T) {
	const good = `{"id":"dev.example.quiet","name":"Quiet","version":"1.0.0","publisher":"Example","summary":"Events.","category":"other","license":"MIT","api":27,
		"host":["servers.read"],"page":{"title":"Events","tabs":[{"id":"quiet","label":"Quiet Times","sections":[{"type":"quiet"}]}]},
		"contributes":{"quietTimes":{"source":"times"}},
		"handlers":{"times":{"file":"a.ts","export":"times","mode":"read"}}}`
	check := func(from, to string) (*Manifest, string) {
		var m Manifest
		if err := json.Unmarshal([]byte(strings.Replace(good, from, to, 1)), &m); err != nil {
			t.Fatal(err)
		}
		return &m, strings.Join(m.Problems(map[string]bool{"a.ts": true}), "\n")
	}
	if m, problems := check("", ""); problems != "" || !slices.Contains(m.Grants(), "host:servers.read") {
		t.Fatal(problems, m.Grants())
	}
	if _, problems := check(`"api":27`, `"api":26`); !strings.Contains(problems, "needs api 27") {
		t.Fatal(problems)
	}
	if _, problems := check(`"contributes":{"quietTimes":{"source":"times"}},`, ``); !strings.Contains(problems, "servers.read needs contributes.quietTimes") {
		t.Fatal(problems)
	}
}
