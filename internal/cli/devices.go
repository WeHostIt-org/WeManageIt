package cli

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// devicesHelp lists the device commands (docs/CLI.md#devices).
const devicesHelp = `usage: wmi devices list | show <id> | refresh <id> | policies | assets [--expiring]
  | code <name> [--profile workstation|server] [--personal] [--share <list>] [--updates] [--assist] [--core <address>]
  | patch-runs | stop-patch-run <id>`

func (c *CLI) devices(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("devices", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	profile := fs.String("profile", "workstation", "workstation or server")
	personal := fs.Bool("personal", false, "the device belongs to a person, not the company")
	share := fs.String("share", "packages,services", "what a workstation reports beyond the basics, or none")
	updates := fs.Bool("updates", false, "let Core update its packages")
	assist := fs.Bool("assist", false, "let somebody ask to see its screen")
	core := fs.String("core", "", "the address the device reaches Core on")
	expiring := fs.Bool("expiring", false, "only warranties that end soon or have ended")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(devicesHelp)
	}
	type device struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Profile    string `json:"profile"`
		State      string `json:"state"`
		System     string `json:"system"`
		User       string `json:"user"`
		Security   *int   `json:"security"`
		Violations int    `json:"violations"`
		Problem    string `json:"problem"`
	}
	show := func(list []device) {
		rows := [][]string{}
		for _, d := range list {
			waiting := "-"
			if d.Security != nil {
				waiting = strconv.Itoa(*d.Security)
			}
			rows = append(rows, []string{termSafe(d.Name), d.State, d.Profile, termSafe(d.System), termSafe(d.User), waiting, strconv.Itoa(d.Violations), d.ID})
		}
		c.table("NAME\tSTATE\tPROFILE\tSYSTEM\tUSER\tSECURITY UPDATES\tVIOLATIONS\tID", rows)
	}
	switch {
	case rest[0] == "list" && len(rest) == 1:
		var list []device
		if err := c.api(ctx, "GET", "/api/devices", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		show(list)
		return nil
	case (rest[0] == "show" || rest[0] == "refresh") && len(rest) == 2:
		method, path := "GET", "/api/devices/"+url.PathEscape(rest[1])
		if rest[0] == "refresh" {
			method, path = "POST", path+"/refresh"
		}
		if *asJSON {
			var raw any
			if err := c.api(ctx, method, path, nil, &raw); err != nil {
				return err
			}
			return c.printJSON(raw)
		}
		var d device
		if err := c.api(ctx, method, path, nil, &d); err != nil {
			return err
		}
		show([]device{d})
		if d.Problem != "" {
			fmt.Fprintln(c.Stdout, termSafe(d.Problem))
		}
		return nil
	case rest[0] == "policies" && len(rest) == 1:
		var list []struct {
			ID      string         `json:"id"`
			Name    string         `json:"name"`
			Kind    string         `json:"kind"`
			Enabled bool           `json:"enabled"`
			Counts  map[string]int `json:"counts"`
		}
		if err := c.api(ctx, "GET", "/api/devices/policies", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, p := range list {
			on := "on"
			if !p.Enabled {
				on = "off"
			}
			rows = append(rows, []string{termSafe(p.Name), p.Kind, on, strconv.Itoa(p.Counts["compliant"]), strconv.Itoa(p.Counts["violation"]), strconv.Itoa(p.Counts["unknown"])})
		}
		c.table("NAME\tKIND\tSTATE\tCOMPLIANT\tVIOLATIONS\tUNKNOWN", rows)
		return nil
	case rest[0] == "assets" && len(rest) == 1:
		var out struct {
			WarrantyDays int `json:"warrantyDays"`
			Items        []struct {
				Device      string `json:"device"`
				Owner       string `json:"owner"`
				Lifecycle   string `json:"lifecycle"`
				CostCentre  string `json:"costCentre"`
				WarrantyEnd string `json:"warrantyEnd"`
				Warranty    string `json:"warranty"`
			} `json:"items"`
		}
		if err := c.api(ctx, "GET", "/api/devices/assets", nil, &out); err != nil {
			return err
		}
		if *expiring {
			kept := out.Items[:0]
			for _, x := range out.Items {
				if x.Warranty == "ending" || x.Warranty == "ended" {
					kept = append(kept, x)
				}
			}
			out.Items = kept
		}
		if *asJSON {
			return c.printJSON(out)
		}
		rows := [][]string{}
		for _, x := range out.Items {
			rows = append(rows, []string{termSafe(x.Device), termSafe(x.Owner), termSafe(x.Lifecycle), termSafe(x.CostCentre), x.WarrantyEnd, x.Warranty})
		}
		c.table("DEVICE\tOWNER\tSTATUS\tCOST CENTRE\tWARRANTY ENDS\tWARRANTY", rows)
		return nil
	case rest[0] == "code" && len(rest) == 2:
		shares := []string{}
		for _, s := range strings.Split(*share, ",") {
			if s = strings.TrimSpace(s); s != "" && s != "none" {
				shares = append(shares, s)
			}
		}
		ownership := "company"
		if *personal {
			ownership = "personal"
		}
		var out struct {
			KeyID     string    `json:"keyId"`
			Command   string    `json:"command"`
			ExpiresAt time.Time `json:"expiresAt"`
		}
		if err := c.api(ctx, "POST", "/api/devices/codes", map[string]any{"name": rest[1], "profile": *profile, "ownership": ownership, "shares": shares, "updates": *updates, "assist": *assist, "core": *core}, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		fmt.Fprintf(c.Stdout, "Run this on the device once, before %s:\n\n%s\n\nAn administrator approves the device after that.\n", out.ExpiresAt.Local().Format("2006-01-02 15:04"), termSafe(out.Command))
		return nil
	case rest[0] == "patch-runs" && len(rest) == 1:
		var list []struct {
			ID          string         `json:"id"`
			Name        string         `json:"name"`
			Status      string         `json:"status"`
			RequestedBy string         `json:"requestedBy"`
			Counts      map[string]int `json:"counts"`
		}
		if err := c.api(ctx, "GET", "/api/devices/patch-runs", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, x := range list {
			rows = append(rows, []string{termSafe(x.Name), x.Status, strconv.Itoa(x.Counts["succeeded"]), strconv.Itoa(x.Counts["failed"]), strconv.Itoa(x.Counts["pending"]), termSafe(x.RequestedBy), x.ID})
		}
		c.table("NAME\tSTATUS\tDONE\tFAILED\tWAITING\tSTARTED BY\tID", rows)
		return nil
	case rest[0] == "stop-patch-run" && len(rest) == 2:
		if err := c.api(ctx, "POST", "/api/devices/patch-runs/"+url.PathEscape(rest[1])+"/stop", map[string]any{}, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "The run starts no more devices. Updates that already run go on.")
		return nil
	}
	return usageError(devicesHelp)
}
