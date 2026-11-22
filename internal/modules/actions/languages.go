package actions

import (
	"context"
	"net/http"
	"strings"

	"wemanageit/internal/platform"
)

// Language is one row of the supported-language matrix: what a runtime
// does in WeManageIt, read from the code that runs it rather than from
// what the editor can highlight.
type Language struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// Runs says where a run executes.
	Runs string `json:"runs"`
	// Version is the pinned image, the Deno version on Core (empty when
	// Deno is missing) or the database drivers.
	Version string `json:"version"`
	// Available is false when nothing can run it now: Deno is missing on
	// Core, or a container runtime has no Docker server and no live worker
	// that has the interpreter.
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Editor is the syntax highlighting; only TypeScript on Deno also has
	// type checking and API completion.
	Editor     string `json:"editor"`
	TypeChecks bool   `json:"typeChecks"`
	// Inputs is true when the input form is read from the script.
	Inputs bool `json:"inputs"`
	// Packages names the dependency ecosystem, empty when there is none.
	Packages      string `json:"packages"`
	SharedModules bool   `json:"sharedModules"`
	Workflows     bool   `json:"workflows"`
	// Workers counts live workers that report the interpreter.
	Workers int `json:"workers"`
	// Evidence lists the automated checks behind the row; Conditional ones
	// run only where the interpreter is configured for the test suite.
	Evidence []Evidence `json:"evidence"`
}

// Evidence is an automated check of a runtime.
type Evidence struct {
	Test        string `json:"test"`
	Proves      string `json:"proves"`
	Conditional bool   `json:"conditional,omitempty"`
}

// workerInterpreters are the runtimes workers report (internal/worker).
var workerInterpreters = []string{"deno", "node", "bun", "python", "bash", "sh", "perl", "lua", "powershell", "php", "ruby", "go"}

// evidence names the tests that exercise each runtime. A runtime that is
// not listed here has only its template and pinned image checked.
var evidence = map[string][]Evidence{
	"deno":       {{Test: "TestActionsRunWithDeno", Proves: "Runs on Core with Deno, with inputs, results and the API client"}, {Test: "TestActionAuthoring", Proves: "Drafts, tests and deploys keep the deployed version running"}, {Test: "TestWorkers", Proves: "Runs on a tagged worker", Conditional: true}},
	"node":       {{Test: "TestWrappers", Proves: "main receives the inputs and returns the result", Conditional: true}, {Test: "TestWorkflowReplay", Proves: "Durable workflow replay", Conditional: true}},
	"python":     {{Test: "TestActionRuntimes", Proves: "Container run against a stand-in Docker engine, with bindings and removal"}, {Test: "TestWrappers", Proves: "main receives the inputs and returns the result", Conditional: true}, {Test: "TestWorkflowReplay", Proves: "Durable workflow replay", Conditional: true}, {Test: "TestActionDependencies", Proves: "Requirements are resolved, locked and installed"}},
	"php":        {{Test: "TestWrappers", Proves: "main receives the inputs and returns the result", Conditional: true}},
	"ruby":       {{Test: "TestWrappers", Proves: "main receives the inputs and returns the result", Conditional: true}},
	"powershell": {{Test: "TestWrappers", Proves: "param() receives the inputs and the result is returned", Conditional: true}},
	"bash":       {{Test: "TestWrappers", Proves: "Inputs arrive as positional arguments", Conditional: true}},
	"sh":         {{Test: "TestWrappers", Proves: "Inputs arrive as positional arguments", Conditional: true}},
	"perl":       {{Test: "TestWrappers", Proves: "WMI_ARGS reaches the script and its result file is read", Conditional: true}},
	"lua":        {{Test: "TestWrappers", Proves: "WMI_ARGS reaches the script and its result file is read", Conditional: true}},
	"ssh":        {{Test: "TestWorkers", Proves: "Runs with bash on a host over SSH, checking its key", Conditional: true}},
	"sql":        {{Test: "TestActionRuntimes", Proves: "Statements and parameters on PostgreSQL"}},
	"ansible":    {{Test: "TestActionRuntimes", Proves: "Playbook, inventory and variables reach the container"}},
	"container":  {{Test: "TestActionRuntimes", Proves: "Image and command run against a stand-in Docker engine"}},
}

// languageFixed explains why an Action's runtime cannot change: its runs,
// schedules and callers rely on the language of the deployed version.
const languageFixed = "An Action's language cannot change once it is saved. Create a copy in another language instead; the original keeps running."

// sameLanguage treats an empty runtime as Deno, as older Actions store it.
func sameLanguage(runtime string) string {
	if runtime == "" {
		return "deno"
	}
	return runtime
}

// languageChanged answers 409 when a save would change an existing
// Action's runtime. A missing Action is left to the caller's 404.
func (m *Module) languageChanged(w http.ResponseWriter, r *http.Request, id, runtime string) bool {
	var current string
	if m.DB.QueryRow(r.Context(), `SELECT runtime FROM actions WHERE id::text=$1`, id).Scan(&current) != nil {
		return false
	}
	if sameLanguage(current) != sameLanguage(runtime) {
		platform.Error(w, 409, languageFixed)
		return true
	}
	return false
}

func (m *Module) languages(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.Languages(r.Context()))
}

// Languages builds the matrix. Docker servers and live workers decide
// whether a container runtime can run now.
func (m *Module) Languages(ctx context.Context) []Language {
	workers := map[string]int{}
	if rows, err := m.DB.Query(ctx, `SELECT unnest(runtimes),count(*) FROM workers WHERE last_seen>now()-interval '60 seconds' GROUP BY 1`); err == nil {
		for rows.Next() {
			var id string
			var n int
			if rows.Scan(&id, &n) == nil {
				workers[id] = n
			}
		}
		rows.Close()
	}
	var servers int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM environments WHERE kind='docker'`).Scan(&servers)
	runner := map[string]bool{}
	for _, id := range m.runner(ctx).Runtimes {
		runner[id] = true
	}
	deno := m.DenoVersion()
	out := make([]Language, 0, len(Runtimes))
	for _, rt := range Runtimes {
		l := Language{ID: rt.ID, Label: rt.Label, Kind: rt.Kind, Editor: rt.Language, TypeChecks: rt.ID == "deno",
			Inputs: Infers(rt.ID), SharedModules: SharesModules(rt.ID), Workflows: rt.ID == "deno" || rt.ID == "bun" || rt.ID == "node" || rt.ID == "python",
			Workers: workers[rt.ID], Evidence: evidence[rt.ID], Available: true}
		for _, e := range Ecosystems {
			if e.ID == EcosystemFor(rt.ID) {
				l.Packages = e.Label
			}
		}
		if l.Evidence == nil {
			l.Evidence = []Evidence{}
		}
		switch rt.Kind {
		case "deno":
			l.Runs, l.Version = "On Core, or on a worker with a tag", deno
			if deno == "" {
				l.Available, l.Reason = false, "Deno is not installed on Core"
			}
		case "sql":
			l.Runs, l.Version = "On Core, against the connection's database", strings.Join(Dialects, ", ")
		case "ssh":
			l.Runs, l.Version = "With bash on the host in an SSH secret", "The host's bash"
		default:
			l.Runs, l.Version = "On WeManageIt (the bundled runner, else the default Docker Server), in a container on a Docker Server, or on a worker with a tag", rt.Image
			if runner[rt.ID] {
				l.Runs = "On WeManageIt's bundled runner now, or in a container on a Docker Server, or on a worker with a tag"
			}
			if needsContainer(rt) {
				l.Runs = "In a container on a Docker Server (placed on WeManageIt: the default Docker Server)"
			}
			if rt.ID == "container" {
				l.Version = "The image you choose"
			}
			if servers == 0 && (workers[rt.ID] == 0 || needsContainer(rt)) {
				l.Available, l.Reason = false, "Add a Docker Server, start the bundled runner (wmi-runner) or add a worker to run it"
			}
		}
		out = append(out, l)
	}
	return out
}
