package websites

import (
	"encoding/json"
	"testing"
)

func TestLabels(t *testing.T) {
	for in, want := range map[string]string{"homePriceOverride": "Home price override", "hero_image": "Hero image", "FAQ": "Faq", "seoTitle": "Seo title", "minimumGb": "Minimum gb", "id": "Id", "imageURL": "Image url"} {
		if got := labelFor(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestDescribeInfersFieldsInDocumentOrder(t *testing.T) {
	yes := true
	body := []byte(`{
  "games": [
    {"name": "Minecraft", "description": "Build, explore, survive in blocky worlds", "tier": "light", "image": "/images/games/minecraftjava.png", "featured": true},
    {"name": "ARK", "tier": "heavy", "homePriceOverride": 17.99, "link": "/games/ark"}
  ],
  "contact": {"email": "mailto:contact@example.com", "hours": null}
}`)
	hints := &schemaHints{Files: map[string]struct {
		Label  string                `json:"label"`
		Fields map[string]fieldHints `json:"fields"`
	}{"games.json": {Label: "Game catalog", Fields: map[string]fieldHints{
		"/games/*/tier":              {Type: "enum", Options: []string{"light", "medium", "heavy", "extra"}, Label: "Tier"},
		"/games/*/homePriceOverride": {Help: "Leave empty to use the tier's price", ReadOnly: &yes},
		"/games/*/bogus":             {Type: "enum"},
		"/contact/hours":             {Type: "nonsense"},
	}}}}
	f := describe("games.json", body, hints)
	if f.Error != "" || f.Label != "Game catalog" || f.Schema.Type != "object" {
		t.Fatalf("%+v", f)
	}
	games := f.Schema.Fields[0]
	if games.Key != "games" || games.Type != "list" || games.Title != "name" || games.Item == nil {
		t.Fatalf("games %+v", games)
	}
	var keys, types []string
	for _, field := range games.Item.Fields {
		keys = append(keys, field.Key)
		types = append(types, field.Type)
	}
	want, _ := json.Marshal([]any{[]string{"name", "description", "tier", "image", "featured", "homePriceOverride", "link"}, []string{"text", "longtext", "enum", "image", "boolean", "number", "url"}})
	if got, _ := json.Marshal([]any{keys, types}); string(got) != string(want) {
		t.Fatalf("got %s want %s", got, want)
	}
	if tier := games.Item.Fields[2]; len(tier.Options) != 4 {
		t.Fatalf("tier %+v", tier)
	}
	if o := games.Item.Fields[5]; !o.ReadOnly || o.Help == "" || o.Label != "Home price override" {
		t.Fatalf("override %+v", o)
	}
	contact := f.Schema.Fields[1]
	if contact.Fields[0].Type != "url" || contact.Fields[1].Type != "json" {
		t.Fatalf("contact %+v", contact)
	}
	if id := describe("x.json", []byte(`{"id": "a"}`), nil).Schema.Fields[0]; !id.ReadOnly {
		t.Fatal("id is editable")
	}
	if bad := describe("broken.json", []byte(`{"a":`), nil); bad.Error == "" || bad.Value != nil {
		t.Fatalf("broken %+v", bad)
	}
}

func TestListsOfScalarsAndMixedLists(t *testing.T) {
	f := describe("x.json", []byte(`{"tags": ["a", "b"], "mixed": [1, "a"], "empty": []}`), nil)
	if f.Schema.Fields[0].Item.Type != "text" || f.Schema.Fields[1].Item.Type != "json" || f.Schema.Fields[2].Item.Type != "json" {
		t.Fatalf("%+v", f.Schema.Fields)
	}
}
