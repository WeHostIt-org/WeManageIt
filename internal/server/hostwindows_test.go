package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/winps"
)

// windowsStandIns change the agent's stand-ins (internal/agent/testdata) to a
// computer whose updates and last start are files of a folder.
const windowsStandIns = `
$dir = 'DIR'
function Has($f) { [IO.File]::Exists("$dir/$f") }
function Test-Path([string]$LiteralPath) { $LiteralPath -like '*RebootRequired' -and (Has 'restart') }
function Get-Service { }
function Get-Item { throw 'none' }
${function:Laptop-Instance} = ${function:Get-CimInstance}
function Get-CimInstance($ClassName, $Namespace, $Filter) {
    $o = Laptop-Instance $ClassName $Namespace $Filter
    if ($ClassName -eq 'Win32_OperatingSystem') { $o.LastBootUpTime = [datetime][IO.File]::ReadAllText("$dir/boot") }
    $o
}
function Method($o, $name, $do) { $o | Add-Member -MemberType ScriptMethod -Name $name -Value $do }
function New-Object($TypeName, $ComObject) {
    if (-not $ComObject) { return Microsoft.PowerShell.Utility\New-Object $TypeName }
    if ($ComObject -eq 'Microsoft.Update.UpdateColl') { return , (Microsoft.PowerShell.Utility\New-Object Collections.ArrayList) }
    $o = [pscustomobject]@{ ClientApplicationID = ''; RebootRequired = (Has 'restart'); Updates = $null; IsBusy = $false; AllowSourcePrompts = $true; ForceQuiet = $false }
    foreach ($n in 'CreateUpdateSearcher', 'CreateUpdateDownloader', 'CreateUpdateInstaller') { Method $o $n { $this } }
    Method $o 'Search' {
        $list = @()
        if (-not (Has 'installed') -or (Has 'restart')) {
            $list = @([pscustomobject]@{ KBArticleIDs = @('5091234'); Identity = [pscustomobject]@{ UpdateID = 'AAAAAAAA-0000-4000-8000-000000000001'; RevisionNumber = 201 }; Title = '2026-12 Cumulative Update'
                    Categories = @([pscustomobject]@{ Name = 'Security Updates'; Type = 'UpdateClassification'; CategoryID = '0FA1201D-4330-4FA8-8AE9-B877473B6441' }); RebootRequired = (Has 'restart'); BrowseOnly = $false
                    MsrcSeverity = 'Critical'; MaxDownloadSize = 5; InstallationBehavior = [pscustomobject]@{ RebootBehavior = 1 }; CveIDs = @(); LastDeploymentChangeTime = [datetime]'2026-12-08'; EulaAccepted = $true; IsDownloaded = $true })
        }
        [pscustomobject]@{ ResultCode = 2; Updates = $list }
    }
    Method $o 'Install' {
        [IO.File]::WriteAllText("$dir/installed", ''); [IO.File]::WriteAllText("$dir/restart", '')
        $r = [pscustomobject]@{ ResultCode = 2; HResult = 0; RebootRequired = $true }
        Method $r 'GetUpdateResult' { $this }
        $r
    }
    $o
}
`

// TestWindowsUpdates takes a Windows server's update through the same plan,
// restart and verification as a Linux server's packages.
func TestWindowsUpdates(t *testing.T) {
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
	dir := t.TempDir()
	write := func(name, content string) { os.WriteFile(filepath.Join(dir, name), []byte(content), 0644) }
	has := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	write("boot", "2026-12-01T00:00:00Z")
	laptop, err := os.ReadFile("../agent/testdata/windows.ps1")
	if err != nil {
		t.Fatal(err)
	}
	winps.Shell = shell
	winps.StandIns = string(laptop) + strings.ReplaceAll(windowsStandIns, "DIR", dir)
	t.Cleanup(func() { winps.Shell, winps.StandIns = "", "" })
	// The restart script calls shutdown.exe by its path.
	t.Setenv("SystemRoot", dir)
	os.MkdirAll(filepath.Join(dir, "System32"), 0755)
	os.WriteFile(filepath.Join(dir, "System32", "shutdown.exe"), []byte("#!/bin/sh\ntouch '"+dir+"/rebooting'\n"), 0755)
	f := newBackupFixture(t, func(c *agent.Config) { c.HostRoot, c.OSUpdates, c.System = dir, true, "windows" })
	f.app.Hosts.RebootPoll = 200 * time.Millisecond
	go func() {
		for f.ctx.Err() == nil {
			if has("rebooting") {
				// Windows gives notice, so the agent's answer arrives first.
				time.Sleep(500 * time.Millisecond)
				f.stopAgent()
				write("boot", "2026-12-20T00:00:00Z")
				os.Remove(filepath.Join(dir, "restart"))
				os.Remove(filepath.Join(dir, "rebooting"))
				f.startAgent()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	base := "/api/environments/" + f.server + "/host/"
	f.call("PUT", base+"settings", map[string]any{"enabled": true}, 200)
	f.call("POST", base+"updates/check", nil, 200)
	var p struct {
		ID, Digest, Family string
		Packages           []struct{ Name, Available, Title string }
		Commands           []string
	}
	json.Unmarshal(f.call("POST", base+"update-plans", map[string]any{}, 200), &p)
	if p.Family != "windows" || len(p.Packages) != 1 || p.Packages[0].Name != "KB5091234" || strings.Join(p.Commands, "; ") != "Windows Update: install KB5091234; Restart Windows (when it asks for a restart)" {
		t.Fatalf("%+v", p)
	}
	state, output := f.wait(f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "now"}, 202))
	for _, want := range []string{"KB5091234: 2026-12 Cumulative Update", "Installing 1 of 1", "Installed, and waits for a restart.", "Back: running since 2026-12-20", "Verified: the packages are upgraded, the server restarted."} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("run %s lacks %q:\n%s", state, want, output)
		}
	}
}
