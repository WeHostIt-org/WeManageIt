// Package runbooks holds Runbooks: documented, step-by-step operational
// procedures a person works through, with instructions, checks, inputs,
// approvals and steps that run existing Actions, Procedures and Flows
// inline. A run is a record people advance, not a coordinating execution;
// only Run steps queue executions, through the items' own run paths and as
// the person who runs the step (docs/RUNBOOKS.md).
package runbooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Step kinds.
const (
	Instruction = "instruction"
	Check       = "check"
	InputStep   = "input"
	ActionStep  = "action"
	Procedure   = "procedure"
	FlowStep    = "flow"
	Approval    = "approval"
)

var stepKinds = []string{Instruction, Check, InputStep, ActionStep, Procedure, FlowStep, Approval}

// Limits.
const (
	maxSteps     = 100
	maxBody      = 16 << 10
	maxTotal     = 256 << 10
	maxExcerpt   = 64 << 10
	maxNote      = 4000
	maxLinks     = 50
	maxAnswers   = 8
	maxFields    = 16
	defaultHours = 24
)

// Definition is what a Runbook version holds.
type Definition struct {
	Steps []Step `json:"steps"`
}

// Step is one step of a Runbook.
type Step struct {
	// ID is stable across versions, so history and diffs line up.
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Section starts a new section (a heading) at this step.
	Section string `json:"section,omitempty"`
	// Body is Markdown.
	Body     string `json:"body,omitempty"`
	Optional bool   `json:"optional,omitempty"`
	// Changes marks a step that changes something: Run steps by default.
	// Freeze windows block these and never the others.
	Changes *bool `json:"changes,omitempty"`
	Minutes int   `json:"minutes,omitempty"`

	// Check: the answers, each passing or failing; OnFail is shown when a
	// failing answer is given.
	Answers      []Answer `json:"answers,omitempty"`
	NoteRequired bool     `json:"noteRequired,omitempty"`
	OnFail       string   `json:"onFail,omitempty"`

	// Input: the fields to record, used by later steps as {{inputs.<name>}}.
	Fields []Field `json:"fields,omitempty"`

	// Run steps: the Action, Procedure or Flow, by ID, and the Action's or
	// Flow's arguments, which may use {{inputs.x}}, {{subject.id}} and the
	// like. PassWhen is a Flow expression over result that must hold.
	Item      string         `json:"item,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
	PassWhen  string         `json:"passWhen,omitempty"`

	// Approval: workspace groups and Core roles that may approve, and how
	// long to wait. The person who asked never approves their own.
	Groups []string `json:"groups,omitempty"`
	Roles  []string `json:"roles,omitempty"`
	Hours  int      `json:"hours,omitempty"`
}

// Answer is one answer of a Check step.
type Answer struct {
	Label string `json:"label"`
	Pass  bool   `json:"pass"`
}

// Field is one field of an Input step.
type Field struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // text, number, choice or secret (a shared value's name)
	Choices  []string `json:"choices,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// MakesChange reports whether a step changes something.
func (s Step) MakesChange() bool {
	if s.Changes != nil {
		return *s.Changes
	}
	return s.Runs()
}

// Runs reports whether a step queues an execution.
func (s Step) Runs() bool { return s.Kind == ActionStep || s.Kind == Procedure || s.Kind == FlowStep }

var (
	stepID    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	fieldName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,39}$`)
	uuidRe    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// Validate checks a definition; compile checks a pass-when expression.
func (d *Definition) Validate(compile func(string) error) error {
	if len(d.Steps) == 0 || len(d.Steps) > maxSteps {
		return fmt.Errorf("A Runbook needs 1–%d steps", maxSteps)
	}
	seen, names, total := map[string]bool{}, map[string]bool{}, 0
	for i := range d.Steps {
		s := &d.Steps[i]
		s.Title, s.Section = strings.TrimSpace(s.Title), strings.TrimSpace(s.Section)
		where := fmt.Sprintf("Step %d", i+1)
		if !stepID.MatchString(s.ID) || seen[s.ID] {
			return fmt.Errorf("%s: step IDs are unique, 1–40 lower-case letters, digits and dashes", where)
		}
		seen[s.ID] = true
		if !slices.Contains(stepKinds, s.Kind) {
			return fmt.Errorf("%s: unknown kind %q", where, s.Kind)
		}
		if s.Title == "" || len(s.Title) > 120 || len(s.Section) > 120 {
			return fmt.Errorf("%s needs a title of up to 120 characters", where)
		}
		if len(s.Body) > maxBody || len(s.OnFail) > maxBody {
			return fmt.Errorf("%s: keep the text under 16 KiB", where)
		}
		total += len(s.Body) + len(s.OnFail)
		if s.Minutes < 0 || s.Minutes > 7*24*60 {
			return fmt.Errorf("%s: the expected duration is 0 to 10080 minutes", where)
		}
		if s.Kind != Check && (len(s.Answers) > 0 || s.OnFail != "" || s.NoteRequired) {
			return fmt.Errorf("%s: only Checks have answers", where)
		}
		if s.Kind != InputStep && len(s.Fields) > 0 {
			return fmt.Errorf("%s: only Inputs have fields", where)
		}
		if !s.Runs() && (s.Item != "" || len(s.Arguments) > 0 || s.PassWhen != "") {
			return fmt.Errorf("%s: only Run steps name an item", where)
		}
		if s.Kind != Approval && (len(s.Groups) > 0 || len(s.Roles) > 0 || s.Hours != 0) {
			return fmt.Errorf("%s: only Approvals have approvers", where)
		}
		switch s.Kind {
		case Check:
			if len(s.Answers) < 2 || len(s.Answers) > maxAnswers {
				return fmt.Errorf("%s: a Check has 2–%d answers", where, maxAnswers)
			}
			labels, pass := map[string]bool{}, false
			for j := range s.Answers {
				a := &s.Answers[j]
				a.Label = strings.TrimSpace(a.Label)
				if a.Label == "" || len(a.Label) > 80 || labels[a.Label] {
					return fmt.Errorf("%s: answers are unique, up to 80 characters", where)
				}
				labels[a.Label], pass = true, pass || a.Pass
			}
			if !pass {
				return fmt.Errorf("%s: at least one answer must pass", where)
			}
		case InputStep:
			if len(s.Fields) == 0 || len(s.Fields) > maxFields {
				return fmt.Errorf("%s: an Input has 1–%d fields", where, maxFields)
			}
			for j := range s.Fields {
				f := &s.Fields[j]
				f.Label = strings.TrimSpace(f.Label)
				if !fieldName.MatchString(f.Name) || names[f.Name] {
					return fmt.Errorf("%s: field names are unique across the Runbook: letters, digits and _, up to 40", where)
				}
				names[f.Name] = true
				if f.Label == "" || len(f.Label) > 80 {
					return fmt.Errorf("%s: each field needs a label of up to 80 characters", where)
				}
				switch f.Type {
				case "text", "number", "secret":
					if len(f.Choices) > 0 {
						return fmt.Errorf("%s: only choice fields have choices", where)
					}
				case "choice":
					if len(f.Choices) < 2 || len(f.Choices) > 20 {
						return fmt.Errorf("%s: a choice field has 2–20 choices", where)
					}
				default:
					return fmt.Errorf("%s: field type is text, number, choice or secret", where)
				}
			}
		case ActionStep, Procedure, FlowStep:
			if !uuidRe.MatchString(s.Item) {
				return fmt.Errorf("%s: choose the %s it runs", where, kindWord(s.Kind))
			}
			if s.Kind == Procedure && len(s.Arguments) > 0 {
				return fmt.Errorf("%s: Procedures take no arguments", where)
			}
			if b, _ := json.Marshal(s.Arguments); len(b) > 16<<10 {
				return fmt.Errorf("%s: arguments must be 16 KiB or less", where)
			}
			if err := checkPlaceholders(s.Arguments, names); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
			if s.PassWhen != "" && compile != nil {
				if err := compile(s.PassWhen); err != nil {
					return fmt.Errorf("%s: pass when: %w", where, err)
				}
			}
		case Approval:
			if s.Hours == 0 {
				s.Hours = defaultHours
			}
			if s.Hours < 1 || s.Hours > 30*24 {
				return fmt.Errorf("%s: an approval waits 1 to 720 hours", where)
			}
			for _, role := range s.Roles {
				if role != "admin" && role != "operator" {
					return fmt.Errorf("%s: approver roles are admin or operator", where)
				}
			}
			if len(s.Groups) > 16 {
				return fmt.Errorf("%s: at most 16 groups", where)
			}
		}
	}
	if total > maxTotal {
		return errors.New("A Runbook's text must be 256 KiB or less")
	}
	return nil
}

func kindWord(kind string) string {
	switch kind {
	case ActionStep:
		return "Action"
	case Procedure:
		return "Procedure"
	case FlowStep:
		return "Flow"
	}
	return kind
}

// placeholder is {{inputs.x}}, {{subject.id}}, {{incident.number}} …
var placeholder = regexp.MustCompile(`\{\{\s*([a-zA-Z]+)\.([a-zA-Z_][a-zA-Z0-9_]*)\s*\}\}`)

var contextNames = map[string][]string{
	"subject":  {"id", "kind", "name", "serverId"},
	"incident": {"id", "number", "title"},
	"run":      {"id", "number"},
}

// checkPlaceholders rejects placeholders that could never resolve: inputs
// named by no earlier Input step, and unknown names.
func checkPlaceholders(v any, inputs map[string]bool) error {
	var err error
	walkStrings(v, func(s string) {
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			if err != nil {
				return
			}
			if m[1] == "inputs" {
				if !inputs[m[2]] {
					err = fmt.Errorf("{{inputs.%s}} is not a field of an earlier Input step", m[2])
				}
			} else if !slices.Contains(contextNames[m[1]], m[2]) {
				err = fmt.Errorf("unknown placeholder {{%s.%s}}", m[1], m[2])
			}
		}
	})
	return err
}

func walkStrings(v any, f func(string)) {
	switch t := v.(type) {
	case string:
		f(t)
	case map[string]any:
		for _, x := range t {
			walkStrings(x, f)
		}
	case []any:
		for _, x := range t {
			walkStrings(x, f)
		}
	}
}

// Resolve fills placeholders in arguments from vars ("inputs.x",
// "subject.id" …). A string that is exactly one placeholder takes the
// value as it is, so numbers stay numbers; a missing value is an error.
func Resolve(v any, vars map[string]any) (any, error) {
	switch t := v.(type) {
	case string:
		if m := placeholder.FindStringSubmatch(t); m != nil && m[0] == strings.TrimSpace(t) {
			x, ok := vars[m[1]+"."+m[2]]
			if !ok || x == nil || x == "" {
				return nil, fmt.Errorf("{{%s.%s}} has no value in this run", m[1], m[2])
			}
			return x, nil
		}
		var err error
		out := placeholder.ReplaceAllStringFunc(t, func(s string) string {
			m := placeholder.FindStringSubmatch(s)
			x, ok := vars[m[1]+"."+m[2]]
			if !ok || x == nil || x == "" {
				err = fmt.Errorf("{{%s.%s}} has no value in this run", m[1], m[2])
				return s
			}
			return fmt.Sprint(x)
		})
		return out, err
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			r, err := Resolve(x, vars)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			r, err := Resolve(x, vars)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return v, nil
}

// Runbook is a Runbook with its draft and published version.
type Runbook struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Owner       string  `json:"owner"`
	// Published is the latest published version, 0 before the first.
	Published  int         `json:"published"`
	Definition *Definition `json:"definition,omitempty"`
	// Draft is the unpublished definition, when there is one.
	Draft   *Definition `json:"draft,omitempty"`
	DraftBy string      `json:"draftBy,omitempty"`
	DraftAt *time.Time  `json:"draftAt,omitempty"`
	Links   []Link      `json:"links"`
	// Workspaces are the ids of the workspaces its links are about, such as
	// infrastructure; only the list says them.
	Workspaces []string `json:"workspaces,omitempty"`
	// Version is the row's, for optimistic concurrency.
	Version   int        `json:"version"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `json:"deletedAt,omitempty"`
	LastRun   *RunInfo   `json:"lastRun,omitempty"`
	OpenRuns  int        `json:"openRuns"`
	// Can lists what the caller may do: run, edit.
	Can []string `json:"can"`
}

// RunInfo is a short view of a run.
type RunInfo struct {
	ID       string    `json:"id"`
	Number   int64     `json:"number"`
	State    string    `json:"state"`
	Started  time.Time `json:"startedAt"`
	Progress Progress  `json:"progress"`
}

// Progress counts a run's steps.
type Progress struct {
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current,omitempty"`
}

// Link says where a Runbook is offered.
type Link struct {
	// Kind is environment (a Server), stack, asset, tag, alert-type,
	// alerter or workspace (a workspace's id, such as infrastructure).
	Kind string `json:"kind"`
	Ref  string `json:"ref"`
	// Name is the linked thing's name, when known.
	Name string `json:"name,omitempty"`
}

var linkKinds = []string{"environment", "stack", "asset", "tag", "alert-type", "alerter", "workspace"}

// Version is one published version.
type Version struct {
	Version     int         `json:"version"`
	ChangeNote  string      `json:"changeNote"`
	PublishedBy string      `json:"publishedBy"`
	PublishedAt time.Time   `json:"publishedAt"`
	Definition  *Definition `json:"definition,omitempty"`
}

// Input saves a Runbook's name, description, folder and draft.
type Input struct {
	WorkspaceID string      `json:"workspaceId"`
	FolderID    *string     `json:"folderId"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Draft       *Definition `json:"draft"`
	Version     int         `json:"version"`
	// Area is the id of the workspace a new Runbook is written in, such as
	// infrastructure: it is linked to it, so it lists there too.
	Area string `json:"area,omitempty"`
}

// PublishInput publishes the draft.
type PublishInput struct {
	ChangeNote string `json:"changeNote"`
	Version    int    `json:"version"`
}

// LinkList replaces a Runbook's links.
type LinkList struct {
	Links []Link `json:"links"`
}

// VersionRef names a row version.
type VersionRef struct {
	Version int `json:"version"`
}
