package pluginkit

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestPersonPanelManifest(t *testing.T) {
	const good = `{"id":"dev.example.roles","name":"Roles","version":"1.0.0","publisher":"Example","summary":"Roles.","category":"identity","license":"MIT","api":28,
		"contributes":{"personPanel":{"label":"Example Roles","source":"person"}},
		"handlers":{"person":{"file":"a.ts","export":"person","mode":"read"}}}`
	check := func(from, to string) (*Manifest, string) {
		var m Manifest
		if err := json.Unmarshal([]byte(strings.Replace(good, from, to, 1)), &m); err != nil {
			t.Fatal(err)
		}
		return &m, strings.Join(m.Problems(map[string]bool{"a.ts": true}), "\n")
	}
	m, problems := check("", "")
	if problems != "" || m.PersonPanel() == nil || !slices.Contains(m.Grants(), "person-panel") || !m.ContributionHandlers()["person"] {
		t.Fatalf("%q %v %v", problems, m.Grants(), m.ContributionHandlers())
	}
	for name, c := range map[string][3]string{
		"an older API":                  {`"api":28`, `"api":27`, "contributes.personPanel needs api 28"},
		"a write":                       {`"mode":"read"`, `"mode":"write"`, "contributes.personPanel"},
		"no handler":                    {`"source":"person"`, `"source":"other"`, "contributes.personPanel"},
		"no label":                      {`"label":"Example Roles"`, `"label":" "`, "contributes.personPanel: label is required"},
		"a container panel's handler":   {`"personPanel"`, `"containerPanel":{"label":"Access","source":"person"},"personPanel"`, `a panel also runs "person"`},
		"quiet times' handler":          {`"personPanel"`, `"quietTimes":{"source":"person"},"personPanel"`, "quietTimes also runs"},
		"a Notifications source's poll": {`"personPanel"`, `"notify":{"sources":[{"id":"s","label":"S","mode":"poll","poll":{"handler":"person"}}]},"personPanel"`, "Notifications source s also runs"},
		"a Flow node's operation":       {`"contributes"`, `"nodes":[{"id":"n","title":"N","operations":[{"id":"o","title":"O","action":"read","handler":"person"}]}],"contributes"`, "Flow node n also runs"},
		"a Flow node's choices":         {`"contributes"`, `"nodes":[{"id":"n","title":"N","parameters":[{"name":"p","label":"P","type":"string","optionsFrom":{"handler":"person"}}]}],"contributes"`, "Flow node n also runs"},
		"a Flow node's poll":            {`"contributes"`, `"nodes":[{"id":"n","title":"N","trigger":{"poll":{"handler":"person"}}}],"contributes"`, "Flow node n also runs"},
		"an issue panel's handler":      {`"personPanel"`, `"workIssuePanel":{"label":"Issue","source":"person"},"personPanel"`, `also runs "person"`},
	} {
		if _, problems := check(c[0], c[1]); !strings.Contains(problems, c[2]) {
			t.Errorf("%s: %q", name, problems)
		}
	}
	if m, _ := check(`"api":28`, `"api":27`); m.PersonPanel() != nil {
		t.Fatal("an older API has no person panel")
	}
}
