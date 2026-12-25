package cli

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// updatesHelp lists the update proposal commands (docs/CLI.md#update-proposals).
const updatesHelp = "usage: wmi updates list [--past] | show <id> | apply <id> | close <id> | rollback <id> [--json]"

type updateProposal struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Source    string    `json:"source"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	Change    string    `json:"change"`
	URL       string    `json:"url"`
	Message   string    `json:"message"`
	UpdatedAt time.Time `json:"updatedAt"`
	Updates   []struct {
		Path  string `json:"path"`
		Where string `json:"where"`
		From  string `json:"from"`
		To    string `json:"to"`
	} `json:"updates"`
}

func (c *CLI) updates(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("updates", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	past := fs.Bool("past", false, "applied, closed and failed proposals instead of open ones")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(updatesHelp)
	}
	if rest[0] == "list" && len(rest) == 1 {
		state := "open"
		if *past {
			state = "past"
		}
		var list []updateProposal
		if err := c.api(ctx, "GET", "/api/update-bot/proposals?state="+state, nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, p := range list {
			rows = append(rows, []string{p.ID, termSafe(p.Title), termSafe(p.Source), p.Change, p.State, p.UpdatedAt.Local().Format("2006-01-02 15:04")})
		}
		c.table("ID\tUPDATE\tSOURCE\tCHANGE\tSTATE\tUPDATED", rows)
		return nil
	}
	if len(rest) != 2 {
		return usageError(updatesHelp)
	}
	path := "/api/update-bot/proposals/" + url.PathEscape(rest[1])
	switch rest[0] {
	case "show":
		var p updateProposal
		if err := c.api(ctx, "GET", path, nil, &p); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(p)
		}
		fmt.Fprintf(c.Stdout, "%s: %s\n", termSafe(p.Title), termSafe(p.State))
		if p.Message != "" {
			fmt.Fprintln(c.Stdout, termSafe(p.Message))
		}
		if p.URL != "" {
			fmt.Fprintln(c.Stdout, termSafe(p.URL))
		}
		for _, u := range p.Updates {
			fmt.Fprintf(c.Stdout, "  %s (%s)\n    %s\n    %s\n", termSafe(u.Path), termSafe(u.Where), termSafe(u.From), termSafe(u.To))
		}
		return nil
	case "apply", "close", "rollback":
		// The answer is the proposal, or the execution that does the work.
		var out struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			State string `json:"state"`
		}
		if err := c.api(ctx, "POST", path+"/"+rest[0], nil, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		if strings.HasPrefix(out.Kind, "updatebot.") {
			fmt.Fprintf(c.Stdout, "Queued as execution %s\n", termSafe(out.ID))
			return nil
		}
		fmt.Fprintf(c.Stdout, "Done: %s\n", termSafe(out.State))
		return nil
	}
	return usageError(updatesHelp)
}
