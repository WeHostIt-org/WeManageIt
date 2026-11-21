package pluginkit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAreaManifest(t *testing.T) {
	if API < 9 {
		t.Fatalf("API is %d", API)
	}
	withArea := func(api int, area string, page bool) map[string]any {
		return func(m map[string]any) map[string]any {
			m["api"] = api
			if area != "" {
				m["area"] = area
			}
			if page {
				m["page"] = map[string]any{"title": "Panel", "tabs": []any{map[string]any{"id": "main", "label": "Main", "sections": []any{
					map[string]any{"type": "facts", "source": "poll", "items": []any{map[string]any{"key": "state", "label": "State"}}},
				}}}}
			}
			return m
		}(map[string]any{})
	}
	for name, c := range map[string]struct {
		change func(m map[string]any)
		want   string
	}{
		"suggests an area":        {func(m map[string]any) { apply(m, withArea(9, "infrastructure", true)) }, ""},
		"suggests none":           {func(m map[string]any) { apply(m, withArea(8, "", true)) }, ""},
		"unknown area":            {func(m map[string]any) { apply(m, withArea(9, "settings", true)) }, "area must be one of"},
		"area before api 9":       {func(m map[string]any) { apply(m, withArea(8, "observe", true)) }, "area needs api 9"},
		"area without a page":     {func(m map[string]any) { apply(m, withArea(9, "status", false)) }, "declare a page"},
		"area names its title":    {func(m map[string]any) { apply(m, withArea(9, "Infrastructure", true)) }, "area must be one of"},
		"newer api than this one": {func(m map[string]any) { apply(m, withArea(API+1, "status", true)) }, "api must be 1-"},
	} {
		p := strings.Join(parse8(t, c.change).Problems(notifyFiles), "; ")
		if c.want == "" && p != "" || c.want != "" && !strings.Contains(p, c.want) {
			t.Errorf("%s: got %q, want %q", name, p, c.want)
		}
	}
	m := parse8(t, func(m map[string]any) { apply(m, withArea(9, "backup-recovery", true)) })
	if m.SuggestedArea() != "backup-recovery" {
		t.Fatalf("suggested %q", m.SuggestedArea())
	}
	if (&Manifest{}).SuggestedArea() != AreaIntegrations {
		t.Fatal("no suggestion means Integrations")
	}
	if !ValidArea("integrations") || ValidArea("") || ValidArea("Settings") {
		t.Fatal("ValidArea")
	}
}

// TestAreaKeepsDigests: a manifest without an area digests as it did
// before the field existed, so installed plugins' reviewed digests hold.
func TestAreaKeepsDigests(t *testing.T) {
	m := parse8(t, nil)
	before := m.Digest()
	m.Area = ""
	if m.Digest() != before {
		t.Fatal("digest changed")
	}
	m.Area = "status"
	if m.Digest() == before {
		t.Fatal("the area is part of what was reviewed")
	}
}

// TestAreaSchema keeps plugin.schema.json, which wmi plugin init writes for
// editors, in step with Areas and API.
func TestAreaSchema(t *testing.T) {
	b, err := os.ReadFile("../cli/sdk/plugin.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties struct {
			API  struct{ Maximum int }
			Area struct{ Enum []string }
		}
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s.Properties.API.Maximum != API || strings.Join(s.Properties.Area.Enum, ",") != strings.Join(Areas, ",") {
		t.Fatalf("schema: api %d, areas %v", s.Properties.API.Maximum, s.Properties.Area.Enum)
	}
}

func apply(dst, src map[string]any) {
	for k, v := range src {
		dst[k] = v
	}
}
