package dashboards

import (
	"fmt"

	"wemanageit/internal/edition"
)

// In a standalone edition (docs/EDITIONS.md) such as WeObserveIt,
// dashboards offer only the widgets whose data the edition serves: Monitor
// list and Verdict need Status, My approvals needs Approvals, Servers needs
// Server monitoring. Widgets already on a dashboard (one made in the full
// WeManageIt) stay, so it can still be saved; their reads answer 404, as
// every route of an absent module does, and the web app shows them as not
// included without asking.

// widgetServed reports whether the edition serves every module the
// widget needs.
func (m *Module) widgetServed(s Spec) bool {
	if m.Serves == nil {
		return true
	}
	for _, need := range s.needs {
		if !m.Serves(need) {
			return false
		}
	}
	return true
}

// catalog is the widgets the role may add in this edition.
func (m *Module) catalog(role string) catalogList {
	out := catalogList{}
	for _, s := range Catalog(role) {
		if m.widgetServed(s) {
			out = append(out, s)
		}
	}
	return out
}

// notIncluded is the error for a widget the edition leaves out.
func notIncluded(s Spec) error {
	return fmt.Errorf("%s is not included in %s: it shows data only the full WeManageIt keeps", s.Name, edition.Product())
}

// servedFor refuses widgets the edition leaves out, a group's included.
// Widgets already on the dashboard (previous) stay.
func (m *Module) servedFor(widgets, previous []Widget) error {
	if m.Serves == nil {
		return nil
	}
	had := map[string]string{}
	var remember func(ws []Widget)
	remember = func(ws []Widget) {
		for _, w := range ws {
			had[w.ID] = w.Type
			if kids, err := w.children(); err == nil {
				remember(kids)
			}
		}
	}
	remember(previous)
	var check func(ws []Widget) error
	check = func(ws []Widget) error {
		for _, w := range ws {
			s, ok := spec(w.Type)
			if ok && had[w.ID] != w.Type && !m.widgetServed(s) {
				return notIncluded(s)
			}
			if ok && s.Container {
				kids, _ := w.children()
				if err := check(kids); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return check(widgets)
}
