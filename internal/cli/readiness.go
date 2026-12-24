package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

const readinessUsage = "usage: wmi readiness list [--team ID|none] [--tier N] [--below] [--json] | wmi readiness show SERVICE [--json] | wmi readiness overview [--json] | wmi readiness export [--format csv|json] [--out FILE] | wmi readiness evaluate"

type cliCard struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	OwnerName string `json:"ownerName"`
	Tier      int    `json:"tier"`
	Score     int    `json:"score"`
	Change    *int   `json:"change"`
	Level     *struct {
		Name string `json:"name"`
	} `json:"level"`
	Checks []struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		Detail string `json:"detail"`
		Fix    string `json:"fix"`
	} `json:"checks"`
	Shortfalls []struct {
		Rule   string `json:"rule"`
		Level  string `json:"level"`
		Blocks bool   `json:"blocks"`
	} `json:"shortfalls"`
}

func (s cliCard) level() string {
	if s.Level == nil {
		return "no level"
	}
	return s.Level.Name
}

func tierName(n int) string {
	if n == 0 {
		return "no tier"
	}
	return fmt.Sprintf("tier %d", n)
}

func (c *CLI) readiness(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(readinessUsage)
	}
	fs := flag.NewFlagSet("readiness "+args[0], flag.ContinueOnError)
	asJSON, team, tier, below, format, out := new(bool), new(string), new(string), new(bool), new(string), new(string)
	switch args[0] {
	case "list":
		team = fs.String("team", "", "only this owner team's (ID, or none)")
		tier = fs.String("tier", "", "1 to 4, or 0 for services without one")
		below = fs.Bool("below", false, "only those below a rule")
		asJSON = fs.Bool("json", false, "print JSON")
	case "show", "overview":
		asJSON = fs.Bool("json", false, "print JSON")
	case "export":
		format = fs.String("format", "csv", "csv or json")
		out = fs.String("out", "", "write it to this file")
	case "evaluate":
	default:
		return usageError(readinessUsage)
	}
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if want := map[bool]int{true: 1}[args[0] == "show"]; len(rest) != want {
		return usageError(readinessUsage)
	}
	var raw json.RawMessage
	switch args[0] {
	case "list":
		q := url.Values{}
		for name, v := range map[string]string{"owner": *team, "tier": *tier, "below": map[bool]string{true: "1"}[*below]} {
			if v != "" {
				q.Set(name, v)
			}
		}
		if err = c.api(ctx, "GET", "/api/readiness/services?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var list []cliCard
		if err = json.Unmarshal(raw, &list); err != nil {
			return err
		}
		for _, s := range list {
			missing := 0
			for _, x := range s.Checks {
				if x.State == "fail" || x.State == "unknown" {
					missing++
				}
			}
			rule := ""
			if len(s.Shortfalls) > 0 {
				rule = "below " + s.Shortfalls[0].Rule
			}
			fmt.Fprintf(c.Stdout, "%s\t%s\t%d\t%s\t%s\t%s\t%d not met\t%s\n", s.ID, s.Name, s.Score, s.level(), tierName(s.Tier), s.OwnerName, missing, rule)
		}
		if len(list) == 0 {
			fmt.Fprintln(c.Stderr, "No services found.")
		}
	case "show":
		if err = c.api(ctx, "GET", "/api/readiness/services/"+url.PathEscape(rest[0]), nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var s cliCard
		if err = json.Unmarshal(raw, &s); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "%s: %d, %s, %s\n", s.Name, s.Score, s.level(), tierName(s.Tier))
		if s.Change != nil {
			fmt.Fprintf(c.Stdout, "Change in a week\t%+d\n", *s.Change)
		}
		for _, x := range s.Shortfalls {
			fmt.Fprintf(c.Stdout, "Below the rule\t%s (%s)\n", x.Rule, x.Level)
		}
		for _, x := range s.Checks {
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\n", x.State, x.Name, x.Detail, x.Fix)
		}
	case "overview":
		if err = c.api(ctx, "GET", "/api/readiness/overview", nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var o struct {
			Services    int        `json:"services"`
			Score       int        `json:"score"`
			Below       int        `json:"below"`
			CollectedAt *time.Time `json:"collectedAt"`
			Gaps        []struct {
				Name     string `json:"name"`
				Services int    `json:"services"`
				Applies  int    `json:"applies"`
			} `json:"gaps"`
			Slipped []struct {
				Name string   `json:"name"`
				From int      `json:"from"`
				To   int      `json:"to"`
				Lost []string `json:"lost"`
			} `json:"slipped"`
		}
		if err = json.Unmarshal(raw, &o); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Services\t%d\nAverage score\t%d\nBelow a rule\t%d\n", o.Services, o.Score, o.Below)
		if o.CollectedAt != nil {
			fmt.Fprintf(c.Stdout, "Collected\t%s\n", o.CollectedAt.Local().Format(time.DateTime))
		}
		for _, g := range o.Gaps {
			fmt.Fprintf(c.Stdout, "Gap\t%s\t%d of %d services\n", g.Name, g.Services, g.Applies)
		}
		for _, s := range o.Slipped {
			fmt.Fprintf(c.Stdout, "Slipped this week\t%s\t%d to %d\t%s\n", s.Name, s.From, s.To, strings.Join(s.Lost, ", "))
		}
	case "export":
		if *format != "csv" && *format != "json" {
			return usageError("--format is csv or json")
		}
		if err = c.api(ctx, "GET", "/api/readiness/export?format="+*format, nil, &raw); err != nil {
			return err
		}
		if *out != "" {
			if err = os.WriteFile(*out, raw, 0o600); err != nil {
				return err
			}
			fmt.Fprintln(c.Stderr, "Wrote "+*out+".")
			return nil
		}
		_, err = c.Stdout.Write(raw)
		return err
	case "evaluate":
		if err = c.api(ctx, "POST", "/api/readiness/evaluate", nil, &raw); err != nil {
			return err
		}
		fmt.Fprintln(c.Stderr, "Evaluated.")
	}
	return nil
}
