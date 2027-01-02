package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/winps"
)

// onWindows makes the agent's scripts run in pwsh against the stand-ins of
// testdata.
func onWindows(t *testing.T, files ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the scripts would change this computer")
	}
	p := os.Getenv("WMI_PWSH")
	if p == "" {
		var err error
		if p, err = exec.LookPath("pwsh"); err != nil {
			t.Skip("pwsh is not installed")
		}
	}
	winps.Shell = p
	for _, f := range files {
		raw, err := os.ReadFile("testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		winps.StandIns += string(raw) + "\n"
	}
	t.Cleanup(func() { winps.Shell, winps.StandIns = "", "" })
}

func TestWindowsInventory(t *testing.T) {
	onWindows(t, "windows.ps1")
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`, Profile: agentprotocol.ProfileWorkstation, Shares: []string{"packages"}}}
	inv := c.deviceInventory(context.Background(), time.Date(2027, 1, 2, 8, 0, 0, 0, time.UTC))
	raw, _ := json.MarshalIndent(inv, "", " ")
	w := inv.Windows
	if len(inv.Errors) != 0 || w == nil {
		t.Fatalf("%s", raw)
	}
	if inv.System.Name != "Microsoft Windows 11 Pro" || inv.System.Kernel != "10.0.26200.4061" || inv.System.UptimeSeconds != 86400 || !inv.System.RestartNeeded ||
		inv.Hardware.Form != "laptop" || inv.Hardware.Serial != "7XK2P4" || inv.Hardware.Battery.HealthPercent != 90 || len(inv.Hardware.Disks) != 1 ||
		inv.Security.DiskEncryption != "on" || inv.Security.SecureBoot != "on" || w.Release != "25H2" || w.Domain != "" || !w.TPM.Ready || w.TPM.Version != "2.0" ||
		!w.Defender.RealTime || w.Defender.DefinitionsAt != "2027-01-01T05:00:00Z" || w.Firewall["public"].Enabled || !w.Firewall["private"].Enabled ||
		!w.BitLocker[0].RecoveryKey || *w.RemoteDesktop || *w.SMB1 {
		t.Errorf("%s", raw)
	}
	if len(inv.Packages) != 1 || inv.Packages[0].Name != "Zeitplan für Büro" || len(inv.Services) != 0 || w.Administrators != nil || !strings.Contains(strings.Join(inv.Withheld, " "), "sessions") {
		t.Errorf("a workstation reports what it shares, no more: %s", raw)
	}
}

func TestWindowsHost(t *testing.T) {
	onWindows(t, "windows.ps1")
	windowsCache.at = time.Time{}
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`}}
	id, err := c.windowsHost(context.Background(), "identity")
	raw, _ := json.Marshal(id)
	if err != nil || !strings.Contains(string(raw), `"smbiosUuid":"4c4c4544-0058-4b10-8032-b7c04f503432"`) || !strings.Contains(string(raw), `"macs":["aa:bb:cc:00:11:22"]`) {
		t.Fatalf("%v %s", err, raw)
	}
	for _, action := range []string{"list", "read", "write", "delete"} {
		if _, err := c.windowsHost(context.Background(), action); err == nil {
			t.Fatalf("%s is open on Windows", action)
		}
	}
}

func TestWindowsUpdate(t *testing.T) {
	onWindows(t, "windows.ps1", "windowsupdate.ps1")
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`, OSUpdates: true}}
	check := c.osCheck(context.Background())
	if check.Error != "" || check.Family != "windows" || len(check.Updates) != 2 || check.Security != 1 || len(check.LeftOut) != 1 || !check.RebootRequired {
		t.Fatalf("%+v", check)
	}
	u := check.Updates[0]
	if u.Name != "KB5091234" || u.Available != "aaaaaaaa-0000-4000-8000-000000000001.201" || u.Severity != "Critical" || len(u.CVEs) != 1 || u.Restart != "maybe" {
		t.Fatalf("%+v", u)
	}
	install := func(names ...string) (string, error) {
		body, _ := json.Marshal(agentprotocol.OSUpdate{Family: "windows", Packages: names})
		var out strings.Builder
		err := c.osUpdate(context.Background(), agentprotocol.Task{Body: body}, &out)
		return out.String(), err
	}
	if out, err := install(u.Name + "~" + u.Available); err != nil || !strings.Contains(out, "Installing 1 of 1: 2026-12 Cumulative Update") || !strings.Contains(out, "needs a restart") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := install("KB890830"); err == nil || err.Error() != "KB890830: its installer failed (0x80070643)" {
		t.Fatalf("%v", err)
	}
	if _, err := install("KB5091234~" + strings.Replace(u.Available, ".201", ".202", 1)); err == nil || !strings.Contains(err.Error(), "no longer offered as it was reviewed") {
		t.Fatalf("another revision than the reviewed one was installed: %v", err)
	}
	data, err := c.windowsUpdates(context.Background(), agentprotocol.DeviceRequest{Command: agentprotocol.DeviceUpdatesRead})
	got, _ := data.(agentprotocol.WindowsUpdates)
	if err != nil || len(got.History) != 1 || got.History[0].State != "failed" || got.History[0].Why != "0x80240017" || got.Policy.Decides != "windows" || len(got.Policy.Managers) != 0 {
		t.Fatalf("%v %+v", err, data)
	}
}

func TestWindowsUpdatePolicyKeepsOffOthers(t *testing.T) {
	onWindows(t)
	winps.StandIns = `function Get-Service { 'CcmExec' }
function Get-Item { throw 'none' }
function New-ItemProperty { throw 'changed' }`
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`, OSUpdates: true}}
	_, err := c.windowsUpdates(context.Background(), agentprotocol.DeviceRequest{Command: agentprotocol.DeviceUpdatesWrite, Arguments: json.RawMessage(`{"decides":"core"}`)})
	if err == nil || !strings.Contains(err.Error(), "Configuration Manager already decides") {
		t.Fatalf("%v", err)
	}
}

// TestWindowsFacts reads the facts of a baseline, with stand-ins for the
// programs that export the password and audit policies.
func TestWindowsFacts(t *testing.T) {
	onWindows(t, "windows.ps1", "windowsfacts.ps1")
	root := t.TempDir()
	// The paths of the script have backslashes, which are plain characters here.
	t.Setenv("SystemRoot", root)
	policy := "[System Access]\nMinimumPasswordLength = 14\nPasswordComplexity = 1\nClearTextPassword = 0\nLockoutBadCount = 5\nEnableGuestAccount = 0\nNewGuestName = \"Gast\"\n"
	audit := "Machine Name,Policy Target,Subcategory,Subcategory GUID,Inclusion Setting,Exclusion Setting,Setting Value\nA,System,Anmelden,{0CCE9215-69AE-11D9-BED3-505054503030},Erfolg und Fehler,,3\nA,System,Abmelden,{0CCE9216-69AE-11D9-BED3-505054503030},Erfolg,,1\n"
	for name, script := range map[string]string{
		"secedit.exe":  "#!/bin/sh\ncat > \"$3\" <<'X'\n" + policy + "X\n",
		"auditpol.exe": "#!/bin/sh\ncat > \"${2#/file:}\" <<'X'\n" + audit + "X\n",
	} {
		if err := os.MkdirAll(root+"/System32", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+"/System32/"+name, []byte(script), 0o755); err != nil { // #nosec G306 -- a program of the test
			t.Fatal(err)
		}
	}
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`}}
	body, _ := json.Marshal(agentprotocol.FactsRequest{Families: []string{"os", "packages", "users", "groups", "units", "firewall", "time", "windows", "sshd"}})
	res := c.facts(context.Background(), agentprotocol.Task{Kind: "facts", Body: body})
	raw, _ := json.Marshal(res.Facts)
	if len(res.Errors) != 1 || res.Errors["sshd"] == "" {
		t.Fatalf("%v", res.Errors)
	}
	for _, want := range []string{
		`"kernel":"10.0.26100.4061"`, `"server":true`, `"Zeitplan für Büro":"2.1"`, `"Administrators":["FRONT\\Administrator"]`, `"active":["CDPUserSvc","Spooler"]`,
		`"off":["Public"]`, `"ntp":true`, `"passwordLength":14`, `"lockoutThreshold":5`, `"guestEnabled":0`, `"audit":{"logon":3}`, `"definitionsAgeDays":1`,
		`"oldTls":["TLS 1.0","TLS 1.1"]`, `"passwordState":"locked"`, `"lsaProtection":2`, `"smbServerSigning":true`, `"remoteDesktopNla":true`, `"autorun":255`, `"uid":500`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("no %s in %s", want, raw)
		}
	}
}
