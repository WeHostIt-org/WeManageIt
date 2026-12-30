package resources

import (
	"testing"

	"wemanageit/internal/sections"
)

// Needs Attention and the summary leave out what a person hid, except
// critical alerts, as notifications do (docs/SECTIONS.md).
func TestAttentionLeavesOutHiddenSections(t *testing.T) {
	items := []AttentionItem{
		{ID: "a", Level: "warning", Page: "Monitoring", section: sections.ForEvent("alert.server_usage_disk")},
		{ID: "b", Level: "critical", Page: "Monitoring", section: sections.ForEvent("alert.server_usage_disk")},
		{ID: "c", Level: "warning", Page: "Alerts", section: sections.ForEvent("alert.observability_rule")},
		{ID: "d", Level: "warning", Page: "Executions"},
		{ID: "e", Level: "warning", Page: "Settings"},
		{ID: "f", Level: "warning", Page: "Approvals"},
	}
	if got := shownItems(sections.Effective{}, items); len(got) != len(items) {
		t.Fatalf("nothing hidden: %d items", len(got))
	}
	e := sections.Effective{Prefs: sections.Prefs{Hidden: []string{"infrastructure/monitoring", "observe", "automation/executions"}}}
	var ids string
	for _, i := range shownItems(e, items) {
		ids += i.ID
	}
	if ids != "bef" {
		t.Fatalf("shown = %q, want bef", ids)
	}
}

func TestSummaryLeavesOutHiddenSections(t *testing.T) {
	e := sections.Effective{Prefs: sections.Prefs{Hidden: []string{"infrastructure/containers", "infrastructure/image-updates", "automation/executions", "backup-recovery"}}}
	var s Summary
	s.countAlerts(e, "container_state", "warning", 3)
	s.countAlerts(e, "container_state", "critical", 1)
	s.countAlerts(e, "server_usage_cpu", "warning", 2)
	if s.Alerts.Open != 3 || s.Alerts.Critical != 1 {
		t.Fatalf("alerts = %+v, want 3 open, 1 critical", s.Alerts)
	}
	s.ImageUpdates.Images, s.Servers.Total = 4, 2
	s.Executions, s.Schedules, s.Backups = &Executions{Failed: 1}, &Schedules{}, &Backups{}
	s.hide(e)
	if s.ImageUpdates.Images != 0 || s.Executions != nil || s.Backups != nil || s.Schedules == nil || s.Servers.Total != 2 {
		t.Fatalf("summary = %+v", s)
	}
}

// Every kind the search before the index answers with has a section.
func TestLegacySearchKindsHaveSections(t *testing.T) {
	for _, k := range []string{"action", "automation", "build", "builder", "checkout", "environment", "flow", "procedure", "registry", "repository", "schedule", "stack", "sync", "webhook", "service", "container", "website"} {
		if sections.ForSearchType(k) == "" {
			t.Errorf("kind %s has no section", k)
		}
	}
}
