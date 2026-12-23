package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const changesUsage = "usage: wmi changes list [--from T] [--to T] [--areas A] [--server ID] [--stack NAME] [--actor NAME] [--search WORDS] [--limit N] | wmi changes related KIND:ID [--at T] [--minutes N] [--limit N] | wmi changes announce TITLE [--minutes N] [--stack NAME] [--server NAME] [--tag TAG] | wmi changes ical-token create [--kinds K] [--classes C] [--servers IDS] [--stacks IDS] | wmi changes ical-token show|revoke"

type cliChange struct {
	At      time.Time `json:"at"`
	Area    string    `json:"area"`
	Summary string    `json:"summary"`
	Actor   string    `json:"actor"`
	State   string    `json:"state"`
	Why     string    `json:"why"`
}

// listChanges prints what changed, newest first.
func (c *CLI) listChanges(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("changes list", flag.ContinueOnError)
	q := url.Values{}
	values := map[string]*string{}
	for name, about := range map[string]string{"from": "from this date or time (24 hours ago by default)", "to": "to this date or time", "areas": "areas, comma-separated, such as deployments,firewall",
		"server": "a Server's ID", "stack": "a Stack's ID or name", "actor": "who made them", "search": "words in them", "limit": "at most this many (100)"} {
		values[name] = fs.String(name, "", about)
	}
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return usageError(changesUsage)
	}
	for name, v := range values {
		if *v == "" {
			continue
		}
		if name == "search" {
			name = "q"
		}
		q.Set(name, *v)
	}
	var out struct {
		Changes []cliChange `json:"changes"`
		Hidden  int         `json:"hidden"`
		Next    string      `json:"next"`
	}
	if err = c.api(ctx, "GET", "/api/changes/timeline?"+q.Encode(), nil, &out); err != nil {
		return err
	}
	for _, x := range out.Changes {
		fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\t%s\n", x.At.Local().Format(time.DateTime), x.Area, x.Summary, x.Actor, x.State)
	}
	if len(out.Changes) == 0 {
		fmt.Fprintln(c.Stderr, "No changes found.")
	}
	if out.Hidden > 0 {
		fmt.Fprintf(c.Stderr, "%d more you may not read.\n", out.Hidden)
	}
	if out.Next != "" {
		fmt.Fprintln(c.Stderr, "There are older ones: narrow the time with --to, or raise --limit.")
	}
	return nil
}

// relatedChanges prints what changed before a problem.
func (c *CLI) relatedChanges(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("changes related", flag.ContinueOnError)
	at := fs.String("at", "", "when the problem began (RFC 3339 time; now by default)")
	minutes := fs.String("minutes", "", "how long before to look")
	limit := fs.String("limit", "", "at most this many (10)")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || !strings.Contains(rest[0], ":") {
		return usageError(changesUsage)
	}
	q := url.Values{"object": {rest[0]}}
	for name, v := range map[string]string{"at": *at, "minutes": *minutes, "limit": *limit} {
		if v != "" {
			q.Set(name, v)
		}
	}
	var out struct {
		Minutes int         `json:"minutes"`
		Changes []cliChange `json:"changes"`
		Hidden  int         `json:"hidden"`
	}
	if err = c.api(ctx, "GET", "/api/changes/related?"+q.Encode(), nil, &out); err != nil {
		return err
	}
	for _, x := range out.Changes {
		fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\n", x.At.Local().Format(time.DateTime), x.Summary, x.Actor, x.Why)
	}
	if len(out.Changes) == 0 {
		fmt.Fprintf(c.Stderr, "Nothing changed near it in the %d minutes before.\n", out.Minutes)
	} else {
		fmt.Fprintln(c.Stderr, "Likely related by time and place, not known to be the cause.")
	}
	if out.Hidden > 0 {
		fmt.Fprintf(c.Stderr, "%d more near it that you may not read.\n", out.Hidden)
	}
	return nil
}

// changes lists what changed, and manages your Change Calendar
// subscription (iCal feed).
func (c *CLI) changes(ctx context.Context, args []string) error {
	if len(args) > 0 && args[0] == "list" {
		return c.listChanges(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "related" {
		return c.relatedChanges(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "announce" {
		return c.announce(ctx, args[1:])
	}
	if len(args) < 2 || args[0] != "ical-token" {
		return usageError(changesUsage)
	}
	switch args[1] {
	case "create", "regenerate":
		fs := flag.NewFlagSet("changes ical-token create", flag.ContinueOnError)
		kinds := fs.String("kinds", "", "freezes, planned, windows, requests, overrides (comma-separated; all by default)")
		classes := fs.String("classes", "", "change classes to keep (comma-separated)")
		servers := fs.String("servers", "", "Server IDs to keep (comma-separated)")
		stacks := fs.String("stacks", "", "Stack IDs to keep (comma-separated)")
		rest, err := parse(fs, args[2:])
		if err != nil {
			return err
		}
		if len(rest) != 0 {
			return usageError(changesUsage)
		}
		var out struct {
			URL  string `json:"url"`
			Hint string `json:"hint"`
		}
		if err = c.api(ctx, "POST", "/api/changes/ical-token", nil, &out); err != nil {
			return err
		}
		feed := out.URL
		for _, p := range []struct{ name, value string }{{"kinds", *kinds}, {"classes", *classes}, {"servers", *servers}, {"stacks", *stacks}} {
			if v := strings.TrimSpace(p.value); v != "" {
				feed += "&" + p.name + "=" + url.QueryEscape(v)
			}
		}
		fmt.Fprintln(c.Stdout, feed)
		fmt.Fprintln(c.Stderr, "Shown once. Anyone with this address can read your Change Calendar: keep it secret. Any address made before is revoked.")
		return nil
	case "show", "status":
		if len(args) != 2 {
			return usageError(changesUsage)
		}
		var out struct {
			Active bool `json:"active"`
			Token  *struct {
				Hint       string     `json:"hint"`
				CreatedAt  time.Time  `json:"createdAt"`
				LastUsedAt *time.Time `json:"lastUsedAt"`
			} `json:"token"`
		}
		if err := c.api(ctx, "GET", "/api/changes/ical-token", nil, &out); err != nil {
			return err
		}
		if !out.Active || out.Token == nil {
			fmt.Fprintln(c.Stdout, "No calendar subscription.")
			return nil
		}
		used := "never"
		if out.Token.LastUsedAt != nil {
			used = out.Token.LastUsedAt.Local().Format(time.DateTime)
		}
		fmt.Fprintf(c.Stdout, "Token ending %s, made %s, last used %s.\n", out.Token.Hint, out.Token.CreatedAt.Local().Format(time.DateTime), used)
		return nil
	case "revoke":
		if len(args) != 2 {
			return usageError(changesUsage)
		}
		if err := c.api(ctx, "POST", "/api/changes/ical-token/revoke", nil, nil); err != nil {
			var apiErr *APIError
			if errors.As(err, &apiErr) && apiErr.Status == 404 {
				fmt.Fprintln(c.Stdout, "No calendar subscription to revoke.")
				return nil
			}
			return err
		}
		fmt.Fprintln(c.Stdout, "Revoked. The calendar address stops working now.")
		return nil
	}
	return usageError(changesUsage)
}
