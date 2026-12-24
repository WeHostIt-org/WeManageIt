package pluginkit

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Plugin API 15 adds:
//
//   - rights: up to 32 rights of the plugin's own (16 before);
//   - a console's portsField: a text field of the connection that lists,
//     comma separated, which of the console's declared ports this
//     connection may use; Core refuses every other port on a host other
//     than the connection's own addresses, so an administrator narrows a
//     console per connection;
//   - a connection field's guards: handlers whose guards a change to the
//     field needs, because the field decides what those handlers do (such
//     as a mapping of a platform's terminate request). Core asks for the
//     strongest of them when someone changes the field: a recent sign-in,
//     the connection's name typed, and another administrator's approval
//     when one of the handlers needs one;
//   - a handler's callerEmail: a guarded write handler gets the calling
//     person's own address in ctx.caller.email, with consent at install;
//   - an approval's hide: input keys the approval's description shows as
//     dots, such as a typed confirmation that repeats an email.

// maxRights is how many rights a plugin of api may declare.
func maxRights(api int) int {
	if api >= 15 {
		return 32
	}
	return 16
}

// ListedPorts reads the ports a connection lists for the console, or nil
// when the console has no portsField (every declared port may be used).
func (c Console) ListedPorts(values map[string]string) (map[int]bool, error) {
	if c.PortsField == "" {
		return nil, nil
	}
	out := map[int]bool{}
	for _, raw := range strings.Split(values[c.PortsField], ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("the connection's console ports must be numbers from 1 to 65535, separated by commas")
		}
		out[n] = true
	}
	return out, nil
}

// CheckConsolePorts refuses connection values that list a console port
// the console does not declare: the administrator consented to the
// declared ports only.
func (m *Manifest) CheckConsolePorts(values map[string]string) error {
	for _, c := range m.Consoles {
		listed, err := c.ListedPorts(values)
		if err != nil {
			return err
		}
		for p := range listed {
			declared := false
			for _, d := range c.Ports {
				declared = declared || d == p
			}
			if !declared {
				return fmt.Errorf("%s: port %d is not one the plugin declares for this console", c.Label, p)
			}
		}
	}
	return nil
}

// FieldGuard is what a change to guarded connection fields needs: the
// strongest of their handlers' guards.
type FieldGuard struct {
	// Fields are the labels of the changed guarded fields.
	Fields []string
	// Approval asks for another administrator's approval. A change to a
	// guarded field always needs a recent sign-in and the connection's
	// name typed.
	Approval bool
	// Approvals are the steered handlers that need an approval, sorted:
	// the change needs the strictest of their approvals.
	Approvals []string
}

// ChangedFieldGuard is the guard a change from old to new values needs,
// or nil when no guarded field changes. From API 20 a new connection's
// field left at the default its manifest declares is not a change, so a
// read-only connection does not wait for an approval.
func (m *Manifest) ChangedFieldGuard(old, new map[string]string) *FieldGuard {
	if m.API < 15 {
		return nil
	}
	var g *FieldGuard
	for _, f := range m.Connection.Fields {
		if len(old) == 0 && m.API >= 20 {
			if v := strings.TrimSpace(new[f.ID]); v == "" || (f.Default != nil && v == strings.TrimSpace(defaultText(f.Default))) {
				continue
			}
		}
		if len(f.Guards) == 0 || strings.TrimSpace(old[f.ID]) == strings.TrimSpace(new[f.ID]) {
			continue
		}
		if g == nil {
			g = &FieldGuard{}
		}
		g.Fields = append(g.Fields, f.Label)
		for _, h := range f.Guards {
			if m.Handlers[h].Approval != nil {
				g.Approval = true
				if !slices.Contains(g.Approvals, h) {
					g.Approvals = append(g.Approvals, h)
				}
			}
		}
	}
	if g != nil {
		sort.Strings(g.Approvals)
	}
	return g
}

// defaultText is a field's declared default as a connection saves it.
func defaultText(v any) string {
	if n, ok := v.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// defaultGrants names the default of each guarded field: a new connection
// may keep it without the field's guards (ChangedFieldGuard), so an update
// that changes one asks for consent.
func (m *Manifest) defaultGrants() []string {
	out := []string{}
	if m.API < 20 {
		return out
	}
	for _, f := range m.Connection.Fields {
		if len(f.Guards) == 0 || f.Default == nil {
			continue
		}
		if v := strings.TrimSpace(defaultText(f.Default)); v != "" {
			out = append(out, "guarded-default:"+f.ID+"="+v)
		}
	}
	return out
}

// api15Problems checks what API 15 adds.
func (m *Manifest) api15Problems(conn map[string]Field, bad func(string, ...any)) {
	for _, c := range m.Consoles {
		if c.PortsField == "" {
			continue
		}
		w := fmt.Sprintf("console %q", c.ID)
		if m.API < 15 {
			bad("%s: portsField needs api 15", w)
		}
		if f, ok := conn[c.PortsField]; !ok || f.Type != "text" {
			bad("%s: portsField names a text field of the connection", w)
		}
		if len(c.Ports) == 0 {
			bad("%s: portsField chooses among the console's ports, so declare them", w)
		}
	}
	for name, h := range m.Handlers {
		if !h.CallerEmail {
			continue
		}
		if m.API < 15 {
			bad("handler %q: callerEmail needs api 15", name)
		}
		if h.Mode != "write" || h.Right == "" {
			bad("handler %q: callerEmail is for guarded write handlers, which a person calls with a right", name)
		}
	}
	confirms, inputs := m.confirmInputs(bad)
	for name, h := range m.Handlers {
		if h.Approval == nil || len(h.Approval.Hide) == 0 {
			continue
		}
		if m.API < 15 {
			bad("handler %q: approval.hide needs api 15", name)
		}
		if len(h.Approval.Hide) > 16 {
			bad("handler %q: approval.hide: up to 16 keys", name)
		}
		for _, k := range h.Approval.Hide {
			if !inputKey.MatchString(k) {
				bad("handler %q: approval.hide: %q is not an input key", name, k)
				continue
			}
			if !confirms[name][k] {
				bad("handler %q: approval.hide: %q is not a field marked confirms on an action or form of this handler", name, k)
			}
			if slices.Contains(h.Audit, k) {
				bad("handler %q: approval.hide: %q is audited, so it cannot be hidden from the approver", name, k)
			}
		}
		for _, in := range inputs[name] {
			shown := 0
			for k := range in {
				if !slices.Contains(h.Approval.Hide, k) {
					shown++
				}
			}
			if shown == 0 {
				bad("handler %q: approval.hide hides every input of an action or form; the approver must see what runs", name)
				break
			}
		}
	}
	for _, f := range m.Connection.Fields {
		if len(f.Guards) == 0 {
			continue
		}
		w := fmt.Sprintf("connection field %q", f.ID)
		if m.API < 15 {
			bad("%s: guards needs api 15", w)
		}
		if f.Type == "secret" {
			bad("%s: a secret is never shown, so it cannot be guarded", w)
		}
		if len(f.Guards) > 8 {
			bad("%s: guards names up to 8 handlers", w)
		}
		for _, h := range f.Guards {
			// From API 20 a guarded job counts too: a change that takes
			// minutes runs as one.
			if x, ok := m.Handlers[h]; !ok || (x.Mode != "write" && (x.Mode != "job" || m.API < 20)) {
				bad("%s: guards names write handlers; %q is not one", w, h)
			}
		}
	}
}

// grants15 names what API 15 asks consent for: each handler that gets the
// caller's email address.
func (m *Manifest) grants15() []string {
	out := []string{}
	if m.API < 15 {
		return out
	}
	for name, h := range m.Handlers {
		if h.CallerEmail {
			out = append(out, "caller-email:"+name)
		}
	}
	return out
}

// inputKey is what approval.hide may name.
var inputKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// confirmInputs walks the page's actions and forms: for each handler, the
// fields marked confirms, and each action's or form's input keys (its
// fields, bound row values and fixed args). A field marked confirms needs
// api 15 and is a text field.
func (m *Manifest) confirmInputs(bad func(string, ...any)) (map[string]map[string]bool, map[string][]map[string]bool) {
	confirms := map[string]map[string]bool{}
	inputs := map[string][]map[string]bool{}
	add := func(handler string, fields []Field, bind map[string]string, args map[string]any) {
		in := map[string]bool{}
		for _, f := range fields {
			in[f.ID] = true
			if !f.Confirms {
				continue
			}
			if m.API < 15 {
				bad("field %q: confirms needs api 15", f.ID)
			}
			if f.Type != "text" {
				bad("field %q: confirms is for a text field", f.ID)
			}
			if confirms[handler] == nil {
				confirms[handler] = map[string]bool{}
			}
			confirms[handler][f.ID] = true
		}
		for k := range bind {
			in[k] = true
		}
		for k := range args {
			in[k] = true
		}
		inputs[handler] = append(inputs[handler], in)
	}
	for _, f := range m.Connection.Fields {
		if f.Confirms {
			bad("connection field %q: confirms is for an action's or form's field", f.ID)
		}
	}
	if m.Page == nil {
		return confirms, inputs
	}
	var walk func([]View)
	walk = func(views []View) {
		for _, v := range views {
			if v.Type == "form" && v.Handler != "" {
				add(v.Handler, v.Fields, nil, nil)
			}
			for _, a := range append(append([]Action{}, v.Toolbar...), v.Actions...) {
				add(a.Handler, a.Fields, a.Bind, a.Args)
			}
			if v.Detail != nil {
				walk(v.Detail.Sections)
			}
		}
	}
	for _, t := range m.Page.Tabs {
		walk(t.Sections)
	}
	return confirms, inputs
}
