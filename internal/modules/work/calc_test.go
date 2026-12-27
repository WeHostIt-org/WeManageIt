package work

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestFormulas: what a formula may say, and what it is told otherwise.
func TestFormulas(t *testing.T) {
	refs := func(name string) (calcRef, error) {
		if x, ok := calcSystem[strings.ToLower(name)]; ok {
			return x, nil
		}
		return calcRef{}, fmt.Errorf("there is no field {%s}", name)
	}
	for _, good := range []string{"1", "-(2 + 3) * 4 / 2", "{Story Points}*1.5", "if({Votes} >= 10, 1, 0)", "round(days({Created}, today()), 1)", "count(done()) / count() * 100",
		"sum(if(not(empty({Due Date})), {story points}, 0))", "first({Time Spent}, 0)", "if(and({Votes}>1,or(done(),{Votes}<5)),1,2)", "min(1, 2, 3)"} {
		if _, err := parseFormula(good, refs); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for bad, want := range map[string]string{"": "too soon", "1 +": "too soon", "1 2": "unexpected", "{Nope}": "no field", "{Votes": "not closed", "(1": "not closed", "{Due Date}": "must give a number",
		"{Due Date} - {Created}": "days(from, to)", "{Votes} > 1": "must give a number", "sum(count())": "inside each other", "power(2,3)": "no function", "round(1.5, 9)": "write round", "days(1,2)": "write days",
		"1.2.3": "not a number", "1; DROP TABLE x": "unexpected", "'x'": "unexpected", strings.Repeat("(", 30) + "1": "too many brackets", strings.Repeat("1+", 200) + "1": "too long", "{Due Date} > 3": "compares"} {
		if _, err := parseFormula(bad, refs); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", bad, err, want)
		}
	}
}

// TestCalculatedFields: values follow the fields they read, in the issue,
// lists and searches, and stay hidden where those are.
func TestCalculatedFields(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lee", "operator", "")
	member := h.person("mia", "operator", "")
	h.call(lead, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "kanban"}, 201)
	now := decode[Rules](t, h.call(lead, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(lead, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: now.Fingerprint, Rules: []Rule{{PrincipalKind: "everyone", Permissions: []string{"browse", "edit"}}}}, 200)
	field := func(in FieldInput, want int) string {
		t.Helper()
		raw := h.call(admin, "POST", "/api/work/fields", in, want)
		if want != 201 {
			return ""
		}
		return decode[map[string]string](t, raw)["id"]
	}
	reach := field(FieldInput{Name: "Reach", Type: "number"}, 201)
	cost := field(FieldInput{Name: "Cost", Type: "money", ViewAccess: "administer", EditAccess: "administer"}, 201)
	field(FieldInput{Name: "Note", Type: "text"}, 201)
	field(FieldInput{Name: "Score", Type: "calculated"}, 400)
	field(FieldInput{Name: "Score", Type: "calculated", Formula: "{Note} * 2"}, 400)
	score := field(FieldInput{Name: "Score", Type: "calculated", Formula: "{ reach } * 2 / {Story Points}"}, 201)
	kids := field(FieldInput{Name: "Kids", Type: "calculated", Formula: "sum({Reach}) + count(done())"}, 201)
	margin := field(FieldInput{Name: "Margin", Type: "calculated", Formula: "{Cost} * 0.5"}, 201)
	field(FieldInput{Name: "Again", Type: "calculated", Formula: "{Score} + 1"}, 400)

	epic := decode[Issue](t, h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: typeNamed(t, h, admin, "Epic"), Summary: "Epic"}, 201))
	task := typeNamed(t, h, admin, "Task")
	x := decode[Issue](t, h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Task", ParentID: epic.Key}, 201))
	if len(x.Fields[score]) != 0 {
		t.Errorf("no value yet: %s", x.Fields[score])
	}
	h.call(lead, "PUT", "/api/work/issues/"+x.Key, map[string]any{"revision": x.Revision, "fields": map[string]any{score: 5}}, 403)
	h.call(lead, "PUT", "/api/work/issues/"+x.Key, map[string]any{"revision": x.Revision, "storyPoints": 3, "fields": map[string]any{reach: 10, cost: map[string]any{"amount": 8, "currency": "EUR"}}}, 200)
	get := func(who person, key string) Issue {
		return decode[Issue](t, h.call(who, "GET", "/api/work/issues/"+key, nil, 200))
	}
	if got := get(lead, x.Key).Fields; string(got[score]) != "6.6667" || string(got[margin]) != "4" {
		t.Errorf("values: %s %s", got[score], got[margin])
	}
	if got := get(member, x.Key).Fields; string(got[score]) != "6.6667" || got[margin] != nil {
		t.Errorf("a member's: %s %s", got[score], got[margin])
	}
	if got := get(lead, epic.Key).Fields[kids]; string(got) != "10" {
		t.Errorf("children: %s", got)
	}

	// Lists show it and searches compare it.
	find := func(who person, q string) []string {
		t.Helper()
		out := []string{}
		for _, i := range decode[struct{ Items []IssueRow }](t, h.call(who, "GET", "/api/work/search?columns=cf:"+score+"&wql="+strings.NewReplacer(" ", "%20", `"`, "%22", ">", "%3E", "=", "%3D").Replace(q), nil, 200)).Items {
			out = append(out, i.Key+string(i.Custom[score]))
		}
		slices.Sort(out)
		return out
	}
	if got := find(member, `"Score" > 6`); !slices.Equal(got, []string{x.Key + "6.6667"}) {
		t.Errorf("search: %v", got)
	}
	if got := find(member, `"Score" is empty`); !slices.Equal(got, []string{epic.Key}) {
		t.Errorf("empty: %v", got)
	}

	// The formula reads with the fields' names as they are now.
	for _, f := range decode[[]Field](t, h.call(admin, "GET", "/api/work/fields", nil, 200)) {
		if f.ID == reach {
			h.call(admin, "PUT", "/api/work/fields/"+reach, FieldInput{Name: "Audience", Type: "number", Version: f.Version}, 200)
		}
	}
	for _, f := range decode[[]Field](t, h.call(admin, "GET", "/api/work/fields", nil, 200)) {
		if f.ID == score && f.Formula != "{Audience} * 2 / {Story Points}" || f.ID == margin && f.ViewAccess != "administer" {
			t.Errorf("read back: %+v", f)
		}
	}
	// Dividing by nothing gives nothing.
	y := get(lead, x.Key)
	h.call(lead, "PUT", "/api/work/issues/"+x.Key, map[string]any{"revision": y.Revision, "storyPoints": 0}, 200)
	if got := get(lead, x.Key).Fields[score]; got != nil {
		t.Errorf("divided by 0: %s", got)
	}
}
