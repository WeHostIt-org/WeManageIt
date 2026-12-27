package work

import (
	"errors"
	"strings"
	"testing"
)

func TestParseWQL(t *testing.T) {
	for _, q := range []string{
		``,
		`status = "In Progress"`,
		`assignee = currentUser() AND statusCategory != Done ORDER BY priority, updated DESC`,
		`(priority IN (high, highest) OR labels = urgent) AND NOT resolution IS EMPTY`,
		`created >= -7d AND due < endOfWeek()`,
		`summary ~ "it's \"quoted\""`,
		`"Customer Tier" = Gold`,
		`status = Done && !(priority = low || votes > 3)`,
	} {
		if _, err := ParseWQL(q); err != nil {
			t.Errorf("%q: %v", q, err)
		}
	}
	for q, near := range map[string]string{
		`statuss = Done`:    "status",
		`status = `:         "",
		`status = "open`:    "",
		`(status = Done`:    "",
		`status == Done`:    "",
		`ORDER BY nothing`:  "",
		`status = Done AND`: "",
	} {
		_, err := ParseWQL(q)
		var we *WQLError
		if !errors.As(err, &we) {
			t.Errorf("%q parsed", q)
			continue
		}
		if we.Pos < 0 || we.Pos > len(q) {
			t.Errorf("%q: position %d", q, we.Pos)
		}
		if near != "" && !strings.Contains(strings.Join(we.Suggestions, ","), near) {
			t.Errorf("%q: suggestions %v", q, we.Suggestions)
		}
	}
	// Limits: length, nesting and clauses.
	if _, err := ParseWQL(strings.Repeat("x", maxWQL+1)); err == nil {
		t.Error("an overlong query parsed")
	}
	if _, err := ParseWQL(strings.Repeat("(", maxDepth+1) + "status = Done" + strings.Repeat(")", maxDepth+1)); err == nil {
		t.Error("an over-nested query parsed")
	}
	if _, err := ParseWQL(strings.Repeat("status = Done OR ", maxClauses) + "status = Done"); err == nil {
		t.Error("a query with too many clauses parsed")
	}
}

func TestSuggestAt(t *testing.T) {
	for q, want := range map[string]string{
		``:                        "field",
		`sta`:                     "field",
		`status `:                 "operator",
		`status = `:               "value",
		`status = Done `:          "keyword",
		`status = Done AND `:      "field",
		`status = Done ORDER BY `: "order",
	} {
		if kind, _, _, _ := suggestAt(q, len(q)); kind != want {
			t.Errorf("%q: %s, want %s", q, kind, want)
		}
	}
}
