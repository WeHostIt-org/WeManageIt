package vulnerabilities

import (
	"fmt"
	"strings"
	"testing"

	"wemanageit/internal/vulnscan"
)

func TestSplitPlaces(t *testing.T) {
	places := []PlanPlace{{EnvironmentID: "e1", Environment: "netsec01", Containers: []string{"pangolin", "web"}}, {EnvironmentID: "e2", Environment: "whmcs01", Containers: []string{}}}
	run, excluded := splitPlaces(places, []Exclusion{{Step: 0, EnvironmentID: "e1", Containers: []string{"pangolin"}, Reason: unmanagedReason("netsec01_pangolin")}})
	if fmt.Sprint(run) != "[{e1 netsec01 [web] map[]} {e2 whmcs01 [] map[]}]" || fmt.Sprint(excluded) != "[pangolin on netsec01: Managed outside WeManageIt (Compose project netsec01_pangolin)]" {
		t.Fatalf("containers: %v %v", run, excluded)
	}
	run, excluded = splitPlaces(places, []Exclusion{{EnvironmentID: "e2", Reason: "Frozen"}})
	if len(run) != 1 || run[0].EnvironmentID != "e1" || fmt.Sprint(excluded) != "[whmcs01: Frozen]" {
		t.Fatalf("server: %v %v", run, excluded)
	}
	if run, excluded = splitPlaces(places, []Exclusion{{Reason: "Later"}}); len(run) != 0 || len(excluded) != 2 {
		t.Fatalf("step: %v %v", run, excluded)
	}
	// Automatic exclusions give way to a substituted Procedure.
	p := Plan{Exclusions: []Exclusion{{Step: 1, Auto: true}, {Step: 1, Reason: "x"}, {Step: 2}}}
	if len(stepExclusions(p, 1, map[string]string{})) != 2 || len(stepExclusions(p, 1, map[string]string{"1": "proc"})) != 1 {
		t.Fatal("procedures")
	}
}

func TestScanCounts(t *testing.T) {
	findings := []vulnscan.Finding{}
	for _, pkg := range []string{"linux-image-6.12.38-amd64", "linux-headers-6.12.38-amd64", "linux-libc-dev"} {
		for _, cve := range []string{"CVE-1", "CVE-2"} {
			findings = append(findings, vulnscan.Finding{Advisory: cve, Package: pkg, SourcePackage: "linux"})
		}
	}
	findings = append(findings, vulnscan.Finding{Advisory: "CVE-1", Package: "libbrotli1"})
	if n := advisories(findings); n != 3 {
		t.Fatalf("advisories %d", n)
	}
	s := Scan{}
	for range 70 {
		s.churn("linux-image-6.12.41-amd64", 0)
		s.churn("linux-image-6.12.38-amd64", 1)
	}
	s.churn("libbrotli1", 1)
	s.New, s.Resolved = 70, 71
	if got := s.churnSummary(2); got != "linux-image-6.12.38-amd64 70 resolved; linux-image-6.12.41-amd64 70 new" {
		t.Fatal(got)
	}
	if (&Scan{New: 3}).churnSummary(5) != "" || !strings.Contains(unmanagedReason("komodo"), "komodo") {
		t.Fatal("small scans")
	}
}
