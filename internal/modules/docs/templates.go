package docs

import (
	"fmt"
	"net/http"
	"strings"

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

// runbookSteps turns a page into Runbook steps: each list item is an
// instruction (a task item a check with Done and Not Done), text under a
// heading with no list is one instruction, and headings start sections.
func runbookSteps(body string) []map[string]any {
	var steps []map[string]any
	section, heading := "", ""
	var para []string
	add := func(kind, title, text string) {
		if len(steps) >= 100 {
			return
		}
		title = strings.TrimSpace(title)
		if r := []rune(title); len(r) > 120 {
			title = string(r[:119]) + "…"
		}
		if title == "" {
			return
		}
		if len(text) > 16000 {
			text = text[:16000]
		}
		s := map[string]any{"id": fmt.Sprintf("step-%d", len(steps)+1), "kind": kind, "title": title}
		if text != "" {
			s["body"] = text
		}
		if section != "" {
			s["section"] = section
			section = ""
		}
		if kind == "check" {
			s["answers"] = []map[string]any{{"label": "Done", "pass": true}, {"label": "Not Done", "pass": false}}
		}
		steps = append(steps, s)
	}
	flush := func() {
		if t := strings.TrimSpace(strings.Join(para, "\n")); t != "" && heading != "" {
			add("instruction", heading, t)
			heading = ""
		}
		para = nil
	}
	inCode := false
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inCode = !inCode
			para = append(para, raw)
			continue
		}
		if inCode {
			para = append(para, raw)
			continue
		}
		if strings.HasPrefix(line, "#") {
			flush()
			h := strings.TrimSpace(strings.TrimLeft(line, "#"))
			if r := []rune(h); len(r) > 120 {
				h = string(r[:120])
			}
			section, heading = h, h
			continue
		}
		item, kind := listItem(line)
		if item != "" {
			para = nil
			heading = ""
			add(kind, item, "")
			continue
		}
		para = append(para, raw)
	}
	flush()
	return steps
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
	steps := runbookSteps(p.Body)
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(out)
}
