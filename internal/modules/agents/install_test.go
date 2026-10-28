package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// The key is in the environment, never on a command line.
	want := ` export WMI_ONBOARDING_KEY='`
	if !strings.HasPrefix(out.Command, want) || strings.Contains(out.Command, "--key") ||
		!strings.Contains(out.Command, `'; curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo --preserve-env=WMI_ONBOARDING_KEY sh -s -- --core 'https://manage.example.org' --method systemd`) ||
		!strings.HasSuffix(out.Command, `--method systemd --name 'web 01'\''s' --backups --host-management`) {
		t.Fatalf("command %q", out.Command)
	}
	token := regexp.MustCompile(`WMI_ONBOARDING_KEY='([^']+)'`).FindStringSubmatch(out.Command)[1]
	// It enrols only the server it was made for.
	csr, _ := newCSR(t)
	request(t, mux, "POST", "/agent/v1/enroll", agentprotocol.Enrollment{Key: token, Name: "web-01", CSR: csr}, "", 403)
	identity, _ := enroll(t, mux, token, "web 01's")
	if identity.ID == "" || identity.TaskKey == "" {
		t.Fatalf("identity %+v", identity)
	}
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

// TestInstallCommandPinsCoreAuthority: with a Core certificate public roots
// do not trust, the command fetches Core's authority, accepts it only with
// its digest, and verifies the script, the download and the agent with it.
func TestInstallCommandPinsCoreAuthority(t *testing.T) {
	m, mux := fixture(t)
	request(t, mux, "GET", "/agent/v1/ca.pem", nil, "", 404)
	ca := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	m.CoreCA = func(context.Context) string { return ca }
	if got := request(t, mux, "GET", "/agent/v1/ca.pem", nil, "", 200); string(got) != ca {
		t.Fatalf("ca.pem %q", got)
	}
	var out struct {
		Command         string
		PinnedAuthority bool
	}
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "systemd"}, "admin", 201), &out); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(ca))
	hash := hex.EncodeToString(sum[:])
	want := `'; ca=$(mktemp) && curl -fsSLk -o "$ca" 'https://manage.example.org/agent/v1/ca.pem' && echo "` + hash + `  $ca" | sha256sum -c --quiet && ` +
		`curl -fsSL --cacert "$ca" 'https://manage.example.org/agent/v1/install.sh' | sudo --preserve-env=WMI_ONBOARDING_KEY sh -s -- --ca-file "$ca" --ca-sha256 ` + hash + ` --core 'https://manage.example.org' --method systemd`
	if !out.PinnedAuthority || !strings.HasPrefix(out.Command, ` export WMI_ONBOARDING_KEY='`) || !strings.Contains(out.Command, want) {
		t.Fatalf("command %q", out.Command)
	}
	// The recovery script pins the same authority, and its kernel and
	// initrd must come over HTTPS.
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "recovery", "kernel": "http://live.example.org/live/vmlinuz"}, "admin", 400)
	var rec struct{ IPXE string }
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "recovery", "kernel": "https://live.example.org/live/vmlinuz", "initrd": "https://live.example.org/live/initrd.img"}, "admin", 201), &rec); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.IPXE, " wmi.ca="+hash+" ") || !strings.Contains(rec.IPXE, "fetch=https://live.example.org/live/filesystem.squashfs") {
		t.Fatalf("ipxe %q", rec.IPXE)
	}
	for _, s := range []string{`wmi.ca=*) ca=`, `sha256sum -c --quiet`, `--cacert "$pem"`, `WMI_ONBOARDING_KEY="$key" sh "$script"`, `tee /dev/console`} {
		if !strings.Contains(recoveryHook, s) {
			t.Errorf("recovery hook lacks %s", s)
		}
	}
	if strings.Contains(recoveryHook, "--key") {
		t.Error("recovery hook passes the key on a command line")
	}
	// The script verifies the digest itself, and passes the authority on.
	for _, s := range []string{`--ca-sha256) ca_sha256=`, `[ "$got" = "$ca_sha256" ] || fail`, `--cacert "$3"`, `fetch "$1" "$2" "$ca_file"`, `-ca /etc/wemanageit/core-ca.pem`, `-ca=/etc/wemanageit/core-ca.pem`} {
		if !bytes.Contains(installScript, []byte(s)) {
			t.Errorf("install.sh lacks %s", s)
		}
	}
}
