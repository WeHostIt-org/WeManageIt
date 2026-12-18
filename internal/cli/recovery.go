package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// recoveryHelp lists the read-only recovery commands (docs/CLI.md#recovery).
// Runs and drills are started, approved and decided in the app: the CLI
// reads them.
const recoveryHelp = "usage: wmi recovery overview | plans | runs [--plan ID] [--kind live|drill] [--active] | run <id> | drills [--plan ID] | report [--quarter 2026-Q4] [--format text|json|csv|pdf] [--out FILE]"

// Plain shapes of the recovery API: the client does not import the server
// module (see cmd/wmi/deps_test.go).
type (
	recoveryOverview struct {
		Readiness struct {
			Score    *float64 `json:"score"`
			Services int      `json:"services"`
		} `json:"readiness"`
		Counts      map[string]int `json:"counts"`
		CollectedAt *time.Time     `json:"collectedAt"`
		Stale       bool           `json:"stale"`
		Problems    []string       `json:"problems"`
	}
	recoveryPlan struct {
		ID               string    `json:"id"`
		Name             string    `json:"name"`
		PublishedVersion int       `json:"publishedVersion"`
		Pending          bool      `json:"pending"`
		Changed          bool      `json:"changed"`
		UpdatedAt        time.Time `json:"updatedAt"`
	}
	recoveryRun struct {
		ID         string     `json:"id"`
		PlanName   string     `json:"planName"`
		Kind       string     `json:"kind"`
		State      string     `json:"state"`
		Mode       string     `json:"mode"`
		StartedBy  string     `json:"startedBy"`
		CreatedAt  time.Time  `json:"createdAt"`
		FinishedAt *time.Time `json:"finishedAt"`
		Steps      int        `json:"steps"`
		Done       int        `json:"done"`
	}
	recoveryRunView struct {
		recoveryRun
		Outcome       string `json:"outcome"`
		RecordProblem string `json:"recordProblem"`
		Next          struct {
			Text string `json:"text"`
		} `json:"next"`
		Steps []struct {
			Title   string `json:"title"`
			Type    string `json:"type"`
			Stage   string `json:"stage"`
			State   string `json:"state"`
			Message string `json:"message"`
		} `json:"steps"`
	}
	recoveryDrillResult struct {
		PlanName   string    `json:"planName"`
		Name       string    `json:"name"`
		Counted    bool      `json:"counted"`
		Why        string    `json:"why"`
		RTOMinutes int       `json:"rtoMinutes"`
		RTOSeconds *int64    `json:"rtoSeconds"`
		RPOMinutes int       `json:"rpoMinutes"`
		RPOSeconds *int64    `json:"rpoSeconds"`
		At         time.Time `json:"at"`
	}
	recoveryReport struct {
		Quarter    string `json:"quarter"`
		Truncated  bool   `json:"truncated"`
		DrillsOnly bool   `json:"drillsOnly"`
		Summary    struct {
			Drills, DrillsSucceeded, LiveRuns, Results              int
			WithinRTO, OverRTO, WithinRPO, OverRPO                  int
			ServicesDrilled, ServicesWithObjectives, RecordProblems int
		} `json:"summary"`
		Gaps []struct {
			Kind    string `json:"kind"`
			Subject string `json:"subject"`
			Text    string `json:"text"`
		} `json:"gaps"`
		Trend []struct {
			Quarter   string `json:"quarter"`
			Drills    int    `json:"drills"`
			Results   int    `json:"results"`
			WithinRTO int    `json:"withinRto"`
			JudgedRTO int    `json:"judgedRto"`
			WithinRPO int    `json:"withinRpo"`
			JudgedRPO int    `json:"judgedRpo"`
		} `json:"trend"`
	}
)

func (c *CLI) recovery(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("recovery", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	plan := fs.String("plan", "", "only this plan's runs or drill results")
	kind := fs.String("kind", "", "live or drill")
	active := fs.Bool("active", false, "only runs that have not ended")
	quarter := fs.String("quarter", "", "the report's quarter, such as 2026-Q4 (this quarter by default)")
	format := fs.String("format", "text", "report: text, json, csv or pdf")
	out := fs.String("out", "", "report: save to FILE")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(recoveryHelp)
	}
	switch rest[0] {
	case "overview":
		var o recoveryOverview
		if err := c.api(ctx, "GET", "/api/recovery/overview", nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o)
		}
		score := "not known"
		if o.Readiness.Score != nil {
			score = fmt.Sprintf("%.0f", *o.Readiness.Score)
		}
		fmt.Fprintf(c.Stdout, "Readiness: %s of 100 over %d services\n", score, o.Readiness.Services)
		for _, k := range []string{"protected", "partial", "none", "unknown", "rpoBreached", "untested"} {
			fmt.Fprintf(c.Stdout, "  %-12s %d\n", k, o.Counts[k])
		}
		if o.Stale {
			fmt.Fprintln(c.Stdout, "The facts are stale: collect them again in the app.")
		}
		return nil
	case "plans":
		var o struct{ Plans []recoveryPlan }
		if err := c.api(ctx, "GET", "/api/recovery/plans?limit=500", nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o.Plans)
		}
		rows := [][]string{}
		for _, p := range o.Plans {
			ver := "draft"
			if p.PublishedVersion > 0 {
				ver = "v" + strconv.Itoa(p.PublishedVersion)
			}
			if p.Pending {
				ver += " (publish waiting)"
			}
			rows = append(rows, []string{p.ID, p.Name, ver, p.UpdatedAt.Local().Format("2006-01-02 15:04")})
		}
		c.table("ID\tPLAN\tVERSION\tUPDATED", rows)
		return nil
	case "runs":
		q := url.Values{"limit": {"200"}}
		if *plan != "" {
			q.Set("plan", *plan)
		}
		if *kind != "" {
			q.Set("kind", *kind)
		}
		if *active {
			q.Set("active", "true")
		}
		var o struct{ Runs []recoveryRun }
		if err := c.api(ctx, "GET", "/api/recovery/runs?"+q.Encode(), nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o.Runs)
		}
		rows := [][]string{}
		for _, r := range o.Runs {
			rows = append(rows, []string{r.ID, r.PlanName, r.Kind, r.State, fmt.Sprintf("%d/%d", r.Done, r.Steps), r.StartedBy, r.CreatedAt.Local().Format("2006-01-02 15:04")})
		}
		c.table("ID\tPLAN\tKIND\tSTATE\tSTEPS\tSTARTED BY\tCREATED", rows)
		return nil
	case "run":
		if len(rest) != 2 {
			return usageError(recoveryHelp)
		}
		var r recoveryRunView
		if err := c.api(ctx, "GET", "/api/recovery/runs/"+url.PathEscape(rest[1]), nil, &r); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(r)
		}
		fmt.Fprintf(c.Stdout, "%s (%s): %s, %d of %d steps done\n", termSafe(r.PlanName), termSafe(r.Kind), termSafe(r.State), r.Done, len(r.Steps))
		if r.Outcome != "" {
			fmt.Fprintln(c.Stdout, termSafe(r.Outcome))
		}
		if r.Next.Text != "" {
			fmt.Fprintln(c.Stdout, "Next: "+termSafe(r.Next.Text))
		}
		if r.RecordProblem != "" {
			fmt.Fprintln(c.Stdout, "Record problem: "+termSafe(r.RecordProblem))
		}
		rows := [][]string{}
		for _, s := range r.Steps {
			rows = append(rows, []string{s.Stage, s.Title, s.Type, s.State, oneLine(s.Message, 80)})
		}
		c.table("STAGE\tSTEP\tTYPE\tSTATE\tMESSAGE", rows)
		return nil
	case "drills":
		q := url.Values{"limit": {"200"}}
		if *plan != "" {
			q.Set("plan", *plan)
		}
		var o struct{ Results []recoveryDrillResult }
		if err := c.api(ctx, "GET", "/api/recovery/drill-results?"+q.Encode(), nil, &o); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(o.Results)
		}
		rows := [][]string{}
		for _, d := range o.Results {
			rto, rpo := measuredText(d.RTOSeconds, d.RTOMinutes), measuredText(d.RPOSeconds, d.RPOMinutes)
			if !d.Counted {
				rto, rpo = "not counted", oneLine(d.Why, 60)
			}
			rows = append(rows, []string{d.At.Local().Format("2006-01-02 15:04"), d.PlanName, d.Name, rto, rpo})
		}
		c.table("AT\tPLAN\tSERVICE\tRECOVERY (RTO)\tDATA LOSS (RPO)", rows)
		return nil
	case "report":
		return c.recoveryReport(ctx, *quarter, *format, *out)
	}
	return usageError(recoveryHelp)
}

// recoveryReport prints a quarter's report, or saves it as JSON, CSV or
// PDF.
func (c *CLI) recoveryReport(ctx context.Context, quarter, format, out string) error {
	q := url.Values{}
	if quarter != "" {
		q.Set("quarter", quarter)
	}
	switch format {
	case "text":
		var rep recoveryReport
		if err := c.api(ctx, "GET", "/api/recovery/reports/quarter?"+q.Encode(), nil, &rep); err != nil {
			return err
		}
		s := rep.Summary
		fmt.Fprintf(c.Stdout, "Recovery report %s\n", termSafe(rep.Quarter))
		if rep.Truncated {
			fmt.Fprintln(c.Stdout, "Truncated: the quarter held more runs or drill results than one report reads; the newest are counted.")
		}
		if rep.DrillsOnly {
			fmt.Fprintln(c.Stdout, "Drills only: live runs are left out.")
		}
		fmt.Fprintf(c.Stdout, "Drills: %d (%d succeeded). Live runs: %d. Counted results: %d.\n", s.Drills, s.DrillsSucceeded, s.LiveRuns, s.Results)
		fmt.Fprintf(c.Stdout, "Within RTO: %d of %d. Within RPO: %d of %d. Services drilled: %d of %d with objectives.\n",
			s.WithinRTO, s.WithinRTO+s.OverRTO, s.WithinRPO, s.WithinRPO+s.OverRPO, s.ServicesDrilled, s.ServicesWithObjectives)
		if s.RecordProblems > 0 {
			fmt.Fprintf(c.Stdout, "Runs whose record was changed: %d.\n", s.RecordProblems)
		}
		rows := [][]string{}
		for _, t := range rep.Trend {
			rows = append(rows, []string{t.Quarter, strconv.Itoa(t.Drills), strconv.Itoa(t.Results), share(t.WithinRTO, t.JudgedRTO), share(t.WithinRPO, t.JudgedRPO)})
		}
		fmt.Fprintln(c.Stdout)
		c.table("QUARTER\tDRILLS\tRESULTS\tRTO MET\tRPO MET", rows)
		rows = [][]string{}
		for _, g := range rep.Gaps {
			rows = append(rows, []string{g.Kind, g.Subject, oneLine(g.Text, 90)})
		}
		fmt.Fprintln(c.Stdout)
		c.table("GAP\tSUBJECT\tDETAIL", rows)
		return nil
	case "json", "csv", "pdf":
	default:
		return usageError(recoveryHelp)
	}
	q.Set("format", format)
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", cfg.URL+"/api/recovery/reports/quarter?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("User-Agent", "wmi-cli")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		return &APIError{Status: res.StatusCode, Message: strings.TrimSpace(string(body))}
	}
	if out == "" {
		if format == "pdf" {
			return usageError("a PDF is saved with --out FILE")
		}
		// What the server sent goes to the terminal line by line, without
		// the characters that steer it.
		lines := strings.Split(string(body), "\n")
		for i, l := range lines {
			lines[i] = termSafe(l)
		}
		body = []byte(strings.Join(lines, "\n"))
		_, err = c.Stdout.Write(body)
		return err
	}
	if err := os.WriteFile(out, body, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Saved %s.\n", out)
	return nil
}

func measuredText(seconds *int64, objective int) string {
	if seconds == nil {
		return "-"
	}
	s := (time.Duration(*seconds) * time.Second).String()
	if objective > 0 {
		s += " of " + (time.Duration(objective) * time.Minute).String()
	}
	return s
}

func share(n, of int) string {
	if of == 0 {
		return "-"
	}
	return fmt.Sprintf("%d of %d", n, of)
}
