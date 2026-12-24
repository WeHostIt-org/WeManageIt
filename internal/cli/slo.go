package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const sloUsage = "usage: wmi slo list [--service ID] [--state S] [--json] | wmi slo show ID [--json] | wmi slo breaches [--open] [--json] | wmi slo report [--month YYYY-MM | --from DATE --to DATE] [--service ID] [--format json|csv|pdf] [--out FILE]"

type cliSLO struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ServiceName string  `json:"serviceName"`
	Target      float64 `json:"target"`
	Hidden      bool    `json:"hidden"`
	Standing    *struct {
		State            string              `json:"state"`
		Achieved         *float64            `json:"achieved"`
		BudgetRemaining  *float64            `json:"budgetRemaining"`
		RemainingMinutes *float64            `json:"remainingMinutes"`
		BurnRates        map[string]*float64 `json:"burnRates"`
		ExhaustsAt       *time.Time          `json:"exhaustsAt"`
	} `json:"standing"`
}

// sloShare writes a ratio as a percentage, or a dash when nothing is
// known.
func sloShare(v *float64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatFloat(*v*100, 'f', 3, 64) + "%"
}

func (s cliSLO) state() string {
	switch {
	case s.Hidden:
		return "hidden"
	case s.Standing == nil:
		return "unknown"
	}
	return s.Standing.State
}

// slo reads service level objectives, their error budgets and reports.
func (c *CLI) slo(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(sloUsage)
	}
	fs := flag.NewFlagSet("slo "+args[0], flag.ContinueOnError)
	asJSON, service, state, open := new(bool), new(string), new(string), new(bool)
	month, from, to, format, out := new(string), new(string), new(string), new(string), new(string)
	switch args[0] {
	case "list":
		service = fs.String("service", "", "only this inventory service's (ID)")
		state = fs.String("state", "", "healthy, low, exhausted or unknown")
		asJSON = fs.Bool("json", false, "print JSON")
	case "show":
		asJSON = fs.Bool("json", false, "print JSON")
	case "breaches":
		open = fs.Bool("open", false, "only those still going on")
		asJSON = fs.Bool("json", false, "print JSON")
	case "report":
		service = fs.String("service", "", "only this inventory service's (ID)")
		month = fs.String("month", "", "a month such as 2026-11 (this month so far by default)")
		from = fs.String("from", "", "from this date")
		to = fs.String("to", "", "to this date, included")
		format = fs.String("format", "json", "json, csv or pdf")
		out = fs.String("out", "", "write it to this file")
	default:
		return usageError(sloUsage)
	}
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if want := map[bool]int{true: 1}[args[0] == "show"]; len(rest) != want {
		return usageError(sloUsage)
	}
	q := url.Values{}
	for name, v := range map[string]string{"serviceId": *service, "state": *state, "month": *month, "from": *from, "to": *to} {
		if v != "" {
			q.Set(name, v)
		}
	}
	switch args[0] {
	case "list":
		var raw json.RawMessage
		if err = c.api(ctx, "GET", "/api/observe/slos?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var list []cliSLO
		if err = json.Unmarshal(raw, &list); err != nil {
			return err
		}
		for _, s := range list {
			var got, left *float64
			if s.Standing != nil {
				got, left = s.Standing.Achieved, s.Standing.BudgetRemaining
			}
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\ttarget %s\tachieved %s\tbudget left %s\t%s\n", s.ID, s.Name, s.state(), sloShare(&s.Target), sloShare(got), sloShare(left), s.ServiceName)
		}
		if len(list) == 0 {
			fmt.Fprintln(c.Stderr, "No SLOs found.")
		}
		return nil
	case "show":
		var raw json.RawMessage
		if err = c.api(ctx, "GET", "/api/observe/slos/"+url.PathEscape(rest[0]), nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var s cliSLO
		if err = json.Unmarshal(raw, &s); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "%s: %s\nTarget\t%s\n", s.Name, s.state(), sloShare(&s.Target))
		if s.Standing == nil {
			return nil
		}
		fmt.Fprintf(c.Stdout, "Achieved\t%s\nBudget left\t%s\n", sloShare(s.Standing.Achieved), sloShare(s.Standing.BudgetRemaining))
		if v := s.Standing.RemainingMinutes; v != nil {
			fmt.Fprintf(c.Stdout, "Minutes left\t%.1f\n", *v)
		}
		for _, w := range []string{"1h", "6h", "1d", "3d"} {
			if b := s.Standing.BurnRates[w]; b != nil {
				fmt.Fprintf(c.Stdout, "Burn rate %s\t%.2fx\n", w, *b)
			}
		}
		if s.Standing.ExhaustsAt != nil {
			fmt.Fprintf(c.Stdout, "Spent at this rate\t%s\n", s.Standing.ExhaustsAt.Local().Format(time.DateTime))
		}
		return nil
	case "breaches":
		if *open {
			q.Set("open", "1")
		}
		var raw json.RawMessage
		if err = c.api(ctx, "GET", "/api/observe/slo-breaches?"+q.Encode(), nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var list []struct {
			SLO       string     `json:"slo"`
			StartedAt time.Time  `json:"startedAt"`
			EndedAt   *time.Time `json:"endedAt"`
			Worst     float64    `json:"worst"`
		}
		if err = json.Unmarshal(raw, &list); err != nil {
			return err
		}
		for _, b := range list {
			end := "still going on"
			if b.EndedAt != nil {
				end = b.EndedAt.Local().Format(time.DateTime)
			}
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\tworst %s\n", b.StartedAt.Local().Format(time.DateTime), end, b.SLO, sloShare(&b.Worst))
		}
		if len(list) == 0 {
			fmt.Fprintln(c.Stderr, "No breaches found.")
		}
		return nil
	}
	switch strings.ToLower(*format) {
	case "json":
	case "csv":
		q.Set("format", "csv")
	case "pdf":
		if *out == "" {
			return usageError("a PDF needs --out FILE")
		}
		q.Set("format", "pdf")
	default:
		return usageError("--format is json, csv or pdf")
	}
	var raw json.RawMessage
	if err = c.api(ctx, "GET", "/api/observe/slo-reports?"+q.Encode(), nil, &raw); err != nil {
		return err
	}
	if *out != "" {
		if err = os.WriteFile(*out, raw, 0o600); err != nil {
			return err
		}
		fmt.Fprintln(c.Stderr, "Wrote "+*out+".")
		return nil
	}
	if q.Get("format") == "" {
		return c.printJSON(raw)
	}
	_, err = c.Stdout.Write(raw)
	return err
}
