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
	"path/filepath"
	"sort"
	"strings"

	"wemanageit/internal/definitions"
)

// workspaceID resolves a workspace name or ID; empty is the default one.
func (c *CLI) workspaceID(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		return defaultWorkspace, nil
	}
	for id, name := range c.workspaceNames(ctx) {
		if id == ref || strings.EqualFold(name, ref) {
			return id, nil
		}
	}
	return "", fmt.Errorf("no workspace named %s", ref)
}

// items lists and runs Flows, and lists Schedules, HTTP routes and
// Triggers, alongside the actions and apps commands.
func (c *CLI) items(ctx context.Context, kind string, args []string) error {
	set := flag.NewFlagSet(kind, flag.ContinueOnError)
	asJSON := set.Bool("json", false, "print JSON")
	detach := set.Bool("detach", false, "do not wait")
	argsJSON := set.String("args", "", "inputs as JSON or @file")
	var pairs multi
	set.Var(&pairs, "arg", "input key=value")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	api := map[string]string{"flows": "/api/flows", "schedules": "/api/schedules", "routes": "/api/http-routes", "triggers": "/api/triggers"}[kind]
	if len(rest) == 0 || (rest[0] != "list" && rest[0] != "ls" && !(kind == "flows" && rest[0] == "run")) {
		if kind == "flows" {
			return usageError("usage: wmi flows list | wmi flows run <flow> [--arg key=value]... [--args JSON|@file] [--detach]")
		}
		return usageError("usage: wmi " + kind + " list")
	}
	var list []map[string]any
	if err = c.api(ctx, "GET", api, nil, &list); err != nil {
		return err
	}
	names := c.workspaceNames(ctx)
	if rest[0] == "run" {
		if len(rest) != 2 {
			return usageError("usage: wmi flows run <flow>")
		}
		workspace, ref := inWorkspace(names, rest[1])
		f, err := resolve(scoped(list, workspace, func(m map[string]any) string { s, _ := m["workspaceId"].(string); return s }), ref, "Flow",
			func(m map[string]any) (string, string) {
				id, _ := m["id"].(string)
				n, _ := m["name"].(string)
				return id, n
			})
		if err != nil {
			return err
		}
		input := map[string]any{}
		if *argsJSON != "" {
			raw, err := c.readValue(*argsJSON)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &input); err != nil || input == nil {
				return usageError("--args must be a JSON object")
			}
		}
		for _, kv := range pairs {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return usageError("--arg uses key=value")
			}
			input[k] = v
		}
		var j job
		if err = c.api(ctx, "POST", "/api/flows/"+f["id"].(string)+"/run", map[string]any{"version": f["version"], "input": input}, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	}
	if *asJSON {
		return c.printJSON(list)
	}
	s := func(m map[string]any, k string) string {
		switch v := m[k].(type) {
		case string:
			return v
		case bool:
			return map[bool]string{true: "on", false: "off"}[v]
		case nil:
			return ""
		default:
			return fmt.Sprint(v)
		}
	}
	rows := [][]string{}
	header := ""
	for _, m := range list {
		ws := names[s(m, "workspaceId")]
		switch kind {
		case "flows":
			header = "NAME\tWORKSPACE\tVERSION\tDESCRIPTION\tID"
			rows = append(rows, []string{s(m, "name"), ws, s(m, "version"), s(m, "description"), s(m, "id")})
		case "schedules":
			header = "NAME\tWORKSPACE\tWHEN\tENABLED\tNEXT RUN\tID"
			rows = append(rows, []string{s(m, "name"), ws, s(m, "expression"), s(m, "enabled"), s(m, "nextRun"), s(m, "id")})
		case "routes":
			header = "NAME\tWORKSPACE\tMETHOD\tPATH\tAUTH\tENABLED\tID"
			rows = append(rows, []string{s(m, "name"), ws, s(m, "method"), "/r" + s(m, "path"), s(m, "auth"), s(m, "enabled"), s(m, "id")})
		case "triggers":
			header = "NAME\tWORKSPACE\tKIND\tSTATUS\tEVENTS\tID"
			status := s(m, "status")
			if e := s(m, "lastError"); e != "" {
				status += ": " + e
			}
			rows = append(rows, []string{s(m, "name"), ws, s(m, "kind"), status, s(m, "events"), s(m, "id")})
		}
	}
	c.table(header, rows)
	return nil
}

// readDir reads definition files below dir, skipping the CLI's own.
func readDir(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && rel != "." || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if len(files) > 5000 {
			return errors.New("more than 5000 files")
		}
		body, err := os.ReadFile(p)
		files[rel] = body
		return err
	})
	return files, err
}

// sync pulls a workspace's definitions into a directory or pushes them.
func (c *CLI) sync(ctx context.Context, args []string) error {
	set := flag.NewFlagSet("sync", flag.ContinueOnError)
	workspace := set.String("workspace", "", "workspace name or ID")
	env := set.String("env", "", "environment whose variables.<env>.yaml applies")
	prune := set.Bool("prune", false, "delete items the directory does not have")
	dryRun := set.Bool("dry-run", false, "show the changes without making them")
	message := set.String("message", "", "deploy message")
	kinds := set.String("kinds", "", "only these kinds (action,flow,app,route,schedule,trigger,variable)")
	asJSON := set.Bool("json", false, "print JSON")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 || len(rest) > 2 || (rest[0] != "pull" && rest[0] != "push" && rest[0] != "diff") {
		return usageError("usage: wmi sync pull|push|diff [dir] [--workspace W] [--env E] [--prune] [--dry-run] [--message M] [--kinds K]")
	}
	dir := "."
	if len(rest) == 2 {
		dir = rest[1]
	}
	ws, err := c.workspaceID(ctx, *workspace)
	if err != nil {
		return err
	}
	if rest[0] == "pull" {
		q := url.Values{"format": {"files"}}
		if *kinds != "" {
			q.Set("kinds", *kinds)
		}
		var files map[string]string
		if err = c.api(ctx, "GET", "/api/workspaces/"+ws+"/definitions?"+q.Encode(), nil, &files); err != nil {
			return err
		}
		// Owned directories match Core afterwards; other files stay.
		old, _ := readDir(dir)
		removed := 0
		for name := range old {
			if _, keep := files[name]; keep || !owned(name) {
				continue
			}
			if os.Remove(filepath.Join(dir, filepath.FromSlash(name))) == nil {
				removed++
			}
		}
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if !validRel(name) {
				return fmt.Errorf("Core sent an unsafe path %s", name)
			}
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(files[name]), 0o644); err != nil {
				return err
			}
		}
		fmt.Fprintf(c.Stdout, "Pulled %d files into %s (%d removed)\n", len(files), dir, removed)
		return nil
	}
	files, err := readDir(dir)
	if err != nil {
		return err
	}
	if problems := definitions.Lint(files, *env, nil); len(problems) > 0 && hasSyntax(problems) {
		for _, p := range problems {
			fmt.Fprintln(c.Stderr, p.String())
		}
		return errors.New("fix the definitions first (wmi lint)")
	}
	body := map[string]string{}
	for k, v := range files {
		if owned(k) || strings.HasPrefix(k, "variables") {
			body[k] = string(v)
		}
	}
	in := map[string]any{"files": body, "env": *env, "prune": *prune, "dryRun": *dryRun || rest[0] == "diff", "message": *message}
	if *kinds != "" {
		in["kinds"] = strings.Split(*kinds, ",")
	}
	var out struct {
		Changes []struct {
			Kind, Name, Op, Diff, Error string
			Notes                       []string
		}
	}
	if err = c.api(ctx, "POST", "/api/workspaces/"+ws+"/definitions", in, &out); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(out)
	}
	failed := 0
	for _, ch := range out.Changes {
		if ch.Op == "unchanged" {
			continue
		}
		fmt.Fprintf(c.Stdout, "%-9s %s %s\n", ch.Op, ch.Kind, ch.Name)
		if rest[0] == "diff" || *dryRun {
			for _, l := range strings.Split(strings.TrimRight(ch.Diff, "\n"), "\n") {
				if l != "" {
					fmt.Fprintln(c.Stdout, "    "+l)
				}
			}
		}
		for _, n := range ch.Notes {
			fmt.Fprintln(c.Stdout, "    note: "+n)
		}
		if ch.Error != "" {
			failed++
			fmt.Fprintln(c.Stdout, "    error: "+ch.Error)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d changes failed", failed)
	}
	return nil
}

func owned(name string) bool {
	for _, k := range definitions.Kinds {
		if strings.HasPrefix(name, k+"s/") {
			return true
		}
	}
	return name == "variables.yaml"
}

func validRel(name string) bool {
	return name != "" && !strings.HasPrefix(name, "/") && !strings.Contains(name, "..") && !strings.Contains(name, "\\") && !strings.Contains(name, ":")
}

// hasSyntax reports problems that make files unreadable (not missing
// references, which Core may know).
func hasSyntax(p definitions.Problems) bool {
	for _, x := range p {
		if !strings.Contains(x.Message, "is not defined") && !strings.Contains(x.Message, "is not listed") {
			return true
		}
	}
	return false
}

// lint checks definition files, offline or (--server) also against Core.
func (c *CLI) lint(ctx context.Context, args []string) error {
	set := flag.NewFlagSet("lint", flag.ContinueOnError)
	env := set.String("env", "", "environment whose variables.<env>.yaml applies")
	server := set.Bool("server", false, "also check against Core (names it knows, and a dry run)")
	workspace := set.String("workspace", "", "workspace for --server")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	dir := "."
	if len(rest) == 1 {
		dir = rest[0]
	} else if len(rest) > 1 {
		return usageError("usage: wmi lint [dir] [--env E] [--server [--workspace W]]")
	}
	files, err := readDir(dir)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	var ws string
	if *server {
		if ws, err = c.workspaceID(ctx, *workspace); err != nil {
			return err
		}
		var b definitions.Bundle
		if err = c.api(ctx, "GET", "/api/workspaces/"+ws+"/definitions", nil, &b); err != nil {
			return err
		}
		for _, it := range b.Items {
			known[it.Key()] = true
		}
		for _, v := range b.Variables {
			known["variable/"+v.Name] = true
		}
	}
	problems := definitions.Lint(files, *env, known)
	if len(problems) == 0 && *server {
		body := map[string]string{}
		for k, v := range files {
			body[k] = string(v)
		}
		var out struct {
			Changes []struct{ Kind, Name, Error string }
		}
		if err = c.api(ctx, "POST", "/api/workspaces/"+ws+"/definitions", map[string]any{"files": body, "env": *env, "dryRun": true}, &out); err != nil {
			problems = append(problems, definitions.Problem{File: dir, Message: err.Error()})
		}
		for _, ch := range out.Changes {
			if ch.Error != "" {
				problems = append(problems, definitions.Problem{File: ch.Kind + "s/" + definitions.Slug(ch.Name) + ".yaml", Message: ch.Error})
			}
		}
	}
	count := 0
	for name := range files {
		if owned(name) && strings.Contains(name, "/") && strings.HasSuffix(name, ".yaml") {
			count++
		}
	}
	for _, p := range problems {
		fmt.Fprintln(c.Stdout, p.String())
	}
	if len(problems) > 0 {
		return jobExit(1)
	}
	fmt.Fprintf(c.Stdout, "%d definition files are valid\n", count)
	return nil
}

// versions lists an item's versions, shows a version's difference, or
// redeploys it.
func (c *CLI) versions(ctx context.Context, args []string) error {
	set := flag.NewFlagSet("versions", flag.ContinueOnError)
	workspace := set.String("workspace", "", "workspace name or ID")
	asJSON := set.Bool("json", false, "print JSON")
	message := set.String("message", "", "deploy message")
	against := set.String("against", "previous", "previous, current, or a version ID")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	usage := usageError("usage: wmi versions list <kind> <name> [--workspace W] | wmi versions diff <version-id> [--against previous|current|ID] | wmi versions redeploy <version-id> [--message M]")
	if len(rest) < 2 {
		return usage
	}
	switch rest[0] {
	case "list", "ls":
		if len(rest) != 3 {
			return usage
		}
		q := url.Values{"kind": {rest[1]}, "name": {rest[2]}}
		if rest[1] != "variable" {
			ws, err := c.workspaceID(ctx, *workspace)
			if err != nil {
				return err
			}
			q.Set("workspace", ws)
		}
		var list []struct {
			ID, Message, Author, CreatedAt string
			Number                         int
		}
		if err = c.api(ctx, "GET", "/api/item-versions?"+q.Encode(), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, v := range list {
			rows = append(rows, []string{fmt.Sprint(v.Number), v.CreatedAt, v.Author, v.Message, v.ID})
		}
		c.table("VERSION\tDEPLOYED\tBY\tMESSAGE\tID", rows)
		return nil
	case "diff":
		var out struct{ Diff string }
		if err = c.api(ctx, "GET", "/api/item-versions/"+url.PathEscape(rest[1])+"/diff?against="+url.QueryEscape(*against), nil, &out); err != nil {
			return err
		}
		if out.Diff == "" {
			fmt.Fprintln(c.Stdout, "No differences")
		}
		fmt.Fprint(c.Stdout, out.Diff)
		return nil
	case "redeploy":
		if err = c.api(ctx, "POST", "/api/item-versions/"+url.PathEscape(rest[1])+"/redeploy", map[string]any{"message": *message}, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Redeployed")
		return nil
	}
	return usage
}

// promotions requests, reviews and applies promotions.
func (c *CLI) promotions(ctx context.Context, args []string) error {
	set := flag.NewFlagSet("promote", flag.ContinueOnError)
	from := set.String("from", "", "source workspace")
	to := set.String("to", "", "target workspace (default: the paired one)")
	message := set.String("message", "", "message")
	comment := set.String("comment", "", "review comment")
	asJSON := set.Bool("json", false, "print JSON")
	var items multi
	set.Var(&items, "item", "kind/name to promote (repeatable; default: every changed item)")
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	usage := usageError("usage: wmi promote request --from W [--to W] [--item kind/name]... [--message M]\n       wmi promote list [--from W] | show|approve|reject|apply|refresh <id> [--comment C]")
	if len(rest) == 0 {
		return usage
	}
	type promotion struct {
		ID, Status, SourceName, TargetName, CreatedBy string
		Items                                         []struct{ Kind, Name string }
		Gates, Drift                                  []string
		Changes                                       []struct{ Kind, Name, Op, Diff string }
		Tests                                         []struct{ Kind, Name, State string }
	}
	show := func(p promotion) error {
		if *asJSON {
			return c.printJSON(p)
		}
		fmt.Fprintf(c.Stdout, "Promotion %s: %s → %s (%s)\n", p.ID, p.SourceName, p.TargetName, p.Status)
		for _, ch := range p.Changes {
			fmt.Fprintf(c.Stdout, "  %-9s %s %s\n", ch.Op, ch.Kind, ch.Name)
		}
		for _, t := range p.Tests {
			if t.State != "none" {
				fmt.Fprintf(c.Stdout, "  tests of %s %s: %s\n", t.Kind, t.Name, t.State)
			}
		}
		for _, g := range p.Gates {
			fmt.Fprintln(c.Stdout, "  blocked: "+g)
		}
		return nil
	}
	var p promotion
	switch rest[0] {
	case "request":
		src, err := c.workspaceID(ctx, *from)
		if err != nil {
			return err
		}
		in := map[string]any{"sourceId": src, "message": *message}
		if *to != "" {
			if in["targetId"], err = c.workspaceID(ctx, *to); err != nil {
				return err
			}
		}
		var refs []map[string]string
		for _, it := range items {
			k, n, ok := strings.Cut(it, "/")
			if !ok {
				return usageError("--item uses kind/name")
			}
			refs = append(refs, map[string]string{"kind": k, "name": n})
		}
		in["items"] = refs
		if err = c.api(ctx, "POST", "/api/promotions", in, &p); err != nil {
			return err
		}
		return show(p)
	case "list", "ls":
		q := url.Values{}
		if *from != "" {
			ws, err := c.workspaceID(ctx, *from)
			if err != nil {
				return err
			}
			q.Set("workspace", ws)
		}
		var list []promotion
		if err = c.api(ctx, "GET", "/api/promotions?"+q.Encode(), nil, &list); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, x := range list {
			rows = append(rows, []string{x.ID, x.SourceName, x.TargetName, x.Status, fmt.Sprint(len(x.Items)), x.CreatedBy})
		}
		c.table("ID\tFROM\tTO\tSTATUS\tITEMS\tBY", rows)
		return nil
	case "show", "approve", "reject", "apply", "refresh":
		if len(rest) != 2 {
			return usage
		}
		path := "/api/promotions/" + url.PathEscape(rest[1])
		switch rest[0] {
		case "show":
			err = c.api(ctx, "GET", path, nil, &p)
		case "approve", "reject":
			err = c.api(ctx, "POST", path+"/review", map[string]any{"approve": rest[0] == "approve", "comment": *comment}, &p)
		default:
			err = c.api(ctx, "POST", path+"/"+rest[0], map[string]any{}, &p)
		}
		if err != nil {
			return err
		}
		return show(p)
	}
	return usage
}

// initDir prepares a directory for developing definitions locally: editor
// schemas for the YAML files, Deno settings and types for Action scripts,
// and an example Action when the directory has none.
func (c *CLI) initDir(args []string) error {
	set := flag.NewFlagSet("init", flag.ContinueOnError)
	rest, err := parse(set, args)
	if err != nil {
		return err
	}
	dir := "."
	if len(rest) == 1 {
		dir = rest[0]
	} else if len(rest) > 1 {
		return usageError("usage: wmi init [dir]")
	}
	write := func(name string, body []byte, overwrite bool) error {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if _, err := os.Stat(p); err == nil && !overwrite {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "wrote "+name)
		return os.WriteFile(p, body, 0o644)
	}
	pretty := func(v any) []byte { b, _ := json.MarshalIndent(v, "", "  "); return append(b, '\n') }
	schemas := map[string]any{}
	for _, k := range definitions.Kinds {
		if err := write(".wmi/schemas/"+k+".json", pretty(definitions.Schema(k)), true); err != nil {
			return err
		}
		glob := k + "s/*.yaml"
		if k == "app" {
			glob = "apps/*/app.yaml"
		}
		schemas["./.wmi/schemas/"+k+".json"] = glob
	}
	if err := write(".wmi/schemas/variables.json", pretty(definitions.VariablesSchema()), true); err != nil {
		return err
	}
	schemas["./.wmi/schemas/variables.json"] = []string{"variables.yaml", "variables.*.yaml"}
	if err := write(".wmi/wmi.d.ts", []byte(actionTypes), true); err != nil {
		return err
	}
	settings := map[string]any{}
	if raw, err := os.ReadFile(filepath.Join(dir, ".vscode", "settings.json")); err == nil {
		_ = json.Unmarshal(raw, &settings)
	}
	settings["yaml.schemas"] = schemas
	settings["deno.enable"] = true
	settings["deno.enablePaths"] = []string{"actions"}
	if err := write(".vscode/settings.json", pretty(settings), true); err != nil {
		return err
	}
	if err := write("deno.json", pretty(map[string]any{"compilerOptions": map[string]any{"types": []string{"./.wmi/wmi.d.ts"}},
		"lint": map[string]any{"include": []string{"actions/"}}, "fmt": map[string]any{"include": []string{"actions/"}}}), false); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "actions")); os.IsNotExist(err) {
		if err := write("actions/hello.yaml", []byte("name: hello\nruntime: deno\nscriptFile: hello.ts\ndescription: Says hello\n"), false); err != nil {
			return err
		}
		if err := write("actions/hello.ts", []byte("export function main(name: string = \"world\") {\n  return { greeting: `Hello, ${name}` };\n}\n"), false); err != nil {
			return err
		}
	}
	fmt.Fprintln(c.Stdout, "Next: wmi lint, then wmi sync push --workspace <name> (wmi sync pull fetches what a workspace has)")
	return nil
}

// actionTypes declares what Core gives Deno Actions.
const actionTypes = `// What WeManageIt gives Deno Actions (written by wmi init).

/** Environment of a running Action. */
interface WmiEnv {
  /** Core's API, for calls back as the run (Authorization: Bearer WMI_TOKEN). */
  WMI_API_URL: string;
  /** A token valid while the run lasts. */
  WMI_TOKEN: string;
  /** The run's arguments as JSON. */
  WMI_ARGS: string;
}

declare namespace Deno {
  export const env: {
    get<K extends keyof WmiEnv>(key: K): WmiEnv[K] | undefined;
    get(key: string): string | undefined;
  };
}

/**
 * Progress lines a script prints are shown on its run:
 *   console.log("WMI_PROGRESS " + JSON.stringify({ percent: 40, message: "Uploading", data: { files: 2 } }))
 */
declare type WmiProgress = { percent?: number; message?: string; data?: Record<string, unknown> };
`
