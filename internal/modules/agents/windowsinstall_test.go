package agents

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"wemanageit/internal/releasekey"
)

// windowsAgents gives m a folder with both Windows agents and their
// checksums, and returns the digest of each.
func windowsAgents(t *testing.T, m *Module) string {
	t.Helper()
	m.AgentDir = t.TempDir()
	sum := sha256.Sum256([]byte("agent"))
	digest, lines := hex.EncodeToString(sum[:]), ""
	for _, arch := range []string{"amd64", "arm64"} {
		file := "wemanageit-agent-windows-" + arch + ".exe"
		if err := os.WriteFile(filepath.Join(m.AgentDir, file), []byte("agent"), 0o755); err != nil {
			t.Fatal(err)
		}
		lines += digest + "  " + file + "\n"
	}
	if err := os.WriteFile(filepath.Join(m.AgentDir, "SHA256SUMS"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	return digest
}

func TestWindowsInstallerIsServed(t *testing.T) {
	t.Setenv(releasekey.Env, "")
	m := &Module{}
	digest := windowsAgents(t, m)
	mux := http.NewServeMux()
	m.Register(mux, mux)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	script := get("/agent/v1/install.ps1")
	builtIn := strings.TrimSpace(strings.ReplaceAll(string(releasekey.BuiltIn()), "\r\n", "\n"))
	if !strings.Contains(script, "$releaseKey = '"+builtIn+"'") {
		t.Fatal("install.ps1 does not carry internal/releasekey/release-signing.pub")
	}
	if !strings.Contains(script, "$checksums = @{ 'windows-amd64' = '"+digest+"'; 'windows-arm64' = '"+digest+"' }") {
		t.Fatal("the checksums are not in the script")
	}
	// PowerShell 5.1 reads other characters by the computer's language, and
	// the command joins the lines with a line feed.
	if strings.HasSuffix(script, "\n") || strings.Contains(script, "\r") || strings.ContainsFunc(script, func(r rune) bool { return r > 126 || r < 32 && r != '\n' }) {
		t.Fatal("install.ps1 must be plain ASCII with line feeds, and end without one")
	}
	if get("/agent/v1/download/windows-amd64") != "agent" || get("/agent/v1/download/windows-arm64") != "agent" {
		t.Fatal("the agents are not served")
	}
}

func TestWindowsInstallCommand(t *testing.T) {
	m, mux := fixture(t)
	in := map[string]any{"name": "win-app-01's", "core": "https://manage.example.org/", "method": "windows", "backups": true, "hostManagement": true, "firewallRules": true, "profile": "workstation", "shares": []string{}}
	request(t, mux, "POST", "/api/agents/install", in, "admin", 409)
	windowsAgents(t, m)
	var made struct{ Command string }
	if err := json.Unmarshal(request(t, mux, "POST", "/api/agents/install", in, "admin", 201), &made); err != nil {
		t.Fatal(err)
	}
	command := made.Command
	for _, want := range []string{"$env:WMI_ONBOARDING_KEY = '", "'https://manage.example.org/agent/v1/install.ps1'", "'--name' 'win-app-01''s'", "'--backups' '--host-management'", "'--firewall-rules'", "'--profile' 'workstation' '--share' 'none'"} {
		if !strings.Contains(command, want) {
			t.Errorf("the command lacks %s:\n%s", want, command)
		}
	}
	for field, value := range map[string]any{"builds": true, "machineBackups": true, "name": `a"b`, "fileConnector": true} {
		bad := map[string]any{"core": "https://manage.example.org", "method": "windows", field: value}
		request(t, mux, "POST", "/api/agents/install", bad, "admin", 400)
	}
	request(t, mux, "POST", "/api/agents/install/review", in, "admin", 200)
	if got := psQuote("a\u2019; calc"); got != "'a\u2019\u2019; calc'" {
		t.Errorf("a curly quote ends the string: %s", got)
	}
}

// pwsh runs a script, or skips the test where there is no PowerShell.
func pwsh(t *testing.T, script string) string {
	t.Helper()
	exe, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell is not installed here")
	}
	file := filepath.Join(t.TempDir(), "test.ps1")
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-NoProfile", "-NonInteractive", "-File", file)
	cmd.Env = append(os.Environ(), "TERM=dumb", "NO_COLOR=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// The script checks the release signature itself, in a form Windows
// PowerShell 5.1 has: true signatures pass whatever the size of their
// numbers, changed ones do not.
func TestWindowsSignatureCheck(t *testing.T) {
	text := string(windowsScript)
	start, end := strings.Index(text, "    # Reads one DER integer"), strings.Index(text, "    # Options for this script")
	if start < 0 || end < start {
		t.Fatal("the signature functions were not found")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	public := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	data := []byte(`{"version":"1.60.0"}`)
	sum := sha256.Sum256(data)
	var script bytes.Buffer
	script.WriteString("$file = '" + filepath.Join(t.TempDir(), "f.ps1") + "'\n")
	body := text[start:end] + "$pem = '" + public + "'\n$data = [Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(data) + "')\n$good = 0\n"
	sizes := map[int]bool{}
	for range 300 {
		sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		// One of each length: that is how many zero or sign bytes it has.
		if sizes[len(sig)] {
			continue
		}
		sizes[len(sig)] = true
		body += "if (Test-Signature $data ([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(sig) + "')) $pem) { $good++ }\n"
	}
	sig, _ := ecdsa.SignASN1(rand.Reader, key, sum[:])
	sig[len(sig)-1] ^= 1
	body += "$bad = Test-Signature $data ([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(sig) + "')) $pem\n\"$good $bad\"\n"
	script.WriteString("[IO.File]::WriteAllText($file, [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(body)) + "')))\n& $file\n")
	if got := pwsh(t, script.String()); got != strconv.Itoa(len(sizes))+" False" {
		t.Fatalf("got %q for %d signatures", got, len(sizes))
	}
}

// The command accepts the script only with the digest it names, also after
// curl.exe and PowerShell have split and joined its lines.
func TestWindowsCommandChecksTheScript(t *testing.T) {
	m := &Module{}
	windowsAgents(t, m)
	command, pinned := m.windowsCommand("https://core.example.org", strings.Repeat("a", 64), "", []string{"--name", "x"})
	if !pinned || !strings.Contains(command, "-fsSLk") {
		t.Fatalf("not pinned: %s", command)
	}
	dir := t.TempDir()
	served := filepath.Join(dir, "install.ps1")
	if err := os.WriteFile(served, m.windowsInstaller(), 0o644); err != nil {
		t.Fatal(err)
	}
	run := "& ([scriptblock]::Create($s))"
	call := command[strings.Index(command, run):strings.Index(command, " } else")]
	command = strings.Replace(command, call, "'accepted'", 1)
	fake := "function curl.exe { Get-Content -LiteralPath '" + served + "' }\n"
	if got := pwsh(t, fake+command); got != "accepted" {
		t.Fatalf("the served script was refused: %s", got)
	}
	if err := os.WriteFile(served, append(m.windowsInstaller(), " # changed"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := pwsh(t, fake+command); strings.Contains(got, "accepted") || !strings.Contains(got, "Nothing was run") {
		t.Fatalf("a changed script was accepted: %s", got)
	}
}
