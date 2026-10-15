// Package flows runs visual workflows: graphs of steps written in any
// Action runtime, Actions and other Flows, with branches, loops, retries,
// timeouts, caching and failure handling. Definitions use the OpenFlow
// format; each run is a coordinating execution whose steps are child
// executions.
package flows

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/modules/actions"
)

// OpenFlow is a flow definition in the OpenFlow format.
type OpenFlow struct {
	Summary     string          `json:"summary"`
	Description string          `json:"description,omitempty"`
	Value       FlowValue       `json:"value"`
	Schema      *actions.Schema `json:"schema,omitempty"`
}

// FlowValue holds a flow's steps and flow-wide settings.
type FlowValue struct {
	Modules []Step `json:"modules"`
	// FailureModule runs when a step fails and nothing handles it; it gets
	// error with the message and the failed step.
	FailureModule *Step `json:"failure_module,omitempty"`
	// EarlyReturn names a top-level step: when it finishes, its result is
	// returned to the caller while the remaining steps continue.
	EarlyReturn string `json:"early_return,omitempty"`
	// Notes and Groups are editor annotations; OpenFlow readers ignore them.
	Notes  []Note  `json:"notes,omitempty"`
	Groups []Group `json:"groups,omitempty"`
}

// Step is one step (an OpenFlow module).
type Step struct {
	ID      string      `json:"id"`
	Summary string      `json:"summary,omitempty"`
	Value   ModuleValue `json:"value"`
	// StopAfterIf ends the flow, or breaks out of the enclosing loop, when
	// its expression is true for the step's result.
	StopAfterIf *StopAfterIf `json:"stop_after_if,omitempty"`
	// SkipIf skips the step when its expression is true.
	SkipIf *Expr `json:"skip_if,omitempty"`
	// Sleep waits this many seconds after the step.
	Sleep *InputTransform `json:"sleep,omitempty"`
	// CacheTTL reuses the step's result for the same inputs for this many
	// seconds.
	CacheTTL int `json:"cache_ttl,omitempty"`
	// Timeout stops each attempt after this many seconds.
	Timeout int    `json:"timeout,omitempty"`
	Retry   *Retry `json:"retry,omitempty"`
	// Mock replaces the step with a pinned result in test runs.
	Mock *Mock `json:"mock,omitempty"`
	// ContinueOnError makes a failure the step's result ({"error": ...})
	// instead of failing the flow.
	ContinueOnError bool `json:"continue_on_error,omitempty"`
	// Priority orders the step's executions among pending ones (-100 to
	// 100).
	Priority int `json:"priority,omitempty"`
	// DeleteAfterUse deletes the step's execution arguments, output and
	// result once the flow has read it.
	DeleteAfterUse bool `json:"delete_after_use,omitempty"`
	// Suspend waits for an approval after the step: the run ends its
	// execution and resumes on another once someone responds.
	Suspend *Suspend `json:"suspend,omitempty"`
}

// Suspend is an approval step's options, as in OpenFlow.
type Suspend struct {
	// RequiredEvents is the number of approvals needed; WeManageIt waits
	// for one.
	RequiredEvents int `json:"required_events,omitempty"`
	// Timeout is how long to wait, in seconds: at most 30 days, 7 by default.
	Timeout    int         `json:"timeout,omitempty"`
	ResumeForm *ResumeForm `json:"resume_form,omitempty"`
	// UserAuthRequired lets only signed-in workspace members respond.
	UserAuthRequired bool `json:"user_auth_required,omitempty"`
	// UserGroupsRequired is a list of workspace groups whose members may
	// respond, static or from an expression.
	UserGroupsRequired *InputTransform `json:"user_groups_required,omitempty"`
	// SelfApprovalDisabled stops whoever started the run from approving.
	SelfApprovalDisabled bool `json:"self_approval_disabled,omitempty"`
	HideCancel           bool `json:"hide_cancel,omitempty"`
	// Description is Markdown shown above the form.
	Description string `json:"description,omitempty"`
}

type ResumeForm struct {
	Schema *actions.Schema `json:"schema,omitempty"`
}

// ModuleValue is what a step does.
type ModuleValue struct {
	// Type is rawscript, script (an Action), flow (a subflow),
	// forloopflow, whileloopflow, branchone, branchall or identity, or
	// plugin: a plugin's Flow step, Path plugin:<plugin>:<step> (a
	// WeManageIt extension other OpenFlow readers do not know).
	Type string `json:"type"`
	// Content and Language are an inline script.
	Content  string `json:"content,omitempty"`
	Language string `json:"language,omitempty"`
	// Path names an Action (script) or Flow (flow) of the workspace, by
	// name or ID.
	Path string `json:"path,omitempty"`
	// InputTransforms compute the step's inputs.
	InputTransforms map[string]InputTransform `json:"input_transforms,omitempty"`
	// Iterator is a for loop's list.
	Iterator     *InputTransform `json:"iterator,omitempty"`
	Modules      []Step          `json:"modules,omitempty"`
	SkipFailures bool            `json:"skip_failures,omitempty"`
	Parallel     bool            `json:"parallel,omitempty"`
	Parallelism  int             `json:"parallelism,omitempty"`
	Branches     []Branch        `json:"branches,omitempty"`
	// Default runs when no branch of a branchone matches.
	Default []Step `json:"default,omitempty"`
	// Runtime picks an Action runtime the language does not name (r,
	// browser, container, node); Settings are its runtime settings.
	// Tag routes a script step to workers with the tag.
	Tag      string            `json:"tag,omitempty"`
	Runtime  string            `json:"x-wmi-runtime,omitempty"`
	Settings *actions.Settings `json:"x-wmi-settings,omitempty"`
	// Connection names the plugin connection (by name or ID) a plugin
	// step runs for, when the plugin has several.
	Connection string `json:"x-wmi-connection,omitempty"`
}

// Branch is a conditional (branchone) or parallel (branchall) branch.
type Branch struct {
	Summary     string `json:"summary,omitempty"`
	Expr        string `json:"expr,omitempty"`
	Modules     []Step `json:"modules"`
	SkipFailure bool   `json:"skip_failure,omitempty"`
}

// InputTransform is a static value or a JavaScript expression over
// flow_input, results, previous_result and, in loops, flow_input.iter.
type InputTransform struct {
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`
	Expr  string `json:"expr,omitempty"`
}

type StopAfterIf struct {
	Expr string `json:"expr"`
	// SkipIfStopped marks the run skipped rather than succeeded.
	SkipIfStopped bool `json:"skip_if_stopped,omitempty"`
	// ErrorMessage fails the run with this message instead.
	ErrorMessage string `json:"error_message,omitempty"`
}

type Expr struct {
	Expr string `json:"expr"`
}

// Retry repeats a failed step: a constant delay, or one that grows.
type Retry struct {
	Constant    *ConstantRetry    `json:"constant,omitempty"`
	Exponential *ExponentialRetry `json:"exponential,omitempty"`
}
type ConstantRetry struct {
	Attempts int `json:"attempts"`
	Seconds  int `json:"seconds"`
}
type ExponentialRetry struct {
	Attempts   int     `json:"attempts"`
	Multiplier float64 `json:"multiplier"`
	Seconds    int     `json:"seconds"`
}

type Mock struct {
	Enabled     bool `json:"enabled"`
	ReturnValue any  `json:"return_value"`
}

// Note is a Markdown sticky note on the canvas.
type Note struct {
	ID    string  `json:"id"`
	Text  string  `json:"text"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Width float64 `json:"width,omitempty"`
	Color string  `json:"color,omitempty"`
}

// Group gathers consecutive steps under a name; collapsed groups show as
// one node.
type Group struct {
	ID        string   `json:"id"`
	Summary   string   `json:"summary"`
	Modules   []string `json:"modules"`
	Collapsed bool     `json:"collapsed,omitempty"`
	Color     string   `json:"color,omitempty"`
}

// languages map OpenFlow languages to Action runtimes.
var languages = map[string]string{
	"deno": "deno", "bun": "bun", "nativets": "node", "python3": "python", "go": "go", "bash": "bash", "powershell": "powershell",
	"php": "php", "rust": "rust", "csharp": "csharp", "nu": "nushell", "java": "java", "ruby": "ruby", "duckdb": "duckdb", "ansible": "ansible",
	"postgresql": "sql", "mysql": "sql", "bigquery": "sql", "snowflake": "sql", "mssql": "sql", "oracledb": "sql",
}

// dialects map OpenFlow SQL languages to Action SQL dialects.
var dialects = map[string]string{"postgresql": "postgresql", "mysql": "mysql", "bigquery": "bigquery", "snowflake": "snowflake", "mssql": "mssql", "oracledb": "oracle"}

// Languages lists the step languages, for the editor.
func Languages() []string {
	out := make([]string, 0, len(languages))
	for k := range languages {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// runtimeOf is the Action runtime of an inline script step.
func runtimeOf(v ModuleValue) (string, error) {
	if v.Runtime != "" {
		if _, ok := actions.RuntimeByID(v.Runtime); !ok {
			return "", fmt.Errorf("unknown runtime %q", v.Runtime)
		}
		return v.Runtime, nil
	}
	rt, ok := languages[v.Language]
	if !ok {
		return "", fmt.Errorf("unknown language %q", v.Language)
	}
	return rt, nil
}

var (
	stepID      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	inputName   = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$`)
	moduleTypes = []string{"rawscript", "script", "flow", "forloopflow", "whileloopflow", "branchone", "branchall", "identity", "plugin"}
)

const (
	maxModules      = 500
	maxDepth        = 8
	maxSleep        = 6 * 3600
	maxStepTimeout  = 24 * 3600
	maxCacheTTL     = 30 * 24 * 3600
	maxParallelism  = 16
	maxApprovalWait = 30 * 24 * 3600
)

type checker struct {
	ids      map[string]bool
	count    int
	problems []string
}

func (c *checker) problem(format string, args ...any) {
	if len(c.problems) < 50 {
		c.problems = append(c.problems, fmt.Sprintf(format, args...))
	}
}

func (c *checker) transform(where string, t *InputTransform) {
	if t == nil {
		return
	}
	switch t.Type {
	case "static":
	case "javascript":
		if err := compile(t.Expr); err != nil {
			c.problem("%s: %v", where, err)
		}
	default:
		c.problem("%s: an input is static or javascript", where)
	}
}

func (c *checker) expr(where, expr string) {
	if strings.TrimSpace(expr) == "" {
		c.problem("%s: write an expression", where)
	} else if err := compile(expr); err != nil {
		c.problem("%s: %v", where, err)
	}
}

func (c *checker) modules(mods []Step, depth int) {
	if depth > maxDepth {
		c.problem("Steps nest at most %d levels deep", maxDepth)
		return
	}
	for i := range mods {
		c.module(&mods[i], depth)
	}
}

func (c *checker) module(m *Step, depth int) {
	c.count++
	if c.count > maxModules {
		if c.count == maxModules+1 {
			c.problem("A flow has at most %d steps", maxModules)
		}
		return
	}
	where := "Step " + m.ID
	switch {
	case !stepID.MatchString(m.ID):
		c.problem("Step IDs are lower-case letters, digits and underscores, starting with a letter: %q", m.ID)
	case c.ids[m.ID]:
		c.problem("Two steps have the ID %s", m.ID)
	}
	c.ids[m.ID] = true
	if utf8.RuneCountInString(m.Summary) > 200 {
		c.problem("%s: keep the summary to 200 characters", where)
	}
	v := &m.Value
	if !slices.Contains(moduleTypes, v.Type) {
		c.problem("%s: unknown step type %q", where, v.Type)
		return
	}
	for name, t := range v.InputTransforms {
		if !inputName.MatchString(name) {
			c.problem("%s: invalid input name %q", where, name)
		}
		t := t
		c.transform(where+" input "+name, &t)
	}
	switch v.Type {
	case "rawscript":
		if _, err := runtimeOf(*v); err != nil {
			c.problem("%s: %v", where, err)
		}
		if strings.TrimSpace(v.Content) == "" {
			c.problem("%s: write the script", where)
		}
	case "script", "flow":
		if strings.TrimSpace(v.Path) == "" {
			c.problem("%s: choose the %s to run", where, map[string]string{"script": "Action", "flow": "Flow"}[v.Type])
		}
	case "plugin":
		if !strings.HasPrefix(v.Path, "plugin:") || strings.Count(v.Path, ":") != 2 {
			c.problem("%s: choose the plugin step to run", where)
		}
		if len(v.Connection) > 80 {
			c.problem("%s: a connection name is up to 80 characters", where)
		}
	case "forloopflow":
		if v.Iterator == nil {
			c.problem("%s: give the list to iterate over", where)
		}
		c.transform(where+" iterator", v.Iterator)
		c.modules(v.Modules, depth+1)
	case "whileloopflow":
		c.modules(v.Modules, depth+1)
	case "branchone", "branchall":
		if len(v.Branches) == 0 || len(v.Branches) > 32 {
			c.problem("%s: give 1 to 32 branches", where)
		}
		for i, b := range v.Branches {
			if v.Type == "branchone" {
				c.expr(fmt.Sprintf("%s branch %d", where, i+1), b.Expr)
			}
			c.modules(b.Modules, depth+1)
		}
		c.modules(v.Default, depth+1)
	}
	if v.Parallelism < 0 || v.Parallelism > maxParallelism {
		c.problem("%s: run at most %d iterations or branches at once", where, maxParallelism)
	}
	if m.StopAfterIf != nil {
		c.expr(where+" stop condition", m.StopAfterIf.Expr)
	}
	if m.SkipIf != nil {
		c.expr(where+" skip condition", m.SkipIf.Expr)
	}
	if m.Sleep != nil {
		c.transform(where+" sleep", m.Sleep)
		if n, ok := m.Sleep.Value.(float64); m.Sleep.Type == "static" && (!ok || n < 0 || n > maxSleep) {
			c.problem("%s: sleep 0 to %d seconds", where, maxSleep)
		}
	}
	if s := m.Suspend; s != nil {
		if s.RequiredEvents > 1 {
			c.problem("%s: an approval step waits for one approval", where)
		}
		if s.Timeout < 0 || s.Timeout > maxApprovalWait {
			c.problem("%s: wait for an approval at most 30 days", where)
		}
		if s.ResumeForm != nil && s.ResumeForm.Schema != nil {
			if s.ResumeForm.Schema.Type == "" {
				s.ResumeForm.Schema.Type = "object"
			}
			if err := s.ResumeForm.Schema.Validate(); err != nil {
				c.problem("%s approval form: %v", where, err)
			}
		}
		c.transform(where+" approval groups", s.UserGroupsRequired)
		if len(s.Description) > 10000 {
			c.problem("%s: an approval description is at most 10000 characters", where)
		}
	}
	if m.Priority < -100 || m.Priority > 100 {
		c.problem("%s: priority is -100 to 100", where)
	}
	if len(m.Value.Tag) > 50 || strings.ContainsAny(m.Value.Tag, " ,") {
		c.problem("%s: a worker tag is up to 50 characters without spaces or commas", where)
	}
	if m.Timeout < 0 || m.Timeout > maxStepTimeout {
		c.problem("%s: a timeout is at most 24 hours", where)
	}
	if m.CacheTTL < 0 || m.CacheTTL > maxCacheTTL {
		c.problem("%s: cache results for at most 30 days", where)
	}
	if r := m.Retry; r != nil {
		if r.Constant != nil && (r.Constant.Attempts < 0 || r.Constant.Attempts > 20 || r.Constant.Seconds < 0 || r.Constant.Seconds > 3600) {
			c.problem("%s: retry up to 20 times, waiting up to an hour", where)
		}
		if e := r.Exponential; e != nil && (e.Attempts < 0 || e.Attempts > 20 || e.Seconds < 0 || e.Seconds > 3600 || e.Multiplier < 1 || e.Multiplier > 10) {
			c.problem("%s: exponential retries take up to 20 attempts, a delay up to an hour and a multiplier from 1 to 10", where)
		}
	}
}

// check validates a definition's shape; references are checked when it is
// saved or run.
func check(f *OpenFlow) error {
	c := &checker{ids: map[string]bool{}}
	if utf8.RuneCountInString(f.Summary) > 200 || utf8.RuneCountInString(f.Description) > 2000 {
		c.problem("Keep the summary to 200 and the description to 2000 characters")
	}
	if err := f.Schema.Validate(); err != nil {
		c.problem("Inputs: %v", err)
	}
	c.modules(f.Value.Modules, 0)
	if f.Value.FailureModule != nil {
		if f.Value.FailureModule.ID == "" {
			f.Value.FailureModule.ID = "failure"
		}
		c.module(f.Value.FailureModule, 0)
	}
	if r := f.Value.EarlyReturn; r != "" && !slices.ContainsFunc(f.Value.Modules, func(m Step) bool { return m.ID == r }) {
		c.problem("Early return names %s, which is not a top-level step", r)
	}
	if len(f.Value.Notes) > 200 || len(f.Value.Groups) > 100 {
		c.problem("A flow has at most 200 notes and 100 groups")
	}
	for _, n := range f.Value.Notes {
		if len(n.Text) > 10000 {
			c.problem("Keep notes under 10,000 characters")
		}
	}
	for _, g := range f.Value.Groups {
		for _, id := range g.Modules {
			if !c.ids[id] {
				c.problem("Group %s names a step that does not exist: %s", g.Summary, id)
			}
		}
	}
	if len(c.problems) > 0 {
		return &Problems{List: c.problems}
	}
	return nil
}

// Problems are everything wrong with a definition.
type Problems struct {
	List []string `json:"problems"`
}

func (p *Problems) Error() string { return strings.Join(p.List, "; ") }

// walk visits every step, nested ones included, with its path.
func walk(mods []Step, prefix string, visit func(m *Step, path string) error) error {
	for i := range mods {
		m := &mods[i]
		path := prefix + m.ID
		if err := visit(m, path); err != nil {
			return err
		}
		v := &m.Value
		if err := walk(v.Modules, path+"/", visit); err != nil {
			return err
		}
		for b := range v.Branches {
			if err := walk(v.Branches[b].Modules, path+"/", visit); err != nil {
				return err
			}
		}
		if err := walk(v.Default, path+"/", visit); err != nil {
			return err
		}
	}
	return nil
}

var errCycle = errors.New("A flow cannot run itself, directly or through its subflows")
