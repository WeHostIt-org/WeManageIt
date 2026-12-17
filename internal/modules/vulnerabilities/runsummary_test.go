package vulnerabilities

import (
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

func TestRunStatus(t *testing.T) {
	step := func(action, status string, findings []string, resolved ...string) StepResult {
		s := StepResult{Action: action, Status: status, Resolved: resolved}
		for _, id := range findings {
			s.Findings = append(s.Findings, PlanFinding{ID: id})
		}
		return s
	}
	for _, c := range []struct {
		name               string
		steps              []StepResult
		status             string
		targeted, verified int
		needsYou           int
	}{
		{"every finding verified", []StepResult{step("update-image", "succeeded", []string{"a", "b"}, "a", "b"), step("no-fix", "no-fix", []string{"c"})}, "succeeded", 2, 2, 0},
		{"some verified, one by hand", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("upgrade-packages", "manual", []string{"b"})}, "needs-you", 2, 1, 1},
		{"some verified, some failed", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("update-image", "rolled-back", []string{"b"})}, "partial", 2, 1, 0},
		{"failed, nothing done", []StepResult{step("update-image", "failed", []string{"a"}), step("update-image", "stopped", []string{"b"})}, "failed", 2, 0, 0},
		{"failed with a merge request", []StepResult{step("update-image", "proposed", []string{"a"}), step("update-image", "stale", []string{"b"})}, "partial", 2, 0, 1},
		{"all left to a person", []StepResult{step("update-image", "manual", []string{"a"}), step("rebuild-image", "manual", []string{"b"})}, "needs-you", 2, 0, 2},
		{"merge requests waiting", []StepResult{step("use-fixed-image", "proposed", []string{"a"})}, "needs-you", 1, 0, 1},
		{"not in use and excluded", []StepResult{step("update-image", "skipped", []string{"a"}), step("update-image", "excluded", []string{"b"})}, "no-change", 1, 0, 0},
		{"no fix at all", []StepResult{step("no-fix", "no-fix", []string{"a"})}, "no-fix", 0, 0, 0},
		{"nothing to run", []StepResult{step("mitigated", "skipped", []string{"a"})}, "no-change", 0, 0, 0},
		{"one finding in two steps", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("rebuild-image", "unchanged", []string{"a"})}, "succeeded", 1, 1, 0},
		// What happened, not Failed: nothing failed.
		{"no newer image", []StepResult{step("rebuild-image", "waiting-upstream", []string{"a"}), step("waiting-upstream", "waiting-upstream", []string{"b"})}, "waiting-upstream", 1, 0, 0},
		{"verified, the rest upstream", []StepResult{step("update-image", "succeeded", []string{"a"}, "a"), step("rebuild-image", "waiting-upstream", []string{"b"})}, "waiting-upstream", 2, 1, 0},
		{"a restart left", []StepResult{step("kernel-upgrade", "restart-needed", []string{"a"}), step("update-image", "succeeded", []string{"b"}, "b")}, "needs-you", 2, 1, 1},
		{"Core stopped during a step", []StepResult{step("update-image", "interrupted", []string{"a"}), step("update-image", "succeeded", []string{"b"}, "b")}, "needs-you", 2, 1, 1},
		// Changed, but its image could not be scanned: neither verified nor failed.
		{"could not verify", []StepResult{step("rebuild-image", "unverified", []string{"a"}), step("update-image", "succeeded", []string{"b"}, "b")}, "needs-you", 2, 1, 1},
	} {
		s := summarizeRun(c.steps)
		if got := runStatus(s); got != c.status || s.Targeted != c.targeted || s.Verified != c.verified || s.NeedsYou != c.needsYou {
			t.Errorf("%s: %s %+v", c.name, got, s)
		}
	}
	if runLabel("no-change") != "No Change" || runLabel("succeeded") != "Done" || runLabel("needs-you") != "Needs You" || runLabel("waiting-upstream") != "Waiting on Upstream" || runLabel("failed") != "Failed" {
		t.Fatal("labels")
	}
}

// TestRunCounts separates what waits for a restart, on upstream and for a
// fix to exist, and groups findings without a fix by what they are in,
// once each: a target another step lists is shown under that step.
func TestRunCounts(t *testing.T) {
	step := func(index int, action, status, target, env string, findings ...string) StepResult {
		s := StepResult{Index: index, Action: action, Status: status, Target: target, Environment: env}
		for _, id := range findings {
			s.Findings = append(s.Findings, PlanFinding{ID: id})
		}
		return s
	}
	kernel := step(0, "kernel-upgrade", "restart-needed", "web-01", "web-01", "k1", "k2", "k3")
	kernel.Pending = []string{"k1", "k2", "k3"}
	steps := []StepResult{
		kernel,
		step(1, "rebuild-image", "waiting-upstream", "nginx:1", "web-01", "u1", "u2"),
		step(2, "waiting-upstream", "waiting-upstream", "redis:7", "web-02", "u3"),
		step(3, "no-fix", "no-fix", "web-01", "web-01", "n1", "n2", "n3"),
		step(4, "no-fix", "no-fix", "web-02", "web-02", "n4", "n5", "n6"),
		step(5, "no-fix", "no-fix", "busybox:1", "web-01, web-02", "n7"),
		step(6, "update-image", "excluded", "busybox:1", "", "e1"),
	}
	s := summarizeRun(steps)
	if s.WaitingRestart != 3 || s.WaitingUpstream != 3 || s.NoFix != 7 || s.Restart != 1 || runStatus(s) != "needs-you" {
		t.Fatalf("%+v", s)
	}
	got := []string{}
	for _, x := range s.NoFixTargets {
		got = append(got, strings.Join([]string{x.Target, x.Environment, string(rune('0' + x.Findings)), string(rune('0' + x.Step + 1))}, "|"))
	}
	// web-01 also has the kernel step (0), busybox:1 the excluded step (6).
	want := []string{"web-01|web-01|3|1", "web-02|web-02|3|0", "busybox:1|web-01, web-02|1|7"}
	if !slices.Equal(got, want) {
		t.Fatalf("groups %q", got)
	}
	if line := waitingLine(s); line != "3 findings for a server restart, 3 findings on upstream (no fixed image or package published yet), 7 findings with no fixed version" {
		t.Fatal(line)
	}
	if line := needsYouLine(s); line != "1 servers to restart" {
		t.Fatal(line)
	}
}

// TestFixLists names each package once, with the highest fix it needs.
func TestFixLists(t *testing.T) {
	for _, c := range [][2]string{{"6.12.85-1", "6.12.57-1"}, {"6.12.100-1", "6.12.99-1"}, {"3.0.11-1~deb12u2", "3.0.11-1~deb12u1"}, {"1.0", "1.0~rc1"}, {"2.7.3-1", "2.7.3"}, {"1:2.0", "1:1.9"}} {
		if versionCompare(c[0], c[1]) <= 0 || versionCompare(c[1], c[0]) >= 0 {
			t.Fatalf("%s should be above %s", c[0], c[1])
		}
	}
	if versionCompare("6.12.57-1", "6.12.57-1") != 0 {
		t.Fatal("equal")
	}
	findings := []PlanFinding{}
	for _, fixed := range []string{"6.12.57-1", "6.12.85-1", "6.12.63-1"} {
		findings = append(findings,
			PlanFinding{Package: "linux-headers-6.12.48+deb13-cloud-amd64", Installed: "6.12.48-1", Fixed: fixed},
			PlanFinding{Package: "libbrotli1", Installed: "1.1.0-2", Fixed: "1.1.0-2+deb13u1"})
	}
	if got := fixList(findings); !slices.Equal(got, []string{"linux-headers-6.12.48+deb13-cloud-amd64 6.12.48-1 (fixed in 6.12.85-1)", "libbrotli1 1.1.0-2 (fixed in 1.1.0-2+deb13u1)"}) {
		t.Fatalf("%q", got)
	}
	if got := upgradeList(findings); !slices.Equal(got, []string{"linux-headers-6.12.48+deb13-cloud-amd64 6.12.48-1 → 6.12.85-1", "libbrotli1 1.1.0-2 → 1.1.0-2+deb13u1"}) {
		t.Fatalf("%q", got)
	}
	// The kernel's hand step too.
	stuck := []agentprotocol.PackageCandidate{}
	for _, f := range findings {
		if strings.HasPrefix(f.Package, "linux-") {
			stuck = append(stuck, agentprotocol.PackageCandidate{Name: f.Package, Current: f.Installed, Fixed: f.Fixed})
		}
	}
	note := kernelNote(stuck)
	if strings.Count(note, "linux-headers-6.12.48+deb13-cloud-amd64") != 1 || !strings.Contains(note, "(fixed in 6.12.85-1)") {
		t.Fatal(note)
	}
}

// TestWorkloadChanges lists, for a server's packages, only the containers
// whose health changed or that are unhealthy afterwards.
func TestWorkloadChanges(t *testing.T) {
	c := func(name, image, health string, running bool) ContainerState {
		return ContainerState{Name: name, ImageID: image, Health: health, Running: running}
	}
	before := []ContainerState{c("web", "a", "healthy", true), c("db", "b", "", true), c("proxy", "c", "unhealthy", true), c("job", "d", "", true)}
	after := []ContainerState{c("web", "a", "healthy", true), c("db", "b", "", true), c("proxy", "c", "unhealthy", true), c("job", "d", "starting", true)}
	b, a, line := workloadChanges(before, after)
	if len(b) != 2 || b[0].Name != "proxy" || a[1].Name != "job" || line != "2 other containers run as before" {
		t.Fatalf("%+v %+v %q", b, a, line)
	}
	b, a, line = workloadChanges(before[:2], after[:2])
	if len(b) != 0 || len(a) != 0 || line != "All 2 containers on the Server run as before" {
		t.Fatalf("%+v %q", b, line)
	}
	// A failed step that never read them afterwards shows none.
	if b, _, line = workloadChanges(before, nil); len(b) != 0 || line != "" {
		t.Fatal("no after")
	}
}

// TestKernelStep plans versioned kernel findings no fix check covered as a
// kernel upgrade on apt, naming the metapackages it checks, and leaves
// other systems and flavourless packages alone.
func TestKernelStep(t *testing.T) {
	findings := []PlanFinding{
		{ID: "1", Package: "linux-headers-6.12.48+deb13-cloud-amd64", Installed: "6.12.48-1", Fixed: "6.12.57-1"},
		{ID: "2", Package: "linux-headers-6.12.48+deb13-cloud-amd64", Installed: "6.12.48-1", Fixed: "6.12.85-1"},
		{ID: "3", Package: "linux-kbuild-6.12.48+deb13", Installed: "6.12.48-1", Fixed: "6.12.85-1"},
		{ID: "4", Package: "libexpat1", Installed: "2.7.1-2", Fixed: "2.7.3-1"},
	}
	base := PlanItem{ArtifactID: "a", Kind: "host", Target: "web-01"}
	item, rest := kernelStep(base, "debian 13", findings)
	if item == nil || item.Action != "kernel-upgrade" || len(item.Findings) != 3 || len(rest) != 1 || rest[0].ID != "4" || len(item.Packages) != 0 ||
		item.Command != "apt-get update && apt-get install --only-upgrade linux-image-cloud-amd64 linux-headers-cloud-amd64" ||
		!strings.Contains(item.Detail, "upgrades the kernel metapackages installed on the Server (of linux-image-cloud-amd64, linux-headers-cloud-amd64, only those apt says are installed)") ||
		strings.Count(item.Detail, "linux-headers-6.12.48+deb13-cloud-amd64") != 1 || !strings.Contains(item.Detail, "With no kernel metapackage installed, the step is left to you") {
		t.Fatalf("%+v %+v", item, rest)
	}
	for _, os := range []string{"rocky 9.4", "alpine 3.20"} {
		if item, rest := kernelStep(base, os, findings); item != nil || len(rest) != 4 {
			t.Fatalf("%s: %+v", os, item)
		}
	}
	if item, rest := kernelStep(base, "debian 13", findings[2:]); item != nil || len(rest) != 2 {
		t.Fatalf("flavourless %+v", item)
	}
	// Debian 13 with findings only in the cloud kernel's headers, the
	// common headers and kbuild: a kernel upgrade, not a package upgrade.
	cloud := []PlanFinding{
		{ID: "h", Package: "linux-headers-6.12.69+deb13-cloud-amd64", Installed: "6.12.69-1", Fixed: "6.12.73-1"},
		{ID: "c", Package: "linux-headers-6.12.69+deb13-common", Installed: "6.12.69-1", Fixed: "6.12.73-1"},
		{ID: "k", Package: "linux-kbuild-6.12.69+deb13", Installed: "6.12.69-1", Fixed: "6.12.73-1"},
	}
	if item, rest := kernelStep(base, "debian 13", cloud); item == nil || item.Action != "kernel-upgrade" || len(item.Findings) != 3 || len(rest) != 0 ||
		item.Command != "apt-get update && apt-get install --only-upgrade linux-image-cloud-amd64 linux-headers-cloud-amd64" {
		t.Fatalf("Debian 13 cloud kernel: %+v %+v", item, rest)
	}
}
