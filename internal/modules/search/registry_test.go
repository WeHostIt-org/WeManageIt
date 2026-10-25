package search

import (
	"encoding/json"
	"strings"
	"testing"
)

// A type registered without fields still sends "fields": [], since the
// query bar iterates it (a null blanked the Search page on a fresh Core).
func TestTypesSendEmptyFields(t *testing.T) {
	var g registry
	g.add(&Type{Name: "user", Label: "Users"})
	b, err := json.Marshal(TypesResponse{Types: g.all(), Common: common})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"fields":[]`) || strings.Contains(string(b), `"fields":null`) {
		t.Fatalf("types response = %s, want fields []", b)
	}
}
