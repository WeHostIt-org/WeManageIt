package websites

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConsistencyFindings(t *testing.T) {
	var v any
	json.Unmarshal([]byte(`{
  "team": [{"id": "a", "name": "Placeholder"}, {"id": "a", "name": "Kyle"}],
  "featured": {"game": "hytale", "priceOverride": 23.99, "unusedOverride": null},
  "about": {"story": "", "image": "/images/missing.png", "logo": "/images/logo.png"}
}`), &v)
	rep := Report{}
	consistency(v, "", "home.json", map[string]bool{"/images/logo.png": true}, &rep)
	got := []string{}
	for _, f := range rep.Findings {
		got = append(got, f.Severity+" "+f.Title+" "+f.Pointer)
	}
	want := []string{
		"warn Image not found /about/image",
		"info Empty text /about/story",
		"info Override in use /featured/priceOverride",
		"warn Placeholder text /team/0/name",
		"warn Duplicate record /team/1",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s", strings.Join(got, "\n"))
	}
	if !strings.Contains(rep.Findings[2].Detail, "Price override is set to 23.99") {
		t.Fatal(rep.Findings[2].Detail)
	}
}
