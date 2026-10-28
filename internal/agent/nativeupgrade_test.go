package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/releasekey"
	"wemanageit/internal/version"
)

// releaseSigner signs release manifests with a test key that agents trust
// through WMI_RELEASE_PUBLIC_KEY.
type releaseSigner struct{ key ed25519.PrivateKey }

func newReleaseSigner(t *testing.T) releaseSigner {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	t.Setenv(releasekey.Env, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	return releaseSigner{key}
}

func (s releaseSigner) sign(m releasekey.Manifest) (manifest, signature string) {
	raw, _ := json.Marshal(m)
	return base64.StdEncoding.EncodeToString(raw), base64.StdEncoding.EncodeToString(ed25519.Sign(s.key, raw))
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// TestNativeUpgradeTask: a systemd agent accepts only a newer release whose
// manifest the release key signed and which names the binary Core sends;
// it stages the binary and starts the helper in its own systemd unit.
func TestNativeUpgradeTask(t *testing.T) {
	old := version.Version
	version.Version = "1.21.4"
	defer func() { version.Version = old }()
	signer := newReleaseSigner(t)
	binary := []byte("#!/bin/sh\necho 1.22.0\n")
	core := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agent/v1/artifact" {
			w.WriteHeader(404)
			return
		}
		w.Write(binary)
	}))
	defer core.Close()
	dir := t.TempDir()
	state := savedIdentity(t, core.URL, "", false)
	c, err := New(Config{Core: core.URL, StateFile: state, Socket: filepath.Join(dir, "docker.sock")})
	if err != nil {
		t.Fatal(err)
	}
	c.systemRoots = func() (*x509.CertPool, error) {
		pool := x509.NewCertPool()
		pool.AddCert(core.Certificate())
		return pool, nil
	}
	c.http = core.Client()
	var helper []string
	c.upgradeCommand = func(_ context.Context, name string, args ...string) (string, error) {
		if len(args) == 1 && args[0] == "-version" {
			return "1.22.0\n", nil
		}
		helper = append([]string{name}, args...)
		return "", nil
	}
	platform := upgradePlatform()
	id := "6f1c1a2e-0000-4000-8000-000000000001"
	task := func(m releasekey.Manifest, in agentprotocol.NativeUpgrade) agentprotocol.Task {
		in.Manifest, in.Signature = signer.sign(m)
		body, _ := json.Marshal(in)
		tk := agentprotocol.Task{ID: "task-" + fmt.Sprint(time.Now().UnixNano()), Kind: agentprotocol.NativeUpgradeTask, Body: body, Artifact: true, ArtifactSHA256: sha(binary)}
		c.artifacts[tk.ID] = tk.ArtifactSHA256
		return tk
	}
	good := releasekey.Manifest{Version: "1.22.0", Binaries: map[string]string{platform: "sha256:" + sha(binary)}}
	upgrade := agentprotocol.NativeUpgrade{ID: id, Version: "1.22.0", Platform: platform, Timeout: 5 * time.Minute}
	ctx := context.Background()
	var out bytes.Buffer

	// Only as the system service.
	if err = c.nativeUpgrade(ctx, task(good, upgrade), &out); err == nil || !strings.Contains(err.Error(), "system service") {
		t.Fatalf("not systemd: %v", err)
	}
	c.install = "systemd"
	refused := func(name string, m releasekey.Manifest, in agentprotocol.NativeUpgrade, want string) {
		t.Helper()
		if err := c.nativeUpgrade(ctx, task(m, in), &out); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want %q", name, err, want)
		}
		if helper != nil {
			t.Fatalf("%s: helper started", name)
		}
	}
	other := good
	other.Binaries = map[string]string{platform: "sha256:" + strings.Repeat("0", 64)}
	refused("another binary", other, upgrade, "not the one the signed release names")
	refused("no binary", releasekey.Manifest{Version: "1.22.0"}, upgrade, "no signed agent binary")
	older := upgrade
	older.Version = "1.21.4"
	refused("not newer", releasekey.Manifest{Version: "1.21.4", Binaries: good.Binaries}, older, "already runs")
	refused("version mismatch", releasekey.Manifest{Version: "1.23.0", Binaries: good.Binaries}, upgrade, "not 1.22.0")
	foreign := upgrade
	foreign.Platform = "linux-s390x"
	refused("platform", good, foreign, "but this agent runs on")
	// A manifest signed with another key.
	_, otherKey, _ := ed25519.GenerateKey(rand.Reader)
	forged := releaseSigner{otherKey}
	tk := task(good, upgrade)
	var in agentprotocol.NativeUpgrade
	json.Unmarshal(tk.Body, &in)
	in.Manifest, in.Signature = forged.sign(good)
	tk.Body, _ = json.Marshal(in)
	if err = c.nativeUpgrade(ctx, tk, &out); err == nil || !strings.Contains(err.Error(), "does not match the release signing key") {
		t.Fatalf("forged: %v", err)
	}

	// The genuine release is staged and the helper started.
	if err = c.nativeUpgrade(ctx, task(good, upgrade), &out); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(c.upgradeDir(), "wemanageit-agent-1.22.0")
	if got, _ := os.ReadFile(staged); !bytes.Equal(got, binary) {
		t.Fatalf("staged %q", got)
	}
	if len(helper) < 5 || helper[0] != "systemd-run" || !strings.HasPrefix(helper[1], "--unit=wemanageit-agent-upgrade-6f1c1a2e") || !strings.Contains(strings.Join(helper, " "), staged+" upgrade-native -id "+id) {
		t.Fatalf("helper %q", helper)
	}
	var p pendingUpgrade
	raw, _ := os.ReadFile(filepath.Join(c.upgradeDir(), "pending.json"))
	if json.Unmarshal(raw, &p) != nil || p.ID != id || p.Version != "1.22.0" || p.From != "1.21.4" {
		t.Fatalf("pending %s", raw)
	}

	// The old agent never confirms; the new one does once it reaches Core.
	c.confirmUpgrade()
	if _, err = os.Stat(filepath.Join(c.upgradeDir(), id+".ok")); err == nil {
		t.Fatal("the old version confirmed the upgrade")
	}
	version.Version = "1.22.0"
	again, err := New(Config{Core: core.URL, StateFile: state, Socket: filepath.Join(dir, "docker.sock")})
	if err != nil {
		t.Fatal(err)
	}
	again.confirmUpgrade()
	if _, err = os.Stat(filepath.Join(c.upgradeDir(), id+".ok")); err != nil {
		t.Fatal("the new version did not confirm the upgrade")
	}
}

// TestNativeHelper: the helper keeps the previous binary, installs the new
// one and restarts the service; when the new agent does not confirm in
// time it puts the previous one back and the agent reports the rollback.
func TestNativeHelper(t *testing.T) {
	setup := func() (*nativeHelper, string) {
		dir := t.TempDir()
		target := filepath.Join(dir, "bin", "wemanageit-agent")
		os.MkdirAll(filepath.Dir(target), 0755)
		os.WriteFile(target, []byte("old"), 0755)
		up := filepath.Join(dir, "state", "upgrade")
		os.MkdirAll(up, 0700)
		binary := filepath.Join(up, "wemanageit-agent-1.22.0")
		os.WriteFile(binary, []byte("new"), 0700)
		os.WriteFile(filepath.Join(up, "pending.json"), []byte(`{}`), 0600)
		return &nativeHelper{id: "6f1c1a2e-0000-4000-8000-000000000001", binary: binary, target: target, dir: up, unit: "wemanageit-agent.service",
			timeout: 300 * time.Millisecond, poll: 20 * time.Millisecond, out: &bytes.Buffer{}}, up
	}
	read := func(f string) string { b, _ := os.ReadFile(f); return string(b) }

	h, up := setup()
	restarts := 0
	h.systemctl = func(args ...string) error {
		if strings.Join(args, " ") != "restart wemanageit-agent.service" {
			t.Fatalf("systemctl %q", args)
		}
		restarts++
		// The new agent starts and reaches Core.
		if read(h.target) == "new" {
			os.WriteFile(filepath.Join(up, h.id+".ok"), nil, 0600)
		}
		return nil
	}
	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if read(h.target) != "new" || read(h.target+".previous") != "old" || restarts != 1 {
		t.Fatalf("target %q, previous %q, %d restarts", read(h.target), read(h.target+".previous"), restarts)
	}
	if got := read(filepath.Join(up, "result")); got != h.id+":succeeded\n" {
		t.Fatalf("result %q", got)
	}
	if _, err := os.Stat(filepath.Join(up, "pending.json")); err == nil {
		t.Fatal("pending upgrade left behind")
	}
	if info, _ := os.Stat(h.target); info.Mode().Perm()&0111 == 0 && os.PathSeparator == '/' {
		t.Fatal("the new agent is not executable")
	}

	// The new agent never reaches Core: rolled back.
	h, up = setup()
	restarts = 0
	h.systemctl = func(...string) error { restarts++; return nil }
	if err := h.run(); err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("rollback: %v", err)
	}
	if read(h.target) != "old" || restarts != 2 {
		t.Fatalf("target %q after rollback, %d restarts", read(h.target), restarts)
	}
	if got := read(filepath.Join(up, "result")); got != h.id+":rolled-back\n" {
		t.Fatalf("result %q", got)
	}
	c := &Client{config: Config{StateFile: filepath.Join(filepath.Dir(up), "identity.json")}}
	if got := c.upgradeNote(); got != h.id+":rolled-back" {
		t.Fatalf("note %q", got)
	}

	// Bad arguments are refused before anything changes.
	h, _ = setup()
	h.unit = "sshd.service"
	h.systemctl = func(...string) error { t.Fatal("systemctl ran"); return nil }
	if err := h.run(); err == nil || read(h.target) != "old" {
		t.Fatalf("bad unit: %v", err)
	}
}

func TestSystemdUnit(t *testing.T) {
	for cgroup, want := range map[string]string{
		"0::/system.slice/wemanageit-agent.service\n":                        "wemanageit-agent.service",
		"12:pids:/system.slice/wemanageit-agent.service\n0::/system.slice/x": "wemanageit-agent.service",
		"0::/system.slice/docker-abc.scope\n":                                "",
		"0::/user.slice/user-1000.slice/session-2.scope\n":                   "",
	} {
		if got := systemdUnit(cgroup); got != want {
			t.Errorf("systemdUnit(%q) = %q", cgroup, got)
		}
	}
}
