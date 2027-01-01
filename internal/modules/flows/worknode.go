package flows

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The Work Issue node creates, changes and finds Work issues through
// Core's API, as the person the run acts as: their rights in each project
// decide, as if they had done it by hand.

var workOperations = []string{"create", "update", "transition", "comment", "link", "assign", "get", "search", "bulk", "email"}

type workIssueNode struct{}

func (workIssueNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.work", Version: 1, Title: "Work Issue", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/work-issue.md",
		Description: "Creates, updates, moves along, comments on, links, assigns, reads, searches or bulk-changes Work issues.",
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: workOperations, Required: true, Default: "create"},
			{Name: "issue", Label: "Issue", Type: "string", Description: "Key such as OPS-12, or ID; not for create, search or bulk."},
			{Name: "project", Label: "Project", Type: "string", Description: "For create and email: the project key."},
			{Name: "type", Label: "Issue type", Type: "string", Description: "For create: the type's name or ID (Task when empty)."},
			{Name: "parent", Label: "Parent", Type: "string", Description: "For create: the parent issue's key or ID, for a sub-task."},
			{Name: "summary", Label: "Summary", Type: "string"},
			{Name: "description", Label: "Description", Type: "markdown"},
			{Name: "priority", Label: "Priority", Type: "options", Options: []string{"", "highest", "high", "medium", "low", "lowest"}},
			{Name: "assignee", Label: "Assignee", Type: "string", Description: "A person's ID; empty unassigns with assign."},
			{Name: "labels", Label: "Labels", Type: "list"},
			{Name: "due", Label: "Due", Type: "string", Description: "For create and update: a day such as 2027-01-31, or days from today such as +14."},
			{Name: "transition", Label: "Transition", Type: "string", Description: "For transition: its name or ID."},
			{Name: "comment", Label: "Comment", Type: "markdown", Description: "For comment and transition."},
			{Name: "target", Label: "Linked issue", Type: "string", Description: "For link: the other issue's key or ID."},
			{Name: "linkType", Label: "Link type", Type: "string", Description: "For link: the type's name or ID (Relates when empty)."},
			{Name: "wql", Label: "WQL", Type: "string", Description: "For search and bulk."},
			{Name: "limit", Label: "Limit", Type: "number", Default: 50, Description: "For search, up to 200."},
		}}
}
func (workIssueNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (workIssueNode) Check(n *Node, problem func(string, ...any)) {
	op := paramString(n, "operation")
	if !strings.Contains(op, "{{") && !slices.Contains(workOperations, op) {
		problem("choose an operation: %s", strings.Join(workOperations, ", "))
	}
	switch op {
	case "create":
		required(n, problem, "project", "say which project")
		required(n, problem, "summary", "give the issue a summary")
	case "email":
		required(n, problem, "project", "say which project takes the mail")
	case "search", "bulk":
		if op == "bulk" {
			required(n, problem, "wql", "say which issues with a WQL query")
		}
	default:
		required(n, problem, "issue", "say which issue")
	}
	switch op {
	case "transition":
		required(n, problem, "transition", "say which transition")
	case "comment":
		required(n, problem, "comment", "write the comment")
	case "link":
		required(n, problem, "target", "say which issue to link to")
	}
}

// byNameOrID finds a named thing's ID in a list read from the API.
func byNameOrID(list []map[string]any, want string) string {
	for _, x := range list {
		if str(x["id"]) == want || strings.EqualFold(str(x["name"]), want) {
			return str(x["id"])
		}
	}
	return ""
}

// dueDay reads a day, or a number of days from now such as +14. What is
// neither goes to Work as it is, which says what is wrong with it.
func dueDay(s string, now time.Time) string {
	s = strings.TrimSpace(s)
	if days, ok := strings.CutPrefix(s, "+"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 && n <= 3650 {
			return now.UTC().AddDate(0, 0, n).Format(time.DateOnly)
		}
	}
	return s
}

func (workIssueNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	op, ref := str(p["operation"]), strings.TrimSpace(str(p["issue"]))
	issuePath := func(more ...string) string { return pathOf("api", append([]string{"work", "issues", ref}, more...)...) }
	var res map[string]any
	switch op {
	case "create":
		var types []map[string]any
		if err = r.api(ctx, u, http.MethodGet, "/api/work/issue-types", nil, &types); err != nil {
			return nil, err
		}
		want := str(p["type"])
		if want == "" {
			want = "Task"
		}
		typeID := byNameOrID(types, want)
		if typeID == "" {
			return nil, fmt.Errorf("there is no issue type %q", want)
		}
		body := map[string]any{"projectId": str(p["project"]), "typeId": typeID, "summary": str(p["summary"]), "description": str(p["description"])}
		if s := str(p["priority"]); s != "" {
			body["priority"] = s
		}
		if s := str(p["assignee"]); s != "" {
			body["assigneeId"] = s
		}
		if l := strList(p["labels"]); len(l) > 0 {
			body["labels"] = l
		}
		if s := dueDay(str(p["due"]), time.Now()); s != "" {
			body["dueDate"] = s
		}
		if s := str(p["parent"]); s != "" {
			var parent map[string]any
			if err = r.api(ctx, u, http.MethodGet, pathOf("api", "work", "issues", s), nil, &parent); err != nil {
				return nil, err
			}
			body["parentId"] = str(parent["id"])
		}
		err = r.api(ctx, u, http.MethodPost, "/api/work/issues", body, &res)
	case "update", "assign":
		var cur map[string]any
		if err = r.api(ctx, u, http.MethodGet, issuePath(), nil, &cur); err != nil {
			return nil, err
		}
		body := map[string]any{"revision": cur["revision"]}
		if op == "assign" {
			body["assigneeId"] = str(p["assignee"])
		} else {
			for k, field := range map[string]string{"summary": "summary", "description": "description", "priority": "priority", "assignee": "assigneeId"} {
				if s := str(p[k]); s != "" {
					body[field] = s
				}
			}
			if l := strList(p["labels"]); len(l) > 0 {
				body["labels"] = l
			}
			if s := dueDay(str(p["due"]), time.Now()); s != "" {
				body["dueDate"] = s
			}
		}
		err = r.api(ctx, u, http.MethodPut, issuePath(), body, &res)
	case "transition":
		err = r.api(ctx, u, http.MethodPost, issuePath("transition"), map[string]any{"transition": str(p["transition"]), "comment": str(p["comment"])}, &res)
	case "comment":
		err = r.api(ctx, u, http.MethodPost, issuePath("comments"), map[string]any{"body": str(p["comment"]), "visibility": "internal"}, &res)
	case "link":
		var types []map[string]any
		if err = r.api(ctx, u, http.MethodGet, "/api/work/link-types", nil, &types); err != nil {
			return nil, err
		}
		want := str(p["linkType"])
		if want == "" {
			want = "Relates"
		}
		typeID := byNameOrID(types, want)
		if typeID == "" {
			return nil, fmt.Errorf("there is no link type %q", want)
		}
		err = r.api(ctx, u, http.MethodPost, issuePath("links"), map[string]any{"typeId": typeID, "issueId": str(p["target"]), "direction": "outward"}, &res)
	case "get":
		err = r.api(ctx, u, http.MethodGet, issuePath(), nil, &res)
	case "email":
		// The item is a message from an Email trigger.
		msg := map[string]any{}
		if in := c.input0(); len(in) > 0 {
			for _, k := range []string{"from", "subject", "text", "messageId", "headers"} {
				msg[k] = in[0].JSON[k]
			}
		}
		err = r.api(ctx, u, http.MethodPost, pathOf("api", "work", "projects", str(p["project"]), "email"), msg, &res)
	case "search":
		limit := 50
		if l, ok := num(p["limit"]); ok {
			limit = min(max(int(l), 1), 200)
		}
		q := url.Values{"wql": {str(p["wql"])}, "limit": {strconv.Itoa(limit)}}
		var page struct {
			Items []map[string]any `json:"items"`
		}
		if err = r.api(ctx, u, http.MethodGet, "/api/work/search?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		out := make([]Item, len(page.Items))
		for i, it := range page.Items {
			out[i] = Item{JSON: it}
		}
		return one(out), nil
	case "bulk":
		body := map[string]any{"wql": str(p["wql"])}
		if s := str(p["priority"]); s != "" {
			body["priority"] = s
		}
		if v, ok := p["assignee"]; ok && v != nil {
			body["assigneeId"] = str(v)
		}
		if l := strList(p["labels"]); len(l) > 0 {
			body["addLabels"] = l
		}
		err = r.api(ctx, u, http.MethodPost, "/api/work/bulk", body, &res)
	default:
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	if err != nil {
		return nil, err
	}
	return one([]Item{{JSON: res}}), nil
}
