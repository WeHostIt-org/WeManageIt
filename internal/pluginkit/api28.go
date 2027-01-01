package pluginkit

import "slices"

// Plugin API 28 adds contributes.personPanel: blocks on one person's page
// under Identity & Access, such as their roles in the connected service.
// Source, a read handler, gets { userId } and answers blocks; without any,
// nothing shows for that person. Core alone runs it, for administrators
// (ContributionHandlers), so the page of the plugin cannot share the handler.

// PersonPanel is the panel, nil for none or an older API.
func (m *Manifest) PersonPanel() *Panel {
	if m.API < 28 || m.Contributes == nil {
		return nil
	}
	return m.Contributes.PersonPanel
}

func (m *Manifest) api28Problems(bad func(string, ...any)) {
	if m.API < 28 && m.Contributes != nil && m.Contributes.PersonPanel != nil {
		bad("contributes.personPanel needs api 28")
	}
	if p := m.PersonPanel(); p != nil && p.Source != "" {
		if where := m.alsoRuns(p.Source); where != "" {
			bad("contributes.personPanel: %s also runs %q, so others than administrators could ask it about any person; declare a second handler (both may name the same export)", where, p.Source)
		}
	}
}

// alsoRuns names another place of the manifest that runs the person panel's
// handler, "" for none. Such a place can be open to viewers and pass on their
// own arguments, as a container panel does, past the person panel's checks.
func (m *Manifest) alsoRuns(source string) string {
	rest, c := *m, *m.Contributes
	c.PersonPanel = nil
	rest.Contributes = &c
	if where := rest.coreRuns()[source]; where != "" {
		return where
	}
	if rest.ContributionHandlers()[source] {
		return "another contribution"
	}
	if c.QuietTimes != nil && c.QuietTimes.Source == source {
		return "quietTimes"
	}
	if c.Notify != nil {
		for _, x := range c.Notify.Sources {
			if x.Poll != nil && x.Poll.Handler == source || x.Webhook != nil && x.Webhook.Handler == source {
				return "Notifications source " + x.ID
			}
		}
	}
	for _, n := range m.Nodes {
		if n.runs(source) {
			return "Flow node " + n.ID
		}
	}
	for _, t := range rest.Tools() {
		if t.Handler == source {
			return "tool " + t.ID
		}
	}
	for _, t := range c.Search {
		if t.Handler == source {
			return "search type " + t.Type
		}
	}
	return ""
}

// grants28 names what API 28 asks consent for: learning which person an
// administrator looks at, and showing something about them.
func (m *Manifest) grants28() []string {
	if m.PersonPanel() == nil {
		return nil
	}
	return []string{"person-panel"}
}

// runs says whether the node names the handler: for an operation, a
// parameter's choices or its trigger.
func (n Node) runs(handler string) bool {
	params := slices.Clone(n.Parameters)
	for _, o := range n.Operations {
		if o.Handler == handler {
			return true
		}
		params = append(params, o.Parameters...)
	}
	for _, p := range params {
		if p.OptionsFrom != nil && p.OptionsFrom.Handler == handler {
			return true
		}
	}
	t := n.Trigger
	if t == nil {
		return false
	}
	return t.Poll != nil && t.Poll.Handler == handler ||
		t.Webhook != nil && slices.Contains([]string{t.Webhook.Handler, t.Webhook.Subscribe, t.Webhook.Unsubscribe}, handler)
}
