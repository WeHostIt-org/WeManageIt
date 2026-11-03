package vulnerabilities

import (
	"reflect"
	"strings"
	"testing"
)

func TestPinnedPlaces(t *testing.T) {
	pinned := []PlanPlace{{EnvironmentID: "a", Environment: "shop", Containers: []string{"web"}}}
	// The same image on another server (a shared SBOM) and another container.
	current := []PlanPlace{
		{EnvironmentID: "a", Environment: "shop", Containers: []string{"web", "web2"}},
		{EnvironmentID: "b", Environment: "blog", Containers: []string{"web"}},
	}
	want := []PlanPlace{{EnvironmentID: "a", Environment: "shop", Containers: []string{"web"}}}
	if got := within(pinned, current); !reflect.DeepEqual(got, want) {
		t.Fatalf("within %+v", got)
	}
	if got := unplanned(pinned, current); !reflect.DeepEqual(got, []string{"web2 on shop", "the server blog"}) {
		t.Fatalf("unplanned %q", got)
	}
	// Gone from the server: nothing to change, nothing unplanned.
	if got := within(pinned, nil); len(got) != 0 {
		t.Fatalf("within nothing %+v", got)
	}
	if got := unplanned(pinned, pinned); len(got) != 0 {
		t.Fatalf("unplanned %q", got)
	}

	// Compose recreated a pinned container under another name (v1 to v2
	// naming): the same project and service is the same workload. Another
	// service of the project, or a container outside Compose, is not.
	pinned = []PlanPlace{{EnvironmentID: "a", Environment: "staff01", Containers: []string{"mon_novu-worker-1", "tools"}}}
	current = []PlanPlace{{EnvironmentID: "a", Environment: "staff01", Containers: []string{"mon-novu-worker-1", "mon-novu-api-1", "tools-2"},
		projects: map[string]string{"mon-novu-worker-1": "mon", "mon-novu-api-1": "mon", "tools-2": ""}}}
	if got := within(pinned, current); len(got) != 1 || !reflect.DeepEqual(got[0].Containers, []string{"mon-novu-worker-1"}) {
		t.Fatalf("within renamed %+v", got)
	}
	if got := unplanned(pinned, current); !reflect.DeepEqual(got, []string{"mon-novu-api-1 on staff01", "tools-2 on staff01"}) {
		t.Fatalf("unplanned renamed %q", got)
	}
	for name, want := range map[string]string{"mon-novu-worker-1": "novu-worker", "mon_novu-worker_12": "novu-worker", "monitor-1": "", "other-x-1": "", "mon": ""} {
		if got := composeService(name, "mon"); got != want {
			t.Fatalf("composeService(%s) = %q", name, got)
		}
	}
}

func TestAutoPinned(t *testing.T) {
	item := PlanItem{Places: []PlanPlace{{EnvironmentID: "a"}}, Changes: []PlanChange{{EnvironmentID: "a"}}}
	if !autoPinned(item, "a") {
		t.Fatal("pinned to its server")
	}
	for name, i := range map[string]PlanItem{
		"other server": {Places: []PlanPlace{{EnvironmentID: "b"}}},
		"two servers":  {Places: []PlanPlace{{EnvironmentID: "a"}, {EnvironmentID: "b"}}},
		"no servers":   {Places: []PlanPlace{}},
		"legacy":       {},
		"change on b":  {Places: []PlanPlace{{EnvironmentID: "a"}}, Changes: []PlanChange{{EnvironmentID: "b"}}},
	} {
		if autoPinned(i, "a") {
			t.Fatalf("%s allowed", name)
		}
	}
}

func TestApprovalTextNamesScope(t *testing.T) {
	p := Plan{Items: []PlanItem{
		{Action: "rebuild-image", Target: "web:1", Places: []PlanPlace{{Environment: "shop", Containers: []string{"web", "api"}}}},
		{Action: "update-image", Target: "db:1"},
	}, Procedures: map[string]string{"0": "proc-1"}, Override: "urgent", AmendedBy: "alex"}
	text := approvalText(p)
	for _, want := range []string{"Changes only: shop (web, api)", "Runs the Procedure proc-1 instead", "no server recorded", "outside the maintenance windows:** urgent (set by alex)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("approval text lacks %q:\n%s", want, text)
		}
	}
}
