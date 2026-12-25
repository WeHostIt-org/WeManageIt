package agents

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/releasekey"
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

	// The signed manifest of Core's release, next to the binaries. Without
	// one (a development build), both answer 404 and say why.
	get("/agent/v1/download/manifest.json", 404)
	get("/agent/v1/download/manifest.sig", 404)
	m.ReleaseManifest = func(context.Context) ([]byte, string, error) {
		return nil, "", errors.New("This Core is a development build (dev), so it has no signed release")
	}
	if body := get("/agent/v1/download/manifest.sig", 404); !bytes.Contains(body, []byte("development build")) {
		t.Fatalf("unsigned: %s", body)
	}
	manifest := `{"version":"1.22.0","binaries":{"linux-amd64":"sha256:` + strings.Repeat("a", 64) + `"}}`
	m.ReleaseManifest = func(context.Context) ([]byte, string, error) { return []byte(manifest), "TUVVQ0lR", nil }
	if body := get("/agent/v1/download/manifest.json", 200); string(body) != manifest {
		t.Fatalf("manifest.json: %q", body)
	}
	if body := get("/agent/v1/download/manifest.sig", 200); string(body) != "TUVVQ0lR\n" {
		t.Fatalf("manifest.sig: %q", body)
	}
	// Other names are still only the platforms and SHA256SUMS.
	get("/agent/v1/download/manifest.txt", 404)
}

// The installer carries the built-in release key, so the script Core
// serves is the one in the repository; a fork's WMI_RELEASE_PUBLIC_KEY
// replaces it, and anything that is not a key leaves the script alone.
func TestInstallScriptReleaseKey(t *testing.T) {
	t.Setenv(releasekey.Env, "")
	builtIn := strings.TrimSpace(strings.ReplaceAll(string(releasekey.BuiltIn()), "\r\n", "\n"))
	script := strings.ReplaceAll(string(installScript), "\r\n", "\n")
	if !strings.Contains(script, "\nrelease_key='"+builtIn+"'\n") {
		t.Fatal("install.sh does not carry internal/releasekey/release-signing.pub")
	}
	if got := scriptWithKey(installScript, ""); !bytes.Equal(got, installScript) {
		t.Fatal("the script changed without an override")
	}
	if got := scriptWithKey(installScript, "not a key"); !bytes.Equal(got, installScript) {
		t.Fatal("the script changed with an invalid override")
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	fork := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	got := string(scriptWithKey(installScript, fork+"\n"))
	if !strings.Contains(got, "\nrelease_key='"+fork+"'\n") || strings.Contains(got, builtIn) {
		t.Fatal("the fork's key did not replace the built-in one")
	}
	if len(got) != len(installScript)-len(builtIn)+len(fork) {
		t.Fatal("more than the key changed")
	}
	// Served with the override.
	t.Setenv(releasekey.Env, fork)
	w := httptest.NewRecorder()
	(&Module{}).serveInstallScript(w, httptest.NewRequest("GET", "/agent/v1/install.sh", nil))
	if !strings.Contains(w.Body.String(), "\nrelease_key='"+fork+"'\n") {
		t.Fatal("the served script lacks the fork's key")
	}
}

func TestInstallCommandEnrollsOnce(t *testing.T) {
	_, mux := fixture(t)
	in := map[string]any{"name": "web 01's", "tags": []string{"edge"}, "core": "https://manage.example.org/", "method": "systemd", "backups": true, "hostManagement": true}
	request(t, mux, "POST", "/api/agents/install", in, "operator", 403)
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "http://manage.example.org", "method": "systemd"}, "admin", 400)
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "docker", "terminal": true}, "admin", 400)
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "docker", "hostScripts": true}, "admin", 400)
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
	if listed := request(t, mux, "GET", "/api/agent-keys", nil, "admin", 200); !bytes.Contains(listed, []byte("Install Command: web 01's")) {
		t.Fatalf("install key not listed: %s", listed)
	}
	// A build that names no registry needs WMI_AGENT_IMAGE.
	t.Setenv("WMI_AGENT_IMAGE", "")
	request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "docker"}, "admin", 409)
	t.Setenv("WMI_AGENT_IMAGE", "registry.example.com/wemanageit/agent:1.2.3")
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", map[string]any{"core": "https://manage.example.org", "method": "docker"}, "admin", 201), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Command, "--method docker --image 'registry.example.com/wemanageit/agent:1.2.3'") {
		t.Fatalf("docker command %q", out.Command)
	}
}

// TestInstallCommandDockerRestricted: new installs run with
// -docker-restricted, the script's default, unless dockerRestricted is
// false, which adds --no-docker-restricted (not for recovery).
func TestInstallCommandDockerRestricted(t *testing.T) {
	t.Setenv("WMI_AGENT_IMAGE", "registry.example.com/wemanageit/agent:1.2.3")
	_, mux := fixture(t)
	command := func(in map[string]any) string {
		t.Helper()
		var out struct{ Command string }
		if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", in, "admin", 201), &out); err != nil {
			t.Fatal(err)
		}
		return out.Command
	}
	for _, method := range []string{"systemd", "docker"} {
		for _, on := range []any{nil, true} {
			in := map[string]any{"core": "https://manage.example.org", "method": method, "builds": true}
			if on != nil {
				in["dockerRestricted"] = on
			}
			if c := command(in); strings.Contains(c, "docker-restricted") || !strings.HasSuffix(c, " --builds") {
				t.Fatalf("%s, dockerRestricted %v: %q", method, on, c)
			}
		}
		c := command(map[string]any{"core": "https://manage.example.org", "method": method, "builds": true, "dockerRestricted": false})
		if !strings.HasSuffix(c, " --builds --no-docker-restricted") {
			t.Fatalf("%s, unrestricted: %q", method, c)
		}
	}
	if c := command(map[string]any{"core": "https://manage.example.org", "method": "recovery", "dockerRestricted": false}); strings.Contains(c, "docker-restricted") {
		t.Fatalf("recovery: %q", c)
	}
	// The script turns the restriction on when neither flag is given.
	for _, s := range []string{`--no-docker-restricted) docker_restricted=0`, `[ -n "$docker_restricted" ] || docker_restricted=1`} {
		if !bytes.Contains(installScript, []byte(s)) {
			t.Errorf("install.sh lacks %s", s)
		}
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

// TestInstallCommandTrustsPublicAddress: when the address the command uses
// answers with a publicly trusted certificate (a proxy in front of Core),
// the command verifies it with the system's authorities and passes
// --system-roots, so the agent accepts it after pinning Core's authority at
// enrolment. A failed check, or an administrator's choice of pinned, keeps
// the pinned download; a choice of both adds --system-roots to it.
func TestInstallCommandTrustsPublicAddress(t *testing.T) {
	m, mux := fixture(t)
	m.CoreCA = func(context.Context) string { return "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n" }
	trusted := true
	probed := 0
	old := probePublic
	probePublic = func(_ context.Context, host, address string) (string, error) {
		probed++
		if host != "manage.example.org" || address != "manage.example.org:443" {
			t.Errorf("probed %s at %s", host, address)
		}
		if !trusted {
			return "", errors.New("x509: certificate signed by unknown authority")
		}
		return "GlobalSign Root CA", nil
	}
	t.Cleanup(func() { probePublic = old })
	install := func(core string) (string, bool) {
		var out struct {
			Command         string
			PinnedAuthority bool
		}
		if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", map[string]any{"core": core, "method": "systemd"}, "admin", 201), &out); err != nil {
			t.Fatal(err)
		}
		return out.Command, out.PinnedAuthority
	}
	cmd, pinned := install("https://manage.example.org")
	if pinned || !strings.Contains(cmd, `curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo --preserve-env=WMI_ONBOARDING_KEY sh -s -- --core 'https://manage.example.org' --method systemd --system-roots`) || strings.Contains(cmd, "--cacert") {
		t.Fatalf("public command %q", cmd)
	}
	// The check is cached for the hour.
	install("https://manage.example.org")
	if probed != 1 {
		t.Fatalf("probed %d times", probed)
	}
	// An administrator who chose pinned gets the pinned command.
	if _, err := m.DB.Exec(context.Background(), `INSERT INTO agent_trust(mode,updated_by,updated_at) VALUES('pinned','admin',now())`); err != nil {
		t.Fatal(err)
	}
	if cmd, pinned = install("https://manage.example.org"); !pinned || strings.Contains(cmd, "--system-roots") {
		t.Fatalf("pinned-mode command %q", cmd)
	}
	// With no choice, an address public authorities refuse keeps the pin.
	if _, err := m.DB.Exec(context.Background(), `DELETE FROM agent_trust`); err != nil {
		t.Fatal(err)
	}
	trusted = false
	m.probe.results = nil
	if cmd, pinned = install("https://manage.example.org"); !pinned || strings.Contains(cmd, "--system-roots") {
		t.Fatalf("private command %q", cmd)
	}
	// Chosen both before Core's certificate changes: the download stays
	// pinned and the agent trusts the system's authorities too.
	if _, err := m.DB.Exec(context.Background(), `INSERT INTO agent_trust(mode,updated_by,updated_at) VALUES('both','admin',now())`); err != nil {
		t.Fatal(err)
	}
	if cmd, pinned = install("https://manage.example.org"); !pinned || !strings.Contains(cmd, "--cacert") || !strings.HasSuffix(cmd, "--method systemd --system-roots") {
		t.Fatalf("both command %q", cmd)
	}
}
