package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wemanageit/internal/migrate"
)

// importer converts another tool's configuration into Resource Sync TOML.
// It reads only from the source and writes a file; nothing in WeManageIt
// changes until the file is applied through a Resource Sync.
func (c *CLI) importer(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("usage: wmi import komodo <file.toml>... | wmi import portainer --url URL (see wmi help)")
	}
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	out := fs.String("out", "", "write the TOML to this file instead of standard output")
	var mappings multi
	fs.Var(&mappings, "map", "source=environment, mapping a Komodo server or Portainer environment to a WeManageIt environment (repeatable)")
	address := fs.String("url", "", "Portainer address")
	caFile := fs.String("ca", "", "PEM CA for Portainer's certificate")
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	mapping := map[string]string{}
	for _, m := range mappings {
		from, to, ok := strings.Cut(m, "=")
		if !ok || from == "" || to == "" {
			return usageError("--map takes source=environment")
		}
		mapping[from] = to
	}
	var result migrate.Result
	var source string
	switch args[0] {
	case "komodo":
		if len(rest) == 0 {
			return usageError("usage: wmi import komodo <file.toml>... [--map server=environment]... [--out FILE]")
		}
		files := map[string][]byte{}
		for _, name := range rest {
			b, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			files[filepath.Base(name)] = b
		}
		source = "Komodo"
		if result, err = migrate.Komodo(files, mapping); err != nil {
			return err
		}
	case "portainer":
		token := c.Getenv("WMI_PORTAINER_TOKEN")
		if *address == "" || token == "" {
			return usageError("usage: WMI_PORTAINER_TOKEN=ptr_… wmi import portainer --url URL [--ca FILE] [--map environment=environment]... [--out FILE]")
		}
		// Redirects are not followed, so the API key is never sent elsewhere.
		client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		if *caFile != "" {
			pem, err := os.ReadFile(*caFile)
			if err != nil {
				return err
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return errors.New("--ca contains no PEM certificates")
			}
			client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
		}
		source = "Portainer"
		if result, err = migrate.Portainer(ctx, client, *address, token, mapping); err != nil {
			return err
		}
	default:
		return usageError("import supports komodo and portainer")
	}
	text, err := migrate.Encode(result.Document, source)
	if err != nil {
		return err
	}
	if *out == "" {
		fmt.Fprint(c.Stdout, text)
	} else if err = os.WriteFile(*out, []byte(text), 0600); err != nil {
		return err
	}
	d := result.Document
	fmt.Fprintf(c.Stderr, "Converted %d stack(s), %d deployment(s) and %d repository(ies) from %s.\n", len(d.Stacks), len(d.Deployments), len(d.Repositories), source)
	if len(result.Notes) > 0 {
		fmt.Fprintln(c.Stderr, "Review before applying:")
		for _, n := range result.Notes {
			fmt.Fprintln(c.Stderr, "  - "+n)
		}
	}
	return nil
}
