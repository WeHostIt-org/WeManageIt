package pluginkit

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCategoryList(t *testing.T) {
	seen := map[string]bool{}
	groups := map[string]bool{GroupInfrastructure: true, GroupSecurity: true, GroupCommunication: true, GroupBusiness: true}
	for _, c := range CategoryList {
		if seen[c.ID] || !categoryPattern.MatchString(c.ID) || c.Label == "" || c.Definition == "" {
			t.Errorf("category %+v", c)
		}
		seen[c.ID] = true
		if c.ID != "other" && !groups[c.Group] {
			t.Errorf("%s has no rail heading", c.ID)
		}
		if c.Deprecated && !contains(Categories, c.Replacement) {
			t.Errorf("%s: replacement %q", c.ID, c.Replacement)
		}
	}
	for _, id := range []string{"marketing", "crm", "productivity", "data", "devops", "forms", "events", "content", "commerce", "utilities"} {
		if !seen[id] {
			t.Errorf("missing %s", id)
		}
		// New categories never gate Flow nodes' writes behind an approval.
		if InfraCategories[id] {
			t.Errorf("%s is an infrastructure category", id)
		}
		if newCategories[id] != 0 {
			t.Errorf("%s needs an api", id)
		}
	}
	if CategoryOf("marketing") != "marketing" || CategoryOf("games") != "other" || CategoryOf("") != "other" {
		t.Fatal("CategoryOf")
	}
}

func TestUnknownCategory(t *testing.T) {
	for name, c := range map[string]struct {
		api      int
		category string
		want     string
	}{
		"a newer Core's category": {1, "games", ""},
		"a new category at api 1": {1, "marketing", ""},
		"not an id":               {1, "Games!", "category must be"},
		"empty":                   {1, "", "category must be"},
		"known with its api":      {6, "cloud", ""},
		"known before its api":    {5, "cloud", "category cloud needs api 6"},
		"deprecated access":       {6, "access", ""},
	} {
		p := strings.Join(parse8(t, func(m map[string]any) { m["api"] = c.api; m["category"] = c.category; delete(m, "contributes") }).Problems(notifyFiles), "; ")
		if c.want == "" && strings.Contains(p, "category") || c.want != "" && !strings.Contains(p, c.want) {
			t.Errorf("%s: %q", name, p)
		}
	}
	// A catalog listing a plugin of an unknown category still verifies.
	m := parse8(t, func(m map[string]any) { m["category"] = "games" })
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	index, _ := json.Marshal(Index{Channel: "v2", Serial: 1, Expires: time.Now().Add(time.Hour), Plugins: []Entry{{Manifest: *m, Bundle: "x.wmip", SHA256: strings.Repeat("a", 64)}}})
	x, err := Verify(index, base64.StdEncoding.EncodeToString(ed25519.Sign(priv, index)), "ed25519:"+base64.StdEncoding.EncodeToString(pub))
	if err != nil || len(x.Plugins) != 1 {
		t.Fatalf("catalog: %v", err)
	}
}

func TestKeywords(t *testing.T) {
	long := strings.Repeat("a", MaxKeywordLength+1)
	many := make([]any, MaxKeywords+1)
	for i := range many {
		many[i] = "k" + string(rune('a'+i))
	}
	for name, c := range map[string]struct {
		api      int
		keywords []any
		want     string
	}{
		"valid":          {9, []any{"ssl", "tls certificates", "pki", "c++", "r&d"}, ""},
		"before api 9":   {8, []any{"ssl"}, "keywords need api 9"},
		"too many":       {9, many, "keywords: up to"},
		"too long":       {9, []any{long}, "keyword"},
		"uppercase":      {9, []any{"SSL"}, "keyword"},
		"duplicate":      {9, []any{"ssl", "ssl"}, "keyword"},
		"empty":          {9, []any{""}, "keyword"},
		"padded":         {9, []any{" ssl"}, "keyword"},
		"trailing space": {9, []any{"ssl "}, "keyword"},
	} {
		p := strings.Join(parse8(t, func(m map[string]any) { m["api"] = c.api; m["keywords"] = c.keywords }).Problems(notifyFiles), "; ")
		if c.want == "" && p != "" || c.want != "" && !strings.Contains(p, c.want) {
			t.Errorf("%s: %q", name, p)
		}
	}
}
