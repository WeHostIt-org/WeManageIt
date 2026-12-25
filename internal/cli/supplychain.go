package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

// supplyChainHelp lists the supply chain commands (docs/CLI.md#supply-chain).
const supplyChainHelp = "usage: wmi supply-chain search <name|package URL> | sbom <image@sha256:...> <file> [--stack <id>] | images | vex <file> [--json]"

// maxDocument bounds a file read for the server, which takes 32 MiB.
const maxDocument = 32 << 20

// document reads a file, or standard input for -.
func (c *CLI) document(name string) (string, error) {
	in := c.Stdin
	if name != "-" {
		f, err := os.Open(name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		in = f
	}
	b, err := io.ReadAll(io.LimitReader(in, maxDocument+1))
	if err == nil && len(b) > maxDocument {
		err = fmt.Errorf("%s is over 32 MiB", name)
	}
	return string(b), err
}

func (c *CLI) supplyChain(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("supply-chain", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	stack := fs.String("stack", "", "the ID of the Stack the image is for")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(supplyChainHelp)
	}
	switch {
	case rest[0] == "search" && len(rest) == 2:
		key := "q"
		if strings.HasPrefix(rest[1], "pkg:") {
			key = "purl"
		}
		var out struct {
			Total int `json:"total"`
			Items []struct {
				Name     string   `json:"name"`
				Version  string   `json:"version"`
				PURL     string   `json:"purl"`
				Licenses []string `json:"licenses"`
				Uses     []struct {
					Server   string `json:"serverName"`
					Resource string `json:"resource"`
				} `json:"uses"`
			} `json:"items"`
		}
		if err := c.api(ctx, "GET", "/api/supply-chain/components?"+key+"="+url.QueryEscape(rest[1]), nil, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		rows := [][]string{}
		for _, i := range out.Items {
			for _, u := range i.Uses {
				rows = append(rows, []string{termSafe(i.Name), termSafe(i.Version), termSafe(u.Server), termSafe(u.Resource)})
			}
		}
		c.table("COMPONENT\tVERSION\tSERVER\tWHERE", rows)
		return nil
	case rest[0] == "images" && len(rest) == 1:
		var list []struct {
			Reference string   `json:"reference"`
			Digest    string   `json:"digest"`
			Servers   []string `json:"servers"`
			Check     *struct {
				State string `json:"state"`
			} `json:"check"`
			Base struct {
				Outdated bool `json:"outdated"`
				Retired  bool `json:"retired"`
			} `json:"base"`
		}
		if err := c.api(ctx, "GET", "/api/supply-chain/images", nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, i := range list {
			state, base := "not checked", "current"
			if i.Check != nil {
				state = i.Check.State
			}
			if i.Base.Retired {
				base = "no more updates"
			} else if i.Base.Outdated {
				base = "newer build"
			}
			rows = append(rows, []string{termSafe(i.Reference), termSafe(state), base, termSafe(strings.Join(i.Servers, ", "))})
		}
		c.table("IMAGE\tSIGNATURE\tBASE\tSERVERS", rows)
		return nil
	case rest[0] == "sbom" && len(rest) == 3:
		content, err := c.document(rest[2])
		if err != nil {
			return err
		}
		var out struct {
			ID         string `json:"id"`
			Components int    `json:"components"`
		}
		if err := c.api(ctx, "POST", "/api/supply-chain/sboms", map[string]string{"image": rest[1], "stackId": *stack, "content": content}, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		fmt.Fprintf(c.Stdout, "Saved %d components as %s\n", out.Components, termSafe(out.ID))
		return nil
	case rest[0] == "vex" && len(rest) == 2:
		content, err := c.document(rest[1])
		if err != nil {
			return err
		}
		var out struct {
			Added   int `json:"added"`
			Known   int `json:"known"`
			Skipped int `json:"skipped"`
		}
		if err := c.api(ctx, "POST", "/api/supply-chain/vex/import", map[string]string{"content": content}, &out); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(out)
		}
		fmt.Fprintf(c.Stdout, "Added %d statements; %d were known, %d name no image\n", out.Added, out.Known, out.Skipped)
		return nil
	}
	return usageError(supplyChainHelp)
}
