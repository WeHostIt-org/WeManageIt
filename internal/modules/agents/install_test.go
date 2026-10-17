package agents

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"wemanageit/internal/agentprotocol"
)

// The installer writes the same unit as deploy/wemanageit-agent.service.
func TestInstallScriptMatchesServiceUnit(t *testing.T) {
	want, err := os.ReadFile("../../../deploy/wemanageit-agent.service")
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(string(installScript), "\r\n", "\n")
	start := strings.Index(script, "<<'UNIT'\n")
	end := strings.Index(script, "\nUNIT\n")
	if start < 0 || end < start {
		t.Fatal("no unit in install.sh")
	}
	if got := script[start+len("<<'UNIT'\n") : end+1]; got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Fatalf("install.sh unit differs from deploy/wemanageit-agent.service:\n%s", got)
	}
}

func TestInstallScriptAndBinaries(t *testing.T) {
	dir := t.TempDir()
	m := &Module{AgentDir: dir}
	mux := http.NewServeMux()
	m.Register(mux, mux)
	get := func(path string, want int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Fatalf("%s: got %d want %d", path, w.Code, want)
		}
		return w.Body.Bytes()
	}
	if body := get("/agent/v1/install.sh", 200); !bytes.HasPrefix(body, []byte("#!/bin/sh")) {
		t.Fatal("install.sh not served")
	}
	get("/agent/v1/download/linux-amd64", 404)
	if err := os.WriteFile(filepath.Join(dir, "wemanageit-agent-linux-amd64"), []byte("agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	if body := get("/agent/v1/download/linux-amd64", 200); string(body) != "agent" {
		t.Fatalf("binary: %q", body)
	}
	get("/agent/v1/download/linux-mips", 404)
	get("/agent/v1/download/..%2Finstall.go", 404)
}

func TestInstallCommandEnrollsOnce(t *testing.T) {
	_, mux := fixture(t)
	in := map[string]any{"name": "web 01's", "tags": []string{"edge"}, "core": "https://manage.example.org/", "method": "systemd", "backups": true, "hostManagement": true}
	request(t, mux, "POST", "/api/agents/install", in, "operator", 403)
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "http://manage.example.org", "method": "systemd"}, "admin", 400)
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "docker", "terminal": true}, "admin", 400)
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "ssh"}, "admin", 400)
	var out struct{ Command, Core string }
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", in, "admin", 201), &out); err != nil {
		t.Fatal(err)
	}
	if out.Core != "https://manage.example.org" {
		t.Fatalf("core %q", out.Core)
	}
	want := `curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo sh -s -- --core 'https://manage.example.org' --key '`
	if !strings.HasPrefix(out.Command, want) || !strings.HasSuffix(out.Command, `--method systemd --name 'web 01'\''s' --backups --host-management`) {
		t.Fatalf("command %q", out.Command)
	}
	token := regexp.MustCompile(`--key '([^']+)'`).FindStringSubmatch(out.Command)[1]
	identity, _ := enroll(t, mux, token, "web-01")
	if identity.ID == "" {
		t.Fatal("no identity")
	}
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: token, Name: "web-02", CSR: csr}, "", 401)
	if listed := request(t, mux, "GET", "/api/agent-keys", nil, "admin", 200); !bytes.Contains(listed, []byte("Install command: web 01's")) {
		t.Fatalf("install key not listed: %s", listed)
	}
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "docker"}, "admin", 201), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Command, "--method docker --image 'registry.wehostit.org/wehostit_staff/wemanageit/agent:latest'") {
		t.Fatalf("docker command %q", out.Command)
	}
}
