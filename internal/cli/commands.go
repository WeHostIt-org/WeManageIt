package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/api"
)

// Operations come from the same catalog as the OpenAPI contract and the
// Actions client, so names match wmi.<name>() in scripts.
func findOperation(name string) (api.Operation, bool) {
	for _, op := range api.Operations() {
		if strings.EqualFold(op.Name, name) {
			return op, true
		}
	}
	return api.Operation{}, false
}

func (c *CLI) ops(args []string) error {
	if len(args) > 1 {
		return usageError("usage: wmi ops [filter|operation]")
	}
	filter := ""
	if len(args) == 1 {
		if op, ok := findOperation(args[0]); ok {
			fmt.Fprintf(c.Stdout, "%s — %s\n%s %s (role: %s)\n", op.Name, op.Title, op.Method, op.Path, op.Access)
			if len(op.Params) > 0 {
				fmt.Fprintf(c.Stdout, "Path parameters: %s\n", strings.Join(op.Params, ", "))
			}
			if op.Input != "" {
				fmt.Fprintf(c.Stdout, "Request body: %s (pass with -d)\n", op.Input)
			}
			if op.Output != "" {
				fmt.Fprintf(c.Stdout, "Response: %s\n", op.Output)
			}
			if op.Note != "" {
				fmt.Fprintln(c.Stdout, op.Note)
			}
			fmt.Fprintf(c.Stdout, "Example: wmi call %s", op.Name)
			for _, p := range op.Params {
				fmt.Fprintf(c.Stdout, " <%s>", p)
			}
			if op.Input != "" {
				fmt.Fprint(c.Stdout, " -d '{...}'")
			}
			fmt.Fprintln(c.Stdout)
			return nil
		}
		filter = strings.ToLower(args[0])
	}
	rows := [][]string{}
	for _, op := range api.Operations() {
		text := strings.ToLower(op.Name + " " + op.Path + " " + op.Title)
		if filter == "" || strings.Contains(text, filter) {
			rows = append(rows, []string{op.Name, op.Method, op.Path, op.Access})
		}
	}
	if len(rows) == 0 {
		return fmt.Errorf("no operation matches %q", args[0])
	}
	c.table("OPERATION\tMETHOD\tPATH\tROLE", rows)
	return nil
}

func (c *CLI) call(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("call", flag.ContinueOnError)
	data := fs.String("d", "", "JSON body, @file or - for stdin")
	wait := fs.Bool("wait", false, "wait for a queued execution")
	var query multi
	fs.Var(&query, "q", "query parameter key=value")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi call <operation> [path parameters...] [-d JSON|@file|-] [-q key=value] [--wait]; list operations with wmi ops")
	}
	op, ok := findOperation(rest[0])
	if !ok {
		return usageError("unknown operation " + rest[0] + "; list operations with wmi ops")
	}
	values := rest[1:]
	if len(values) != len(op.Params) {
		return usageError(fmt.Sprintf("%s needs %d path parameter(s): %s", op.Name, len(op.Params), strings.Join(op.Params, ", ")))
	}
	path := op.Path
	for i, p := range op.Params {
		path = strings.Replace(path, "{"+p+"}", url.PathEscape(values[i]), 1)
	}
	q := url.Values{}
	for _, kv := range query {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return usageError("query parameters use key=value")
		}
		q.Add(k, v)
	}
	var body any
	if *data != "" {
		raw, err := c.readValue(*data)
		if err != nil {
			return err
		}
		if !json.Valid(raw) {
			return usageError("the -d body is not valid JSON")
		}
		body = json.RawMessage(raw)
	} else if op.Input != "" {
		body = json.RawMessage("{}")
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	var out json.RawMessage
	status, err := c.do(ctx, cfg, op.Method, path, q, body, &out)
	if err != nil {
		return err
	}
	if status == 202 && *wait {
		var j struct{ ID string }
		if json.Unmarshal(out, &j) == nil && j.ID != "" {
			return c.wait(ctx, j.ID)
		}
	}
	return c.printJSON(out)
}

// resolve finds a resource by ID or exact (then case-insensitive) name.
func resolve[T any](items []T, ref, kind string, key func(T) (id, name string)) (T, error) {
	var zero T
	var exact, folded []T
	for _, it := range items {
		id, name := key(it)
		if id == ref {
			return it, nil
		}
		if name == ref {
			exact = append(exact, it)
		} else if strings.EqualFold(name, ref) {
			folded = append(folded, it)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) == 0 && len(folded) == 1:
		return folded[0], nil
	case len(exact)+len(folded) > 1:
		return zero, fmt.Errorf("more than one %s is named %q; use workspace/name or its ID", kind, ref)
	}
	return zero, fmt.Errorf("no %s named %q", kind, ref)
}

// workspaceNames maps workspace IDs to names; empty when unavailable.
func (c *CLI) workspaceNames(ctx context.Context) map[string]string {
	var list []struct{ ID, Name string }
	out := map[string]string{}
	if c.api(ctx, "GET", "/api/workspaces", nil, &list) == nil {
		for _, w := range list {
			out[w.ID] = w.Name
		}
	}
	return out
}

// inWorkspace splits a "workspace/name" reference when its first part names
// a workspace; other references, including names with slashes, are unchanged.
func inWorkspace(names map[string]string, ref string) (workspace, name string) {
	before, after, ok := strings.Cut(ref, "/")
	if ok {
		for id, n := range names {
			if strings.EqualFold(n, before) {
				return id, after
			}
		}
	}
	return "", ref
}

// scoped keeps the items of one workspace, or all of them.
func scoped[T any](items []T, workspace string, of func(T) string) []T {
	if workspace == "" {
		return items
	}
	out := []T{}
	for _, it := range items {
		if of(it) == workspace {
			out = append(out, it)
		}
	}
	return out
}

type job struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Label      string     `json:"label"`
	Actor      string     `json:"actor"`
	State      string     `json:"state"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Output     string     `json:"output"`
}

func finished(state string) bool { return state != "pending" && state != "running" }

// queued prints an accepted execution and waits for it unless detached.
func (c *CLI) queued(ctx context.Context, j job, detach bool) error {
	if detach {
		fmt.Fprintf(c.Stdout, "Queued execution %s (%s). Follow it with: wmi jobs wait %s\n", j.ID, j.Label, j.ID)
		return nil
	}
	fmt.Fprintf(c.Stderr, "Queued execution %s (%s)\n", j.ID, j.Label)
	return c.wait(ctx, j.ID)
}

// wait streams new output until the execution finishes. Interrupting stops
// waiting only; the execution keeps running on Core.
func (c *CLI) wait(ctx context.Context, id string) error {
	cfg, err := c.target()
	if err != nil {
		return err
	}
	printed := ""
	failures := 0
	for {
		var j job
		_, err := c.do(ctx, cfg, "GET", "/api/jobs/"+url.PathEscape(id), nil, nil, &j)
		if ctx.Err() != nil {
			fmt.Fprintf(c.Stderr, "\nStopped waiting. Execution %s continues on the server; cancel it with: wmi jobs cancel %s\n", id, id)
			return jobExit(130)
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status != 503 && apiErr.Status != 502 {
			return err
		}
		if err != nil {
			// Transient network errors: keep waiting for a while.
			if failures++; failures > 30 {
				return err
			}
		} else {
			failures = 0
			fmt.Fprint(c.Stdout, newOutput(printed, j.Output))
			printed = j.Output
			if finished(j.State) {
				if printed != "" && !strings.HasSuffix(printed, "\n") {
					fmt.Fprintln(c.Stdout)
				}
				fmt.Fprintf(c.Stderr, "Execution %s %s\n", id, j.State)
				if j.State == "succeeded" {
					return nil
				}
				return jobExit(1)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(c.PollInterval):
		}
	}
}

// newOutput returns the part of next not yet printed. Output is a bounded
// tail, so once it is truncated the previous text may no longer be a prefix.
func newOutput(printed, next string) string {
	if strings.HasPrefix(next, printed) {
		return next[len(printed):]
	}
	tail := printed
	if len(tail) > 512 {
		tail = tail[len(tail)-512:]
	}
	if i := strings.LastIndex(next, tail); tail != "" && i >= 0 {
		return next[i+len(tail):]
	}
	return "\n" + next
}

func when(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func (c *CLI) stacks(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("stacks", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	detach := fs.Bool("detach", false, "do not wait")
	services := fs.String("services", "", "comma-separated services")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi stacks list | wmi stacks deploy|start|stop|down|validate <stack>")
	}
	type stack struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		EnvironmentID string `json:"environmentId"`
		Updated       string `json:"updated"`
		Version       int    `json:"version"`
	}
	var list []stack
	if err = c.api(ctx, "GET", "/api/stacks", nil, &list); err != nil {
		return err
	}
	switch rest[0] {
	case "list", "ls":
		if *asJSON {
			return c.printJSON(list)
		}
		var envs []struct{ ID, Name string }
		_ = c.api(ctx, "GET", "/api/environments", nil, &envs)
		names := map[string]string{}
		for _, e := range envs {
			names[e.ID] = e.Name
		}
		rows := [][]string{}
		for _, s := range list {
			env := names[s.EnvironmentID]
			if env == "" {
				env = s.EnvironmentID
			}
			rows = append(rows, []string{s.Name, env, fmt.Sprint(s.Version), s.ID})
		}
		c.table("NAME\tENVIRONMENT\tVERSION\tID", rows)
		return nil
	case "deploy", "start", "stop", "down", "validate":
		if len(rest) != 2 {
			return usageError("usage: wmi stacks " + rest[0] + " <stack> [--services a,b] [--detach]")
		}
		s, err := resolve(list, rest[1], "stack", func(s stack) (string, string) { return s.ID, s.Name })
		if err != nil {
			return err
		}
		body := map[string]any{"version": s.Version}
		if *services != "" {
			body["services"] = strings.Split(*services, ",")
		}
		var j job
		if err = c.api(ctx, "POST", "/api/stacks/"+s.ID+"/"+rest[0], body, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	}
	return usageError("unknown stacks command " + rest[0])
}

func (c *CLI) actions(ctx context.Context, args []string) error {
	if len(args) > 0 && (args[0] == "metadata" || args[0] == "push") {
		return c.develop(ctx, args)
	}
	fs := flag.NewFlagSet("actions", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	detach := fs.Bool("detach", false, "do not wait")
	argsJSON := fs.String("args", "", "arguments as a JSON object, @file or -")
	var pairs multi
	fs.Var(&pairs, "arg", "string argument key=value")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi actions list | wmi actions run <action> [--arg key=value]... [--args JSON] | wmi actions metadata <file> | wmi actions push <file>")
	}
	type run struct {
		State     string    `json:"state"`
		CreatedAt time.Time `json:"createdAt"`
	}
	type action struct {
		ID          string `json:"id"`
		WorkspaceID string `json:"workspaceId"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Version     int    `json:"version"`
		LastRun     *run   `json:"lastRun"`
	}
	var list []action
	if err = c.api(ctx, "GET", "/api/actions", nil, &list); err != nil {
		return err
	}
	names := c.workspaceNames(ctx)
	switch rest[0] {
	case "list", "ls":
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, a := range list {
			last := "never"
			if a.LastRun != nil {
				last = a.LastRun.State + " " + when(a.LastRun.CreatedAt)
			}
			rows = append(rows, []string{a.Name, names[a.WorkspaceID], last, a.Description, a.ID})
		}
		c.table("NAME\tWORKSPACE\tLAST RUN\tDESCRIPTION\tID", rows)
		return nil
	case "run":
		if len(rest) != 2 {
			return usageError("usage: wmi actions run <action> [--arg key=value]... [--args JSON|@file] [--detach]")
		}
		workspace, ref := inWorkspace(names, rest[1])
		a, err := resolve(scoped(list, workspace, func(a action) string { return a.WorkspaceID }), ref, "Action", func(a action) (string, string) { return a.ID, a.Name })
		if err != nil {
			return err
		}
		arguments := map[string]any{}
		if *argsJSON != "" {
			raw, err := c.readValue(*argsJSON)
			if err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &arguments); err != nil || arguments == nil {
				return usageError("--args must be a JSON object")
			}
		}
		for _, kv := range pairs {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return usageError("--arg uses key=value")
			}
			arguments[k] = v
		}
		var j job
		if err = c.api(ctx, "POST", "/api/actions/"+a.ID+"/run", map[string]any{"version": a.Version, "arguments": arguments}, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	}
	return usageError("unknown actions command " + rest[0])
}

func (c *CLI) procedures(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("procedures", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	detach := fs.Bool("detach", false, "do not wait")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi procedures list | wmi procedures run <procedure> [--detach]")
	}
	type procedure struct {
		ID          string            `json:"id"`
		WorkspaceID string            `json:"workspaceId"`
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Version     int               `json:"version"`
		Stages      []json.RawMessage `json:"stages"`
	}
	var list []procedure
	if err = c.api(ctx, "GET", "/api/procedures", nil, &list); err != nil {
		return err
	}
	names := c.workspaceNames(ctx)
	switch rest[0] {
	case "list", "ls":
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, p := range list {
			rows = append(rows, []string{p.Name, names[p.WorkspaceID], fmt.Sprint(len(p.Stages)), p.Description, p.ID})
		}
		c.table("NAME\tWORKSPACE\tSTAGES\tDESCRIPTION\tID", rows)
		return nil
	case "run":
		if len(rest) != 2 {
			return usageError("usage: wmi procedures run <procedure> [--detach]")
		}
		workspace, ref := inWorkspace(names, rest[1])
		p, err := resolve(scoped(list, workspace, func(p procedure) string { return p.WorkspaceID }), ref, "Procedure", func(p procedure) (string, string) { return p.ID, p.Name })
		if err != nil {
			return err
		}
		var j job
		if err = c.api(ctx, "POST", "/api/procedures/"+p.ID+"/run", map[string]int{"version": p.Version}, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	}
	return usageError("unknown procedures command " + rest[0])
}

func (c *CLI) jobs(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("jobs", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	state := fs.String("state", "", "filter by state")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi jobs list [--state STATE] | wmi jobs show|wait|cancel <id>")
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	if rest[0] == "list" || rest[0] == "ls" {
		q := url.Values{}
		if *state != "" {
			q.Set("state", *state)
		}
		var page struct {
			Items []job `json:"items"`
		}
		if _, err = c.do(ctx, cfg, "GET", "/api/jobs", q, nil, &page); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(page.Items)
		}
		rows := [][]string{}
		for _, j := range page.Items {
			rows = append(rows, []string{j.ID, j.State, when(j.CreatedAt), j.Actor, j.Label})
		}
		c.table("ID\tSTATE\tCREATED\tACTOR\tLABEL", rows)
		return nil
	}
	if len(rest) != 2 {
		return usageError("usage: wmi jobs " + rest[0] + " <id>")
	}
	id := url.PathEscape(rest[1])
	switch rest[0] {
	case "show":
		var raw json.RawMessage
		if _, err = c.do(ctx, cfg, "GET", "/api/jobs/"+id, nil, nil, &raw); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(raw)
		}
		var j job
		_ = json.Unmarshal(raw, &j)
		fmt.Fprintf(c.Stdout, "%s  %s  %s\nKind: %s  Actor: %s  Created: %s\n", j.ID, j.State, j.Label, j.Kind, j.Actor, when(j.CreatedAt))
		if j.Output != "" {
			fmt.Fprintln(c.Stdout, "---")
			fmt.Fprint(c.Stdout, j.Output)
			if !strings.HasSuffix(j.Output, "\n") {
				fmt.Fprintln(c.Stdout)
			}
		}
		return nil
	case "wait":
		return c.wait(ctx, rest[1])
	case "cancel":
		var j job
		if _, err = c.do(ctx, cfg, "POST", "/api/jobs/"+id+"/cancel", nil, nil, &j); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Cancellation requested for %s (%s). Changes already applied are not undone.\n", j.ID, j.State)
		return nil
	}
	return usageError("unknown jobs command " + rest[0])
}

func (c *CLI) vars(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("vars", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	secret := fs.Bool("secret", false, "store as a secret")
	plain := fs.Bool("plain", false, "store as a plain value")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usageError("usage: wmi vars list | wmi vars set <name> [value] [--secret|--plain] | wmi vars rm <name>")
	}
	type value struct {
		Name    string `json:"name"`
		Value   string `json:"value,omitempty"`
		Secret  bool   `json:"secret"`
		Version int    `json:"version"`
	}
	var list []value
	if err = c.api(ctx, "GET", "/api/stack-values", nil, &list); err != nil {
		return err
	}
	find := func(name string) (value, bool) {
		for _, v := range list {
			if v.Name == name {
				return v, true
			}
		}
		return value{}, false
	}
	switch rest[0] {
	case "list", "ls":
		if *asJSON {
			return c.printJSON(list)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		rows := [][]string{}
		for _, v := range list {
			shown := v.Value
			if v.Secret {
				shown = "(secret)"
			}
			rows = append(rows, []string{v.Name, shown, fmt.Sprint(v.Version)})
		}
		c.table("NAME\tVALUE\tVERSION", rows)
		return nil
	case "set":
		if len(rest) < 2 || len(rest) > 3 || (*secret && *plain) {
			return usageError("usage: wmi vars set <name> [value] [--secret|--plain]")
		}
		current, exists := find(rest[1])
		isSecret := current.Secret
		if *secret {
			isSecret = true
		} else if *plain {
			isSecret = false
		}
		var v string
		if len(rest) == 3 {
			v = rest[2]
		} else if c.ReadSecret != nil {
			if v, err = c.ReadSecret("Value for " + rest[1] + ": "); err != nil {
				return err
			}
		} else {
			// Read stdin so secrets stay out of shell history; drop one trailing newline.
			b, err := io.ReadAll(bufio.NewReader(c.Stdin))
			if err != nil {
				return err
			}
			v = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		}
		body := map[string]any{"value": v, "secret": isSecret, "version": current.Version}
		var out struct{ Version int }
		if err = c.api(ctx, "PUT", "/api/stack-values/"+url.PathEscape(rest[1]), body, &out); err != nil {
			return err
		}
		verb := "Created"
		if exists {
			verb = "Updated"
		}
		kind := "value"
		if isSecret {
			kind = "secret"
		}
		fmt.Fprintf(c.Stdout, "%s %s %s (version %d). Running stacks pick it up on their next deploy.\n", verb, kind, rest[1], out.Version)
		return nil
	case "rm", "delete":
		if len(rest) != 2 {
			return usageError("usage: wmi vars rm <name>")
		}
		current, ok := find(rest[1])
		if !ok {
			return fmt.Errorf("no shared value named %q", rest[1])
		}
		if err = c.api(ctx, "DELETE", "/api/stack-values/"+url.PathEscape(rest[1]), map[string]int{"version": current.Version}, nil); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Deleted %s.\n", rest[1])
		return nil
	}
	return usageError("unknown vars command " + rest[0])
}
