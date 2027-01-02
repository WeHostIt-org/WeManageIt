package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestWindowsExtra: accounts, roles, program updates, IIS, Hyper-V, Active
// Directory and SQL Server, with stand-ins for what only a server has.
func TestWindowsExtra(t *testing.T) {
	onWindows(t, "windowsextra.ps1")
	folder := t.TempDir()
	log := filepath.Join(folder, "did")
	t.Setenv("WMI_TEST_DID", log)
	t.Setenv("WMI_TEST_FOLDER", folder)
	c := &Client{goos: "windows", config: Config{HostRoot: `C:\`, Terminal: true}}
	ask := func(c *Client, command string, in any) (agentprotocol.Live, string) {
		t.Helper()
		args, _ := json.Marshal(in)
		body, _ := json.Marshal(agentprotocol.DeviceRequest{Schema: 1, Command: command, Arguments: args})
		res := c.deviceTask(context.Background(), agentprotocol.Task{Kind: agentprotocol.DeviceTask, Body: body})
		var out agentprotocol.Live
		if res.Data != nil {
			if err := json.Unmarshal(res.Data, &out); err != nil {
				t.Fatal(err)
			}
		}
		return out, res.Message
	}
	read := func(what, text string, want ...string) {
		t.Helper()
		out, problem := ask(c, agentprotocol.DeviceLiveRead, agentprotocol.LiveQuery{What: what, Text: text})
		raw, _ := json.Marshal(out)
		for _, w := range want {
			if !strings.Contains(string(raw), w) {
				t.Errorf("%s: no %s in %s %s", what, w, raw, problem)
			}
		}
	}
	change := func(what, name, action, value, secret, want string) {
		t.Helper()
		_ = os.Remove(log)
		_, problem := ask(c, agentprotocol.DeviceLiveWrite, agentprotocol.LiveChange{What: what, Name: name, Action: action, Value: value, Secret: secret})
		if long(agentprotocol.LiveChange{What: what}) && problem == "" {
			for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if w := c.work.read(what); w.State != "running" {
					problem = w.State + " " + w.Text
					break
				} else if time.Now().After(end) {
					t.Fatal("the work does not end")
				}
			}
		}
		did, _ := os.ReadFile(log)
		if got := strings.TrimSpace(strings.ReplaceAll(string(did), "\n", "; ") + problem); !strings.Contains(got, want) {
			t.Errorf("%s %s %s: %q, want %q", what, action, name, got, want)
		}
	}
	t.Run("lists", func(t *testing.T) {
		read("users", "", `"name":"ada","fullName":"Ada L","description":"","enabled":true,"locked":true,"builtIn":false,"lastSignIn":"2027-01-01T08:00:00Z","passwordSet":"","groups":["Users"]`, `"name":"Administrators","description":"All rights","members":["Administrator"]`, `"members":["ada"]`)
		read("roles", "", `"has":["iis","hyperv","sql"]`, `"name":"Web-Server","title":"Web Server (IIS)","description":"Sites","kind":"role","installed":true,"pending":false`, `"kind":"service","installed":false,"pending":true`)
		read("programs", "", `"programs":[{"id":"7zip.7zip","name":"7-Zip 23.01 (x64)","version":"23.01","newer":"24.09","from":"winget","pinned":false},{"id":"Microsoft.VSCode"`, `1.90.0","newer":"1.96.2"`,
			`},{"id":"git","name":"git","version":"2.40.0","newer":"2.47.1","from":"chocolatey","pinned":false},{"id":"nodejs","name":"nodejs","version":"20.1.0","newer":"22.0.0","from":"chocolatey","pinned":true}]`, `"managers":["winget","chocolatey"]`)
		read("iis", "", `"bindings":[{"address":"https://shop.example.com","certificate":"shop.example.com","until":"2027-03-30T00:00:00Z"},{"address":"http://[::1]:8080"},{"address":"net.tcp 808:*"}]`, `"pools":[{"name":"Shop","running":true,"runtime":"No managed code","account":"CORP\\web"}]`)
		read("hyperv", "", `"name":"db-01","state":"running","cpu":12,"processors":4,"memoryBytes":4294967296`, `"checkpoints":2,"addresses":["10.0.0.9","fe80::1"],"switches":["LAN"],"replication":""`)
		read("sql", "", `"version":"16.0.4165.4","edition":"Standard Edition (64-bit)","running":true,"problem":"","history":true`, `{"name":"Shop","state":"ONLINE","recovery":"FULL","sizeBytes":8192,"lastBackup":"2027-01-01T00:00:00Z","lastLog":""}`, `"name":"OLD","version":"","edition":"","running":false`)
	})
	t.Run("changes", func(t *testing.T) {
		change("users", "bob", "create", "Bob B", "s3cret wörd", "create bob s3cret wörd Bob B; join Users bob")
		change("users", "bob", "create", "", "", "A password is needed")
		change("users", "Administrator", "disable", "", "", "last administrator")
		change("users", "ada", "disable", "", "", "disable S-1-5-21-1-2-3-1001")
		change("users", "Administrator", "delete", "", "", "cannot delete its own")
		change("users", "nobody", "enable", "", "", "no such account")
		change("users", `CORP\eve`, "join", "Administrators", "", `join Administrators CORP\eve`)
		change("users", "ada", "leave", "Nothing", "", "no such group")
		change("iis", "site:Shop [new]", "stop", "", "", "stop IIS:\\Sites\\Shop `[new`]")
		change("iis", "pool:Shop", "recycle", "", "", `recycle IIS:\AppPools\Shop`)
		change("iis", "site:Shop [new]", "recycle", "", "", "Only an application pool")
		change("iis", "pool:Other", "start", "", "", "no such application pool")
		change("hyperv", "11111111-2222-3333-4444-555555555555", "shutdown", "", "", "shutdown db-01")
		change("hyperv", "11111111-2222-3333-4444-555555555555", "off", "", "", "off db-01")
		change("hyperv", "db-01", "off", "", "", "db-01")
	})
	t.Run("work", func(t *testing.T) {
		change("roles", "Web-Asp-Net45", "install", "", "", "install Web-Asp-Net45 True; done The computer must restart to finish")
		change("roles", "Web-Server", "remove", "", "", "failed Windows did not finish: Failed")
		change("roles", "Web-*", "install", "", "", "failed Windows has no such role")
		change("programs", "winget:7zip.7zip", "upgrade", "", "", "winget upgrade --id 7zip.7zip --exact --source winget --silent")
		change("programs", "chocolatey:--force", "upgrade", "", "", "failed This is not the ID")
		change("programs", "winget:Broken.App", "upgrade", "", "", "(-1978335189): Kein passendes Upgrade gefunden.")
		change("sql", "MSSQLSERVER/Shop", "backup", "", "", "BACKUP DATABASE [Shop] TO DISK = N'"+folder)
		if _, err := os.Stat(filepath.Join(folder, "WeManageIt-Shop.bak")); err != nil {
			t.Error(err)
		}
		change("sql", "MSSQLSERVER/it's [x]", "backup", "", "", "BACKUP DATABASE [it's [x]]] TO DISK = N'"+folder)
		if got, _ := filepath.Glob(filepath.Join(folder, "WeManageIt-it_s__x_-????????.bak")); len(got) != 1 {
			t.Errorf("%v", got)
		}
		change("sql", "MSSQLSERVER/master; DROP", "backup", "", "", "no such database")
		c.work.last = &agentprotocol.LiveWork{What: "roles", Name: "Web-Server", State: "running"}
		if _, problem := ask(c, agentprotocol.DeviceLiveWrite, agentprotocol.LiveChange{What: "roles", Name: "DNS", Action: "install"}); !strings.Contains(problem, "still works on another change: Web-Server") {
			t.Error(problem)
		}
		read("roles", "", `"work":{"what":"roles"`)
	})
	t.Run("domain", func(t *testing.T) {
		change("ad", "eve", "unlock", "", "", "not a domain controller")
		t.Setenv("WMI_TEST_DC", "1")
		read("ad", `e*(x)`, `"name":"corp.example.com","forest":"corp.example.com","level":"Windows Server 2016"`, `"jobs":["Schema","Domain naming","PDC","RID"]`, `"jobs":["Infrastructure"]`,
			`"partners":[{"name":"DC2","lastSuccess":"2027-01-01T08:00:00Z","failures":3}],"locked":1,"inactive":2`, `(anr=e\\2a\\28x\\29)`, `"path":"OU=Sales,DC=corp"`, `"groups":["All","Sales, EU"]`)
		change("ad", "eve", "password", "", "n3w", "password eve n3w True; change-at-logon eve True")
		change("ad", "krbtgt", "password", "", "n3w", "signs its tickets")
		change("ad", "Administrator", "disable", "", "", "built-in administrator")
		change("users", "ada", "enable", "", "", "no accounts of its own")
	})
	t.Run("refusals", func(t *testing.T) {
		desk := &Client{goos: "windows", config: Config{HostRoot: `C:\`, Profile: agentprotocol.ProfileWorkstation, Shares: []string{"packages"}, OSUpdates: true}}
		for what, want := range map[string]string{"iis": "does not have this", "users": "does not share who", "services": "does not share its services", "programs": ""} {
			if _, problem := ask(desk, agentprotocol.DeviceLiveRead, agentprotocol.LiveQuery{What: what}); (problem == "") != (want == "") || !strings.Contains(problem, want) {
				t.Errorf("%s: %q", what, problem)
			}
		}
		if no := desk.liveRefuses("programs", true); no != nil {
			t.Error(no.message)
		}
		if no := desk.liveRefuses("users", true); no == nil {
			t.Error("a workstation without Host Scripts changes its accounts")
		}
	})
}
