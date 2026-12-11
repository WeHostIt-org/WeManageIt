package pluginkit

import (
	"fmt"
	"slices"
)

// Plugin API 12 also lets a Flow Builder node's operation that changes
// another system carry the guards of an API 11 action: right, enabledBy
// and change. Core checks them for the run's owner (whom the run acts
// as) before it asks for the operation's Approval and again when the
// handler runs, so a Flow cannot do what its owner could not do on the
// plugin's page, while the kind of action is off for the connection, or
// during a freeze. Such an operation:
//
//   - is infra, so someone other than whoever started the run approves
//     every run (a trigger never runs it by itself);
//   - runs a node handler that nothing else names (no other operation,
//     optionsFrom or trigger), since Core finds the guards by the handler;
//   - is on a node whose credential slots take only the plugin's own
//     connection, whose switch Core reads.
//
// rights.holds (host.go) lets a guarded run ask whether its person holds
// another of the plugin's rights, for an action whose input decides what
// it does (such as a game server schedule that may also stop the server).

// Guarded reports whether an operation carries API 12 node guards.
func (o Operation) Guarded() bool {
	return o.Right != "" || o.EnabledBy != "" || o.Change
}

// GuardedOperation finds the guarded operation that runs handler, if any.
func (m *Manifest) GuardedOperation(handler string) (Node, Operation, bool) {
	if handler == "" {
		return Node{}, Operation{}, false
	}
	for _, n := range m.Nodes {
		for _, o := range n.Operations {
			if o.Handler == handler && o.Guarded() {
				return n, o, true
			}
		}
	}
	return Node{}, Operation{}, false
}

// nodeGuardProblems checks guarded node operations.
func (m *Manifest) nodeGuardProblems(conn map[string]Field, bad func(string, ...any)) {
	rights := map[string]bool{}
	for _, r := range m.Rights {
		rights[r.ID] = true
	}
	// named counts every place a handler is named by a node.
	named := map[string]int{}
	for _, n := range m.Nodes {
		for _, o := range n.Operations {
			named[o.Handler]++
		}
		params := slices.Clone(n.Parameters)
		for _, o := range n.Operations {
			params = append(params, o.Parameters...)
		}
		for _, p := range params {
			if p.OptionsFrom != nil {
				named[p.OptionsFrom.Handler]++
			}
		}
		if t := n.Trigger; t != nil {
			if t.Poll != nil {
				named[t.Poll.Handler]++
			}
			if w := t.Webhook; w != nil {
				named[w.Handler]++
				named[w.Subscribe]++
				named[w.Unsubscribe]++
			}
		}
	}
	core := m.personless()
	for _, n := range m.Nodes {
		for _, o := range n.Operations {
			if !o.Guarded() {
				continue
			}
			w := fmt.Sprintf("node %q operation %q", n.ID, o.ID)
			if m.API < 12 {
				bad("%s: right, enabledBy and change on an operation need api 12", w)
				continue
			}
			if o.Handler == "" {
				bad("%s: right, enabledBy and change are for operations that run a handler", w)
			}
			if m.DefaultAction(o) != "infra" {
				bad("%s: a guarded operation is infra, so every run is approved", w)
			}
			if named[o.Handler] > 1 {
				bad("%s: its handler %q is named elsewhere too; a guarded operation's handler is its own", w, o.Handler)
			}
			if where, ok := core[o.Handler]; ok {
				bad("%s: its handler is also run from %s", w, where)
			}
			if o.Right != "" && !rights[o.Right] {
				bad("%s: right %q is not declared in rights", w, o.Right)
			}
			if o.EnabledBy != "" {
				if f, ok := conn[o.EnabledBy]; !ok || f.Type != "boolean" {
					bad("%s: enabledBy names a boolean field of the connection", w)
				}
			}
			if len(n.Credentials) == 0 {
				bad("%s: its node takes the plugin's connection, whose switch Core reads", w)
			}
			for _, s := range n.Credentials {
				if len(s.Types) != 1 || s.Types[0] != "connection" {
					bad("%s: its node takes only the plugin's connection, not a Credential", w)
				}
			}
		}
	}
}
