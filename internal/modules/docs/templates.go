package docs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Template is a starting text for a new page.
type Template struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Body        string `json:"body"`
}

// templates are the built-in page templates. The server onboarding one
// follows the order of the Servers screen: an onboarding key, the install
// command, approval, then monitoring, backups and access.
var templates = []Template{
	{Key: "runbook", Title: "Runbook", Description: "Steps to follow for a task or an alert, ready to turn into a Runbook.", Body: `## When to Use This

Describe the alert, request or situation this runbook is for.

## Before You Start

- Check who is on call and tell them you are starting.
- Make sure you can sign in to the systems below.

## Steps

1. First step: what to do and what you should see.
2. Second step.
3. Check that the service is healthy again.

## If It Does Not Work

Who to call, and how to roll back.
`},
	{Key: "postmortem", Title: "Incident Postmortem", Description: "What happened, the impact, the timeline and what changes now. Blameless.", Body: `## Summary

One paragraph: what happened, for how long, and who was affected.

## Impact

- Who and what was affected:
- Duration:
- Detected by:

## Timeline

| Time | What happened |
| --- | --- |
|  | First sign of the problem |
|  | Incident declared |
|  | Resolved |

## Root Cause

What made this possible, not who.

## What Went Well

-

## What We Change

- [ ] Action, owner, due date
`},
	{Key: "server-onboarding", Title: "Server Onboarding", Description: "Bring a new server under management, following the Servers screen.", Body: `## The Server

- Name:
- Purpose:
- Owner:
- Environment (production, staging, test):

## Checklist

- [ ] Create an onboarding key under Servers, Onboarding Keys, with the right tags and expiry.
- [ ] Run the install command on the server and wait for it to appear.
- [ ] Approve the server, and check its identity before you do.
- [ ] Add an uptime check for what the server serves.
- [ ] Add the server to a backup policy and run a first backup.
- [ ] Check that the server shows in Inventory with the right owner and criticality.
- [ ] Give access to the people who need it, and only them.

## Notes

Anything unusual about this server.
`},
	{Key: "change-record", Title: "Change Record", Description: "A planned change: what, why, risk, the plan and the way back.", Body: `## Change

- What changes:
- Why:
- When:
- Who carries it out:
- Who approved it:

## Risk

What could go wrong, and how likely and how bad that would be.

## Plan

1.
2.

## Rollback

How to undo the change, and when you would decide to.

## Result

What happened, and whether anything is left to do.
`},
	{Key: "faq", Title: "Customer FAQ", Description: "Questions customers ask, with short answers they can act on.", Body: `Short answers to questions we are often asked. Can't find yours? Contact us.

## Getting Started

### How do I sign in?

Answer.

### Who do I contact for help?

Answer.

## Billing

### When am I billed?

Answer.

## Service

### What happens during maintenance?

Answer.
`},
}

func templateBody(key string) (string, error) {
	for _, t := range templates {
		if t.Key == key {
			return t.Body, nil
		}
	}
	return "", refuse(400, "Unknown template; choose one of "+templateKeys())
}

func templateKeys() string {
	keys := make([]string, len(templates))
	for i, t := range templates {
		keys[i] = t.Key
	}
	return strings.Join(keys, ", ")
}

func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	platform.JSON(w, 200, templates)
}

// RunbookFromPage makes a Runbook from a page.
type RunbookFromPage struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
}

// RunbookMade is the Runbook made from a page, and what of the page did
// not fit a Runbook's limits and was left out (empty when nothing).
type RunbookMade struct {
	Runbook json.RawMessage `json:"runbook"`
	Cut     []string        `json:"cut"`
}

// Runbook limits (internal/modules/runbooks): steps, bytes of a step's
// text, of all text, and of a title or section.
const (
	rbMaxSteps = 100
	rbMaxBody  = 16 << 10
	rbMaxTotal = 256 << 10
	rbMaxTitle = 120
)

// runbookSteps turns a page into Runbook steps, keeping all of its text:
// each list item is a step (a task item a Check with Done and Not Done)
// whose text is everything up to the next item or heading (continuation
// lines, paragraphs, code, tables, callouts); text under a heading before
// any item is a step named after the heading; text before any heading or
// item is an Overview step; headings start sections (headings with nothing
// under them are joined into the next section). Code fences (``` and ~~~)
// are followed so nothing inside them is read as a heading or item.
// What does not fit the Runbook's limits is cut on character boundaries
// and named in cuts, so the dialog says what had to be left out.
func runbookSteps(body string) (steps []map[string]any, cuts []string) {
	type step struct {
		kind, title, section string
		text                 []string
	}
	var list []*step
	var cur *step
	section := ""
	var fence string
	start := func(kind, title string) {
		cur = &step{kind: kind, title: title, section: section}
		section = ""
		list = append(list, cur)
	}
	// pendingHeading is a heading nothing has come under yet.
	pendingHeading := ""
	addText := func(raw string) {
		if cur == nil {
			if strings.TrimSpace(raw) == "" {
				return
			}
			title := pendingHeading
			if title == "" {
				title = "Overview"
			}
			start("instruction", title)
			cur.kind = "heading"
			pendingHeading = ""
		}
		cur.text = append(cur.text, raw)
	}
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			addText(raw)
			continue
		}
		if f := fenceOf(line); f != "" {
			fence = f
			addText(raw)
			continue
		}
		indented := strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t")
		if !indented && strings.HasPrefix(line, "#") {
			h := strings.TrimSpace(strings.TrimRight(strings.TrimLeft(line, "#"), "#"))
			if pendingHeading != "" {
				// A heading with nothing under it joins the next one.
				h = pendingHeading + " › " + h
			}
			pendingHeading = h
			section = h
			cur = nil
			continue
		}
		if item, kind := listItem(line); item != "" {
			pendingHeading = ""
			start(kind, item)
			continue
		}
		addText(raw)
	}
	if pendingHeading != "" {
		// A last heading with nothing under it is kept as a step.
		start("instruction", pendingHeading)
	}
	total := 0
	for i, s := range list {
		if len(steps) >= rbMaxSteps {
			cuts = append(cuts, fmt.Sprintf("%d steps after the %d a Runbook holds, from “%s”", len(list)-i, rbMaxSteps, s.title))
			break
		}
		kind := s.kind
		if kind == "heading" {
			kind = "instruction"
		}
		title := s.title
		if t := cutBytes(title, rbMaxTitle); t != title {
			cuts = append(cuts, fmt.Sprintf("the end of the title of step %d “%s”", len(steps)+1, t))
			// The whole title is kept in the text.
			s.text = append([]string{title, ""}, s.text...)
			title = t
		}
		text := strings.Trim(strings.Join(s.text, "\n"), "\n")
		if strings.TrimSpace(text) == "" {
			text = ""
		}
		limit := min(rbMaxBody, rbMaxTotal-total)
		if t := cutBytes(text, limit); t != text {
			cuts = append(cuts, fmt.Sprintf("%d characters at the end of step %d “%s”", utf8.RuneCountInString(text)-utf8.RuneCountInString(t), len(steps)+1, title))
			text = t
		}
		total += len(text)
		st := map[string]any{"id": fmt.Sprintf("step-%d", len(steps)+1), "kind": kind, "title": title}
		if text != "" {
			st["body"] = text
		}
		if s.section != "" {
			sec := cutBytes(s.section, rbMaxTitle)
			if sec != s.section {
				cuts = append(cuts, fmt.Sprintf("the end of the section heading “%s”", sec))
			}
			st["section"] = sec
		}
		if kind == "check" {
			st["answers"] = []map[string]any{{"label": "Done", "pass": true}, {"label": "Not Done", "pass": false}}
		}
		steps = append(steps, st)
	}
	return steps, cuts
}

// fenceOf is the fence a line opens (three or more ` or ~), "" if none.
func fenceOf(line string) string {
	for _, c := range []string{"`", "~"} {
		if strings.HasPrefix(line, c+c+c) {
			n := len(line) - len(strings.TrimLeft(line, c))
			return line[:n]
		}
	}
	return ""
}

// cutBytes keeps at most n bytes of s, ending on a character boundary.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// listItem reads a list item's text, and whether it is a task (a check).
func listItem(line string) (string, string) {
	rest := ""
	switch {
	case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "* "), strings.HasPrefix(line, "+ "):
		rest = line[2:]
	default:
		i := 0
		for i < len(line) && i < 9 && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i == 0 || i+1 >= len(line) || (line[i] != '.' && line[i] != ')') || line[i+1] != ' ' {
			return "", ""
		}
		rest = line[i+2:]
	}
	rest = strings.TrimSpace(rest)
	if len(rest) > 3 && rest[0] == '[' && rest[2] == ']' && (rest[1] == ' ' || rest[1] == 'x' || rest[1] == 'X') {
		return strings.TrimSpace(rest[3:]), "check"
	}
	return rest, "instruction"
}

// pageRunbook creates a Runbook draft from a page, as the caller, through
// the Runbooks API, so its rights and rules apply.
func (m *Module) pageRunbook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if m.API == nil {
		platform.Error(w, 503, "Runbooks are not available")
		return
	}
	var in RunbookFromPage
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = p.Title
	}
	steps, cuts := runbookSteps(p.Body)
	if len(steps) == 0 {
		platform.Error(w, 400, "The page has no steps: write them as a list, or as text under headings")
		return
	}
	code, out, err := m.call(ctx, r, "POST", "/api/runbooks", map[string]any{
		"workspaceId": in.WorkspaceID,
		"name":        in.Name,
		"description": "Made from the Docs page " + p.Title + ".",
		"draft":       map[string]any{"steps": steps},
	})
	if err != nil {
		platform.Error(w, 502, "The Runbook could not be created")
		return
	}
	outcome := "success"
	if code >= 300 {
		outcome = "failure"
	}
	platform.Audit(m.DB, r, "docs.page.runbook", p.ID, outcome)
	if code < 300 && json.Valid(out) {
		if cuts == nil {
			cuts = []string{}
		}
		platform.JSON(w, code, RunbookMade{Runbook: out, Cut: cuts})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(out)
}
