package work

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestWQLMore: the fields kept beside an issue, saved filters inside a
// query, other trackers' names, and what a person may not learn from them.
func TestWQLMore(t *testing.T) {
	h := newHarness(t)
	admin, op, bob := h.person("root", "admin", ""), h.person("ada", "operator", ""), h.person("bob", "operator", "")
	stranger := h.person("eve", "operator", "2")
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", map[string]any{"key": "OPS", "name": "Operations", "template": "software", "leadId": admin.id}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	rights := []string{"browse", "create", "edit", "comment", "assign", "transition"}
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: rights}, {PrincipalKind: "user", PrincipalID: bob.id, Permissions: rights}}}, 200)
	types := decode[[]IssueType](t, h.call(op, "GET", "/api/work/issue-types", nil, 200))
	typeOf := func(name string) string {
		return types[slices.IndexFunc(types, func(x IssueType) bool { return x.Name == name })].ID
	}
	issue := func(who person, summary, kind string, more map[string]any) Issue {
		in := map[string]any{"projectId": p.ID, "typeId": typeOf(kind), "summary": summary}
		for k, v := range more {
			in[k] = v
		}
		return decode[Issue](t, h.call(who, "POST", "/api/work/issues", in, 201))
	}
	version := func(name string) Version {
		return decode[Version](t, h.call(admin, "POST", "/api/work/projects/OPS/versions", map[string]any{"name": name}, 201))
	}
	v1, v2 := version("1.0"), version("2.0")
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE work_versions SET released=true WHERE id::text=$1`, v1.ID); err != nil {
		t.Fatal(err)
	}
	epic := issue(op, "Epic", "Epic", nil)
	a := issue(op, "First", "Task", map[string]any{"parentId": epic.Key, "originalEstimate": 240, "affectedVersionIds": []string{v1.ID}, "startDate": "2026-03-01"})
	issue(bob, "Second", "Task", map[string]any{"fixVersionIds": []string{v2.ID}})
	path := "/api/work/issues/" + a.Key
	h.call(op, "POST", path+"/comments", CommentInput{Body: "The disk is full", Visibility: "internal"}, 201)
	h.call(admin, "POST", path+"/comments", CommentInput{Body: "A secret word", Visibility: "internal", Limit: &CommentLimit{Kind: "permission", ID: "administer"}}, 201)
	day := time.Now().UTC().AddDate(0, 0, -1)
	h.call(op, "POST", path+"/worklogs", WorklogInput{Minutes: 120, StartedAt: &day, Note: "Cleaned up"}, 201)
	h.call(op, "POST", path+"/attachments?name=disk.log", "x", 201)
	h.call(bob, "POST", path+"/vote", nil, 200)
	h.call(op, "GET", path, nil, 200)

	filter := func(who person, name, wql string, shares ...Share) {
		t.Helper()
		h.call(who, "POST", "/api/work/filters", FilterInput{Name: name, WQL: wql, Shares: shares}, 201)
	}
	everyone := Share{Kind: "everyone"}
	filter(op, "Mine", "creator = currentUser() AND type = Task", everyone)
	filter(op, "Private", "type = Epic")
	filter(op, "Outer", `filter = Mine OR filter = Private`, everyone)
	filter(op, "All", "", everyone)

	find := func(who person, q string) string {
		t.Helper()
		page := decode[IssuePage](t, h.call(who, "POST", "/api/work/search", map[string]any{"wql": q + " ORDER BY key"}, 200))
		keys := []string{}
		for _, x := range page.Items {
			keys = append(keys, strings.TrimPrefix(x.Key, "OPS-"))
		}
		return strings.Join(keys, ",")
	}
	E, A, B := "1", "2", "3"
	for q, want := range map[string]string{
		`creator = ada`:                               E + "," + A,
		`creator != currentUser()`:                    B,
		`voter = bob`:                                 A,
		`votes > 0`:                                   A,
		`votes = 0`:                                   E + "," + B,
		`watchers > 5`:                                "",
		`watcher = bob AND NOT voter = bob`:           B,
		`comment ~ "disk is"`:                         A,
		`comment !~ disk AND type = Task`:             B,
		`attachments IS NOT EMPTY`:                    A,
		`attachments ~ ".log"`:                        A,
		`attachments IS EMPTY`:                        E + "," + B,
		`timeSpent >= 2h`:                             A,
		`timespent > "1h 60m"`:                        "",
		`timeSpent IS EMPTY`:                          E + "," + B,
		`originalEstimate = 4h`:                       A,
		`timeestimate <= 1d`:                          A,
		`workRatio = 50`:                              A,
		`worklogAuthor = currentUser()`:               A,
		`worklogDate >= -2d AND worklogDate < 1d`:     A,
		`worklogDate > 1d`:                            "",
		`worklogComment ~ cleaned`:                    A,
		`affectedVersion = "1.0"`:                     A,
		`affectedVersion = latestReleasedVersion()`:   A,
		`fixVersion = earliestUnreleasedVersion(OPS)`: B,
		`start <= 2026-03-01`:                         A,
		`"Start Date" = 2026-03-01`:                   A,
		`"Epic Link" = ` + epic.Key:                   A,
		`issue in childIssuesOf(` + epic.Key + `)`:    A,
		`issue in updatedBy(ada, -1d)`:                E + "," + A,
		`issue in updatedBy(ada, -9d, -8d)`:           "",
		`issue in issueHistory()`:                     A,
		`hierarchyLevel >= 1`:                         E,
		`issuetype in standardIssueTypes() AND created <= endOfYear()`:        E + "," + A + "," + B,
		`issuetype in subtaskIssueTypes()`:                                    "",
		`resolution = Unresolved`:                                             E + "," + A + "," + B,
		`level IS EMPTY`:                                                      E + "," + A + "," + B,
		`issueLinkType IS EMPTY`:                                              E + "," + A + "," + B,
		`lastViewed > -1h`:                                                    A,
		`project in projectsLeadByUser(root)`:                                 E + "," + A + "," + B,
		`project in projectsLeadByUser()`:                                     "",
		`component in componentsLeadByUser()`:                                 "",
		`sprint in activeSprints()`:                                           "",
		`requestType IS EMPTY AND organization IS EMPTY AND sla = breached()`: "",
		`filter = mine`:                                                       A,
		`filter = Outer`:                                                      E + "," + A,
		`filter != Mine`:                                                      E + "," + B,
		`filter IN (Mine, Private) AND "Original Estimate" IS EMPTY`:          E,
		`filter = All AND type = Epic`:                                        E,
		`ORDER BY votes DESC, timeSpent`:                                      "",
	} {
		if strings.HasPrefix(q, "ORDER") {
			h.call(op, "POST", "/api/work/search", map[string]any{"wql": q}, 200)
			continue
		}
		if got := find(op, q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}

	// A comment for administrators is found by them alone.
	if got := find(op, `comment ~ secret`); got != "" {
		t.Errorf("a hidden comment was found: %s", got)
	}
	if got := find(admin, `comment ~ secret`); got != A {
		t.Errorf("the administrator's comment: %q", got)
	}
	// A filter runs as the person asking, who must be able to open it.
	if got := find(bob, `filter = Mine`); got != B {
		t.Errorf("another person's own: %q", got)
	}
	if got := find(stranger, `votes >= 0`); got != "" {
		t.Errorf("another tenant: %q", got)
	}
	bad := func(who person, q, says string) {
		t.Helper()
		rec := h.call(who, "POST", "/api/work/search", map[string]any{"wql": q}, 400)
		if !strings.Contains(string(rec), says) {
			t.Errorf("%s: %s", q, string(rec))
		}
	}
	bad(stranger, `filter = All`, "no saved filter")
	bad(bob, `filter = Private`, "no saved filter")
	bad(bob, `filter = Outer`, "does not work")
	bad(op, `timeSpent > soon`, "Time is such as")
	bad(op, `sla = late()`, "no function")
	bad(op, `"Nothing Here" = breached()`, "There is no field")
	bad(op, `key in updatedBy(ada, -1d, -2d, -3d)`, "at most 3")
	bad(op, `comment = disk`, "takes ~")

	// Filters that name each other end.
	list := decode[[]Filter](t, h.call(op, "GET", "/api/work/filters", nil, 200))
	mine := list[slices.IndexFunc(list, func(f Filter) bool { return f.Name == "Mine" })]
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE work_filters SET wql='filter = Outer' WHERE id::text=$1`, mine.ID); err != nil {
		t.Fatal(err)
	}
	bad(op, `filter = Mine`, "too deeply")
}
