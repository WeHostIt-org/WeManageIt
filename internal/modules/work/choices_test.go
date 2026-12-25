package work

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestChoices renames, orders, archives and adds priorities and
// resolutions, as an administrator only.
func TestChoices(t *testing.T) {
	h := newHarness(t)
	admin, op := h.person("root", "admin", ""), h.person("ada", "operator", "")
	other := h.person("eve", "operator", "2")
	p := decode[Project](t, h.call(op, "POST", "/api/work/projects", map[string]any{"key": "CHO", "name": "Choices", "template": "software"}, 201))
	types := decode[[]IssueType](t, h.call(op, "GET", "/api/work/issue-types", nil, 200))
	task := types[slices.IndexFunc(types, func(x IssueType) bool { return x.Name == "Task" })].ID
	make := func(priority string, status int) Issue {
		rec := h.call(op, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": task, "summary": "Issue " + priority, "priority": priority}, status)
		if status != 201 {
			return Issue{}
		}
		return decode[Issue](t, rec)
	}
	old := make("low", 201)

	c := decode[Choices](t, h.call(op, "GET", "/api/work/choices", nil, 200))
	if len(c.Priorities) != 5 || len(c.Resolutions) != 4 || !c.Priorities[0].BuiltIn {
		t.Fatalf("built-in choices: %+v", c)
	}
	h.call(op, "PUT", "/api/work/choices", c, 403)
	h.call(op, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": task, "summary": "x", "priority": "urgent"}, 400)

	// Nothing is removed, names are unique, one stays offered.
	short := c
	short.Priorities = c.Priorities[1:]
	h.call(admin, "PUT", "/api/work/choices", short, 409)
	twice := c
	twice.Priorities = append(slices.Clone(c.Priorities), Choice{Name: "high"})
	h.call(admin, "PUT", "/api/work/choices", twice, 400)
	none := c
	none.Resolutions = slices.Clone(c.Resolutions)
	for i := range none.Resolutions {
		none.Resolutions[i].Archived = true
	}
	h.call(admin, "PUT", "/api/work/choices", none, 400)

	next := c
	next.Priorities = append([]Choice{{Name: "Drop Everything"}}, slices.Clone(c.Priorities)...)
	next.Priorities[2].Name = "Important" // high
	next.Resolutions = append(slices.Clone(c.Resolutions), Choice{Name: "Not a Fault", Archived: true})
	saved := decode[Choices](t, h.call(admin, "PUT", "/api/work/choices", next, 200))
	if saved.Priorities[0].ID != "drop_everything" || saved.Priorities[2].ID != "high" || saved.Version != c.Version+1 {
		t.Fatalf("saved choices: %+v", saved)
	}
	h.call(admin, "PUT", "/api/work/choices", next, 409) // an old version

	top := make("drop_everything", 201)
	high := make("high", 201)
	page := decode[IssuePage](t, h.call(op, "POST", "/api/work/search", map[string]any{"wql": "project = CHO ORDER BY priority"}, 200))
	keys := []string{}
	for _, x := range page.Items {
		keys = append(keys, x.Key)
	}
	if strings.Join(keys, ",") != strings.Join([]string{top.Key, high.Key, old.Key}, ",") {
		t.Fatalf("order by priority: %v", keys)
	}
	page = decode[IssuePage](t, h.call(op, "POST", "/api/work/search", map[string]any{"wql": `priority = Important`}, 200))
	if page.Total != 1 || page.Items[0].Key != high.Key {
		t.Fatalf("by its new name: %+v", page)
	}
	// Another tenant keeps the built-in ones.
	if x := decode[Choices](t, h.call(other, "GET", "/api/work/choices", nil, 200)); len(x.Priorities) != 5 {
		t.Fatalf("another tenant's choices: %+v", x)
	}

	// An archived one stays on its issue, and is no longer set.
	saved.Priorities = slices.Clone(saved.Priorities)
	saved.Priorities[0].Archived = true
	h.call(admin, "PUT", "/api/work/choices", saved, 200)
	make("drop_everything", 400)
	kept := decode[Issue](t, h.call(op, "GET", "/api/work/issues/"+top.Key, nil, 200))
	if kept.Priority != "drop_everything" {
		t.Fatalf("the archived priority: %q", kept.Priority)
	}
	h.call(op, "PUT", "/api/work/issues/"+top.Key, map[string]any{"revision": kept.Revision, "priority": "drop_everything", "summary": "Renamed"}, 200)
}

// TestHistoryQueries finds issues by what they were, and by the functions
// that name people and issues.
func TestHistoryQueries(t *testing.T) {
	h := newHarness(t)
	op, bob := h.person("ada", "operator", ""), h.person("bob", "operator", "")
	other := h.person("eve", "operator", "2")
	p := decode[Project](t, h.call(op, "POST", "/api/work/projects", map[string]any{"key": "WAS", "name": "Was", "template": "software"}, 201))
	types := decode[[]IssueType](t, h.call(op, "GET", "/api/work/issue-types", nil, 200))
	task := types[slices.IndexFunc(types, func(x IssueType) bool { return x.Name == "Task" })].ID
	issue := func(name string) Issue {
		return decode[Issue](t, h.call(op, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": task, "summary": name}, 201))
	}
	a, b := issue("First"), issue("Second")
	a = decode[Issue](t, h.call(op, "PUT", "/api/work/issues/"+a.Key, map[string]any{"revision": a.Revision, "priority": "high", "assigneeId": op.id}, 200))
	a = decode[Issue](t, h.call(op, "PUT", "/api/work/issues/"+a.Key, map[string]any{"revision": a.Revision, "priority": "low", "assigneeId": ""}, 200))

	find := func(who person, q string) string {
		t.Helper()
		page := decode[IssuePage](t, h.call(who, "POST", "/api/work/search", map[string]any{"wql": q + " ORDER BY key"}, 200))
		keys := []string{}
		for _, x := range page.Items {
			keys = append(keys, x.Key)
		}
		return strings.Join(keys, ",")
	}
	both := a.Key + "," + b.Key
	for q, want := range map[string]string{
		`priority WAS high`:                                          a.Key,
		`priority WAS medium`:                                        both,
		`priority WAS NOT high`:                                      b.Key,
		`priority WAS IN (high, highest)`:                            a.Key,
		`priority WAS NOT IN (high, highest)`:                        b.Key,
		`priority WAS high BY currentUser()`:                         a.Key,
		`priority WAS high BY bob`:                                   "",
		`priority WAS high AFTER -1h`:                                a.Key,
		`priority WAS high BEFORE -1h`:                               "",
		`priority CHANGED`:                                           a.Key,
		`priority CHANGED FROM high TO low`:                          a.Key,
		`priority CHANGED FROM low TO high`:                          "",
		`priority CHANGED DURING (-1d, now()) AND assignee IS EMPTY`: a.Key,
		`assignee WAS currentUser()`:                                 a.Key,
		`assignee WAS EMPTY`:                                         both,
		`status WAS "To Do"`:                                         both,
		`status CHANGED`:                                             "",
	} {
		if got := find(op, q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
		if got := find(other, q); got != "" {
			t.Errorf("another tenant, %s: %q", q, got)
		}
	}
	for _, q := range []string{`summary WAS x`, `priority WAS`, `priority CHANGED DURING -1d`, `priority WAS high FROM low`, `key IN openSprints()`, `assignee = membersOf()`} {
		h.call(op, "POST", "/api/work/search", map[string]any{"wql": q}, 400)
	}

	// Links, watching and votes.
	links := decode[[]LinkType](t, h.call(op, "GET", "/api/work/link-types", nil, 200))
	blocks := links[slices.IndexFunc(links, func(l LinkType) bool { return strings.EqualFold(l.Outward, "blocks") })]
	ids := map[string]string{a.Key: a.ID, b.Key: b.ID}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_links(id,tenant_id,type_id,source_id,target_id) VALUES($1,1,$2,$3,$4)`, platform.ID(), blocks.ID, ids[a.Key], ids[b.Key]); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `DELETE FROM work_watchers`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_watchers(issue_id,user_id,tenant_id) VALUES($1,$2,1)`, b.ID, op.id); err != nil {
		t.Fatal(err)
	}
	team := platform.ID()
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_teams(id,name,tenant_id) VALUES($1,'Crew',1)`, team); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_team_members(team_id,user_id,tenant_id) VALUES($1,$2,1)`, team, op.id); err != nil {
		t.Fatal(err)
	}
	group := platform.ID()
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_groups(id,name,tenant_id) VALUES($1,'Closed Circle',1)`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_group_members(group_id,user_id,tenant_id) VALUES($1,$2,1)`, group, op.id); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]string{
		`key IN linkedIssues("` + a.Key + `")`:              b.Key,
		`key IN linkedIssues("` + a.Key + `", "blocks")`:    b.Key,
		`key IN linkedIssues("` + b.Key + `", "blocks")`:    "",
		`key IN linkedIssues("` + b.Key + `")`:              a.Key,
		`key IN (watchedIssues(), ` + a.Key + `)`:           both,
		`key NOT IN watchedIssues() AND project = WAS`:      a.Key,
		`key IN votedIssues()`:                              "",
		`key IN myApprovals() OR key IN pendingApprovals()`: "",
		`reporter = membersOf("crew")`:                      both,
		`reporter != membersOf(Crew)`:                       "",
		`reporter IN membersOf("Closed Circle")`:            both,
		`watcher = membersOf(Crew)`:                         b.Key,
		`fixVersion = unreleasedVersions()`:                 "",
		`sprint = futureSprints()`:                          "",
	} {
		if got := find(op, q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	// Bob may browse the project, so only the group keeps them out.
	rules := decode[Rules](t, h.call(op, "GET", "/api/work/projects/WAS/rules", nil, 200))
	h.call(op, "PUT", "/api/work/projects/WAS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: append(rules.Rules, Rule{PrincipalKind: "user", PrincipalID: bob.id, Permissions: []string{"browse"}})}, 200)
	// A group's members are not told to people outside it.
	if got := find(bob, `reporter = membersOf("Closed Circle")`); got != "" {
		t.Errorf("a group read from outside: %q", got)
	}
	if got := find(bob, `reporter = membersOf(Crew)`); got != both {
		t.Errorf("a team: %q", got)
	}
}

func TestReadWQL(t *testing.T) {
	for in, want := range map[string]string{
		"assignee = currentUser()":                 "assignee = currentUser()",
		"```wql\nstatus = Done\nORDER BY key\n```": "status = Done ORDER BY key",
		" `priority = high` ":                      "priority = high",
	} {
		if got := readWQL(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for q, want := range map[string]string{
		"status WAS ": "value", "status CHANGED ": "past", "status CHANGED FROM ": "value", "status WAS Done BY ": "value", "status WAS NOT ": "value", "assignee IN (a) ORDER BY ": "order",
	} {
		kind, field, _, _ := suggestAt(q, len(q))
		if kind != want {
			t.Errorf("%q: %s, want %s", q, kind, want)
		}
		if strings.HasSuffix(q, "WAS ") && field != "status" {
			t.Errorf("%q: field %q", q, field)
		}
	}
}

// TestAskSearch turns a sentence into a query: the model gets the names the
// person may see and no issue, and its answer is only checked, not run.
func TestAskSearch(t *testing.T) {
	h := newHarness(t)
	op, other := h.person("ada", "operator", ""), h.person("eve", "operator", "2")
	h.call(op, "POST", "/api/work/projects", map[string]any{"key": "ASK", "name": "Ask Me", "template": "software"}, 201)
	h.call(op, "POST", "/api/work/ai/search", map[string]any{"text": "my issues"}, 404)
	answer, prompt := "```\nassignee = currentUser() AND project = ASK\n```", ""
	h.m.AI = func(_ context.Context, _ platform.User, q AIRequest) (AIAnswer, error) {
		prompt = q.Prompt(false)
		return AIAnswer{Text: answer, Model: "test"}, nil
	}
	allowed := false
	h.m.AIAllowed = func(_ context.Context, _ platform.User, capability, _, _ string) bool {
		return allowed && capability == "explain"
	}
	if x := decode[AIHelpers](t, h.call(op, "GET", "/api/work/ai/search", nil, http.StatusOK)); len(x.Helpers) != 0 {
		t.Fatalf("offered without permission: %v", x.Helpers)
	}
	allowed = true
	if x := decode[AIHelpers](t, h.call(op, "GET", "/api/work/ai/search", nil, http.StatusOK)); len(x.Helpers) != 1 {
		t.Fatalf("not offered: %v", x.Helpers)
	}
	res := decode[AskSearchResult](t, h.call(op, "POST", "/api/work/ai/search", map[string]any{"text": "my issues in Ask Me"}, 200))
	if res.WQL != "assignee = currentUser() AND project = ASK" || res.Problem != "" || !strings.Contains(prompt, "ASK (Ask Me)") {
		t.Fatalf("answer %+v, prompt %s", res, prompt)
	}
	answer = "find everything"
	if res = decode[AskSearchResult](t, h.call(op, "POST", "/api/work/ai/search", map[string]any{"text": "all"}, 200)); res.Problem == "" {
		t.Fatalf("a query that does not parse: %+v", res)
	}
	h.call(op, "POST", "/api/work/ai/search", map[string]any{"text": " "}, 400)
	h.call(other, "POST", "/api/work/ai/search", map[string]any{"text": "all"}, 200)
	if strings.Contains(prompt, "Ask Me") {
		t.Fatal("another tenant's project is in the prompt")
	}
}
