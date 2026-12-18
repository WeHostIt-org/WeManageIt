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

// access is Remote Access's just-in-time access (docs/REMOTE-ACCESS.md,
// "Access requests"): list requests, ask for access, use break-glass,
// cancel, and list policies (administrators).
func (c *CLI) access(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("usage: wmi access requests|request|break-glass|cancel|policies ...")
	}
	switch args[0] {
	case "requests", "list":
		return c.accessRequests(ctx, args[1:])
	case "request":
		return c.askAccess(ctx, args[1:], false)
	case "break-glass":
		return c.askAccess(ctx, args[1:], true)
	case "cancel":
		if len(args) != 2 {
			return usageError("usage: wmi access cancel <request>")
		}
		if err := c.api(ctx, "POST", "/api/remote/requests/"+url.PathEscape(args[1])+"/cancel", map[string]string{}, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Cancelled")
		return nil
	case "policies":
		return c.accessPolicies(ctx, args[1:])
	}
	return usageError("usage: wmi access requests|request|break-glass|cancel|policies ...")
}

func (c *CLI) accessRequests(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("access requests", flag.ContinueOnError)
	all := fs.Bool("all", false, "everyone's requests (administrators)")
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	path := "/api/remote/requests"
	if *all {
		path += "?scope=all"
	}
	var list []struct {
		ID             string     `json:"id"`
		Username       string     `json:"username"`
		ConnectionName string     `json:"connectionName"`
		Minutes        int        `json:"minutes"`
		BreakGlass     bool       `json:"breakGlass"`
		State          string     `json:"state"`
		Active         bool       `json:"active"`
		ExpiresAt      *time.Time `json:"expiresAt"`
		CreatedAt      time.Time  `json:"createdAt"`
	}
	if err := c.api(ctx, "GET", path, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, q := range list {
		state := q.State
		if q.Active {
			state = "active"
		}
		if q.BreakGlass {
			state += " (break-glass)"
		}
		until := ""
		if q.ExpiresAt != nil {
			until = q.ExpiresAt.Local().Format("2006-01-02 15:04")
		}
		rows = append(rows, []string{q.ConnectionName, q.Username, fmt.Sprint(q.Minutes), state, until, q.ID})
	}
	c.table("CONNECTION\tUSER\tMINUTES\tSTATE\tUNTIL\tID", rows)
	return nil
}

func (c *CLI) askAccess(ctx context.Context, args []string, breakGlass bool) error {
	name := "access request"
	if breakGlass {
		name = "access break-glass"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	minutes := fs.Int("minutes", 60, "how long, from approval")
	reason := fs.String("reason", "", "why (required)")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if breakGlass {
		// Break-glass needs a recent sign-in in a browser or the desktop app;
		// API keys and tokens are refused (docs/REMOTE-ACCESS.md).
		return errors.New("break-glass needs a recent sign-in: open Remote Access in a browser or the desktop app and choose Break Glass on the connection")
	}
	if len(rest) != 1 || strings.TrimSpace(*reason) == "" {
		return usageError("usage: wmi " + name + " <connection> --reason TEXT" + map[bool]string{false: " [--minutes N]", true: ""}[breakGlass])
	}
	list, err := c.remoteConnections(ctx)
	if err != nil {
		return err
	}
	conn, err := resolve(list, rest[0], "connection", func(r remoteConnection) (string, string) { return r.ID, r.Name })
	if err != nil {
		return err
	}
	var out struct {
		ID        string     `json:"id"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if err = c.api(ctx, "POST", "/api/remote/requests", map[string]any{"connectionId": conn.ID, "minutes": *minutes, "reason": *reason, "breakGlass": breakGlass}, &out); err != nil {
		return err
	}
	if breakGlass && out.ExpiresAt != nil {
		fmt.Fprintf(c.Stdout, "Break-glass access to %s until %s (%s). A critical alert was raised.\n", conn.Name, out.ExpiresAt.Local().Format("15:04"), out.ID)
		return nil
	}
	fmt.Fprintf(c.Stdout, "Requested access to %s (%s); an approver answers it in Approvals.\n", conn.Name, out.ID)
	return nil
}

func (c *CLI) accessPolicies(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("access policies", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID                string `json:"id"`
		Name              string `json:"name"`
		Enabled           bool   `json:"enabled"`
		ApprovalRequired  bool   `json:"approvalRequired"`
		BreakGlass        bool   `json:"breakGlass"`
		RecordingRequired bool   `json:"recordingRequired"`
		MaxMinutes        int    `json:"maxMinutes"`
	}
	if err := c.api(ctx, "GET", "/api/remote/policies", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	yes := map[bool]string{true: "yes", false: ""}
	rows := [][]string{}
	for _, p := range list {
		rows = append(rows, []string{p.Name, yes[p.Enabled], yes[p.ApprovalRequired], yes[p.BreakGlass], yes[p.RecordingRequired], fmt.Sprint(p.MaxMinutes), p.ID})
	}
	c.table("NAME\tON\tAPPROVAL\tBREAK-GLASS\tRECORDED\tMAX MIN\tID", rows)
	return nil
}
