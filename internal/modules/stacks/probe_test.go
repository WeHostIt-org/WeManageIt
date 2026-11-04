package stacks

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

const testNonce = "00112233445566778899aabbccddeeff"

func blob(t *testing.T, s string) string {
	t.Helper()
	sum, err := BlobHash(strings.NewReader(s), int64(len(s)))
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestBlobHash matches git hash-object.
func TestBlobHash(t *testing.T) {
	if got := blob(t, "hello\n"); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Fatalf("blob hash %s", got)
	}
	if got := blob(t, ""); got != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Fatalf("empty blob hash %s", got)
	}
}

// TestProbeProjects reads a Stack's project directory: the manifest's
// commit, each tracked file's hash, and env values only as HMACs.
func TestProbeProjects(t *testing.T) {
	projects := t.TempDir()
	env := "7f3c2a10-0000-4000-8000-000000000001"
	dir := filepath.Join(projects, env, "blog")
	commit := strings.Repeat("a", 40)
	write(t, dir, ".wmi-project.json", `{"Commit":"`+commit+`","Files":["compose.yaml"]}`)
	write(t, dir, "compose.yaml", "services: {}\n")
	write(t, dir, "conf/site.conf", "edited on the server")
	write(t, dir, "data/upload.bin", "untracked")
	write(t, dir, ".env", "DB_PASSWORD=hunter22\nLOG=debug\n")
	m := &Module{ProjectsDir: projects}
	res := m.Probe(agentprotocol.StackDriftRequest{Project: "blog", EnvironmentID: env, Paths: []string{"compose.yaml", "conf/site.conf", "conf/gone.conf", "../escape", ".git/config"},
		EnvFiles: []string{".env"}, Nonce: testNonce})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if res.Commit != commit || res.Source != "manifest" {
		t.Fatalf("commit %q from %q", res.Commit, res.Source)
	}
	if res.Files["compose.yaml"] != blob(t, "services: {}\n") || res.Files["conf/site.conf"] != blob(t, "edited on the server") || res.Files["conf/gone.conf"] != agentprotocol.DriftMissing {
		t.Fatalf("files %v", res.Files)
	}
	if _, ok := res.Files["../escape"]; ok {
		t.Fatal("a path outside the directory was read")
	}
	if _, ok := res.Files[".git/config"]; ok {
		t.Fatal(".git was read")
	}
	nonce, _ := hex.DecodeString(testNonce)
	if res.Env[".env"]["DB_PASSWORD"] != EnvHMAC(nonce, "hunter22") || res.Env[".env"]["LOG"] != EnvHMAC(nonce, "debug") {
		t.Fatalf("env %v", res.Env)
	}
	for _, keys := range res.Env {
		for _, v := range keys {
			if strings.Contains(v, "hunter22") {
				t.Fatal("an env value was sent")
			}
		}
	}
	// Reading one file for a diff masks env values.
	read := m.Probe(agentprotocol.StackDriftRequest{Project: "blog", EnvironmentID: env, Read: ".env", ReadEnv: true})
	if read.Content == nil || strings.Contains(*read.Content, "hunter22") || !strings.Contains(*read.Content, "DB_PASSWORD=") {
		t.Fatalf("read %+v", read)
	}
	if r := m.Probe(agentprotocol.StackDriftRequest{Project: "blog", EnvironmentID: env, Read: "../../etc/passwd"}); r.Error == "" {
		t.Fatal("a path outside the directory was read")
	}
	if r := m.Probe(agentprotocol.StackDriftRequest{Project: "blog", EnvironmentID: env, Nonce: "00"}); r.Error == "" {
		t.Fatal("a short nonce was accepted")
	}
	if r := m.Probe(agentprotocol.StackDriftRequest{Project: "../blog", Nonce: testNonce}); r.Error == "" {
		t.Fatal("an invalid project was accepted")
	}
	if r := (&Module{}).Probe(agentprotocol.StackDriftRequest{Project: "blog", Nonce: testNonce}); r.Error != NoProjects {
		t.Fatalf("without a projects directory: %q", r.Error)
	}
}

// TestProbeGitCheckout reads the commit of a Komodo clone from .git
// without git: a branch ref, packed refs or a detached HEAD.
func TestProbeGitCheckout(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	a, b := strings.Repeat("1", 40), strings.Repeat("2", 40)
	write(t, dir, ".git/HEAD", "ref: refs/heads/main\n")
	write(t, dir, ".git/packed-refs", "# pack-refs with: peeled fully-peeled sorted\n"+b+" refs/heads/main\n")
	if c, src := probeCommit(root); c != b || src != "git" {
		t.Fatalf("packed ref: %q %q", c, src)
	}
	write(t, dir, ".git/refs/heads/main", a+"\n")
	if c, _ := probeCommit(root); c != a {
		t.Fatalf("loose ref: %q", c)
	}
	write(t, dir, ".git/HEAD", b+"\n")
	if c, _ := probeCommit(root); c != b {
		t.Fatalf("detached: %q", c)
	}
	write(t, dir, ".git/HEAD", "ref: ../../etc/passwd\n")
	if c, _ := probeCommit(root); c != "" {
		t.Fatalf("an unsafe ref was followed: %q", c)
	}
}

// TestProbeWorkingDirectory reads an adopted Stack's directory only below
// the Server's WMI_STACK_DIRS.
func TestProbeWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("working directories are Linux paths")
	}
	allowed := t.TempDir()
	repo := filepath.Join(allowed, "repos", "infra")
	write(t, repo, "blog/compose.yaml", "services: {}\n")
	m := &Module{StackDirs: []string{allowed}}
	res := m.Probe(agentprotocol.StackDriftRequest{WorkingDirectory: repo, Paths: []string{"blog/compose.yaml"}, Nonce: testNonce})
	if res.Error != "" || res.Files["blog/compose.yaml"] != blob(t, "services: {}\n") {
		t.Fatalf("%+v", res)
	}
	if r := (&Module{StackDirs: []string{filepath.Join(allowed, "other")}}).Probe(agentprotocol.StackDriftRequest{WorkingDirectory: repo, Nonce: testNonce}); r.Error == "" {
		t.Fatal("a directory outside WMI_STACK_DIRS was read")
	}
}
