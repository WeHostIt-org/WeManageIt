package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ai covers the AI pieces a pipeline or a terminal needs: running the
// assistant and helper evaluations (docs/AI-EVALUATIONS.md, exiting 1
// when a case fails, for CI) and reading the local model servers
// (docs/AI-LOCAL-MODELS.md). Everything runs as the key's person.
func (c *CLI) ai(ctx context.Context, args []string) error {
	usage := usageError("usage: wmi ai evals [--json] | evals run NAME|ID [--version N] [--hash H] [--json] | evals runs NAME|ID [--json] | models [--json] | models check NAME|ID [--json]")
	if len(args) == 0 {
		return usage
	}
	rest := args[1:]
	switch args[0] {
	case "evals", "eval", "evaluations":
		if len(rest) > 0 && rest[0] == "run" {
			return c.aiEvalRun(ctx, rest[1:])
		}
		if len(rest) > 0 && rest[0] == "runs" {
			return c.aiEvalRuns(ctx, rest[1:])
		}
		return c.aiEvals(ctx, rest)
	case "models", "model-servers":
		if len(rest) > 0 && rest[0] == "check" {
			return c.aiModelCheck(ctx, rest[1:])
		}
		return c.aiModels(ctx, rest)
	}
	return usage
}

type cliEvalRun struct {
	ID        string    `json:"id"`
	RunAs     string    `json:"runAs"`
	State     string    `json:"state"`
	StartedAt time.Time `json:"startedAt"`
	Passed    int       `json:"passed"`
	Failed    int       `json:"failed"`
	Tokens    int64     `json:"tokens"`
	Error     string    `json:"error"`
	// EvalVersion and EvalHash are the definition the run used.
	EvalVersion int    `json:"evalVersion"`
	EvalHash    string `json:"evalHash"`
	Results     []struct {
		Name   string `json:"name"`
		Passed bool   `json:"passed"`
		Error  string `json:"error"`
		Checks []struct {
			Name   string `json:"name"`
			Passed bool   `json:"passed"`
			Note   string `json:"note"`
		} `json:"checks"`
	} `json:"results"`
}

type cliEval struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Title   string      `json:"title"`
	Cases   []any       `json:"cases"`
	Version int         `json:"version"`
	Hash    string      `json:"hash"`
	LastRun *cliEvalRun `json:"lastRun"`
}

func (c *CLI) evalList(ctx context.Context) ([]cliEval, error) {
	var list []cliEval
	err := c.api(ctx, "GET", "/api/ai/evals", nil, &list)
	return list, err
}

// findEval matches an evaluation by id, or by name ignoring case.
func findEval(list []cliEval, ref string) (cliEval, error) {
	for _, e := range list {
		if e.ID == ref {
			return e, nil
		}
	}
	for _, e := range list {
		if strings.EqualFold(e.Name, ref) {
			return e, nil
		}
	}
	return cliEval{}, fmt.Errorf("no evaluation named %q", ref)
}

func (c *CLI) aiEvals(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("evals", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	list, err := c.evalList(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, e := range list {
		last := "never run"
		if e.LastRun != nil {
			last = fmt.Sprintf("%s %d/%d", e.LastRun.State, e.LastRun.Passed, e.LastRun.Passed+e.LastRun.Failed)
		}
		rows = append(rows, []string{e.Name, e.Title, strconv.Itoa(len(e.Cases)), fmt.Sprintf("%d %s", e.Version, e.Hash), last, e.ID})
	}
	c.table("NAME\tOF\tCASES\tVERSION\tLAST RUN\tID", rows)
	return nil
}

// aiEvalRun runs an evaluation and waits for it (up to ten minutes), then
// prints each case. It exits 1 when a case failed or the run stopped.
// --version and --hash pin the definition (for CI): the run is refused
// when the evaluation changed, or was deleted and recreated, since.
func (c *CLI) aiEvalRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("evals run", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	version := fs.Int("version", 0, "run only if the evaluation is at this version")
	hash := fs.String("hash", "", "run only if the evaluation's definition has this hash")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi ai evals run NAME|ID [--version N] [--hash H] [--json]")
	}
	list, err := c.evalList(ctx)
	if err != nil {
		return err
	}
	e, err := findEval(list, rest[0])
	if err != nil {
		return err
	}
	var run cliEvalRun
	q := url.Values{"wait": {"1"}}
	if *version > 0 {
		q.Set("version", strconv.Itoa(*version))
	}
	if *hash != "" {
		q.Set("hash", *hash)
	}
	if err := c.api(ctx, "POST", "/api/ai/evals/"+url.PathEscape(e.ID)+"/run?"+q.Encode(), nil, &run); err != nil {
		return err
	}
	if *asJSON {
		if err := c.printJSON(run); err != nil {
			return err
		}
	} else {
		c.printEvalRun(e.Name, run)
	}
	if run.State != "passed" {
		return jobExit(1)
	}
	return nil
}

func (c *CLI) printEvalRun(name string, run cliEvalRun) {
	fmt.Fprintf(c.Stdout, "%s (version %d, %s): %s, %d passed, %d failed, %d tokens, as %s\n", name, run.EvalVersion, run.EvalHash, run.State, run.Passed, run.Failed, run.Tokens, run.RunAs)
	if run.Error != "" {
		fmt.Fprintln(c.Stdout, "  ", run.Error)
	}
	for _, r := range run.Results {
		mark := "PASS"
		if !r.Passed {
			mark = "FAIL"
		}
		fmt.Fprintf(c.Stdout, "%s %s\n", mark, r.Name)
		if r.Error != "" {
			fmt.Fprintf(c.Stdout, "     %s\n", r.Error)
		}
		for _, ch := range r.Checks {
			if !ch.Passed {
				line := "     failed: " + ch.Name
				if ch.Note != "" {
					line += " (" + ch.Note + ")"
				}
				fmt.Fprintln(c.Stdout, line)
			}
		}
	}
}

func (c *CLI) aiEvalRuns(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("evals runs", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi ai evals runs NAME|ID [--json]")
	}
	list, err := c.evalList(ctx)
	if err != nil {
		return err
	}
	e, err := findEval(list, rest[0])
	if err != nil {
		return err
	}
	var runs []cliEvalRun
	if err := c.api(ctx, "GET", "/api/ai/evals/"+url.PathEscape(e.ID)+"/runs", nil, &runs); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(runs)
	}
	rows := [][]string{}
	for _, r := range runs {
		rows = append(rows, []string{r.StartedAt.Local().Format("2006-01-02 15:04"), r.State, strconv.Itoa(r.Passed), strconv.Itoa(r.Failed),
			strconv.FormatInt(r.Tokens, 10), r.RunAs, r.ID})
	}
	c.table("STARTED\tSTATE\tPASSED\tFAILED\tTOKENS\tAS\tID", rows)
	return nil
}

type cliModelServer struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	KindTitle    string   `json:"kindTitle"`
	Endpoint     string   `json:"endpoint"`
	Enabled      bool     `json:"enabled"`
	Up           bool     `json:"up"`
	Error        string   `json:"error"`
	LatencyMs    int      `json:"latencyMs"`
	Models       []any    `json:"models"`
	Loaded       []any    `json:"loaded"`
	TokensPerSec float64  `json:"tokensPerSec"`
	Provider     string   `json:"provider"`
	PendingPulls []string `json:"pendingPulls"`
}

func (c *CLI) aiModels(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []cliModelServer
	if err := c.api(ctx, "GET", "/api/ai/model-servers", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, s := range list {
		state := "down"
		switch {
		case !s.Enabled:
			state = "off"
		case s.Up:
			state = fmt.Sprintf("up %dms", s.LatencyMs)
		}
		tps := ""
		if s.TokensPerSec > 0 {
			tps = strconv.FormatFloat(s.TokensPerSec, 'f', 1, 64)
		}
		rows = append(rows, []string{s.Name, s.KindTitle, state, fmt.Sprintf("%d/%d", len(s.Loaded), len(s.Models)), tps, s.Provider, s.ID})
	}
	c.table("NAME\tKIND\tSTATE\tLOADED/MODELS\tTOKENS/S\tPROVIDER\tID", rows)
	return nil
}

func (c *CLI) aiModelCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("models check", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi ai models check NAME|ID [--json]")
	}
	var list []cliModelServer
	if err := c.api(ctx, "GET", "/api/ai/model-servers", nil, &list); err != nil {
		return err
	}
	id := ""
	for _, s := range list {
		if s.ID == rest[0] || strings.EqualFold(s.Name, rest[0]) {
			id = s.ID
		}
	}
	if id == "" {
		return errors.New("no model server named " + strconv.Quote(rest[0]))
	}
	var s cliModelServer
	if err := c.api(ctx, "POST", "/api/ai/model-servers/"+url.PathEscape(id)+"/check", nil, &s); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(s)
	}
	if !s.Up {
		fmt.Fprintf(c.Stdout, "%s is down: %s\n", s.Name, s.Error)
		return jobExit(1)
	}
	fmt.Fprintf(c.Stdout, "%s is up (%d ms), %d models, %d loaded\n", s.Name, s.LatencyMs, len(s.Models), len(s.Loaded))
	return nil
}
