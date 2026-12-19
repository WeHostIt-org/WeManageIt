package pluginkit

import "testing"

// TestContributionHandlers: Work places' handlers are Core's only; a
// container panel's source, often a page view, is not.
func TestContributionHandlers(t *testing.T) {
	m := Manifest{Contributes: &Contributes{
		ContainerPanel:   &Panel{Label: "Panel", Source: "view"},
		WorkIssuePanel:   &Panel{Label: "Issue", Source: "issuePanel"},
		WorkFieldTypes:   []WorkFieldType{{ID: "serial", Label: "Serial", Validate: "checkSerial"}},
		WorkCardBadges:   &WorkCardBadges{Label: "Badges", Source: "badges"},
		WorkGadgets:      []WorkGadget{{ID: "g", Label: "G", Source: "gadget"}},
		WorkRequestForms: []WorkRequestForm{{ID: "f", Label: "F", Validate: "checkForm"}},
	}}
	got := m.ContributionHandlers()
	for _, h := range []string{"issuePanel", "checkSerial", "badges", "gadget", "checkForm"} {
		if !got[h] {
			t.Errorf("%s is not Core's only", h)
		}
	}
	if got["view"] || len(got) != 5 {
		t.Fatalf("handlers: %v", got)
	}
	if len((&Manifest{}).ContributionHandlers()) != 0 {
		t.Fatal("a manifest without contributions")
	}
}

// TestContributionHandlersPublishMesh: API 14's publish and mesh handlers
// are in the same one list, so the call route refuses them like Work's.
func TestContributionHandlersPublishMesh(t *testing.T) {
	m := api14Manifest()
	got := m.ContributionHandlers()
	for _, h := range []string{"publishOptions", "publishApply", "publishRemove", "publishStatus", "mesh"} {
		if !got[h] {
			t.Errorf("%s is not Core's only", h)
		}
		if m.CoreContribution(h) == "" {
			t.Errorf("%s: the run does not refuse it either", h)
		}
	}
	if got["other"] {
		t.Fatal("a page handler is Core's only")
	}
	m.API = 13
	if len(m.ContributionHandlers()) != 0 {
		t.Fatal("api 13 has no publish or mesh handlers")
	}
}
