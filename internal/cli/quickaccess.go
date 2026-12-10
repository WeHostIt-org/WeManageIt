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

const quickAccessUsage = "usage: wmi quick-access list | add <workspace/page> [--label L] | add --view <link> --page <workspace/page> [--label L] | remove <id|workspace/page> | move <id|workspace/page> <position>"

// quickAccess manages the signed-in person's own Quick Access
// (docs/QUICK-ACCESS.md). Entries are named by id or by their page's key.
func (c *CLI) quickAccess(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("quick-access", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	label := fs.String("label", "", "your own name for the entry")
	view := fs.String("view", "", "an in-app link to pin as a view")
	page := fs.String("page", "", "the page a view belongs to")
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
