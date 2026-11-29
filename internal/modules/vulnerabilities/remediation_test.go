package vulnerabilities

import (
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestWorse fails a step only on what got worse since before it: a
// container that was already unhealthy or stopped is not the step's doing.
func TestWorse(t *testing.T) {
	state := func(name string, running bool, health string) ContainerState {
		return ContainerState{Name: name, Running: running, Health: health}
	}
	before := []ContainerState{state("proxy", true, "unhealthy"), state("web", true, "healthy"), state("db", true, ""), state("job", false, ""), state("cache", true, "starting")}
	same := []ContainerState{state("proxy", true, "unhealthy"), state("web", true, "healthy"), state("db", true, ""), state("job", false, ""), state("cache", true, "healthy")}
	if p := worse(before, same); p != "" {
		t.Fatalf("already unhealthy failed the step: %q", p)
	}
	if got := strings.Join(alreadyUnhealthy(before), ", "); got != "proxy (unhealthy), job (not running)" {
		t.Fatalf("already unhealthy %q", got)
	}
	for _, c := range []struct {
		after ContainerState
		at    int
		want  string
	}{
		{state("web", true, "unhealthy"), 1, "web is unhealthy"},
		{state("db", true, "unhealthy"), 2, "db is unhealthy"},
		{state("db", false, ""), 2, "db is not running"},
		{state("cache", true, "starting"), 4, "cache is still starting"},
		{state("cache", true, "unhealthy"), 4, "cache is unhealthy"},
		// Recreated and starting again, but it was unhealthy before.
		{state("proxy", true, "starting"), 0, ""},
		{state("proxy", false, ""), 0, ""},
	} {
		after := append([]ContainerState{}, same...)
		after[c.at] = c.after
		if p := worse(before, after); p != c.want {
			t.Fatalf("%+v: %q, want %q", c.after, p, c.want)
		}
	}
}

// TestUnchangedPackages tells a package step that changed nothing from one
// that did, from what the package manager says is installed.
func TestUnchangedPackages(t *testing.T) {
	pc := func(name, current, candidate, fixed, compare string, newer bool) agentprotocol.PackageCandidate {
		return agentprotocol.PackageCandidate{Name: name, Installed: current, Current: current, Candidate: candidate, Fixed: fixed, Compare: compare, Newer: newer}
	}
	before := []agentprotocol.PackageCandidate{pc("libexpat1", "2.7.1-2", "2.7.1-2", "2.7.3-1", "lt", false)}
	if !packagesUnchanged(before, before) {
		t.Fatal("the same version is unchanged")
	}
	if packagesUnchanged(before, []agentprotocol.PackageCandidate{pc("libexpat1", "2.7.3-1", "2.7.3-1", "2.7.3-1", "ge", false)}) {
		t.Fatal("an upgrade changed something")
	}
	if packagesUnchanged(nil, before) || packagesUnchanged(before, nil) {
		t.Fatal("unknown versions are not unchanged")
	}
	// Upgraded outside the plan: at the fix already, which a rescan verifies.
	fixed := []agentprotocol.PackageCandidate{pc("libexpat1", "2.7.3-1", "2.7.3-1", "2.7.3-1", "ge", false)}
	if packagesUnchanged(fixed, fixed) {
		t.Fatal("a package at its fix goes on to the rescan")
	}
	status, detail := unchangedPackages(before, before)
	if status != "unchanged" || !strings.Contains(detail, "nothing to check the health of or roll back") || !strings.Contains(detail, "no newer version of libexpat1 2.7.1-2 (fixed in 2.7.3-1)") {
		t.Fatalf("%s: %s", status, detail)
	}
	held := []agentprotocol.PackageCandidate{pc("libexpat1", "2.7.1-2", "2.7.3-1", "2.7.3-1", "ge", true)}
	if status, detail = unchangedPackages(held, held); status != "manual" || !strings.Contains(detail, "Offered but not installed") || !strings.Contains(detail, "libexpat1 2.7.3-1") {
		t.Fatalf("held back %s: %s", status, detail)
	}
}

// TestKernelPackages leaves versioned kernel packages, whose fix ships
// under the next ABI's name, to a person with the metapackages to install.
func TestKernelPackages(t *testing.T) {
	pc := func(name string) agentprotocol.PackageCandidate {
		return agentprotocol.PackageCandidate{Name: name, Installed: "6.12.69-1", Current: "6.12.69-1", Candidate: "6.12.69-1", Fixed: "6.12.73-1", Compare: "lt"}
	}
	packages := []agentprotocol.PackageCandidate{pc("linux-headers-6.12.69+deb13-common"), pc("linux-kbuild-6.12.69+deb13"), pc("linux-headers-6.12.69+deb13-cloud-amd64")}
	status, detail := unchangedPackages(packages, packages)
	want := "The fix ships as a newer kernel package under a new name, so upgrading linux-headers-6.12.69+deb13-common 6.12.69-1 (fixed in 6.12.73-1), linux-kbuild-6.12.69+deb13 6.12.69-1 (fixed in 6.12.73-1), " +
		"linux-headers-6.12.69+deb13-cloud-amd64 6.12.69-1 (fixed in 6.12.73-1) cannot install it: upgrade the kernel metapackage (apt-get dist-upgrade, or apt-get install linux-image-cloud-amd64 linux-headers-cloud-amd64), restart the server, then remove the old kernel packages"
	if status != "manual" || !strings.Contains(detail, want) || strings.Contains(detail, "no newer version") {
		t.Fatalf("%s: %s", status, detail)
	}
	for name, ok := range map[string]bool{
		"linux-image-6.8.0-45-generic": true, "linux-modules-extra-6.8.0-45-generic": true, "linux-headers-6.8.0-45": true, "linux-image-6.12.69+deb13-amd64-unsigned": true,
		"linux-image-amd64": false, "linux-image-cloud-amd64": false, "linux-libc-dev": false, "linux-headers-generic": false,
	} {
		if versionedKernel.MatchString(name) != ok {
			t.Fatalf("%s versioned %v", name, !ok)
		}
	}
	if note := kernelNote([]agentprotocol.PackageCandidate{pc("linux-image-6.8.0-45-generic")}); !strings.Contains(note, "apt-get install linux-image-generic)") {
		t.Fatal(note)
	}
	if note := kernelNote([]agentprotocol.PackageCandidate{pc("linux-kbuild-6.12.69+deb13")}); !strings.Contains(note, "such as linux-image-amd64") {
		t.Fatal(note)
	}
	// A kernel package the upgrade did change, or one offered newer under
	// the same name, is not stuck.
	newer := pc("linux-image-6.8.0-45-generic")
	newer.Newer, newer.Candidate = true, "6.8.0-45.46"
	if stuck := stuckKernel(packages[:1], []agentprotocol.PackageCandidate{{Name: packages[0].Name, Current: "6.12.73-1", Fixed: "6.12.73-1", Compare: "ge"}, newer}); len(stuck) != 0 {
		t.Fatalf("stuck %+v", stuck)
	}
}

// TestPackageQueries asks about the packages a host step changes.
func TestPackageQueries(t *testing.T) {
	upgrade := PlanItem{Action: "upgrade-packages", Findings: []PlanFinding{{Package: "libexpat1", Installed: "2.7.1-2", Fixed: "2.7.3-1"}, {Package: "libexpat1", Installed: "2.7.1-2", Fixed: "2.7.3-1"}, {Package: "bad;name"}}}
	if q := packageQueries(upgrade); len(q) != 1 || q[0] != (agentprotocol.CandidateQuery{Name: "libexpat1", Installed: "2.7.1-2", Fixed: "2.7.3-1"}) {
		t.Fatalf("upgrade %+v", q)
	}
	install := PlanItem{Action: "install-packages", Packages: []PackageChange{{Name: "libssl3", From: "3.0.11-1", To: "3.0.15-1", Fixed: "3.0.15-1"}}}
	if q := packageQueries(install); len(q) != 1 || q[0] != (agentprotocol.CandidateQuery{Name: "libssl3", Installed: "3.0.11-1", Fixed: "3.0.15-1"}) {
		t.Fatalf("install %+v", q)
	}
}

func TestWindow(t *testing.T) {
	// Wednesday 2026-10-07 01:00 UTC.
	now := time.Date(2026, 10, 7, 1, 0, 0, 0, time.UTC)
	nightly := Window{Name: "Nightly", Days: []int{3}, Start: "00:30", End: "03:00", Timezone: "UTC"}
	if inside, _ := window([]Window{nightly}, now); !inside {
		t.Fatal("inside the window")
	}
	// Across midnight, starting the day before.
	late := Window{Name: "Late", Days: []int{2}, Start: "23:00", End: "02:00", Timezone: "UTC"}
	if inside, _ := window([]Window{late}, now); !inside {
		t.Fatal("inside a window that started yesterday")
	}
	// The next window, in another timezone.
	toronto := Window{Name: "Toronto", Days: []int{5}, Start: "22:00", End: "23:00", Timezone: "America/Toronto"}
	inside, next := window([]Window{toronto}, now)
	if inside || next == nil || !next.Equal(time.Date(2026, 10, 10, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("next %v %v", inside, next)
	}
	if inside, next = window(nil, now); inside || next != nil {
		t.Fatal("no windows")
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"https://deploy:s3cret@registry.example.org/v2/": "https://[redacted]@registry.example.org/v2/",
		"https://example.org/hook?token=abc123&x=1":      "https://example.org/hook?token=[redacted]&x=1",
		"ghcr.io/team/web:1":                             "ghcr.io/team/web:1",
		"api_key=XYZ password=hunter2":                   "api_key=[redacted] password=[redacted]",
	} {
		if got := redact(in); got != want {
			t.Fatalf("redact(%q) = %q", in, got)
		}
	}
}
