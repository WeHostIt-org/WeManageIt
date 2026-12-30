package dbt

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Limits of a project's files, which travel with every run.
const (
	maxFiles = 2000
	maxFile  = 1 << 20
	maxTotal = 4 << 20
)

// built are folders dbt and Python write, which a project leaves out.
var built = []string{"target", "dbt_packages", "dbt_modules", "logs", ".git", ".venv", "venv", "node_modules", "__pycache__"}

// skip reports whether a project leaves a file out.
func skip(name string) bool {
	parts := strings.Split(name, "/")
	for _, p := range parts[:len(parts)-1] {
		if slices.Contains(built, p) {
			return true
		}
	}
	// A profile holds a database's password; WeManageIt writes its own.
	base := parts[len(parts)-1]
	return base == "profiles.yml" || base == ".env" || base == ".user.yml"
}

// validPath reports whether a project may hold a file of this name.
func validPath(name string) bool {
	return name != "" && len(name) <= 300 && path.Clean(name) == name && !strings.HasPrefix(name, "/") && name != ".." && !strings.HasPrefix(name, "../") &&
		!strings.ContainsAny(name, "\\\x00\r\n") && !strings.Contains(name, ":")
}

// text reports whether a file is text that PostgreSQL can keep.
func text(body string) bool { return utf8.ValidString(body) && !strings.Contains(body, "\x00") }

// tidy checks a project's files. Files that are not text are left out:
// dbt's own are all text.
func tidy(files map[string]string) (map[string]string, error) {
	out, total := map[string]string{}, 0
	for name, body := range files {
		switch {
		case skip(name) || !text(body):
			continue
		case !validPath(name):
			return nil, fmt.Errorf("%q is not a file name a project can have", name)
		case len(body) > maxFile:
			return nil, fmt.Errorf("%s is over 1 MiB; load large seeds into the database instead", name)
		}
		total += len(body)
		out[name] = body
	}
	switch {
	case out["dbt_project.yml"] == "":
		return nil, errors.New("There is no dbt_project.yml here. Choose the folder that holds it")
	case len(out) > maxFiles:
		return nil, fmt.Errorf("A project holds up to %d files", maxFiles)
	case total > maxTotal:
		return nil, errors.New("A project's files are at most 4 MiB together")
	}
	return out, nil
}

// merged is a project's files with the changes made here on top; a null
// change removes its file.
func merged(files map[string]string, edits map[string]*string) map[string]string {
	out := make(map[string]string, len(files)+len(edits))
	for k, v := range files {
		out[k] = v
	}
	for k, v := range edits {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = *v
		}
	}
	return out
}

// Commands are what a run can do; parse reads the graph and builds nothing.
var Commands = []string{"build", "run", "test", "seed", "snapshot", "parse"}

var selector = regexp.MustCompile(`^[A-Za-z0-9_.:+*@/,][A-Za-z0-9_.:+*@/,\-]*$`)

// checkSelect checks dbt's node selection: names, tags and paths with
// their + operators, never another option.
func checkSelect(s string) (string, error) {
	words := strings.Fields(s)
	if len(s) > 1000 {
		return "", errors.New("The selection is at most 1,000 characters")
	}
	for _, w := range words {
		if !selector.MatchString(w) {
			return "", fmt.Errorf("%q is not a dbt selection, such as stg_orders+ or tag:daily", w)
		}
	}
	return strings.Join(words, " "), nil
}

// Test is one of a node's data tests.
type Test struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Column string `json:"column"`
}

// Node is a model, seed, snapshot, source or exposure of a project.
type Node struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Path         string   `json:"path"`
	Package      string   `json:"package"`
	Relation     string   `json:"relation"`
	Materialized string   `json:"materialized"`
	Description  string   `json:"description"`
	Tags         []string `json:"tags"`
	Columns      []string `json:"columns"`
	Reads        []string `json:"reads"`
	Tests        []Test   `json:"tests"`
}

// Result is what a run did with a node or a test.
type Result struct {
	ID       string  `json:"id"`
	Status   string  `json:"status"`
	Seconds  float64 `json:"seconds"`
	Message  string  `json:"message"`
	Failures int     `json:"failures"`
}

// output is what run.py returns; graph is null when dbt could not read
// the project.
type output struct {
	Graph   []Node   `json:"graph"`
	Results []Result `json:"results"`
}

// count sums a run's results up: what went right, what failed and what
// was left out because something before it failed.
func count(results []Result) (passed, failed, skipped int) {
	for _, r := range results {
		switch r.Status {
		case "success", "pass", "warn", "no-op":
			passed++
		case "skipped":
			skipped++
		default:
			failed++
		}
	}
	return
}
