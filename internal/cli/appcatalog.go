package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/pluginkit"
)

const catalogUsage = "usage: wmi catalog lint [dir] | index [dir] [--name N] [--serial N] | sign [dir] --key FILE | keygen --out FILE | list | installed | show <id> | import <format> <file> [compose-file] | add <app.yaml> [--replace] | sync <catalog id>"

// catalog works on app catalogs. lint, index, sign and keygen read and
// write files only and need no instance, so a catalog's own CI can run
// them; the others call the API.
func (c *CLI) catalog(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	name := fs.String("name", "", "the catalog's name")
	serial := fs.Int64("serial", 0, "the index's serial; one more than the last by itself")
	key := fs.String("key", "", "the private key file")
	out := fs.String("out", "", "the private key file to write")
	replace := fs.Bool("replace", false, "replace an app with the same id")
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError(catalogUsage)
	}
	dir := "."
	if len(rest) > 1 {
		dir = rest[1]
	}
	switch rest[0] {
	case "lint":
		_, err := c.catalogLint(dir, *asJSON)
		return err
	case "index":
		entries, err := c.catalogLint(dir, false)
		if err != nil {
			return err
		}
		last := catalogIndex(dir)
		if *name == "" {
			*name = last.Name
		}
		// Nothing changed: the same index, so a CI job can compare it.
		at := time.Now()
		if *serial == 0 {
			*serial = last.Serial + 1
			if same, err := time.Parse(time.RFC3339, last.Date); err == nil && last.Name == *name && slices.Equal(last.Apps, entries) {
				*serial, at = last.Serial, same
			}
		} else if *serial <= last.Serial {
			return fmt.Errorf("the serial has to be higher than %d", last.Serial)
		}
		raw, err := appmanifest.BuildIndex(*name, *serial, at, entries)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, appmanifest.IndexFile), raw, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Wrote %s with %d apps, serial %d.\n", appmanifest.IndexFile, len(entries), *serial)
		return nil
	case "sign":
		if *key == "" {
			return usageError(catalogUsage)
		}
		private, err := os.ReadFile(*key)
		if err != nil {
			return err
		}
		index, err := os.ReadFile(filepath.Join(dir, appmanifest.IndexFile))
		if err != nil {
			return err
		}
		sig, err := pluginkit.Sign(index, strings.TrimSpace(string(private)))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, appmanifest.SignatureFile), []byte(sig+"\n"), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Wrote "+appmanifest.SignatureFile+".")
		return nil
	case "keygen":
		if *out == "" {
			return usageError(catalogUsage)
		}
		public, private, err := pluginkit.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		// Never over an existing key, and readable by its owner only.
		f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err = f.WriteString(private + "\n"); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Wrote the private key to %s. Keep it out of the catalog.\nPublic key: %s\n", *out, public)
		return nil
	case "list", "ls":
		var list struct {
			Apps []struct {
				Source, Catalog, ID, Name, Version string
				Signed                             bool
				Warnings, Installed                int
			}
		}
		if err := c.catalogGet(ctx, "/api/app-catalog", &list, *asJSON); err != nil || *asJSON {
			return err
		}
		rows := [][]string{}
		for _, a := range list.Apps {
			rows = append(rows, []string{a.Source + "/" + a.ID, a.Name, a.Version, a.Catalog, map[bool]string{true: "yes", false: "no"}[a.Signed], fmt.Sprint(a.Warnings), fmt.Sprint(a.Installed)})
		}
		c.table("APP\tNAME\tVERSION\tCATALOG\tSIGNED\tRISKS\tINSTALLED", rows)
		return nil
	case "installed":
		var list []struct {
			ID, Name, AppName, Server, State, Version, Latest, URL string
			Health                                                 struct{ State string }
		}
		if err := c.catalogGet(ctx, "/api/app-catalog/installations", &list, *asJSON); err != nil || *asJSON {
			return err
		}
		rows := [][]string{}
		for _, i := range list {
			rows = append(rows, []string{i.ID, i.Name, i.AppName, i.Server, i.State, i.Health.State, i.Version, i.Latest, i.URL})
		}
		c.table("ID\tNAME\tAPP\tSERVER\tSTATE\tHEALTH\tVERSION\tLATEST\tADDRESS", rows)
		return nil
	case "show":
		if len(rest) != 2 {
			return usageError(catalogUsage)
		}
		var d json.RawMessage
		return c.catalogGet(ctx, "/api/app-catalog/installations/"+url.PathEscape(rest[1]), &d, true)
	case "import":
		if len(rest) < 3 || len(rest) > 4 {
			return usageError(catalogUsage)
		}
		return c.catalogImport(rest[1], rest[2:], *asJSON)
	case "add":
		if len(rest) != 2 {
			return usageError(catalogUsage)
		}
		raw, err := os.ReadFile(rest[1])
		if err != nil {
			return err
		}
		if _, err := appmanifest.Parse(raw); err != nil {
			return err
		}
		var saved struct{ ID string }
		if err := c.api(ctx, "PUT", "/api/app-catalog/apps", map[string]any{"text": string(raw), "replace": *replace}, &saved); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Added "+saved.ID+".")
		return nil
	case "sync":
		if len(rest) != 2 {
			return usageError(catalogUsage)
		}
		var s struct {
			Name, Error string
			Apps        int
		}
		if err := c.api(ctx, "POST", "/api/app-catalog/sources/"+url.PathEscape(rest[1])+"/sync", nil, &s); err != nil {
			return err
		}
		if s.Error != "" {
			return errors.New(s.Name + " could not be read: " + s.Error)
		}
		fmt.Fprintf(c.Stdout, "%s has %d apps.\n", s.Name, s.Apps)
		return nil
	}
	return usageError(catalogUsage)
}

func (c *CLI) catalogGet(ctx context.Context, path string, out any, asJSON bool) error {
	if !asJSON {
		return c.api(ctx, "GET", path, nil, out)
	}
	var raw json.RawMessage
	if err := c.api(ctx, "GET", path, nil, &raw); err != nil {
		return err
	}
	return c.printJSON(raw)
}

// catalogLint checks every app of a catalog's directory. Warnings do not
// fail it.
func (c *CLI) catalogLint(dir string, asJSON bool) ([]appmanifest.Entry, error) {
	entries, found, err := appmanifest.Lint(os.DirFS(dir))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("No apps directory in " + dir)
		}
		return nil, err
	}
	errs := 0
	for _, f := range found {
		if f.Level == "error" {
			errs++
		}
	}
	if asJSON {
		if found == nil {
			found = []appmanifest.Finding{}
		}
		if err := c.printJSON(map[string]any{"apps": len(entries), "findings": found}); err != nil {
			return nil, err
		}
	} else {
		for _, f := range found {
			fmt.Fprintf(c.Stdout, "%s: %s: %s\n", f.Path, f.Level, f.Message)
		}
		fmt.Fprintf(c.Stdout, "%d apps, %d errors, %d warnings.\n", len(entries), errs, len(found)-errs)
	}
	if errs > 0 {
		return nil, fmt.Errorf("%d errors in the catalog", errs)
	}
	return entries, nil
}

// catalogIndex reads the index there is, whose name is kept and whose
// serial the next one follows.
func catalogIndex(dir string) appmanifest.Index {
	if raw, err := os.ReadFile(filepath.Join(dir, appmanifest.IndexFile)); err == nil {
		if i, err := appmanifest.ParseIndex(raw); err == nil {
			return *i
		}
	}
	return appmanifest.Index{Name: "App Catalog"}
}

// catalogImport converts files on this computer and prints the manifests;
// what was changed or lost goes to standard error.
func (c *CLI) catalogImport(format string, files []string, asJSON bool) error {
	text := [2]string{}
	for i, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			return err
		}
		if info.Size() > appmanifest.MaxImport {
			return errors.New(f + " is too large")
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		text[i] = string(raw)
	}
	apps, skipped, err := appmanifest.Import(format, text[0], text[1])
	if err != nil {
		return err
	}
	if asJSON {
		return c.printJSON(map[string]any{"apps": apps, "skipped": skipped})
	}
	for i, a := range apps {
		if i > 0 {
			fmt.Fprintln(c.Stdout, "---")
		}
		fmt.Fprint(c.Stdout, a.Manifest)
		for _, r := range a.Report {
			if r.State != "kept" {
				fmt.Fprintf(c.Stderr, "%s: %s %s: %s\n", a.ID, r.State, r.What, r.Detail)
			}
		}
		for _, p := range a.Problems {
			fmt.Fprintf(c.Stderr, "%s: fix %s: %s\n", a.ID, p.Field, p.Message)
		}
	}
	for _, s := range skipped {
		fmt.Fprintf(c.Stderr, "%s: left out: %s\n", s.ID, s.Reason)
	}
	return nil
}
