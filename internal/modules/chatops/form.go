package chatops

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Forms ask for what a command still needs. They open for a command sent
// without its inputs, and for an alert's button whose command has some the
// alert does not answer. Discord, Slack and Mattermost have them; elsewhere
// the command says how to type it.
//
// A form's ID names what it is for, never what was filled in: the command is
// checked again when the form is sent.

// Form is what a person fills in.
type Form struct {
	// ID is own:<command>:<alert>, wmi:<command> or run:<kind>:<id>.
	ID     string
	Title  string
	Fields []FormField
}

// FormField is one line of it.
type FormField struct {
	Name, Label, Help string
	// Long is a box for several lines, and Choices a list to pick from.
	Long     bool
	Choices  []Choice
	Required bool
	Value    string
}

// formTime is less than the three seconds the platforms wait.
const formTime = 2200 * time.Millisecond

// mayForm says whether an event could open a form, before anything is read.
func mayForm(e Event) bool {
	if e.Form != "" {
		return false
	}
	if e.Value != "" {
		return strings.HasPrefix(e.Value, "own:")
	}
	return e.Slash != "" || (len(e.Words) > 0 && slices.Contains([]string{"page", "issue", "run"}, e.Words[0]))
}

// formFor is the form an event opens, nil when it is an ordinary command.
func (m *Module) formFor(ctx context.Context, c Connection, e Event) *Form {
	ctx, cancel := context.WithTimeout(ctx, formTime)
	defer cancel()
	s, ok := m.enter(ctx, c, e)
	if !ok {
		return nil
	}
	cmd, err := s.read(e)
	if err != nil {
		return nil
	}
	if cmd.own != nil && e.Value != "" {
		if cmd.typed, err = s.fromAlert(ctx, *cmd.own, cmd.args[1]); err != nil {
			return nil
		}
	}
	return s.form(ctx, cmd)
}

// form is what cmd still needs, nil when it can run as it is or is not
// allowed: then the command itself says so.
func (s *session) form(ctx context.Context, cmd parsed) *Form {
	p := providers[s.c.Provider]
	if s.e.Form != "" || (p.Open == nil && p.Modal == nil) {
		return nil
	}
	var f *Form
	switch {
	case cmd.own != nil:
		f = s.ownForm(ctx, cmd)
	case cmd.name == "page" || cmd.name == "issue":
		f = s.builtInForm(ctx, cmd)
	case cmd.name == "run":
		f = s.runForm(ctx, cmd)
	}
	if f == nil || len(f.Fields) == 0 {
		return nil
	}
	// What has to be filled in goes first; a platform with few fields leaves
	// out the rest, or has no form when even those do not fit.
	slices.SortStableFunc(f.Fields, func(a, b FormField) int {
		switch {
		case a.Required == b.Required:
			return 0
		case a.Required:
			return -1
		}
		return 1
	})
	if len(f.Fields) > p.MaxFields {
		if f.Fields[p.MaxFields].Required {
			return nil
		}
		f.Fields = f.Fields[:p.MaxFields]
	}
	return f
}

func (s *session) ownForm(ctx context.Context, cmd parsed) *Form {
	x := *cmd.own
	if s.narrowed(ctx, "/"+x.Name, x.Rules, true) != nil {
		return nil
	}
	given := func(in Input) bool { return strings.TrimSpace(cmd.typed[in.Name]) != "" }
	if !slices.ContainsFunc(x.Inputs, func(in Input) bool { return in.Required && in.Default == "" && !given(in) }) {
		return nil
	}
	alert := ""
	if s.e.Value != "" {
		alert = cmd.args[1]
	}
	f := &Form{ID: "own:" + x.ID + ":" + alert, Title: x.Help}
	for _, in := range x.Inputs {
		if alert != "" && given(in) {
			// The alert's own facts are filled in again when it is sent.
			continue
		}
		v := FormField{Name: in.Name, Label: in.Name, Help: in.Help, Required: in.Required && in.Default == "", Value: cmd.typed[in.Name]}
		if v.Value == "" {
			v.Value = in.Default
		}
		switch {
		case in.Type == "choice":
			for _, c := range in.Choices {
				v.Choices = append(v.Choices, Choice{c, c})
			}
		case in.Type == "boolean":
			v.Choices = []Choice{{"Yes", "yes"}, {"No", "no"}}
		case in.Type == "container":
			if v.Help == "" {
				v.Help = "As server/container"
			}
		case in.live():
			v.Choices = s.pickable(ctx, in.Type)
		}
		f.Fields = append(f.Fields, v)
	}
	return f
}

// pickable is a list short enough to pick from, nil for a longer one: its
// name is typed then.
func (s *session) pickable(ctx context.Context, kind string) []Choice {
	list, err := s.choices(ctx, kind, "")
	if err != nil || len(list) == 0 || len(list) > maxSuggestions || slices.ContainsFunc(list, func(c Choice) bool { return c.Value == "" || utf8.RuneCountInString(c.Value) > 100 }) {
		return nil
	}
	return list
}

func (s *session) builtInForm(ctx context.Context, cmd parsed) *Form {
	x, _ := specOf(cmd.name)
	arg := func(n int) string {
		if n < len(cmd.args) {
			return strings.TrimSpace(cmd.args[n])
		}
		return ""
	}
	if s.ready(ctx, x) != nil || (arg(0) != "" && arg(1) != "") {
		return nil
	}
	rest := ""
	if len(cmd.args) > 1 {
		rest = strings.TrimSpace(strings.Join(cmd.args[1:], " "))
	}
	if cmd.name == "page" {
		return &Form{ID: "wmi:page", Title: "Page On-Call", Fields: []FormField{
			{Name: "who", Label: "Who to page", Help: "An escalation policy or on-call schedule", Choices: s.pickable(ctx, "page"), Required: true, Value: arg(0)},
			{Name: "message", Label: "What is wrong", Long: true, Required: true, Value: rest},
		}}
	}
	description := ""
	if q := s.e.Quote; q != nil {
		// The message fills in the form; the person reads it before sending.
		first, _, _ := strings.Cut(strings.TrimSpace(q.Text), "\n")
		rest, description = clip(oneLine(first), 200), clip(strings.TrimSpace(q.Text), 800)
		if q.Author != "" {
			description += "\n\nWritten by " + q.Author + " in chat."
		}
		if q.Link != "" {
			description += "\n" + q.Link
		}
	}
	return &Form{ID: "wmi:issue", Title: "Create an Issue", Fields: []FormField{
		{Name: "project", Label: "Project", Help: "The project's key, such as OPS", Choices: s.pickable(ctx, "project"), Required: true, Value: arg(0)},
		{Name: "summary", Label: "Summary", Required: true, Value: rest},
		{Name: "description", Label: "Description", Long: true, Value: strings.TrimSpace(description)},
	}}
}

// runForm asks for an Action's required values when it was named without
// any.
func (s *session) runForm(ctx context.Context, cmd parsed) *Form {
	x, _ := specOf("run")
	if s.ready(ctx, x) != nil || len(cmd.args) == 0 {
		return nil
	}
	list, err := s.runnables(ctx)
	if err != nil && len(list) == 0 {
		return nil
	}
	it, err := find(list, func(x runnable) string { return x.Name }, strings.Join(cmd.args, " "), "allowed Action or Procedure")
	if err != nil || it.kind != "action" {
		return nil
	}
	missing := false
	f := &Form{ID: "run:action:" + it.ID, Title: it.Name}
	for _, name := range it.fields() {
		p := it.InputSchema.Properties[name]
		v := FormField{Name: name, Label: name, Help: p.Description, Required: slices.Contains(it.InputSchema.Required, name), Value: cmd.values[name]}
		if v.Required && v.Value == "" {
			missing = true
		}
		if p.Type == "boolean" {
			v.Choices = []Choice{{"Yes", "true"}, {"No", "false"}}
		}
		for _, e := range p.Enum {
			if t, ok := e.(string); ok && t != "" && len(p.Enum) <= maxSuggestions {
				v.Choices = append(v.Choices, Choice{t, t})
			}
		}
		f.Fields = append(f.Fields, v)
	}
	if !missing {
		return nil
	}
	return f
}

// openForm shows cmd's form where the platform opens one through its API; it
// says whether the form is showing.
func (s *session) openForm(ctx context.Context, cmd parsed) bool {
	open := providers[s.c.Provider].Open
	if open == nil || s.e.Trigger == "" {
		return false
	}
	f := s.form(ctx, cmd)
	if f == nil {
		return false
	}
	if err := open(ctx, s.m, s.c, s.e, *f); err != nil {
		// The command then says how to type it.
		slog.WarnContext(ctx, "ChatOps: a form could not be opened", "connection", s.c.ID, "error", err)
		return false
	}
	return true
}

// sent reads a form that was sent as the command it was for.
func (s *session) sent(e Event) (parsed, error) {
	gone := refuse(404, "This form is out of date. Send the command again.")
	kind, rest, _ := strings.Cut(e.Form, ":")
	switch kind {
	case "own":
		id, alert, _ := strings.Cut(rest, ":")
		x, ok := s.cfg.ownID(id)
		if !ok {
			return parsed{name: "unknown"}, gone
		}
		p := parsed{name: x.Name, own: &x, typed: map[string]string{}, args: []string{id, alert}}
		for _, in := range x.Inputs {
			if v := strings.TrimSpace(e.Named[in.Name]); v != "" {
				p.typed[in.Name] = clip(v, 2000)
			}
		}
		return p, nil
	case "wmi":
		value := func(name string) string { return clip(strings.TrimSpace(e.Named[name]), 2000) }
		switch rest {
		case "page":
			return parsed{name: "page", args: []string{value("who"), value("message")}}, nil
		case "issue":
			return parsed{name: "issue", args: []string{value("project"), value("summary")}, values: map[string]string{"description": value("description")}}, nil
		}
	case "run":
		p := parsed{name: "run", target: rest, values: map[string]string{}}
		for k, v := range e.Named {
			if v = strings.TrimSpace(v); v != "" {
				p.values[k] = clip(v, 2000)
			}
		}
		return p, nil
	}
	return parsed{name: "unknown"}, gone
}
