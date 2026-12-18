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
	case "transitions":
		return c.workTransitions(ctx, args[1:])
	case "boards":
		return c.workBoards(ctx, args[1:])
	case "sprints":
		return c.workSprints(ctx, args[1:])
	case "rank":
		return c.workRank(ctx, args[1:])
	case "search":
		return c.workSearch(ctx, args[1:])
	case "filters":
		return c.workFilters(ctx, args[1:])
	case "notes":
		return c.workNotes(ctx, args[1:])
	case "mute", "unmute":
		return c.workMute(ctx, args[0] == "mute", args[1:])
	}
	return usageError(workUsage)
}

const workUsage = `usage: wmi work projects|issues|issue|create|comment|move|transitions|boards|sprints|rank|search|filters|notes|mute|unmute
  projects [--json]                     Projects you may browse
  issues [--project KEY] [--q TEXT] [--assignee me|none|ID] [--open] [--json]
                                        Issues, newest change first
  issue <KEY> [--json]                  One issue
  create --project KEY --type NAME --summary TEXT [--description TEXT] [--priority P]
                                        Create an issue
  comment <KEY> --body TEXT [--public]  Comment (internal unless --public)
  move <KEY> --status NAME|--transition ID [--resolution R]
                                        Change an issue's status
  transitions <KEY> [--json]            Transitions you may use now
  boards [--project KEY] [--json]       Boards you may see
  sprints <BOARD-ID> [--state S] [--json]
                                        A board's sprints
  rank <KEY> --before KEY|--after KEY   Rank an issue in its project
  search <WQL> [--filter ID] [--limit N] [--json]
                                        Issues a WQL query or a saved filter finds
  filters [--json]                      Your saved filters and those shared with you
  notes <VERSION-ID> [--json]           A version's release notes as Markdown
  mute|unmute <PROJECT>                 Stop or restart a project's notices to you`

func (c *CLI) workSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work search", flag.ContinueOnError)
	filter := fs.String("filter", "", "run a saved filter (its ID) instead")
	limit := fs.Int("limit", 50, "issues to list (1-200)")
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	wql := strings.Join(rest, " ")
	if *filter != "" {
		var f struct{ WQL string }
		if err := c.api(ctx, "GET", "/api/work/filters/"+url.PathEscape(*filter), nil, &f); err != nil {
			return err
		}
		wql = f.WQL
	}
	var page struct {
		Items []workIssueRow `json:"items"`
		Total int            `json:"total"`
	}
	if err := c.api(ctx, "POST", "/api/work/search", map[string]any{"wql": wql, "limit": *limit}, &page); err != nil {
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
	fmt.Fprintf(c.Stdout, "%d of %d issues\n", len(page.Items), page.Total)
	return nil
}

func (c *CLI) workFilters(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work filters", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID, Name, WQL, OwnerName string
		Mine                     bool
	}
	if err := c.api(ctx, "GET", "/api/work/filters", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, f := range list {
		rows = append(rows, []string{f.ID, f.Name, f.OwnerName, f.WQL})
	}
	c.table("ID\tNAME\tOWNER\tQUERY", rows)
	return nil
}

func (c *CLI) workNotes(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work notes", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi work notes <VERSION-ID> [--json]")
	}
	var notes struct {
		Version  string `json:"version"`
		Project  string `json:"project"`
		Issues   int    `json:"issues"`
		Markdown string `json:"markdown"`
	}
	if err := c.api(ctx, "GET", "/api/work/versions/"+url.PathEscape(rest[0])+"/notes", nil, &notes); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(notes)
	}
	fmt.Fprint(c.Stdout, notes.Markdown)
	return nil
}

func (c *CLI) workMute(ctx context.Context, muted bool, args []string) error {
	if len(args) != 1 {
		return usageError("usage: wmi work mute|unmute <PROJECT>")
	}
	if err := c.api(ctx, "PUT", "/api/work/projects/"+url.PathEscape(args[0])+"/mute", map[string]any{"muted": muted}, nil); err != nil {
		return err
	}
	word := "Unmuted"
	if muted {
		word = "Muted"
	}
	fmt.Fprintf(c.Stdout, "%s %s\n", word, args[0])
	return nil
}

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
	transition := fs.String("transition", "", "transition ID (wmi work transitions)")
	resolution := fs.String("resolution", "", "done, wont_do, duplicate or cannot_reproduce")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || (*status == "") == (*transition == "") {
		return usageError("usage: wmi work move <KEY> --status NAME|--transition ID [--resolution R]")
	}
	if *transition != "" {
		is, err := c.workGet(ctx, rest[0])
		if err != nil {
			return err
		}
		var out workIssueRow
		if err := c.api(ctx, "POST", "/api/work/issues/"+url.PathEscape(is.Key)+"/transition", map[string]any{"transition": *transition, "resolution": *resolution, "revision": is.Revision}, &out); err != nil {
			return err
		}
		if out.Key == "" {
			fmt.Fprintln(c.Stdout, "Waiting for an approval")
			return nil
		}
		fmt.Fprintf(c.Stdout, "%s is %s\n", termSafe(out.Key), termSafe(out.StatusName))
		return nil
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

func (c *CLI) workTransitions(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work transitions", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi work transitions <KEY> [--json]")
	}
	var out struct {
		Transitions []struct {
			ID, Name, ToName string
			Approval         bool
			Missing          []string
		} `json:"transitions"`
		Pending []struct{ TransitionName, RequestedName string } `json:"pending"`
	}
	if err := c.api(ctx, "GET", "/api/work/issues/"+url.PathEscape(rest[0])+"/transitions", nil, &out); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(out)
	}
	rows := [][]string{}
	for _, t := range out.Transitions {
		note := ""
		if t.Approval {
			note = "approval"
		}
		if len(t.Missing) > 0 {
			note = strings.TrimSpace(note + " needs " + strings.Join(t.Missing, ", "))
		}
		rows = append(rows, []string{t.ID, t.Name, t.ToName, note})
	}
	c.table("ID\tTRANSITION\tTO\tNOTE", rows)
	for _, p := range out.Pending {
		fmt.Fprintf(c.Stdout, "Waiting for approval: %s (asked by %s)\n", termSafe(p.TransitionName), termSafe(p.RequestedName))
	}
	return nil
}

func (c *CLI) workBoards(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work boards", flag.ContinueOnError)
	project := fs.String("project", "", "only this project (key)")
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct{ ID, ProjectKey, Name, Kind string }
	if err := c.api(ctx, "GET", "/api/work/boards?project="+url.QueryEscape(*project), nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, b := range list {
		rows = append(rows, []string{b.ID, b.ProjectKey, termSafe(b.Name), b.Kind})
	}
	c.table("ID\tPROJECT\tNAME\tKIND", rows)
	return nil
}

func (c *CLI) workSprints(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work sprints", flag.ContinueOnError)
	state := fs.String("state", "", "future, active or closed")
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi work sprints <BOARD-ID> [--state future|active|closed] [--json]")
	}
	var list []struct {
		ID, Name, State  string
		StartsOn, EndsOn *string
		Issues           int
		Estimate, Done   float64
	}
	if err := c.api(ctx, "GET", "/api/work/boards/"+url.PathEscape(rest[0])+"/sprints?state="+url.QueryEscape(*state), nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	day := func(s *string) string {
		if s == nil {
			return "-"
		}
		return *s
	}
	rows := [][]string{}
	for _, s := range list {
		rows = append(rows, []string{s.ID, termSafe(s.Name), s.State, day(s.StartsOn) + " to " + day(s.EndsOn), strconv.Itoa(s.Issues),
			strconv.FormatFloat(s.Done, 'f', -1, 64) + "/" + strconv.FormatFloat(s.Estimate, 'f', -1, 64)})
	}
	c.table("ID\tNAME\tSTATE\tDATES\tISSUES\tDONE/ESTIMATE", rows)
	return nil
}

func (c *CLI) workRank(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("work rank", flag.ContinueOnError)
	before := fs.String("before", "", "rank just before this issue")
	after := fs.String("after", "", "rank just after this issue")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || (*before == "") == (*after == "") {
		return usageError("usage: wmi work rank <KEY> --before KEY|--after KEY")
	}
	if err := c.api(ctx, "POST", "/api/work/issues/"+url.PathEscape(rest[0])+"/rank", map[string]string{"before": *before, "after": *after}, nil); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Ranked %s\n", termSafe(rest[0]))
	return nil
}
