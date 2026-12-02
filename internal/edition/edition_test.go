package edition

import (
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestEditionsNamesAndImages(t *testing.T) {
	want := map[string][2]string{
		Full:            {"WeManageIt", "server"},
		Status:          {"WeMonitorIt", "wemonitorit"},
		Observe:         {"WeObserveIt", "weobserveit"},
		Vulnerabilities: {"WeSecureIt", "wesecureit"},
		Backup:          {"WeRecoverIt", "werecoverit"},
	}
	if len(IDs()) != len(want) {
		t.Fatalf("IDs %v", IDs())
	}
	for _, id := range IDs() {
		e, err := Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if e.ID != id || e.Product != want[id][0] || e.ImageKey != want[id][1] || e.Family != "WeManageIt" {
			t.Errorf("%s: %+v", id, e)
		}
	}
	if _, err := Get("enterprise"); err == nil || !strings.Contains(err.Error(), "unknown edition") {
		t.Fatalf("unknown edition: %v", err)
	}
}

func TestEditionModuleSets(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range Modules {
		if seen[m] {
			t.Errorf("module %s listed twice", m)
		}
		seen[m] = true
	}
	for _, m := range Platform {
		if !Known(m) {
			t.Errorf("platform module %s is not a module", m)
		}
	}
	for id, s := range standalone {
		for _, m := range s.modules {
			if !Known(m) {
				t.Errorf("%s: %s is not a module", id, m)
			}
		}
	}
	for _, id := range IDs() {
		e := MustGet(id)
		for _, m := range Platform {
			if !e.Has(m) {
				t.Errorf("%s lacks platform module %s", id, m)
			}
		}
		if !sort.StringsAreSorted(e.ModuleIDs()) {
			t.Errorf("%s: modules not sorted", id)
		}
	}
	full := MustGet(Full)
	if !full.IsFull() || !reflect.DeepEqual(full.ModuleIDs(), sorted(Modules)) {
		t.Fatalf("full edition serves %v", full.ModuleIDs())
	}
	status := MustGet(Status)
	if status.IsFull() || !status.Has("uptime") || status.Has("flows") || status.Has("observability") {
		t.Fatalf("status edition %v", status.ModuleIDs())
	}
	// The zero Edition is the full edition.
	var zero Edition
	if !zero.Has("flows") || zero.Manifest().Edition != Full || zero.Manifest().Product != "WeManageIt" {
		t.Fatalf("zero edition %+v", zero.Manifest())
	}
}

// TestModulesMatchPackages keeps Modules in step with internal/modules:
// every package Core wires as a module is listed, and nothing else.
func TestModulesMatchPackages(t *testing.T) {
	// Packages that are libraries other modules use, not modules.
	libraries := map[string]bool{"credentials": true}
	entries, err := os.ReadDir("../modules")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && !libraries[e.Name()] {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	if !reflect.DeepEqual(dirs, sorted(Modules)) {
		t.Fatalf("internal/modules has %v\nModules lists %v", dirs, sorted(Modules))
	}
}

func TestParse(t *testing.T) {
	e, err := Parse("", "")
	if err != nil || e.ID != Full || !e.IsFull() {
		t.Fatalf("default %+v %v", e, err)
	}
	e, err = Parse(" Status ", "")
	if err != nil || e.ID != Status {
		t.Fatalf("status %+v %v", e, err)
	}
	if _, err = Parse("everything", ""); err == nil {
		t.Fatal("unknown edition accepted")
	}
	e, err = Parse("backup", "containers, hosts")
	if err != nil || !e.Has("containers") || !e.Has("hosts") || e.Has("flows") {
		t.Fatalf("WMI_MODULES %v %v", e.ModuleIDs(), err)
	}
	// Adding modules leaves the edition's own set alone.
	if MustGet(Backup).Has("containers") {
		t.Fatal("WMI_MODULES changed the shared module set")
	}
	if _, err = Parse("status", "uptime,nonsense"); err == nil || !strings.Contains(err.Error(), "nonsense") {
		t.Fatalf("unknown module: %v", err)
	}
	if _, err = Parse("full", "nonsense"); err == nil {
		t.Fatal("unknown module accepted for full")
	}
	old := Default
	Default = Observe
	defer func() { Default = old }()
	if e, err = Parse("", ""); err != nil || e.ID != Observe {
		t.Fatalf("baked default %+v %v", e, err)
	}
}

func TestManifest(t *testing.T) {
	m := MustGet(Status).Manifest()
	if m.Edition != "status" || m.Product != "WeMonitorIt" || m.Family != "WeManageIt" || !sort.StringsAreSorted(m.Modules) {
		t.Fatalf("manifest %+v", m)
	}
	for _, id := range m.Modules {
		if id == "flows" {
			t.Fatal("status manifest lists flows")
		}
	}
}

func sorted(list []string) []string {
	out := append([]string{}, list...)
	sort.Strings(out)
	return out
}
