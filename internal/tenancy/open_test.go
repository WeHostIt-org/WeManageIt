package tenancy

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestClosedRoutesStayClosed checks every documented route that is not
// opened against the gate: none may slip in through the pattern of an opened
// one, as "GET /api/x/settings" would through "GET /api/x/{id}".
func TestClosedRoutesStayClosed(t *testing.T) {
	raw, err := os.ReadFile("../../docs/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	if err := json.Unmarshal(raw, &spec); err != nil || len(spec.Paths) < 500 {
		t.Fatalf("%d paths (%v)", len(spec.Paths), err)
	}
	for _, path := range []string{"/api/runbooks/suggest", "/api/runbooks/%73uggest"} {
		if _, ok := openRoute(httptest.NewRequest("GET", path, nil)); ok {
			t.Errorf("%s is open", path)
		}
	}
	open := OpenRoutes()
	holder := regexp.MustCompile(`\{[^}]*\}`)
	shape := func(pattern string) string { return holder.ReplaceAllString(pattern, "{}") }
	shapes := map[string]bool{}
	for _, p := range open {
		shapes[shape(p)] = true
	}
	for path, methods := range spec.Paths {
		for method := range methods {
			method = strings.ToUpper(method)
			if !slices.Contains([]string{"GET", "POST", "PUT", "PATCH", "DELETE"}, method) || shapes[method+" "+shape(path)] {
				continue
			}
			r := httptest.NewRequest(method, holder.ReplaceAllString(path, "x"), nil)
			if s, ok := openRoute(r); ok {
				t.Errorf("%s %s is not opened, but a pattern of %s lets it in: name it in Closed", method, path, s.module)
			}
		}
	}
}
