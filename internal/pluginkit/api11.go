package pluginkit

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Plugin API 11 adds guarded actions: what a write or job handler that
// changes another system needs before Core runs it, enforced by Core rather
// than by the plugin's own code.
//
//   - rights: the plugin's own rights, such as "power", which Core offers in
//     role templates as plugin:<plugin>:<right>. A handler's right must be
//     held by whoever calls it. Administrators hold them, except when duties
//     are separated: plugin rights are then separated too.
//   - handler.enabledBy: a boolean connection field that must be on for the
//     handler to run, so a kind of action stays off until an administrator
//     turns it on for that connection.
//   - handler.change: the call asks the Change Calendar, as Core's own
//     changes do, and a freeze refuses it.
//   - handler.audit: input values recorded with the call in the audit trail,
//     so it says what was changed as well as who changed it.
//   - handler.bulk: an input list capped at a number of items.
//
// Typed confirmation (confirmText), step-up and approvals are API 3 and 6;
// API 11 checks them again when an approved call finally runs.

// PluginRight is a right a plugin declares.
type PluginRight struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Bulk caps an input list: Arg names it, Max is the most items it may hold.
type Bulk struct {
	Arg string `json:"arg"`
	Max int    `json:"max"`
}

var rightID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// RightName is a plugin right's name in Core's rights.
func RightName(plugin, id string) string { return "plugin:" + plugin + ":" + id }

// RightOf finds a declared right by its ID.
func (m *Manifest) RightOf(id string) (PluginRight, bool) {
	for _, r := range m.Rights {
		if r.ID == id {
			return r, true
		}
	}
	return PluginRight{}, false
}

// Guarded reports whether a handler uses any API 11 guard.
func (h Handler) Guarded() bool {
	return h.Right != "" || h.EnabledBy != "" || h.Change || len(h.Audit) > 0 || h.Bulk != nil
}

// NeedsPerson reports whether a handler has a guard only a person's call
// can answer: a right to hold, a switch to check for their connection, or
// the Change Calendar. Core runs such a handler only after those checks,
// never from a path that skips them (a schedule, a Builder node, a
// provisioner and so on).
func (h Handler) NeedsPerson() bool {
	return h.Right != "" || h.EnabledBy != "" || h.Change
}

// personless lists the handlers Core runs other than for a person's call
// to the handler, with where they are named: coreRuns, and the write and
// job handlers Core's own features run (provisioners, imports,
// Notifications providers, and Builder triggers). None of them may need a
// person (NeedsPerson).
func (m *Manifest) personless() map[string]string {
	out := m.coreRuns()
	add := func(name, where string) {
		if _, ok := out[name]; name != "" && !ok {
			out[name] = where
		}
	}
	if c := m.Contributes; c != nil {
		for _, p := range c.Provisioners {
			add(p.Handler, "provisioner "+p.ID)
		}
		for _, x := range c.Imports {
			add(x.Scan, "import "+x.ID)
		}
		if c.Notify != nil {
			for _, p := range c.Notify.Providers {
				add(p.Send, "notify provider "+p.ID)
			}
		}
	}
	for _, n := range m.Nodes {
		if t := n.Trigger; t != nil {
			if t.Poll != nil {
				add(t.Poll.Handler, "node "+n.ID)
			}
			if w := t.Webhook; w != nil {
				add(w.Handler, "node "+n.ID)
				add(w.Subscribe, "node "+n.ID)
				add(w.Unsubscribe, "node "+n.ID)
			}
		}
	}
	return out
}

// grants11 names, for each write and job handler of an API 11 plugin, the
// guards it goes without: unguarded:<handler>:right, :switch and :change.
// An update that drops a guard from an action therefore asks for more than
// the installed version, so it is installed only with an administrator's
// consent (install.go).
func (m *Manifest) grants11() []string {
	out := []string{}
	if m.API < 11 {
		return out
	}
	for name, h := range m.Handlers {
		if h.Mode != "write" && h.Mode != "job" {
			continue
		}
		if h.Right == "" {
			out = append(out, "unguarded:"+name+":right")
		}
		if h.EnabledBy == "" {
			out = append(out, "unguarded:"+name+":switch")
		}
		if !h.Change {
			out = append(out, "unguarded:"+name+":change")
		}
	}
	return out
}

// CheckBulk refuses a call whose capped list holds too many items.
func (h Handler) CheckBulk(args map[string]any) error {
	if h.Bulk == nil {
		return nil
	}
	v, ok := args[h.Bulk.Arg]
	if !ok || v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		return fmt.Errorf("%s must be a list", h.Bulk.Arg)
	}
	if len(list) > h.Bulk.Max {
		return fmt.Errorf("Choose at most %d at a time; %d were chosen", h.Bulk.Max, len(list))
	}
	return nil
}

// AuditDetail is what a call's audit entry records of its input: each
// named value, cut to 100 characters, without control characters; lists
// name up to 10 items and how many there were.
func (h Handler) AuditDetail(args map[string]any) string {
	var parts []string
	for _, k := range h.Audit {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		parts = append(parts, k+"="+auditValue(v))
	}
	return strings.Join(parts, " ")
}

func auditValue(v any) string {
	if list, ok := v.([]any); ok {
		items := []string{}
		for i, x := range list {
			if i == 10 {
				items = append(items, fmt.Sprintf("… %d in all", len(list)))
				break
			}
			items = append(items, auditValue(x))
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == ' ' {
			return '_'
		}
		return r
	}, fmt.Sprint(v))
	if len(s) > 100 {
		s = s[:100] + "…"
	}
	return s
}

// api11Problems checks what API 11 adds.
func (m *Manifest) api11Problems(conn map[string]Field, bad func(string, ...any)) {
	if len(m.Rights) > 0 && m.API < 11 {
		bad("rights need api 11")
	}
	if len(m.Rights) > maxRights(m.API) {
		bad("rights: up to %d", maxRights(m.API))
	}
	seen := map[string]bool{}
	for i, r := range m.Rights {
		switch {
		case !rightID.MatchString(r.ID):
			bad("right %d: id is 1-32 lowercase letters, digits and hyphens, starting with a letter", i+1)
		case seen[r.ID]:
			bad("right %q is declared twice", r.ID)
		}
		seen[r.ID] = true
		if r.Label == "" || len(r.Label) > 60 {
			bad("right %q: a label of 1-60 characters", r.ID)
		}
		if len(r.Description) > 300 {
			bad("right %q: a description of up to 300 characters", r.ID)
		}
	}
	core := m.personless()
	for name, h := range m.Handlers {
		if !h.Guarded() {
			continue
		}
		if m.API < 11 {
			bad("handler %q: right, enabledBy, change, audit and bulk need api 11", name)
		}
		if h.Mode != "write" && h.Mode != "job" {
			bad("handler %q: right, enabledBy, change, audit and bulk are for write and job handlers", name)
		}
		if where, ok := core[name]; ok && (h.Right != "" || h.EnabledBy != "" || h.Change) {
			bad("handler %q runs from %s, without a person to hold a right or answer a freeze", name, where)
		}
		if h.Right != "" && !seen[h.Right] {
			bad("handler %q: right %q is not declared in rights", name, h.Right)
		}
		if h.EnabledBy != "" {
			if f, ok := conn[h.EnabledBy]; !ok || f.Type != "boolean" {
				bad("handler %q: enabledBy names a boolean field of the connection", name)
			}
		}
		if len(h.Audit) > 8 {
			bad("handler %q: audit names up to 8 inputs", name)
		}
		for _, k := range h.Audit {
			if !namePattern.MatchString(k) {
				bad("handler %q: audit names inputs, such as server", name)
			}
		}
		if h.Bulk != nil {
			if !namePattern.MatchString(h.Bulk.Arg) {
				bad("handler %q: bulk.arg names an input", name)
			}
			if h.Bulk.Max < 1 || h.Bulk.Max > 100 {
				bad("handler %q: bulk.max is 1 to 100", name)
			}
		}
	}
}
