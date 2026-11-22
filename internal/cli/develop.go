package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Local development of Actions: metadata writes a script's inputs and its
// dependency lock next to it, and push deploys the script with them, and
// with a codebase directory when one is given.
//
//	wmi actions metadata report.py --server web1
//	wmi actions push report.py --server web1 --codebase ./lib --message "Add totals"

// runtimeByExtension guesses a runtime from a file name.
var runtimeByExtension = map[string]string{
	".ts": "deno", ".js": "deno", ".py": "python", ".php": "php", ".rb": "ruby", ".go": "go", ".rs": "rust", ".cs": "csharp",
	".java": "java", ".r": "r", ".sh": "bash", ".ps1": "powershell", ".nu": "nushell", ".pl": "perl", ".lua": "lua", ".sql": "sql", ".yml": "ansible", ".yaml": "ansible",
}

type developFlags struct {
	runtime, workspace, server, image, name, description, codebase, message string
	asJSON                                                                  bool
}

func (c *CLI) develop(ctx context.Context, args []string) error {
	var f developFlags
	set := flag.NewFlagSet("actions", flag.ContinueOnError)
	set.StringVar(&f.runtime, "runtime", "", "runtime (default from the file extension; .ts is Deno)")
	set.StringVar(&f.workspace, "workspace", "", "workspace name or ID (default: the default workspace)")
	set.StringVar(&f.server, "server", "", "Docker server for container runtimes")
	set.StringVar(&f.image, "image", "", "image override")
	set.StringVar(&f.name, "name", "", "Action name (default: the file name)")
	set.StringVar(&f.description, "description", "", "description")
	set.StringVar(&f.codebase, "codebase", "", "directory deployed with the script")
	set.StringVar(&f.message, "message", "", "deploy message")
	set.BoolVar(&f.asJSON, "json", false, "print JSON")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	if len(rest) != 2 {
		return usageError("usage: wmi actions metadata <file> [--runtime R] [--workspace W] [--server S]\n       wmi actions push <file> [--name N] [--codebase DIR] [--message M] [--runtime R] [--workspace W] [--server S]")
	}
	file := rest[1]
	body, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	script := string(body)
	if f.runtime == "" {
		f.runtime = runtimeByExtension[strings.ToLower(filepath.Ext(file))]
		if f.runtime == "" {
			return usageError("give the runtime with --runtime")
		}
	}
	settings := map[string]any{}
	if f.server != "" {
		e, err := c.environment(ctx, f.server)
		if err != nil {
			return err
		}
		settings["environmentId"] = e.ID
	}
	if f.image != "" {
		settings["image"] = f.image
	}
	workspace := ""
	if f.workspace != "" {
		for id, name := range c.workspaceNames(ctx) {
			if id == f.workspace || strings.EqualFold(name, f.workspace) {
				workspace = id
			}
		}
		if workspace == "" {
			return fmt.Errorf("no workspace named %s", f.workspace)
		}
	}
	if rest[0] == "metadata" {
		return c.metadata(ctx, file, script, f, settings, workspace)
	}
	return c.push(ctx, file, script, f, settings, workspace)
}

func (c *CLI) metadata(ctx context.Context, file, script string, f developFlags, settings map[string]any, workspace string) error {
	var inferred struct {
		Schema json.RawMessage `json:"schema"`
		Main   bool            `json:"main"`
	}
	if err := c.api(ctx, "POST", "/api/actions/infer", map[string]any{"runtime": f.runtime, "script": script}, &inferred); err != nil {
		return err
	}
	if len(inferred.Schema) > 0 && string(inferred.Schema) != "null" {
		if err := writeJSON(file+".schema.json", inferred.Schema); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Wrote %s.schema.json\n", file)
	}
	var view struct {
		Manifest *struct {
			Key  string `json:"key"`
			Deps []any  `json:"deps"`
		} `json:"manifest"`
		Lock  json.RawMessage `json:"lock"`
		JobID string          `json:"jobId"`
	}
	request := map[string]any{"runtime": f.runtime, "script": script, "settings": settings, "workspaceId": workspace, "resolve": true}
	if err := c.api(ctx, "POST", "/api/action-dependencies", request, &view); err != nil {
		return err
	}
	if view.Manifest == nil {
		_ = os.Remove(file + ".lock")
		fmt.Fprintln(c.Stdout, "No dependencies to lock.")
		return nil
	}
	if len(view.Lock) == 0 || string(view.Lock) == "null" {
		if view.JobID != "" {
			fmt.Fprintf(c.Stderr, "Resolving %d dependencies on the server…\n", len(view.Manifest.Deps))
			if err := c.wait(ctx, view.JobID); err != nil {
				return err
			}
		}
		if err := c.api(ctx, "GET", "/api/action-dependencies/locks/"+view.Manifest.Key, nil, &view.Lock); err != nil {
			return err
		}
	}
	if err := writeJSON(file+".lock", view.Lock); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Wrote %s.lock\n", file)
	return nil
}

func writeJSON(path string, raw json.RawMessage) error {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return err
	}
	buf.WriteByte('\n')
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func (c *CLI) push(ctx context.Context, file, script string, f developFlags, settings map[string]any, workspace string) error {
	name := f.name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}
	body := map[string]any{"name": name, "runtime": f.runtime, "script": script, "message": f.message}
	if raw, err := os.ReadFile(file + ".schema.json"); err == nil {
		body["schema"] = json.RawMessage(raw)
	}
	if raw, err := os.ReadFile(file + ".lock"); err == nil {
		body["lock"] = json.RawMessage(raw)
	}
	if f.codebase != "" {
		archive, files, err := packCodebase(f.codebase)
		if err != nil {
			return err
		}
		var uploaded struct {
			Hash string `json:"hash"`
		}
		if err = c.api(ctx, "POST", "/api/action-codebases", json.RawMessage(archive), &uploaded); err != nil {
			return err
		}
		body["codebase"] = uploaded.Hash
		fmt.Fprintf(c.Stderr, "Uploaded the codebase: %d files, %d KiB\n", files, (len(archive)+1023)/1024)
	}
	type action struct {
		ID          string         `json:"id"`
		WorkspaceID string         `json:"workspaceId"`
		Name        string         `json:"name"`
		Version     int            `json:"version"`
		Description string         `json:"description"`
		Settings    map[string]any `json:"settings"`
		Arguments   map[string]any `json:"arguments"`
	}
	var list []action
	if err := c.api(ctx, "GET", "/api/actions", nil, &list); err != nil {
		return err
	}
	var existing *action
	for i, a := range list {
		if a.Name == name && (workspace == "" && a.WorkspaceID == defaultWorkspace || a.WorkspaceID == workspace) {
			existing = &list[i]
		}
	}
	var saved action
	if existing == nil {
		body["settings"], body["description"], body["workspaceId"] = settings, f.description, workspace
		if err := c.api(ctx, "POST", "/api/actions", body, &saved); err != nil {
			return err
		}
	} else {
		// Keep what the flags do not change.
		var current struct {
			action
			Codebase string `json:"codebase"`
		}
		if err := c.api(ctx, "GET", "/api/actions/"+existing.ID, nil, &current); err != nil {
			return err
		}
		if current.Settings == nil {
			current.Settings = map[string]any{}
		}
		for k, v := range settings {
			current.Settings[k] = v
		}
		body["settings"], body["arguments"], body["version"] = current.Settings, current.Arguments, current.Version
		body["description"] = current.Description
		if f.description != "" {
			body["description"] = f.description
		}
		if f.codebase == "" {
			body["codebase"] = current.Codebase
		}
		if err := c.api(ctx, "PUT", "/api/actions/"+existing.ID, body, &saved); err != nil {
			return err
		}
	}
	if f.asJSON {
		return c.printJSON(saved)
	}
	fmt.Fprintf(c.Stdout, "Deployed %s version %d (%s)\n", saved.Name, saved.Version, saved.ID)
	return nil
}

// defaultWorkspace is the default automation workspace's fixed ID.
const defaultWorkspace = "00000000-0000-4000-8000-000000000001"

// skipDirs are left out of codebases.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true, "venv": true, "target": true, ".idea": true, ".vscode": true}

// packCodebase makes a gzipped tar of a directory's files.
func packCodebase(dir string) ([]byte, int, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return tw.WriteHeader(&tar.Header{Name: rel + "/", Typeflag: tar.TypeDir, Mode: 0o755})
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		files++
		if err = tw.WriteHeader(&tar.Header{Name: rel, Mode: mode, Size: int64(len(body)), ModTime: info.ModTime()}); err != nil {
			return err
		}
		_, err = tw.Write(body)
		return err
	})
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = gz.Close()
	}
	if err != nil {
		return nil, 0, err
	}
	if buf.Len() > 50<<20 {
		return nil, 0, errors.New("the codebase is over 50 MiB compressed")
	}
	return buf.Bytes(), files, nil
}
