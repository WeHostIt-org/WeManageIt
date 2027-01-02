package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/vulnscan"
	"wemanageit/internal/winps"
)

// msrcTestDocument is a month of Microsoft's, cut down to what Core reads.
const msrcTestDocument = `{"DocumentTitle":{"Value":"December 2026 Security Updates"},"DocumentTracking":{"Identification":{"ID":{"Value":"MONTH"}},"CurrentReleaseDate":"2026-12-09T08:00:00"},
"ProductTree":{"FullProductName":[{"ProductID":"1","Value":"Windows 11 Version 25H2 for x64-based Systems"},{"ProductID":"2","Value":"Windows 11 Version 25H2 for ARM64-based Systems"},{"ProductID":"3","Value":"Windows Server 2025"},{"ProductID":"4","Value":"Microsoft Edge (Chromium-based)"},{"ProductID":"5","Value":"Microsoft Office 2019"}]},
"Vulnerability":[
{"CVE":"CVE-2026-90111","Title":{"Value":"Windows Kernel Elevation of Privilege Vulnerability"},"Threats":[{"Type":1,"Description":{"Value":"Exploited:Yes"}},{"Type":3,"ProductID":["1","2"],"Description":{"Value":"Important"}}],"CVSSScoreSets":[{"BaseScore":7.8,"ProductID":["1"]}],
 "Remediations":[{"Type":2,"SubType":"Security Update","Description":{"Value":"5091234"},"FixedBuild":"10.0.26200.7462","ProductID":["1","2"]},{"Type":2,"Description":{"Value":"5091234"},"FixedBuild":"10.0.26100.7462","ProductID":["3"]},{"Type":5,"Description":{"Value":"Release Notes"},"ProductID":["1"]}],"RevisionHistory":[{"Date":"2026-12-09T08:00:00"}]},
{"CVE":"CVE-2026-90222","Title":{"Value":"Fixed long ago"},"Threats":[{"Type":3,"ProductID":["1"],"Description":{"Value":"Critical"}}],"CVSSScoreSets":[],"Remediations":[{"Type":2,"Description":{"Value":"5080000"},"FixedBuild":"10.0.26200.4000","ProductID":["1"]}]},
{"CVE":"CVE-2026-90333","Title":{"Value":"Server only"},"Threats":[],"CVSSScoreSets":[],"Remediations":[{"Type":2,"Description":{"Value":"5091234"},"FixedBuild":"10.0.26100.7462","ProductID":["3"]}]},
{"CVE":"CVE-2026-90444","Title":{"Value":"Chromium: Use after free"},"Threats":[],"CVSSScoreSets":[],"Remediations":[{"Type":2,"Description":{"Value":"Release Notes"},"FixedBuild":"143.0.3650.80","ProductID":["4"]}]}]}`

// nvdTestPage has a flaw that is fixed, one of another system and one of a
// release before this one.
const nvdTestPage = `{"resultsPerPage":3,"startIndex":0,"totalResults":3,"vulnerabilities":[
{"cve":{"id":"CVE-2026-80001","published":"2026-11-01T10:15:08.123","vulnStatus":"Analyzed","descriptions":[{"lang":"en","value":"7-Zip writes outside the folder."}],"metrics":{"cvssMetricV31":[{"type":"Primary","cvssData":{"baseScore":7.0,"baseSeverity":"HIGH"}}]},
 "configurations":[{"nodes":[{"operator":"OR","negate":false,"cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:7-zip:7-zip:*:*:*:*:*:*:*:*","versionEndExcluding":"25.01"}]}]}]}},
{"cve":{"id":"CVE-2026-80002","published":"2026-11-01T10:15:08.123","vulnStatus":"Analyzed","descriptions":[],"metrics":{},
 "configurations":[{"operator":"AND","nodes":[{"operator":"OR","cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:7-zip:7-zip:*:*:*:*:*:*:*:*","versionEndExcluding":"25.01"}]},{"operator":"OR","cpeMatch":[{"vulnerable":false,"criteria":"cpe:2.3:o:linux:linux_kernel:-:*:*:*:*:*:*:*"}]}]}]}},
{"cve":{"id":"CVE-2026-80003","published":"2026-11-01T10:15:08.123","vulnStatus":"Analyzed","descriptions":[],"metrics":{},
 "configurations":[{"nodes":[{"operator":"OR","cpeMatch":[{"vulnerable":true,"criteria":"cpe:2.3:a:7-zip:7-zip:*:*:*:*:*:*:*:*","versionEndExcluding":"23.00"}]}]}]}}]}`

// TestWindowsVulnerabilities scans a Windows computer without Docker:
// Windows and Edge against Microsoft's documents, a program against NVD.
func TestWindowsVulnerabilities(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the scripts would change this computer")
	}
	shell := os.Getenv("WMI_PWSH")
	if shell == "" {
		var err error
		if shell, err = exec.LookPath("pwsh"); err != nil {
			t.Skip("pwsh is not installed")
		}
	}
	laptop, err := os.ReadFile("../agent/testdata/windows.ps1")
	if err != nil {
		t.Fatal(err)
	}
	winps.Shell = shell
	winps.StandIns = string(laptop) + `
function Get-ChildItem([string]$LiteralPath) {
    if ($LiteralPath -like '*Uninstall' -and $LiteralPath -notlike '*WOW6432Node*') { foreach ($n in 'zip', 'edge', 'payroll') { [pscustomobject]@{ PSPath = $n } } }
}
function Get-ItemProperty([string]$LiteralPath) {
    @{ zip = [pscustomobject]@{ DisplayName = '7-Zip 24.08 (x64)'; DisplayVersion = '24.08'; Publisher = 'Igor Pavlov' }
        edge = [pscustomobject]@{ DisplayName = 'Microsoft Edge'; DisplayVersion = '143.0.3650.66'; Publisher = 'Microsoft' }
        payroll = [pscustomobject]@{ DisplayName = 'Payroll'; DisplayVersion = '1.0' } }[$LiteralPath]
}
`
	t.Cleanup(func() { winps.Shell, winps.StandIns = "", "" })

	month := time.Now().UTC().AddDate(0, 0, -time.Now().Day()).Format("2006-Jan")
	asked := make(chan string, 20)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.RequestURI()
		switch {
		case r.URL.Path == "/updates":
			fmt.Fprintf(w, `{"value":[{"ID":"2016-Apr","CurrentReleaseDate":"x"},{"ID":%q,"CurrentReleaseDate":"2026-12-09T08:00:00Z"}]}`, month)
		case r.URL.Path == "/cvrf/"+month && r.Header.Get("Accept") == "application/json":
			fmt.Fprint(w, strings.Replace(msrcTestDocument, "MONTH", month, 1))
		case r.URL.Path == "/nvd" && r.URL.Query().Get("virtualMatchString") == "cpe:2.3:a:7-zip:7-zip" && r.URL.Query().Get("versionStart") == "24.08":
			fmt.Fprint(w, nvdTestPage)
		default:
			w.WriteHeader(404)
		}
	}))
	defer source.Close()
	dir := t.TempDir()
	// Only an agent that runs as a Windows service says so itself.
	agentprotocol.SetInfo(&agentprotocol.Install, agentprotocol.InstallWindows)
	t.Cleanup(func() { agentprotocol.SetInfo(&agentprotocol.Install, "") })
	f := newBackupFixture(t, func(c *agent.Config) {
		c.HostRoot, c.System, c.Socket = dir, "windows", filepath.Join(dir, "no-docker.sock")
	})
	f.app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{}}
	f.app.Vulns.Dir = filepath.Join(dir, "work")
	f.app.Vulns.MSRCURL, f.app.Vulns.NVDURL, f.app.Vulns.NVDWait = source.URL+"/", source.URL+"/nvd", 0
	if state, output := f.wait(f.call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": f.server, "host": true}, 202)); state != "succeeded" || !strings.Contains(output, "3 findings") {
		t.Fatal(state, output)
	}
	var page struct {
		Items []struct{ Advisory, Package, Installed, Fixed, Severity, Title, FixState string }
	}
	read := func() string {
		page.Items = nil
		json.Unmarshal(f.call("GET", "/api/vulnerabilities/findings?state=open", nil, 200), &page)
		out := ""
		for _, v := range page.Items {
			out += fmt.Sprintln(v.Advisory, v.Package, v.Installed, v.Fixed, v.Severity, v.Title, v.FixState)
		}
		return out
	}
	got := read()
	for _, want := range []string{"CVE-2026-90111 Windows 11 25H2 10.0.26200.4061 10.0.26200.7462 HIGH Windows Kernel Elevation of Privilege Vulnerability (fixed by KB5091234)",
		"CVE-2026-90444 Microsoft Edge 143.0.3650.66 143.0.3650.80", "CVE-2026-80001 7-Zip 24.08 (x64) 24.08 25.01 HIGH"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	if len(page.Items) != 3 {
		t.Errorf("%d findings:\n%s", len(page.Items), got)
	}
	if state, output := f.wait(f.call("POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": f.server}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	if got = read(); strings.Count(got, "likely") != 3 {
		t.Errorf("fixes:\n%s", got)
	}
	var plan struct {
		Items []struct{ Action, Detail string }
	}
	json.Unmarshal(f.call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Patch", "filter": map[string]any{"environment": f.server}}, 200), &plan)
	if len(plan.Items) != 1 || plan.Items[0].Action != "manual-update" || !strings.Contains(plan.Items[0].Detail, "from its page in Devices") {
		t.Errorf("plan %+v", plan)
	}
	// A second scan the same day asks nobody again.
	for len(asked) > 0 {
		<-asked
	}
	if state, output := f.wait(f.call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": f.server, "host": true}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	if len(asked) > 0 {
		t.Errorf("asked again: %s", <-asked)
	}
}
