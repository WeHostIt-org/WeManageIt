package work

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"wemanageit/internal/platform"
)

// This file turns a sentence into a WQL query with the AI area. The model
// writes a query and nothing else: it reads no issue, and what it wrote is
// checked, shown and run as the person's own query.

// AskSearchInput is what someone looks for, in their own words.
type AskSearchInput struct {
	Text string `json:"text"`
}

// AskSearchResult is the query the model wrote. problem says why it does
// not run, for the person to correct.
type AskSearchResult struct {
	AIAnswer
	WQL     string `json:"wql"`
	Problem string `json:"problem"`
}

var fencePat = regexp.MustCompile("(?s)^```[a-zA-Z]*\\s*\n?(.*?)```")

// readWQL takes the query out of a model's answer.
func readWQL(text string) string {
	text = strings.TrimSpace(text)
	if m := fencePat.FindStringSubmatch(text); m != nil {
		text = strings.TrimSpace(m[1])
	}
	text = strings.Join(strings.Fields(strings.Trim(text, "`")), " ")
	return Cut(text, maxWQL)
}

// askPrompt describes WQL and the names this person may use in it.
func (m *Module) askPrompt(ctx context.Context, v Viewer, text string) (string, error) {
	_, seen, err := m.browsable(ctx, v)
	if err != nil {
		return "", err
	}
	names := func(sql string, args ...any) string {
		rows, err := m.DB.Query(ctx, sql, args...)
		if err != nil {
			return ""
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				out = append(out, clipRunes(s, 60))
			}
		}
		return strings.Join(out, ", ")
	}
	var projects []string
	for i, p := range seen {
		if i == 60 {
			break
		}
		projects = append(projects, p.Key+" ("+clipRunes(p.Name, 60)+")")
	}
	c, err := m.choices(ctx)
	if err != nil {
		return "", err
	}
	t := tenantOf(ctx)
	data := "Projects: " + strings.Join(projects, ", ") +
		"\nStatuses: " + names(`SELECT name FROM work_statuses WHERE tenant_id=$1 AND NOT archived AND project_id IS NULL ORDER BY position LIMIT 60`, t) +
		"\nIssue types: " + names(`SELECT name FROM work_issue_types WHERE tenant_id=$1 AND NOT archived ORDER BY position LIMIT 40`, t) +
		"\nPriorities: " + strings.Join(idsOf(c.Priorities, false), ", ") +
		"\nResolutions: " + strings.Join(idsOf(c.Resolutions, false), ", ") +
		"\nThe sentence: " + text
	return `Write one WQL query that finds what the sentence in the data asks for. Answer with the query alone, on one line, without quotes around it or any explanation.
WQL is clauses joined with AND, OR and NOT, brackets, then optionally ORDER BY field ASC or DESC.
Fields: ` + strings.Join(fieldNames(), ", ") + `. statusCategory is "To Do", "In Progress" or Done.
Operators: =, !=, ~ (contains, for summary, description and text), IN (a, b), NOT IN (a, b), IS EMPTY, IS NOT EMPTY, >, >=, <, <=. ` + strings.Join(wasFields, ", ") + ` also take WAS value and CHANGED, with FROM, TO, BY, AFTER and BEFORE.
Functions: currentUser(), membersOf("team"), openSprints(), futureSprints(), closedSprints(), releasedVersions(), unreleasedVersions(), now(), startOfDay(), startOfWeek(), startOfMonth(), startOfYear(), endOfDay(), endOfWeek(), endOfMonth(); for key: linkedIssues("KEY-1"), watchedIssues(), votedIssues(), pendingApprovals(), myApprovals().
Dates are 2026-01-31 or relative such as -7d. Quote values with spaces.
Example: assignee = currentUser() AND statusCategory != Done AND due < endOfWeek() ORDER BY priority
` + fence(data), nil
}

// askAllowed says whether the person may search in their own words.
func (m *Module) askAllowed(w http.ResponseWriter, r *http.Request) {
	v := m.viewer(r)
	out := AIHelpers{Helpers: []string{}}
	if m.AI != nil && m.AIAllowed != nil && !v.Limited && v.UserID != "" && m.AIAllowed(r.Context(), platform.CurrentUser(r), "explain", "", "") {
		out.Helpers = append(out.Helpers, "ask")
	}
	platform.JSON(w, 200, out)
}

func (m *Module) askSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if m.AI == nil || v.Limited || v.UserID == "" {
		platform.Error(w, 404, "Not found")
		return
	}
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Search")
		return
	}
	var in AskSearchInput
	if !platform.Decode(w, r, &in) {
		return
	}
	text, err := line(in.Text, 500, "The question")
	if err != nil {
		fail(w, err, "Search")
		return
	}
	if text == "" {
		platform.Error(w, 400, "Say what you look for")
		return
	}
	if err := m.allow(ctx, v.UserID, "ai-helper", aiHelpersPerMinute); err != nil {
		fail(w, err, "Search")
		return
	}
	prompt, err := m.askPrompt(ctx, v, text)
	if err != nil {
		fail(w, err, "Search")
		return
	}
	ans, err := m.AI(ctx, platform.CurrentUser(r), AIRequest{Feature: "work.ask", Capability: "explain", System: aiSystem, Prompt: func(bool) string { return prompt }, MaxTokens: 300})
	platform.Audit(m.DB, r, "work.ai.ask", "work", map[bool]string{true: "success", false: "failure"}[err == nil])
	if err != nil {
		fail(w, err, "Search")
		return
	}
	out := AskSearchResult{AIAnswer: ans, WQL: readWQL(ans.Text)}
	out.Text = ""
	s, err := m.scopeOf(ctx, nil, v)
	if err != nil {
		fail(w, err, "Search")
		return
	}
	if _, err := m.run(ctx, s, out.WQL); err != nil {
		var we *WQLError
		if !errors.As(err, &we) {
			fail(w, err, "Search")
			return
		}
		out.Problem = we.Message
	}
	platform.JSON(w, 200, out)
}
