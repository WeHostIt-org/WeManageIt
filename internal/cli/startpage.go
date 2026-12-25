package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"time"
)

const startUsage = "usage: wmi start list | show <page id> | export <page id> | import <file.yaml> [--shared] | check <page id> | links <page id> | link <page id> --name NAME [--days N] [--addresses] | unlink <link id>"

// startPages works on Start pages (docs/START-PAGE.md).
func (c *CLI) startPages(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	name := fs.String("name", "", "the screen a wall link is for")
	days := fs.Int("days", 30, "how many days a wall link works, 1 to 90")
	addresses := fs.Bool("addresses", false, "include the tiles' addresses in a wall link")
	shared := fs.Bool("shared", false, "import as a shared page")
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	want := 2
	if len(rest) > 0 && (rest[0] == "list" || rest[0] == "ls") {
		want = 1
	}
	if len(rest) != want {
		return usageError(startUsage)
	}
	page := ""
	if want == 2 {
		page = "/api/start/pages/" + url.PathEscape(rest[1])
	}
	switch rest[0] {
	case "list", "ls":
		var o struct {
			Pages []struct {
				ID, Name string
				Shared   bool
				Tiles    int
			}
		}
		if err := c.catalogGet(ctx, "/api/start", &o, *asJSON); err != nil || *asJSON {
			return err
		}
		rows := [][]string{}
		for _, p := range o.Pages {
			who := "only you"
			if p.Shared {
				who = "shared"
			}
			rows = append(rows, []string{p.ID, p.Name, who, fmt.Sprint(p.Tiles)})
		}
		c.table("ID\tNAME\tFOR\tTILES", rows)
		return nil
	case "show":
		var p struct {
			Definition struct {
				Groups []struct {
					Name  string
					Tiles []struct{ ID, Title, URL string }
				}
			}
		}
		if err := c.catalogGet(ctx, page, &p, *asJSON); err != nil || *asJSON {
			return err
		}
		var live struct {
			Statuses map[string]struct{ State string }
			Auto     []struct{ ID, Title, URL string }
		}
		if err := c.api(ctx, "GET", page+"/live", nil, &live); err != nil {
			return err
		}
		rows := [][]string{}
		add := func(group, id, title, address string) {
			state := live.Statuses[id].State
			if state == "" {
				state = "-"
			}
			rows = append(rows, []string{group, title, state, address})
		}
		for _, g := range p.Definition.Groups {
			for _, t := range g.Tiles {
				add(g.Name, t.ID, t.Title, t.URL)
			}
		}
		for _, t := range live.Auto {
			add("Installed Apps", t.ID, t.Title, t.URL)
		}
		c.table("GROUP\tTILE\tSTATE\tADDRESS", rows)
		return nil
	case "export":
		var raw json.RawMessage
		if err := c.api(ctx, "GET", page+"/export", nil, &raw); err != nil {
			return err
		}
		_, err := c.Stdout.Write(raw)
		return err
	case "import":
		f, err := os.Open(rest[1])
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil {
			return err
		}
		if len(raw) > 1<<20 {
			return errors.New("The file is larger than 1 MiB")
		}
		var p struct{ ID, Name string }
		if err := c.api(ctx, "POST", "/api/start/import", map[string]any{"text": string(raw), "shared": *shared}, &p); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Imported %s as %s.\n", p.Name, p.ID)
		return nil
	case "check":
		var list []struct{ Title, URL, State, Detail string }
		if err := c.api(ctx, "POST", page+"/check", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows, broken := [][]string{}, 0
		for _, l := range list {
			if l.State == "failed" {
				broken++
			}
			rows = append(rows, []string{l.Title, l.State, l.Detail, l.URL})
		}
		c.table("TILE\tSTATE\tDETAIL\tADDRESS", rows)
		if broken > 0 {
			return fmt.Errorf("%d addresses do not answer", broken)
		}
		return nil
	case "links":
		var list []struct {
			ID, Name, CreatedBy string
			Addresses           bool
			ExpiresAt           time.Time
		}
		if err := c.catalogGet(ctx, page+"/links", &list, *asJSON); err != nil || *asJSON {
			return err
		}
		rows := [][]string{}
		for _, l := range list {
			rows = append(rows, []string{l.ID, l.Name, l.CreatedBy, l.ExpiresAt.Format(time.RFC3339), fmt.Sprint(l.Addresses)})
		}
		c.table("ID\tSCREEN\tMADE BY\tEXPIRES\tADDRESSES", rows)
		return nil
	case "link":
		if *name == "" {
			return usageError(startUsage)
		}
		var l struct {
			URL       string
			ExpiresAt time.Time
		}
		if err := c.api(ctx, "POST", page+"/links", map[string]any{"name": *name, "days": *days, "addresses": *addresses}, &l); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, l.URL)
		fmt.Fprintf(c.Stderr, "Works until %s. It is not shown again.\n", l.ExpiresAt.Format(time.RFC3339))
		return nil
	case "unlink":
		if err := c.api(ctx, "DELETE", "/api/start/links/"+url.PathEscape(rest[1]), nil, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Removed the wall link.")
		return nil
	}
	return usageError(startUsage)
}
