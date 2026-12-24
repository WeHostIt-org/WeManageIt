package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const journeysUsage = "usage: wmi journeys list [--json] | wmi journeys runs MONITOR [--failed] [--json] | wmi journeys show MONITOR RUN [--json] | wmi journeys test FILE [--json]"

type journeyRun struct {
	ID          string `json:"id"`
	At          string `json:"at"`
	VantageName string `json:"vantageName"`
	Up          bool   `json:"up"`
	LatencyMs   int    `json:"latencyMs"`
	Message     string `json:"message"`
	Steps       []struct {
		Name       string `json:"name"`
		State      string `json:"state"`
		DurationMs int    `json:"durationMs"`
		Message    string `json:"message"`
	} `json:"steps"`
}

func (r journeyRun) result() string {
	if r.Up {
		return "passed"
	}
	return "failed"
}

func (c *CLI) printJourney(r journeyRun) {
	fmt.Fprintf(c.Stdout, "%s\t%d ms\t%s\n", r.result(), r.LatencyMs, r.Message)
	for _, s := range r.Steps {
		fmt.Fprintf(c.Stdout, "%s\t%d ms\t%s\t%s\n", s.State, s.DurationMs, s.Name, s.Message)
	}
}

// journeys reads journey monitors' runs, and runs a journey from a file
// once without saving it.
func (c *CLI) journeys(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(journeysUsage)
	}
	fs := flag.NewFlagSet("journeys "+args[0], flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	failed := false
	if args[0] == "runs" {
		fs.BoolVar(&failed, "failed", false, "only failed runs")
	}
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	want := map[string]int{"list": 0, "runs": 1, "show": 2, "test": 1}
	if n, ok := want[args[0]]; !ok || len(rest) != n {
		return usageError(journeysUsage)
	}
	switch args[0] {
	case "list":
		list, err := c.journeyMonitors(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(list)
		}
		for _, m := range list {
			fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\n", m.ID, m.Name, m.State.Status, m.Type)
		}
		if len(list) == 0 {
			fmt.Fprintln(c.Stderr, "None found.")
		}
		return nil
	case "test":
		return c.testJourney(ctx, rest[0], *asJSON)
	}
	id, err := c.journeyMonitor(ctx, rest[0])
	if err != nil {
		return err
	}
	path := "/api/uptime/monitors/" + url.PathEscape(id) + "/journey-runs"
	if args[0] == "show" {
		path += "/" + url.PathEscape(rest[1])
	} else if failed {
		path += "?state=failed"
	}
	var raw json.RawMessage
	if err = c.api(ctx, "GET", path, nil, &raw); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(raw)
	}
	if args[0] == "show" {
		var r journeyRun
		if err = json.Unmarshal(raw, &r); err != nil {
			return err
		}
		c.printJourney(r)
		return nil
	}
	var out struct{ Runs []journeyRun }
	if err = json.Unmarshal(raw, &out); err != nil {
		return err
	}
	for _, r := range out.Runs {
		fmt.Fprintf(c.Stdout, "%s\t%s\t%s\t%s\t%d ms\t%s\n", r.ID, r.At, r.result(), r.VantageName, r.LatencyMs, r.Message)
	}
	if len(out.Runs) == 0 {
		fmt.Fprintln(c.Stderr, "None found.")
	}
	return nil
}

// testJourney runs a journey from a YAML or JSON file, {type, spec} as for
// a monitor, and exits 1 when it fails.
func (c *CLI) testJourney(ctx context.Context, path string, asJSON bool) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var file struct {
		Type string         `yaml:"type"`
		Spec map[string]any `yaml:"spec"`
	}
	if err = yaml.Unmarshal(b, &file); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if file.Type == "" {
		file.Type = "journey"
	}
	var raw json.RawMessage
	if err = c.api(ctx, "POST", "/api/uptime/journeys/test", map[string]any{"type": file.Type, "spec": file.Spec}, &raw); err != nil {
		return err
	}
	var r journeyRun
	if err = json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if asJSON {
		err = c.printJSON(raw)
	} else {
		c.printJourney(r)
	}
	if err == nil && !r.Up {
		return errors.New("the journey failed")
	}
	return err
}

type journeyMonitorRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	State struct {
		Status string `json:"status"`
	} `json:"state"`
}

func (c *CLI) journeyMonitors(ctx context.Context) ([]journeyMonitorRow, error) {
	out := []journeyMonitorRow{}
	for _, typ := range []string{"journey", "browser-journey"} {
		var list []journeyMonitorRow
		if err := c.api(ctx, "GET", "/api/uptime/monitors?type="+typ, nil, &list); err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// journeyMonitor finds a journey by its ID or name.
func (c *CLI) journeyMonitor(ctx context.Context, ref string) (string, error) {
	list, err := c.journeyMonitors(ctx)
	if err != nil {
		return "", err
	}
	found := []string{}
	for _, m := range list {
		if m.ID == ref {
			return m.ID, nil
		}
		if strings.EqualFold(m.Name, ref) {
			found = append(found, m.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no journey %q", ref)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("more than one journey is named %q; use its ID", ref)
}
