package pluginkit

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
}

// grants28 names what API 28 asks consent for: learning which person an
// administrator looks at, and showing something about them.
func (m *Manifest) grants28() []string {
	if m.PersonPanel() == nil {
		return nil
	}
	return []string{"person-panel"}
}
