package cli

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// work lists Work projects and issues, shows, creates, comments on and
// moves issues (docs/WORK.md).
func (c *CLI) work(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(workUsage)
	}
	switch args[0] {
	case "projects":
		return c.workProjects(ctx, args[1:])
	case "issues":
		return c.workIssues(ctx, args[1:])
	case "issue":
		return c.workIssue(ctx, args[1:])
	case "create":
		return c.workCreate(ctx, args[1:])
	case "comment":
		return c.workComment(ctx, args[1:])
	case "move":
		return c.workMove(ctx, args[1:])
	}
	return usageError(workUsage)
}

const workUsage = `usage: wmi work projects|issues|issue|create|comment|move
  projects [--json]                     Projects you may browse
  issues [--project KEY] [--q TEXT] [--assignee me|none|ID] [--open] [--json]
                                        Issues, newest change first
  issue <KEY> [--json]                  One issue
  create --project KEY --type NAME --summary TEXT [--description TEXT] [--priority P]
                                        Create an issue
  comment <KEY> --body TEXT [--public]  Comment (internal unless --public)
  move <KEY> --status NAME [--resolution R]
                                        Change an issue's status`

type workIssueRow struct {
	ID           string `json:"id"`
	Key          string `json:"key"`
	Summary      string `json:"summary"`
	TypeName     string `json:"typeName"`
	StatusName   string `json:"statusName"`
	Priority     string `json:"priority"`
	AssigneeName string `json:"assigneeName"`
	Revision     int    `json:"revision"`
	Description  string `json:"description"`
	ReporterName string `json:"reporterName"`
	Resolution   string `json:"resolution"`
}

func (c *CLI) workProjects(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work projects", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID, Key, Name, LeadName, Template string
		Open, Total                       int
	}
	if err := c.api(ctx, "GET", "/api/work/projects", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, p := range list {
		rows = append(rows, []string{p.Key, p.Name, p.LeadName, p.Template, strconv.Itoa(p.Open) + "/" + strconv.Itoa(p.Total)})
	}
	c.table("KEY\tNAME\tLEAD\tTEMPLATE\tOPEN/ALL", rows)
	return nil
}

func (c *CLI) workIssues(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work issues", flag.ContinueOnError)
	project := fs.String("project", "", "only this project (key)")
	q := fs.String("q", "", "an issue key or words to find")
	assignee := fs.String("assignee", "", "me, none or a person's ID")
	open := fs.Bool("open", false, "only issues not done")
	limit := fs.Int("limit", 50, "issues to list (1-200)")
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	v := url.Values{"limit": {strconv.Itoa(*limit)}}
	for k, s := range map[string]string{"project": *project, "q": *q, "assignee": *assignee} {
		if s != "" {
			v.Set(k, s)
		}
	}
	if *open {
		v.Set("category", "open")
	}
	var page struct {
		Items []workIssueRow `json:"items"`
		Total int            `json:"total"`
	}
	if err := c.api(ctx, "GET", "/api/work/issues?"+v.Encode(), nil, &page); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(page)
	}
	rows := [][]string{}
	for _, i := range page.Items {
		rows = append(rows, []string{i.Key, i.TypeName, i.StatusName, i.Priority, i.AssigneeName, i.Summary})
	}
	c.table("KEY\tTYPE\tSTATUS\tPRIORITY\tASSIGNEE\tSUMMARY", rows)
	if page.Total > len(page.Items) {
		fmt.Fprintf(c.Stdout, "%d of %d shown\n", len(page.Items), page.Total)
	}
	return nil
}

func (c *CLI) workGet(ctx context.Context, key string) (workIssueRow, error) {
	var is workIssueRow
	err := c.api(ctx, "GET", "/api/work/issues/"+url.PathEscape(key)+"?record=false", nil, &is)
	return is, err
}

func (c *CLI) workIssue(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work issue", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi work issue <KEY> [--json]")
	}
	if *asJSON {
		var raw any
		if err := c.api(ctx, "GET", "/api/work/issues/"+url.PathEscape(rest[0])+"?record=false", nil, &raw); err != nil {
			return err
		}
		return c.printJSON(raw)
	}
	is, err := c.workGet(ctx, rest[0])
	if err != nil {
		return err
	}
	t := termSafe
	fmt.Fprintf(c.Stdout, "%s  %s\n%s · %s · %s\nReporter: %s  Assignee: %s\n", t(is.Key), t(is.Summary), t(is.TypeName), t(is.StatusName), t(is.Priority), t(is.ReporterName), t(orNone(is.AssigneeName)))
	if is.Description != "" {
		// Line by line, each line stripped of what could steer the terminal.
		fmt.Fprintln(c.Stdout)
		for _, l := range strings.Split(is.Description, "\n") {
			fmt.Fprintln(c.Stdout, termSafe(l))
		}
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func (c *CLI) workCreate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work create", flag.ContinueOnError)
	project := fs.String("project", "", "project key")
	typ := fs.String("type", "Task", "issue type name")
	summary := fs.String("summary", "", "one line")
	description := fs.String("description", "", "Markdown")
	priority := fs.String("priority", "medium", "highest, high, medium, low or lowest")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if *project == "" || *summary == "" {
		return usageError("usage: wmi work create --project KEY --type NAME --summary TEXT")
	}
	var types []struct{ ID, Name string }
	if err := c.api(ctx, "GET", "/api/work/issue-types", nil, &types); err != nil {
		return err
	}
	typeID := ""
	for _, t := range types {
		if strings.EqualFold(t.Name, *typ) {
			typeID = t.ID
		}
	}
	if typeID == "" {
		return fmt.Errorf("no issue type named %q", *typ)
	}
	var is workIssueRow
	if err := c.api(ctx, "POST", "/api/work/issues", map[string]any{"projectId": *project, "typeId": typeID, "summary": *summary, "description": *description, "priority": *priority}, &is); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, termSafe(is.Key))
	return nil
}

func (c *CLI) workComment(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work comment", flag.ContinueOnError)
	body := fs.String("body", "", "Markdown")
	public := fs.Bool("public", false, "visible to customers once the service desk exists")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || *body == "" {
		return usageError("usage: wmi work comment <KEY> --body TEXT [--public]")
	}
	vis := "internal"
	if *public {
		vis = "public"
	}
	if err := c.api(ctx, "POST", "/api/work/issues/"+url.PathEscape(rest[0])+"/comments", map[string]string{"body": *body, "visibility": vis}, nil); err != nil {
		return err
	}
	fmt.Fprintln(c.Stdout, "Comment added")
	return nil
}

func (c *CLI) workMove(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work move", flag.ContinueOnError)
	status := fs.String("status", "", "status name")
	resolution := fs.String("resolution", "", "done, wont_do, duplicate or cannot_reproduce")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || *status == "" {
		return usageError("usage: wmi work move <KEY> --status NAME [--resolution R]")
	}
	var statuses []struct{ ID, Name string }
	if err := c.api(ctx, "GET", "/api/work/statuses", nil, &statuses); err != nil {
		return err
	}
	id := ""
	for _, s := range statuses {
		if strings.EqualFold(s.Name, *status) {
			id = s.ID
		}
	}
	if id == "" {
		return fmt.Errorf("no status named %q", *status)
	}
	is, err := c.workGet(ctx, rest[0])
	if err != nil {
		return err
	}
	var out workIssueRow
	if err := c.api(ctx, "POST", "/api/work/issues/"+url.PathEscape(is.Key)+"/transition", map[string]any{"statusId": id, "resolution": *resolution, "revision": is.Revision}, &out); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s is %s\n", termSafe(out.Key), termSafe(out.StatusName))
	return nil
}
