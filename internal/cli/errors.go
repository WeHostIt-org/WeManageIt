package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const errorsUsage = "usage: wmi errors projects [--json] | wmi errors sourcemaps upload FOLDER --project NAME [--release VERSION] [--prefix PATH] [--dry-run]"

// Core's own limits for one source map and for a project's (docs/ERROR-TRACKING.md).
const (
	maxSourceMap  = 16 << 20
	maxSourceMaps = 500
)

type errorProject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Events int64  `json:"events"`
}

// errorTracking reads Errors projects and uploads a build's source maps.
func (c *CLI) errorTracking(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(errorsUsage)
	}
	switch args[0] {
	case "projects":
		set := flag.NewFlagSet("errors projects", flag.ContinueOnError)
		asJSON := set.Bool("json", false, "print JSON")
		rest, err := parse(set, args[1:])
		if err != nil {
			return err
		}
		if len(rest) != 0 {
			return usageError(errorsUsage)
		}
		list, err := c.errorProjects(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, p := range list {
			rows = append(rows, []string{p.ID, p.Name, strconv.FormatInt(p.Events, 10)})
		}
		c.table("ID\tNAME\tEVENTS THIS MONTH", rows)
		return nil
	case "sourcemaps", "sourcemap":
		if len(args) > 1 && args[1] == "upload" {
			return c.uploadSourceMaps(ctx, args[2:])
		}
	}
	return usageError(errorsUsage)
}

func (c *CLI) errorProjects(ctx context.Context) ([]errorProject, error) {
	var out struct {
		Projects []errorProject `json:"projects"`
	}
	err := c.api(ctx, "GET", "/api/errors/projects", nil, &out)
	return out.Projects, err
}

// uploadSourceMaps sends every .map file below a folder, each named after
// the built file it belongs to. One that is refused does not stop the rest.
func (c *CLI) uploadSourceMaps(ctx context.Context, args []string) error {
	set := flag.NewFlagSet("errors sourcemaps upload", flag.ContinueOnError)
	project := set.String("project", "", "the project's name or ID")
	release := set.String("release", "", "the release that contains the files")
	prefix := set.String("prefix", "/", "the path the website serves the folder at")
	dry := set.Bool("dry-run", false, "only list what would be uploaded")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || *project == "" {
		return usageError(errorsUsage)
	}
	files, err := sourceMaps(rest[0], *prefix)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no .map files in %s", rest[0])
	}
	if len(files) > maxSourceMaps {
		return fmt.Errorf("%s holds %d source maps; a project keeps %d at most", rest[0], len(files), maxSourceMaps)
	}
	if *dry {
		for _, f := range files {
			fmt.Fprintln(c.Stdout, f.name)
		}
		fmt.Fprintf(c.Stdout, "%d source maps would be uploaded.\n", len(files))
		return nil
	}
	list, err := c.errorProjects(ctx)
	if err != nil {
		return err
	}
	id := ""
	for _, p := range list {
		if p.ID == *project || strings.EqualFold(p.Name, *project) {
			if id != "" {
				return fmt.Errorf("more than one project is named %q; use its ID", *project)
			}
			id = p.ID
		}
	}
	if id == "" {
		return fmt.Errorf("no Errors project %q", *project)
	}
	failed := 0
	for _, f := range files {
		if err := c.uploadSourceMap(ctx, id, *release, f); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed++
			fmt.Fprintf(c.Stderr, "%s: %v\n", f.name, err)
			var refused *APIError
			if errors.As(err, &refused) && (refused.Status == 401 || refused.Status == 403) {
				return err
			}
			continue
		}
		fmt.Fprintln(c.Stdout, f.name)
	}
	fmt.Fprintf(c.Stdout, "%d of %d source maps uploaded.\n", len(files)-failed, len(files))
	if failed > 0 {
		return fmt.Errorf("%d source maps were not uploaded", failed)
	}
	return nil
}

type sourceMapFile struct{ path, name string }

// sourceMaps finds the source maps of scripts below a folder. Links are not
// followed, so nothing outside it is sent.
func sourceMaps(folder, prefix string) (out []sourceMapFile, err error) {
	info, err := os.Stat(folder)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", folder)
	}
	// A folder named through a link is walked where it leads.
	if folder, err = filepath.EvalSymlinks(folder); err != nil {
		return nil, err
	}
	err = filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !strings.HasSuffix(p, ".map") || strings.HasSuffix(p, ".css.map") {
			return err
		}
		rel, err := filepath.Rel(folder, p)
		if err != nil {
			return err
		}
		out = append(out, sourceMapFile{path: p, name: path.Join("/", prefix, strings.TrimSuffix(filepath.ToSlash(rel), ".map"))})
		return nil
	})
	return out, err
}

func (c *CLI) uploadSourceMap(ctx context.Context, project, release string, f sourceMapFile) error {
	info, err := os.Stat(f.path)
	if err != nil {
		return err
	}
	if info.Size() > maxSourceMap {
		return errors.New("a source map is at most 16 MiB")
	}
	body, err := os.ReadFile(f.path)
	if err != nil {
		return err
	}
	q := url.Values{"file": {f.name}}
	if release != "" {
		q.Set("release", release)
	}
	var out json.RawMessage
	for try := 0; ; try++ {
		err = c.upload(ctx, "/api/errors/projects/"+url.PathEscape(project)+"/sourcemaps?"+q.Encode(), body, &out)
		var busy *APIError
		// Core takes one map of a project at a time.
		if !errors.As(err, &busy) || busy.Status != 429 || try == 3 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(uploadPause << try):
		}
	}
}

// uploadPause is the first wait after Core says it is busy.
var uploadPause = 5 * time.Second
