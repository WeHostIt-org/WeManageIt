package main

import (
	"bufio"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNativeServiceFiles keeps the native packages' files true to Core:
// the example settings name only variables Core reads, the systemd unit
// and the launchd job start Core with the shared settings file as an
// unprivileged user, and the Windows installer does the same with its
// own virtual account.
func TestNativeServiceFiles(t *testing.T) {
	root := filepath.Join("..", "..", "deploy", "native")
	known := map[string]bool{"WMI_ENV_FILE": true}
	getenv := regexp.MustCompile(`(?:os\.Getenv|get)\("([A-Z0-9_]+)"`)
	for _, dir := range []string{".", "../../internal/platform", "../../internal/server", "../../internal/modules/agents"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			for _, m := range getenv.FindAllSubmatch(b, -1) {
				known[string(m[1])] = true
			}
		}
	}
	example, err := os.Open(filepath.Join(root, "core.env.example"))
	if err != nil {
		t.Fatal(err)
	}
	defer example.Close()
	s := bufio.NewScanner(example)
	for s.Scan() {
		line := strings.TrimPrefix(s.Text(), "#")
		key, _, ok := strings.Cut(line, "=")
		if !ok || strings.Contains(key, " ") || key == "" {
			continue
		}
		if !known[key] {
			t.Errorf("core.env.example names %s, which Core does not read", key)
		}
	}

	unit, _ := os.ReadFile(filepath.Join(root, "linux", "wemanageit.service"))
	for _, want := range []string{"ExecStart=/opt/wemanageit/wemanageit --env-file /etc/wemanageit/core.env", "User=wemanageit", "NoNewPrivileges=yes", "ProtectSystem=strict",
		"StateDirectory=wemanageit", "Environment=DATA_DIR=/var/lib/wemanageit", "CapabilityBoundingSet=\n", "[Install]\nWantedBy=multi-user.target"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("the systemd unit lacks %q", want)
		}
	}

	var plist struct {
		Dict struct {
			Items []struct {
				XMLName xml.Name
				Value   string   `xml:",chardata"`
				Strings []string `xml:"string"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	raw, _ := os.ReadFile(filepath.Join(root, "macos", "org.wehostit.wemanageit.plist"))
	if err = xml.Unmarshal(raw, &plist); err != nil {
		t.Fatalf("plist: %v", err)
	}
	keys := map[string]string{}
	var args []string
	for i := 0; i+1 < len(plist.Dict.Items); i++ {
		if plist.Dict.Items[i].XMLName.Local == "key" {
			k := plist.Dict.Items[i].Value
			keys[k] = plist.Dict.Items[i+1].Value
			if k == "ProgramArguments" {
				args = plist.Dict.Items[i+1].Strings
			}
		}
	}
	if keys["Label"] != "org.wehostit.wemanageit" || keys["UserName"] != "_wemanageit" || strings.Join(args, " ") != "/usr/local/wemanageit/wemanageit --env-file /usr/local/etc/wemanageit/core.env" {
		t.Errorf("launchd job: %v %v", keys, args)
	}

	ps1, _ := os.ReadFile(filepath.Join(root, "windows", "install.ps1"))
	for _, want := range []string{`--env-file`, `NT SERVICE\$name`, `New-Service -Name $name`, "sc.exe failure", "icacls $DataRoot /inheritance:r"} {
		if !strings.Contains(string(ps1), want) {
			t.Errorf("the Windows installer lacks %q", want)
		}
	}
	if serviceName != "WeManageIt" || !strings.Contains(string(ps1), "$name = '"+serviceName+"'") {
		t.Error("the installer's service name differs from Core's")
	}
}
