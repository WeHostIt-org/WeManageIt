package api

import (
	"regexp"
	"testing"

	"wemanageit/internal/modules/auth"
)

// TestNoCatalogEntryShadowsAnother checks that every catalog entry is the
// operation authorize finds for its own paths, whatever the catalog order:
// a concrete path built from the template (parameters filled with values
// no literal segment uses) must resolve to that entry.
func TestNoCatalogEntryShadowsAnother(t *testing.T) {
	ops := AuthOperations()
	param := regexp.MustCompile(`\{[^}]+\}`)
	for _, op := range ops {
		concrete := param.ReplaceAllStringFunc(op.Path, func(p string) string {
			if p[len(p)-4:] == "...}" {
				return "zz-rest/zz-more"
			}
			return "zz-value"
		})
		got, ok := auth.MatchOperation(ops, op.Method, concrete)
		if !ok || got.Method != op.Method || got.Path != op.Path {
			t.Errorf("%s %s resolves to %s %s", op.Method, concrete, got.Method, got.Path)
		}
		// The template itself, as the access inspector passes it, too.
		if got, _ := auth.MatchOperation(ops, op.Method, op.Path); got.Path != op.Path {
			t.Errorf("template %s %s resolves to %s", op.Method, op.Path, got.Path)
		}
	}
}
