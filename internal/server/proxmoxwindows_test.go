package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// guestStandIns is the new guest: each change is a line in DIR/log.
const guestStandIns = `
function Log($l) { Add-Content -LiteralPath 'DIR/log' -Value $l }
function Get-ItemProperty($LiteralPath) {
    if ($LiteralPath -eq 'HKLM:\SYSTEM\Setup') { $b = Test-Path 'DIR/fresh'; if ($b) { Remove-Item 'DIR/fresh' }; return [pscustomobject]@{ OOBEInProgress = [int]$b; SystemSetupInProgress = 0 } }
    [pscustomobject]@{ ImageState = 'IMAGE_STATE_COMPLETE' }
}
function Get-LocalUser { [pscustomobject]@{ Name = 'Guest'; SID = 'S-1-5-21-1-2-3-501' }; [pscustomobject]@{ Name = 'Administrateur'; SID = 'S-1-5-21-1-2-3-500' } }
function Set-LocalUser($SID, $Password) { if (Test-Path 'DIR/strict') { throw 'The password does not meet the policy' }; Log "password $SID $([Net.NetworkCredential]::new('', $Password).Password)" }
function Enable-LocalUser($SID) { Log "enable $SID" }
function Get-NetAdapter([switch]$Physical) { [pscustomobject]@{ Status = 'Disconnected'; ifIndex = 3 }; [pscustomobject]@{ Status = 'Up'; ifIndex = 7 } }
function Set-NetIPInterface($InterfaceIndex, $Dhcp) { Log "dhcp $InterfaceIndex $Dhcp" }
function Get-NetIPAddress($InterfaceIndex, $AddressFamily) { }
function Get-NetRoute($InterfaceIndex, $DestinationPrefix) { }
function Remove-NetIPAddress([Parameter(ValueFromPipeline)]$o, [switch]$Confirm) { }
function Remove-NetRoute([Parameter(ValueFromPipeline)]$o, [switch]$Confirm) { }
function New-NetIPAddress($InterfaceIndex, $IPAddress, $PrefixLength, $AddressFamily, $DefaultGateway) { Log "address $InterfaceIndex $IPAddress/$PrefixLength $AddressFamily $DefaultGateway" }
function Set-DnsClientServerAddress($InterfaceIndex, $ServerAddresses) { Log "dns $InterfaceIndex $ServerAddresses" }
function Set-DnsClient($InterfaceIndex, $ConnectionSpecificSuffix) { Log "suffix $ConnectionSpecificSuffix" }
function Get-Partition($DriveLetter) { [pscustomobject]@{ DiskNumber = 0; PartitionNumber = 3; Size = 30GB } }
function Get-PartitionSupportedSize { [pscustomobject]@{ SizeMax = 60GB } }
function Resize-Partition($DiskNumber, $PartitionNumber, $Size) { Log "resize $PartitionNumber $Size" }
function Rename-Computer($NewName, [switch]$Force) { Log "name $NewName" }
function Get-Service($Name) { if (Test-Path 'DIR/service') { [pscustomobject]@{ Name = $Name } } }
`

// TestProxmoxWindowsGuest makes a guest from a Windows template on a
// simulated Proxmox VE, whose guest agent runs the setup in PowerShell.
func TestProxmoxWindowsGuest(t *testing.T) {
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
	touch := func(name string) { os.WriteFile(filepath.Join(dir, name), nil, 0644) }
	os.MkdirAll(filepath.Join(dir, "System32"), 0755)
	os.WriteFile(filepath.Join(dir, "System32", "shutdown.exe"), []byte("#!/bin/sh\necho \"shutdown $*\" >> '"+dir+"/log'\n"), 0755)
	// The agent's installer is fetched with curl, in a PowerShell of its own.
	bin := t.TempDir()
	os.Symlink(shell, filepath.Join(bin, "powershell.exe"))
	os.WriteFile(filepath.Join(bin, "curl.exe"), []byte("#!/bin/sh\necho \"fetch $*\" >> '"+dir+"/log'\necho \"New-Item -Path '"+dir+"/service' | Out-Null; exit 0\"\n"), 0755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	agents := t.TempDir()
	t.Setenv("AGENT_DIR", agents)
	os.WriteFile(filepath.Join(agents, "SHA256SUMS"), []byte(strings.Repeat("a", 64)+"  wemanageit-agent-windows-amd64.exe\n"), 0644)

	f := newIncidentFixture(t)
	admin := f.admin
	f.app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { stopWorker(); <-workerDone })
	f.app.Proxmox.Poll = 20 * time.Millisecond

	var mu sync.Mutex
	var calls []string
	pings, commandLine := 0, ""
	answers := map[string]string{}
	data := func(w http.ResponseWriter, v string) { fmt.Fprintf(w, `{"data":%s}`, v) }
	const config = `{"name":"win2025","ostype":"win11","boot":"order=sata0;ide2","sata0":"local-lvm:vm-121-disk-1,size=32G","ide2":"none,media=cdrom","net0":"e1000e=AA:BB:CC:00:11:22,bridge=vmbr0"}`
	pve, _ := fakeProxmox(t, "wemanageit@pve!ops=pve-secret", func(w http.ResponseWriter, r *http.Request) bool {
		p := strings.TrimPrefix(r.URL.Path, "/api2/json")
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" {
			r.ParseForm()
			if !strings.Contains(p, "/agent/") {
				calls = append(calls, r.Method+" "+p+" "+r.PostForm.Encode())
			}
		}
		switch {
		case p == "/cluster/resources":
			data(w, `[{"type":"node","node":"pve1","status":"online","maxcpu":16,"maxmem":68719476736},
 {"type":"qemu","vmid":9100,"name":"win2025","node":"pve1","status":"stopped","template":1,"maxdisk":34359738368},
 {"type":"storage","storage":"local-lvm","node":"pve1","plugintype":"lvmthin","content":"images,rootdir","status":"available","disk":1,"maxdisk":429496729600}]`)
		case p == "/cluster/nextid":
			data(w, `"121"`)
		case r.Method == "GET" && (p == "/nodes/pve1/qemu/9100/config" || p == "/nodes/pve1/qemu/121/config"):
			data(w, config)
		case strings.HasSuffix(p, "/clone") || strings.HasSuffix(p, "/status/start"):
			data(w, `"UPID:pve1:task:"`)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/status"):
			data(w, `{"status":"stopped","exitstatus":"OK"}`)
		case strings.Contains(p, "/tasks/") && strings.HasSuffix(p, "/log"):
			data(w, `[]`)
		case strings.HasSuffix(p, "/config") || strings.HasSuffix(p, "/resize"):
			data(w, `null`)
		case strings.HasSuffix(p, "/agent/ping"):
			// Windows starts, and its guest agent after it.
			if pings++; pings < 3 {
				http.Error(w, `{"data":null,"message":"QEMU guest agent is not running"}`, 500)
				return true
			}
			data(w, `{"result":{}}`)
		case strings.HasSuffix(p, "/agent/exec"):
			args := r.PostForm["command"]
			commandLine = strings.Join(args, " ")
			own, script, _ := strings.Cut(r.PostForm.Get("input-data"), "|")
			code, err := base64.StdEncoding.DecodeString(script)
			if err != nil || len(args) < 2 || args[0] != "powershell.exe" {
				t.Errorf("exec %q", args)
			}
			cmd := exec.Command(shell, args[1:]...)
			cmd.Env = append(os.Environ(), "SystemRoot="+dir, "COMPUTERNAME=WIN-TEMPLATE")
			cmd.Stdin = strings.NewReader(own + "|" + base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(guestStandIns, "DIR", dir)+string(code))))
			out, err := cmd.Output()
			if err != nil {
				t.Errorf("setup: %v", err)
			}
			pid := fmt.Sprint(len(answers) + 1)
			b, _ := json.Marshal(map[string]any{"exited": 1, "exitcode": 0, "out-data": string(out)})
			answers[pid] = string(b)
			data(w, `{"pid":`+pid+`}`)
		case strings.HasSuffix(p, "/agent/exec-status"):
			data(w, answers[r.URL.Query().Get("pid")])
		default:
			return false
		}
		return true
	})
	sum := sha256.Sum256(pve.Certificate().Raw)
	cluster := idFrom(f.call(admin, "POST", "/api/proxmox", map[string]any{"name": "lab", "url": pve.URL, "tokenId": "wemanageit@pve!ops", "tokenSecret": "pve-secret",
		"fingerprint": hex.EncodeToString(sum[:])}, 200))
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/discover", nil, 200)
	network := idFrom(f.call(admin, "POST", "/api/proxmox-provisioning/networks", map[string]any{"name": "lan", "cidr": "10.0.0.0/24", "gateway": "10.0.0.1", "dns": []string{"10.0.0.2", "10.0.0.3"},
		"searchDomain": "lan.example.com", "bridge": "vmbr1"}, 200))

	with := func(more map[string]any) map[string]any {
		body := map[string]any{"kind": "qemu", "template": 9100, "node": "pve1", "storage": "local-lvm", "cores": 4, "memoryMiB": 8192, "diskGiB": 64, "bridge": "vmbr1",
			"name": "win-files", "ipMode": "static", "network": network, "address": "10.0.0.50", "start": true, "consoleLogin": true, "installAgent": true}
		for k, v := range more {
			body[k] = v
		}
		return body
	}
	path := "/api/proxmox/" + cluster + "/provision"
	for what, more := range map[string]map[string]any{
		"up to 15 characters": {"name": "a-name-of-16-char"},
		"SSH keys":            {"sshKeys": []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGJ1aWxkLW9ubHkta2V5LWZvci10ZXN0cy0wMDAwMDAw a@b"}},
		"let it start":        {"start": false},
	} {
		if body := string(f.call(admin, "POST", path+"/plan", with(more), 400)); !strings.Contains(body, what) {
			t.Errorf("%s: %s", what, body)
		}
	}
	var plan struct{ Actions, Warnings, Summary []string }
	f.decode(f.call(admin, "POST", path+"/plan", with(nil), 200), &plan)
	if said := strings.Join(append(plan.Actions, plan.Summary...), "\n"); !strings.Contains(said, "through the QEMU guest agent, and restart it") || !strings.Contains(said, "WeManageIt agent: yes") {
		t.Fatalf("plan %+v", plan)
	}

	create := func() (string, string) {
		t.Helper()
		var job struct{ ID string }
		f.decode(f.call(admin, "POST", path, with(map[string]any{"confirm": "win-files"}), 202), &job)
		state := waitJob(t, f.call, admin, job.ID).State
		return state, string(f.call(admin, "GET", "/api/jobs/"+job.ID, nil, 200))
	}
	// An agent without an address to connect to leaves no guest behind.
	if state, out := create(); state != "failed" || !strings.Contains(out, "public HTTPS address") || len(calls) != 0 {
		t.Fatalf("no public address: %s %v %s", state, calls, out)
	}
	if _, err := f.app.Proxmox.DB.Exec(f.ctx, `UPDATE auth_settings SET public_url='https://core.example.com'`); err != nil {
		t.Fatal(err)
	}
	f.app.Proxmox.DB.Exec(f.ctx, `DELETE FROM proxmox_addresses`)
	touch("fresh")
	state, out := create()
	log, _ := os.ReadFile(filepath.Join(dir, "log"))
	if state != "succeeded" {
		t.Fatalf("%s\n%s\n%s", state, out, log)
	}
	var secret struct{ Account, Password string }
	f.decode(f.call(admin, "POST", "/api/proxmox/"+cluster+"/guests/121/break-glass", map[string]any{"reason": "The network is down"}, 200), &secret)
	if secret.Account != "Administrator" || len(secret.Password) != 24 {
		t.Fatalf("console login of %q, %d characters", secret.Account, len(secret.Password))
	}
	for _, want := range []string{"password S-1-5-21-1-2-3-500 " + secret.Password, "enable S-1-5-21-1-2-3-500", "dhcp 7 Disabled", "address 7 10.0.0.50/24 IPv4 10.0.0.1", "dns 7 10.0.0.2 10.0.0.3",
		"suffix lan.example.com", "resize 3 64424509440", "name win-files", "fetch -fsSL https://core.example.com/agent/v1/install.ps1", "shutdown /r /t 20"} {
		if strings.Count(string(log), want) != 1 {
			t.Errorf("not once %q in:\n%s", want, log)
		}
	}
	if len(answers) != 2 {
		t.Errorf("Windows was asked %d times, want once busy and once ready", len(answers))
	}
	if strings.Contains(commandLine, secret.Password) || strings.Contains(out, secret.Password) || strings.Contains(commandLine, "10.0.0.50") {
		t.Errorf("the password shows: %s", commandLine)
	}
	joined, _ := url.QueryUnescape(strings.Join(calls, "\n"))
	for _, want := range []string{"net0=e1000e,bridge=vmbr1", "disk=sata0", "size=64G", "/status/start"} {
		if !strings.Contains(joined, want) {
			t.Errorf("Proxmox was not asked %q:\n%s", want, joined)
		}
	}
	for _, not := range []string{"ipconfig0", "serial0", "cipassword", "cicustom", "nameserver", secret.Password} {
		if strings.Contains(joined, not) {
			t.Errorf("Proxmox was asked %q for a Windows", not)
		}
	}

	// What Windows refuses is said, and a password it does not have is not kept.
	touch("strict")
	f.app.Proxmox.DB.Exec(f.ctx, `DELETE FROM proxmox_addresses`)
	state, _ = create()
	if state != "failed" {
		t.Fatalf("a refused password: %s", state)
	}
	f.call(admin, "POST", "/api/proxmox/"+cluster+"/guests/121/break-glass", map[string]any{"reason": "The network is down"}, 404)
}
