package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
)

// instancePlan mirrors the API's plan of an instance configuration.
type instancePlan struct {
	Changes []struct {
		Section string `json:"section"`
		Name    string `json:"name"`
		Action  string `json:"action"`
		Fields  []struct {
			Field string `json:"field"`
			From  any    `json:"from"`
			To    any    `json:"to"`
		} `json:"fields"`
		Error string `json:"error"`
	} `json:"changes"`
	Problems []string `json:"problems"`
	Applied  bool     `json:"applied"`
}

// instance exports, plans and applies the instance and worker
// configuration as YAML.
func (c *CLI) instance(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("usage: wmi instance export [--out FILE] | plan -f FILE [--prune] | apply -f FILE [--prune] [--yes]")
	}
	fs := flag.NewFlagSet("instance", flag.ContinueOnError)
	file := fs.String("f", "", "the configuration file (- for stdin)")
	out := fs.String("out", "", "write the configuration to FILE instead of stdout")
	prune := fs.Bool("prune", false, "delete worker groups the file does not list")
	yes := fs.Bool("yes", false, "apply without stopping at the plan")
	asJSON := fs.Bool("json", false, "print the plan as JSON")
	if _, err := parse(fs, args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "export":
		var e struct {
			Document string `json:"document"`
		}
		if err := c.api(ctx, "GET", "/api/instance/config", nil, &e); err != nil {
			return err
		}
		if *out != "" {
			return os.WriteFile(*out, []byte(e.Document), 0o600)
		}
		_, err := fmt.Fprint(c.Stdout, e.Document)
		return err
	case "plan", "apply":
	default:
		return usageError("unknown instance command " + args[0] + "; use export, plan or apply")
	}
	if *file == "" {
		return usageError("give the configuration file with -f FILE (or -f - for stdin)")
	}
	var doc []byte
	var err error
	if *file == "-" {
		doc, err = c.readValue("-")
	} else {
		doc, err = os.ReadFile(*file)
	}
	if err != nil {
		return err
	}
	body := map[string]any{"document": string(doc), "prune": *prune}
	var p instancePlan
	plan := func(path string) error {
		err := c.api(ctx, "POST", path, body, &p)
		var apiErr *APIError
		// An invalid document or a refused change comes back as a plan.
		if errors.As(err, &apiErr) && (apiErr.Status == 400 || apiErr.Status == 422) && json.Unmarshal([]byte(apiErr.Message), &p) == nil && p.Changes != nil {
			return apiErr
		}
		return err
	}
	err = plan("/api/instance/config/plan")
	if err == nil && args[0] == "apply" && *yes {
		err = plan("/api/instance/config/apply")
	}
	if *asJSON {
		if perr := c.printJSON(p); perr != nil {
			return perr
		}
	} else {
		c.printPlan(p)
	}
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && p.Changes != nil {
			return jobExit(1)
		}
		return err
	}
	if args[0] == "apply" && !*yes && pending(p) > 0 {
		fmt.Fprintln(c.Stderr, "Nothing was changed. Run again with --yes to apply this plan.")
		return jobExit(1)
	}
	return nil
}

func pending(p instancePlan) int {
	n := 0
	for _, ch := range p.Changes {
		if ch.Action != "unchanged" && ch.Action != "keep" {
			n++
		}
	}
	return n
}

func show(v any) string {
	if v == nil {
		return "(none)"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// printPlan writes a plan as people read it.
func (c *CLI) printPlan(p instancePlan) {
	for _, problem := range p.Problems {
		fmt.Fprintln(c.Stdout, "problem:", problem)
	}
	for _, ch := range p.Changes {
		what := ch.Section
		if ch.Name != "" {
			what = "worker group " + ch.Name
		}
		switch ch.Action {
		case "unchanged":
			continue
		case "keep":
			fmt.Fprintf(c.Stdout, "  keep    %s (not in the file; --prune deletes it)\n", what)
			continue
		}
		fmt.Fprintf(c.Stdout, "  %-7s %s\n", ch.Action, what)
		for _, f := range ch.Fields {
			fmt.Fprintf(c.Stdout, "            %s: %s → %s\n", f.Field, show(f.From), show(f.To))
		}
		if ch.Error != "" {
			fmt.Fprintf(c.Stdout, "            failed: %s\n", ch.Error)
		}
	}
	n := pending(p)
	switch {
	case len(p.Problems) > 0:
		fmt.Fprintf(c.Stdout, "The file has %d problem%s; nothing was changed.\n", len(p.Problems), plural(len(p.Problems)))
	case n == 0:
		fmt.Fprintln(c.Stdout, "No changes: Core already matches the file.")
	case p.Applied:
		fmt.Fprintf(c.Stdout, "Applied %d change%s.\n", n, plural(n))
	default:
		fmt.Fprintf(c.Stdout, "%d change%s.\n", n, plural(n))
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
