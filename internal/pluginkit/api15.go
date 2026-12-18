package pluginkit

import (
	"fmt"
	"regexp"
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
}

// ChangedFieldGuard is the guard a change from old to new values needs,
// or nil when no guarded field changes.
func (m *Manifest) ChangedFieldGuard(old, new map[string]string) *FieldGuard {
	if m.API < 15 {
		return nil
	}
	var g *FieldGuard
	for _, f := range m.Connection.Fields {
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
			}
		}
	}
	return g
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
			if x, ok := m.Handlers[h]; !ok || x.Mode != "write" {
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
