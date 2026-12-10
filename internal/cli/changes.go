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

const changesUsage = "usage: wmi changes ical-token create [--kinds K] [--classes C] [--servers IDS] [--stacks IDS] | wmi changes ical-token show|revoke"

// changes manages your Change Calendar subscription (iCal feed).
func (c *CLI) changes(ctx context.Context, args []string) error {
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
