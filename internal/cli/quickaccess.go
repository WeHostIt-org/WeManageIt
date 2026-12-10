package cli

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// quickAccessItem is one entry of GET /api/me/quick-access.
type quickAccessItem struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	PageKey       string `json:"pageKey"`
	Href          string `json:"href,omitempty"`
	Label         string `json:"label,omitempty"`
	Position      int    `json:"position"`
	HiddenByAdmin bool   `json:"hiddenByAdmin,omitempty"`
}

type quickAccessList struct {
	Items  []quickAccessItem `json:"items"`
	Limit  int               `json:"limit"`
	Recent int               `json:"recent"`
}

const quickAccessUsage = "usage: wmi quick-access list | add <workspace/page> [--label L] | add --view <link> --page <workspace/page> [--label L] | remove <id|workspace/page> | move <id|workspace/page> <position> | defaults list | defaults add <workspace/page> [--view <link>] [--label L] [--group ID | --user ID] | defaults remove <id>"

// quickAccessDefault is one entry of GET /api/quick-access/defaults.
type quickAccessDefault struct {
	ID        string `json:"id"`
	Scope     string `json:"scope"`
	ScopeID   string `json:"scopeId"`
	ScopeName string `json:"scopeName,omitempty"`
	Kind      string `json:"kind"`
	PageKey   string `json:"pageKey"`
	Href      string `json:"href,omitempty"`
	Label     string `json:"label,omitempty"`
	Position  int    `json:"position"`
}

// quickAccessDefaults manages the administrator's default favourites:
// everyone's by default, or a group's or a person's with --group or
// --user.
func (c *CLI) quickAccessDefaults(ctx context.Context, rest []string, asJSON bool, label, view, page, group, user string) error {
	if len(rest) == 0 {
		return usageError(quickAccessUsage)
	}
	var out struct {
		Defaults []quickAccessDefault `json:"defaults"`
	}
	show := func() error {
		if asJSON {
			return c.printJSON(out)
		}
		if len(out.Defaults) == 0 {
			fmt.Fprintln(c.Stdout, "No default favourites.")
			return nil
		}
		rows := [][]string{}
		for _, d := range out.Defaults {
			who := "everyone"
			if d.Scope != "instance" {
				who = d.Scope + " " + d.ScopeName
				if d.ScopeName == "" {
					who = d.Scope + " " + d.ScopeID
				}
			}
			name := d.Label
			if name == "" {
				name = d.PageKey
			}
			rows = append(rows, []string{d.ID, who, d.Kind, name, d.PageKey, d.Href})
		}
		c.table("ID\tAPPLIES TO\tKIND\tNAME\tPAGE\tLINK", rows)
		return nil
	}
	switch rest[0] {
	case "list", "ls":
		if len(rest) != 1 {
			return usageError(quickAccessUsage)
		}
		if err := c.api(ctx, "GET", "/api/quick-access/defaults", nil, &out); err != nil {
			return err
		}
		return show()
	case "add":
		if len(rest) != 2 || (group != "" && user != "") || page != "" {
			return usageError(quickAccessUsage)
		}
		body := map[string]string{"scope": "instance", "kind": "page", "pageKey": rest[1], "label": label}
		if view != "" {
			body["kind"], body["href"] = "view", view
		}
		if group != "" {
			body["scope"], body["scopeId"] = "group", group
		}
		if user != "" {
			body["scope"], body["scopeId"] = "user", user
		}
		if err := c.api(ctx, "POST", "/api/quick-access/defaults", body, &out); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Default favourite added. Each person it applies to receives it once.")
		return nil
	case "remove", "rm":
		if len(rest) != 2 {
			return usageError(quickAccessUsage)
		}
		if err := c.api(ctx, "DELETE", "/api/quick-access/defaults/"+url.PathEscape(rest[1]), nil, &out); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Default favourite removed. People who received it keep it.")
		return nil
	}
	return usageError("unknown quick-access defaults command " + rest[0])
}

// quickAccess manages the signed-in person's own Quick Access
// (docs/QUICK-ACCESS.md). Entries are named by id or by their page's key.
func (c *CLI) quickAccess(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("quick-access", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	label := fs.String("label", "", "your own name for the entry")
	view := fs.String("view", "", "an in-app link to pin as a view")
	page := fs.String("page", "", "the page a view belongs to")
	group := fs.String("group", "", "defaults: give it to this group (id)")
	user := fs.String("user", "", "defaults: give it to this person (id)")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(quickAccessUsage)
	}
	var list quickAccessList
	show := func() error {
		if *asJSON {
			return c.printJSON(list)
		}
		if len(list.Items) == 0 {
			fmt.Fprintln(c.Stdout, "Quick Access is empty. Star a page, or run wmi quick-access add <workspace/page>.")
			return nil
		}
		rows := [][]string{}
		for _, it := range list.Items {
			ws, _, _ := strings.Cut(it.PageKey, "/")
			name := it.Label
			if name == "" {
				name = it.PageKey
			}
			note := it.Href
			if it.HiddenByAdmin {
				note = strings.TrimSpace(note + " (hidden by your administrator)")
			}
			rows = append(rows, []string{it.ID, ws, strconv.Itoa(it.Position), it.Kind, name, note})
		}
		c.table("ID\tWORKSPACE\tPOSITION\tKIND\tNAME\tLINK", rows)
		fmt.Fprintf(c.Stdout, "%d of %d entries.\n", len(list.Items), list.Limit)
		return nil
	}
	// find names an entry by id, or a page entry by its key.
	find := func(ref string) (quickAccessItem, error) {
		if err := c.api(ctx, "GET", "/api/me/quick-access", nil, &list); err != nil {
			return quickAccessItem{}, err
		}
		for _, it := range list.Items {
			if it.ID == ref || (it.Kind == "page" && it.PageKey == ref) {
				return it, nil
			}
		}
		return quickAccessItem{}, fmt.Errorf("no Quick Access entry %q", ref)
	}
	switch rest[0] {
	case "defaults":
		return c.quickAccessDefaults(ctx, rest[1:], *asJSON, *label, *view, *page, *group, *user)
	case "list", "ls":
		if len(rest) != 1 {
			return usageError(quickAccessUsage)
		}
		if err = c.api(ctx, "GET", "/api/me/quick-access", nil, &list); err != nil {
			return err
		}
		return show()
	case "add":
		body := map[string]string{"kind": "page", "label": *label}
		switch {
		case *view != "" && len(rest) == 1 && *page != "":
			body["kind"], body["href"], body["pageKey"] = "view", *view, *page
		case *view == "" && len(rest) == 2:
			body["pageKey"] = rest[1]
		default:
			return usageError(quickAccessUsage)
		}
		if err = c.api(ctx, "POST", "/api/me/quick-access/items", body, &list); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Added to Quick Access.")
		return nil
	case "remove", "rm":
		if len(rest) != 2 {
			return usageError(quickAccessUsage)
		}
		it, err := find(rest[1])
		if err != nil {
			return err
		}
		if err = c.api(ctx, "DELETE", "/api/me/quick-access/items/"+url.PathEscape(it.ID), nil, &list); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Removed from Quick Access.")
		return nil
	case "move", "mv":
		if len(rest) != 3 {
			return usageError(quickAccessUsage)
		}
		position, err := strconv.Atoi(rest[2])
		if err != nil || position < 0 {
			return usageError("position must be a whole number from 0")
		}
		it, err := find(rest[1])
		if err != nil {
			return err
		}
		if err = c.api(ctx, "POST", "/api/me/quick-access/items/"+url.PathEscape(it.ID)+"/move", map[string]int{"position": position}, &list); err != nil {
			return err
		}
		return show()
	}
	return usageError("unknown quick-access command " + rest[0])
}
