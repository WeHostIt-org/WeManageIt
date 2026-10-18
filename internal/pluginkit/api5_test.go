package pluginkit

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// example5 is the API 5 example plugin, which uses every API 5 feature.
const example5 = "../../web/tests/fixtures/plugin-api5"

func TestAPI5Example(t *testing.T) {
	b, err := Load(os.DirFS(example5))
	if err != nil {
		t.Fatal(err)
	}
	m := b.Manifest
	peers := m.Page.Tabs[0].Sections[0]
	if m.API != 5 || m.Page.Capabilities != "capabilities" || peers.Paging != "server" || peers.Search != SearchServer || peers.PageSize != 10 {
		t.Fatalf("example: %+v", peers)
	}
	edit := peers.Actions[0]
	if edit.Values["groups"] != "groups" || !edit.Fields[1].Multiple || !edit.Fields[1].Search || !reflect.DeepEqual(edit.Fields[3].When["ssh"], Match{"true"}) {
		t.Fatalf("edit: %+v", edit)
	}
	rules := m.Page.Tabs[1].Sections[0].Toolbar[0].Fields[1]
	if rules.Type != "list" || rules.Min != 1 || len(rules.Fields) != 4 || !reflect.DeepEqual(rules.Fields[3].When["protocol"], Match{"tcp", "udp"}) {
		t.Fatalf("rules: %+v", rules)
	}
	if e, _ := m.Event("notification"); e.Alert.LevelFrom != "severity" || e.Alert.Describe() != "level from severity" {
		t.Fatalf("notification: %+v", e.Alert)
	}
	// Search written as true by API 1 to 4 keeps its meaning and digest.
	var old View
	if err := json.Unmarshal([]byte(`{"type":"table","search":true}`), &old); err != nil || old.Search != SearchLocal {
		t.Fatalf("search true: %v %q", err, old.Search)
	}
	if out, _ := json.Marshal(old); string(out) != `{"type":"table","search":true}` {
		t.Fatalf("search true marshals as %s", out)
	}
	if out, _ := json.Marshal(View{Type: "form"}); string(out) != `{"type":"form"}` {
		t.Fatalf("no search marshals as %s", out)
	}
}

func TestAlertLevelFor(t *testing.T) {
	a := EventAlert{LevelFrom: "severity", Map: map[string]string{"alert": "critical", "notice": "none"}, Level: "info"}
	for data, want := range map[string]string{
		`{"severity":"alert"}`:    "critical",
		`{"severity":"notice"}`:   "",
		`{"severity":"warning"}`:  "warning",
		`{"severity":"whatever"}`: "info",
		`{}`:                      "info",
		`not json`:                "info",
	} {
		if got := a.LevelFor(json.RawMessage(data)); got != want {
			t.Errorf("%s: %q, want %q", data, got, want)
		}
	}
	if got := (EventAlert{LevelFrom: "s"}).LevelFor(json.RawMessage(`{}`)); got != "warning" {
		t.Errorf("no fallback: %q", got)
	}
	if got := (EventAlert{Level: "critical"}).LevelFor(nil); got != "critical" {
		t.Errorf("api 4: %q", got)
	}
}

func TestAPI5Problems(t *testing.T) {
	raw, err := os.ReadFile(example5 + "/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{"handlers/mesh.ts": true}
	peers := func(m *Manifest) *View { return &m.Page.Tabs[0].Sections[0] }
	edit := func(m *Manifest) *Action { return &peers(m).Actions[0] }
	rules := func(m *Manifest) *Field { return &m.Page.Tabs[1].Sections[0].Toolbar[0].Fields[1] }
	settings := func(m *Manifest) []View { return m.Page.Tabs[5].Sections }
	for name, change := range map[string]func(*Manifest){
		"api 4":            func(m *Manifest) { m.API = 4 },
		"multiple on text": func(m *Manifest) { edit(m).Fields[0].Multiple = true },
		"search without options": func(m *Manifest) {
			edit(m).Fields[1].OptionsFrom = ""
			edit(m).Fields[1].Options = []Option{{Value: "a", Label: "A"}}
		},
		"optionsArgs alone":      func(m *Manifest) { edit(m).Fields[0].OptionsArgs = map[string]any{"a": 1} },
		"multiple default":       func(m *Manifest) { m.Page.Tabs[3].Sections[0].Toolbar[0].Fields[1].Default = "servers" },
		"when on a later field":  func(m *Manifest) { edit(m).Fields[0].When = map[string]Match{"ssh": {"true"}} },
		"when on itself":         func(m *Manifest) { edit(m).Fields[3].When = map[string]Match{"sshUsers": {"x"}} },
		"when without values":    func(m *Manifest) { edit(m).Fields[3].When = map[string]Match{"ssh": {}} },
		"when in the connection": func(m *Manifest) { m.Connection.Fields[1].When = map[string]Match{"instance": {"x"}} },
		"multiple in connection": func(m *Manifest) { m.Connection.Fields[1].Multiple = true },
		"list without fields":    func(m *Manifest) { rules(m).Fields = nil },
		"nested list": func(m *Manifest) {
			rules(m).Fields[0] = Field{ID: "inner", Label: "Inner", Type: "list", Fields: []Field{{ID: "x", Label: "X", Type: "text"}}}
		},
		"file in a list":      func(m *Manifest) { rules(m).Fields[0] = settings(m)[0].Fields[1] },
		"list bounds":         func(m *Manifest) { rules(m).Min = 20 },
		"list too long":       func(m *Manifest) { rules(m).Max = 101 },
		"min on text":         func(m *Manifest) { edit(m).Fields[0].Min = 1 },
		"list as filter":      func(m *Manifest) { peers(m).Filters = []Field{*rules(m)} },
		"bad list item field": func(m *Manifest) { rules(m).Fields[2].Options = nil },
		"code language":       func(m *Manifest) { m.Page.Tabs[1].Sections[1].Fields[0].Language = "cobol" },
		"language on text":    func(m *Manifest) { edit(m).Fields[0].Language = "yaml" },
		"file too big":        func(m *Manifest) { settings(m)[0].Fields[1].MaxBytes = 2 << 20 },
		"accept on text":      func(m *Manifest) { edit(m).Fields[0].Accept = ".xml" },
		"file as filter":      func(m *Manifest) { peers(m).Filters = []Field{settings(m)[0].Fields[1]} },
		"file in a flow step": func(m *Manifest) {
			s := &m.Contributes.FlowSteps[0]
			s.Inputs = append(s.Inputs, settings(m)[0].Fields[1])
		},
		"paging kind":                   func(m *Manifest) { peers(m).Paging = "client" },
		"paging on facts":               func(m *Manifest) { m.Page.Tabs[0].Sections[0].Detail.Sections[0].Paging = "server" },
		"page size":                     func(m *Manifest) { peers(m).PageSize = 5000 },
		"page size unpaged":             func(m *Manifest) { m.Page.Tabs[1].Sections[0].PageSize = 20 },
		"search mode":                   func(m *Manifest) { peers(m).Search = "fuzzy" },
		"server search on a form":       func(m *Manifest) { m.Page.Tabs[1].Sections[1].Search = SearchServer },
		"values on a toolbar":           func(m *Manifest) { m.Page.Tabs[3].Sections[0].Toolbar[0].Values = map[string]string{"name": "name"} },
		"values for no field":           func(m *Manifest) { edit(m).Values["missing"] = "name" },
		"then":                          func(m *Manifest) { edit(m).Then = "close" },
		"form values handler":           func(m *Manifest) { m.Page.Tabs[0].Sections[0].Detail.Sections[1].Values = "savePeerSettings" },
		"values on a table":             func(m *Manifest) { peers(m).Values = "peer" },
		"danger on a table":             func(m *Manifest) { peers(m).Danger = true },
		"requires flag":                 func(m *Manifest) { m.Page.Tabs[4].Requires = "edition=cloud" },
		"requires without capabilities": func(m *Manifest) { m.Page.Capabilities = "" },
		"capabilities handler":          func(m *Manifest) { m.Page.Capabilities = "seed" },
		"link on api 4": func(m *Manifest) {
			// Everything else in the example needs api 5 too; only check
			// that a link column alone is refused.
			*m = Manifest{ID: m.ID, Name: m.Name, Version: m.Version, Publisher: m.Publisher, Summary: m.Summary, Category: "other", License: m.License, API: 4,
				Handlers: map[string]Handler{"peers": m.Handlers["peers"]},
				Page:     &Page{Title: "Mesh", Tabs: []Tab{{ID: "peers", Label: "Peers", Sections: []View{{Type: "table", Source: "peers", Columns: []Column{{Key: "u", Label: "U", Format: "link"}}}}}}}}
		},
		"alert map level": func(m *Manifest) { m.Events[0].Alert.Map["alert"] = "panic" },
		"alert fallback":  func(m *Manifest) { m.Events[0].Alert.Level = "loud" },
		"alert levelFrom": func(m *Manifest) { m.Events[0].Alert.LevelFrom = "missing" },
		"alert map on api 4": func(m *Manifest) {
			*m = Manifest{ID: m.ID, Name: m.Name, Version: m.Version, Publisher: m.Publisher, Summary: m.Summary, Category: "other", License: m.License, API: 4,
				Handlers: map[string]Handler{"poll": m.Handlers["pollNotifications"]}, Events: m.Events,
				Sources: []Source{{ID: "n", Poll: "poll", Every: "1m"}}}
		},
	} {
		var m Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if p := m.Problems(files); len(p) != 0 {
			t.Fatalf("the example must be valid: %v", p)
		}
		change(&m)
		if p := m.Problems(files); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
}

// TestAppContributions checks contributed apps and images: patterns,
// handlers, the update step and the API version.
func TestAppContributions(t *testing.T) {
	raw, err := os.ReadFile(example5 + "/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{"handlers/mesh.ts": true}
	load := func() *Manifest {
		var m Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		job := m.Handlers["seed"]
		job.Mode = "job"
		m.Handlers["updateMail"] = job
		m.Contributes.ProcedureSteps = []ProcedureStep{{ID: "update-mail", Label: "Update Mailcow", Targets: "peers", Run: "updateMail"}}
		m.Contributes.Apps = []App{{ID: "mailcow", Label: "Mailcow", Project: "mailcow*", Images: []string{"ghcr.io/mailcow/*"}, Releases: "peers", Update: "update-mail"}}
		m.Contributes.Images = []PluginImage{{Service: "connector", Reference: "ghcr.io/example/connector:2.4.1"}}
		return &m
	}
	if p := load().Problems(files); len(p) != 0 {
		t.Fatalf("valid apps refused: %v", p)
	}
	for name, change := range map[string]func(*Manifest){
		"api 4":            func(m *Manifest) { m.API = 4 },
		"no id":            func(m *Manifest) { m.Contributes.Apps[0].ID = "Mail Cow" },
		"no label":         func(m *Manifest) { m.Contributes.Apps[0].Label = " " },
		"nothing to match": func(m *Manifest) { m.Contributes.Apps[0].Project, m.Contributes.Apps[0].Images = "", nil },
		"bad pattern":      func(m *Manifest) { m.Contributes.Apps[0].Images = []string{"ghcr.io/[mailcow"} },
		"releases mode":    func(m *Manifest) { m.Contributes.Apps[0].Releases = "seed" },
		"missing handler":  func(m *Manifest) { m.Contributes.Apps[0].Releases = "nothing" },
		"update not step":  func(m *Manifest) { m.Contributes.Apps[0].Update = "other" },
		"duplicate app":    func(m *Manifest) { m.Contributes.Apps = append(m.Contributes.Apps, m.Contributes.Apps[0]) },
		"image reference":  func(m *Manifest) { m.Contributes.Images[0].Reference = "Not An Image" },
		"image service":    func(m *Manifest) { m.Contributes.Images = append(m.Contributes.Images, m.Contributes.Images[0]) },
	} {
		m := load()
		change(m)
		if p := m.Problems(files); len(p) == 0 {
			t.Errorf("%s: expected a problem", name)
		}
	}
}
