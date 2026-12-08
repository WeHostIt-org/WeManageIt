package monitoring

import (
	"testing"

	"wemanageit/internal/sections"
)

// The Infrastructure overview leaves out items and counts about sections
// the person hid, except critical items (docs/SECTIONS.md).
func TestOverviewLeavesOutHiddenSections(t *testing.T) {
	out := Infrastructure{Items: []Item{
		{ID: "a", Level: "warning", Page: "Containers", Source: "alert"},
		{ID: "b", Level: "critical", Page: "Containers", Source: "alert"},
		{ID: "c", Level: "warning", Page: "Executions", Source: "deployment"},
		{ID: "d", Level: "info", Page: "Image updates", Source: "image-updates"},
		{ID: "e", Level: "warning", Page: "Monitoring", Source: "threshold"},
	}}
	out.Counts.ImageUpdates, out.Counts.FailedDeployments = 5, 1
	shownItems(sections.Effective{}, &out)
	if len(out.Items) != 5 || out.Counts.ImageUpdates != 5 {
		t.Fatal("nothing hidden")
	}
	shownItems(sections.Effective{Prefs: sections.Prefs{Hidden: []string{"infrastructure/containers", "infrastructure/image-updates", "automation"}}}, &out)
	var ids string
	for _, i := range out.Items {
		ids += i.ID
	}
	if ids != "be" || out.Counts.ImageUpdates != 0 || out.Counts.FailedDeployments != 0 {
		t.Fatalf("items %q, counts %+v", ids, out.Counts)
	}
}
