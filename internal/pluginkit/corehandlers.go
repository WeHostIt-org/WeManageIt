package pluginkit

// ContributionHandlers are the handlers only Core runs, for the place or
// contribution that names them: the source or validator of a Work place
// (issue panels and the Work extensions), which Core runs after Work's
// checks of who may see that place and with only the arguments Work
// gives, the cutover handlers of API 12 (Recovery runs them for a
// published plan's approved live run), the publish and mesh handlers of
// API 14, the siteRoute handlers of API 17 and the network handlers of API
// 22 (CoreContribution) and the person panel of API 28, which
// Core runs after its own checks (plugins/cutover.go, plugins/publish.go,
// plugins/siteroute.go). The generic
// handler call route refuses every one of them, so none can be reached
// around those checks. Other Core-only handlers belong in this one list.
//
// Container panels and identity tabs are left out: their sources are
// commonly the plugin page's own view sections, and the call route
// already holds them to who may run the plugin's reads.
func (m *Manifest) ContributionHandlers() map[string]bool {
	out := map[string]bool{}
	add := func(name string) {
		if name != "" {
			out[name] = true
		}
	}
	c := m.Contributes
	if c == nil {
		return out
	}
	if m.API >= 14 {
		if p := c.Publish; p != nil {
			add(p.Options)
			add(p.Apply)
			add(p.Remove)
			add(p.Status)
		}
		if c.Mesh != nil {
			add(c.Mesh.Source)
		}
	}
	if m.API >= 12 && c.Cutover != nil {
		add(c.Cutover.Records)
		add(c.Cutover.Apply)
		add(c.Cutover.Maintenance)
	}
	if m.API >= 17 && c.SiteRoute != nil {
		add(c.SiteRoute.Apply)
		add(c.SiteRoute.Remove)
		add(c.SiteRoute.Purge)
	}
	if m.API >= 22 && c.Network != nil {
		add(c.Network.Leases)
		add(c.Network.Records)
		add(c.Network.Apply)
	}
	if x := m.SignOn(); x != nil {
		add(x.Apply)
		add(x.Remove)
	}
	for _, r := range m.SecretRotators() {
		add(r.Check)
		add(r.Create)
		add(r.Revoke)
	}
	if p := m.PersonPanel(); p != nil {
		add(p.Source)
	}
	if c.WorkIssuePanel != nil {
		add(c.WorkIssuePanel.Source)
	}
	if x := m.WorkCustomer(); x != nil {
		add(x.Source)
	}
	for _, f := range c.WorkFieldTypes {
		add(f.Validate)
	}
	if c.WorkCardBadges != nil {
		add(c.WorkCardBadges.Source)
	}
	for _, g := range c.WorkGadgets {
		add(g.Source)
	}
	for _, f := range c.WorkRequestForms {
		add(f.Validate)
	}
	return out
}
