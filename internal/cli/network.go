package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"strings"
)

// networkHelp lists the network inventory commands (docs/CLI.md#network-inventory).
const networkHelp = `usage: wmi network search <address|MAC|name> | prefixes
  | reserve <prefix> --key <key> [--count <n> | --length <n>] [--dns <name>] [--minutes <n>] [--routing-domain <id>] | release <key>
  | import <file> --format wemanageit|csv|netbox|phpipam [--kind <kind>] [--preview] | export [--kind <kind> --format csv] [--json]`

func (c *CLI) network(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("network", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	key := fs.String("key", "", "a key that makes repeating the reservation safe")
	count := fs.Int("count", 0, "how many addresses")
	length := fs.Int("length", 0, "reserve a network of this length")
	dns := fs.String("dns", "", "the DNS name of the address")
	minutes := fs.Int("minutes", 0, "end the reservation after so many minutes")
	domain := fs.String("routing-domain", "", "the ID of a routing domain")
	format := fs.String("format", "", "the file's format")
	kind := fs.String("kind", "", "what the file lists, such as prefixes")
	preview := fs.Bool("preview", false, "say what would happen and keep nothing")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(networkHelp)
	}
	type object struct {
		ID     string         `json:"id"`
		Kind   string         `json:"kind"`
		Name   string         `json:"name"`
		Values map[string]any `json:"values"`
	}
	switch {
	case rest[0] == "search" && len(rest) == 2:
		var list []struct {
			object
			Where string `json:"where"`
		}
		if err := c.api(ctx, "GET", "/api/ipam/search?q="+url.QueryEscape(rest[1]), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, x := range list {
			rows = append(rows, []string{termSafe(x.Name), termSafe(x.Kind), termSafe(x.Where)})
		}
		c.table("NAME\tKIND\tIN", rows)
		return nil
	case rest[0] == "prefixes" && len(rest) == 1:
		var list []struct {
			object
			Depth int     `json:"depth"`
			Used  float64 `json:"used"`
			Next  string  `json:"next"`
		}
		if err := c.api(ctx, "GET", "/api/ipam/tree?routingDomain="+url.QueryEscape(*domain), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, x := range list {
			role, _ := x.Values["role"].(string)
			rows = append(rows, []string{strings.Repeat("  ", min(max(x.Depth, 0), 32)) + termSafe(x.Name), termSafe(role), fmt.Sprintf("%.0f%%", x.Used), termSafe(x.Next)})
		}
		c.table("PREFIX\tROLE\tUSED\tNEXT FREE", rows)
		return nil
	case rest[0] == "reserve" && len(rest) == 2 && *key != "":
		var out struct {
			Key       string   `json:"key"`
			Created   bool     `json:"created"`
			Addresses []object `json:"addresses"`
			Prefixes  []object `json:"prefixes"`
		}
		in := map[string]any{"prefix": rest[1], "routingDomainId": *domain, "key": *key, "count": *count, "length": *length, "dnsName": *dns, "minutes": *minutes}
		if err := c.api(ctx, "POST", "/api/ipam/reservations", in, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		for _, x := range append(out.Addresses, out.Prefixes...) {
			fmt.Fprintln(c.Stdout, termSafe(x.Name))
		}
		return nil
	case rest[0] == "release" && len(rest) == 2:
		var out struct {
			Released int `json:"released"`
		}
		if err := c.api(ctx, "DELETE", "/api/ipam/reservations?key="+url.QueryEscape(rest[1]), nil, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		fmt.Fprintf(c.Stdout, "Released %d\n", out.Released)
		return nil
	case rest[0] == "import" && len(rest) == 2 && *format != "":
		content, err := c.document(rest[1])
		if err != nil {
			return err
		}
		var out struct {
			Created   int      `json:"created"`
			Updated   int      `json:"updated"`
			Unchanged int      `json:"unchanged"`
			Skipped   []string `json:"skipped"`
		}
		if err := c.api(ctx, "POST", "/api/ipam/import", map[string]any{"format": *format, "kind": *kind, "content": content, "preview": *preview}, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		what := "Imported"
		if *preview {
			what = "Would import"
		}
		fmt.Fprintf(c.Stdout, "%s: %d new, %d changed, %d unchanged\n", what, out.Created, out.Updated, out.Unchanged)
		for _, s := range out.Skipped {
			fmt.Fprintln(c.Stdout, "Skipped: "+termSafe(s))
		}
		return nil
	case rest[0] == "export" && len(rest) == 1:
		f := *format
		if f == "" {
			f = "json"
		}
		var b json.RawMessage
		if err := c.api(ctx, "GET", "/api/ipam/export?format="+url.QueryEscape(f)+"&kind="+url.QueryEscape(*kind), nil, &b); err != nil {
			return err
		}
		_, err = c.Stdout.Write(b)
		return err
	}
	return usageError(networkHelp)
}
