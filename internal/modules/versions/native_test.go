package versions

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/releasekey"
)

// TestNativeUpgrade: Core sends a systemd agent the binary its signed
// release names and waits for the agent to reconnect with the new version;
// an agent that rolled back is reported as such, and a binary the release
// does not name is never sent.
func TestNativeUpgrade(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schemaName := "versions_native_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `CREATE TABLE agents(id uuid PRIMARY KEY,install text NOT NULL DEFAULT '',platform text NOT NULL DEFAULT '',version text NOT NULL DEFAULT '',upgrade_note text NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	m.Current = "1.22.0"
	defer func(d, p time.Duration) { nativeTimeout, agentPoll = d, p }(nativeTimeout, agentPoll)
	nativeTimeout, agentPoll = time.Second, 20*time.Millisecond

	// The release, signed with a test key, and the binary Core serves.
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	t.Setenv(releasekey.Env, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	m.AgentDir = t.TempDir()
	binary := []byte("agent 1.22.0")
	os.WriteFile(filepath.Join(m.AgentDir, "wemanageit-agent-linux-amd64"), binary, 0644)
	sum := sha256.Sum256(binary)
	publish := func(binaries map[string]string) {
		payload, _ := json.Marshal(releasekey.Manifest{Version: "1.22.0", Images: map[string]releasekey.Image{"agent": {Repository: "r/agent", Digest: "sha256:" + strings.Repeat("a", 64)}}, Binaries: binaries})
		if _, err := db.Exec(ctx, `UPDATE version_settings SET manifest=$1,manifest_signature=$2`, base64.StdEncoding.EncodeToString(payload), base64.StdEncoding.EncodeToString(ed25519.Sign(key, payload))); err != nil {
			t.Fatal(err)
		}
	}
	publish(map[string]string{"linux-amd64": "sha256:" + hex.EncodeToString(sum[:])})

	agent := platform.ID()
	db.Exec(ctx, `INSERT INTO agents VALUES($1,'systemd','linux/amd64','1.21.4','')`, agent)
	if got := agentEligibility("docker", "none", "", "systemd"); !got.Eligible || got.Method != "native" {
		t.Fatalf("eligibility %+v", got)
	}
	// The agent behaves as told: it reconnects with the new version, or
	// reports that its helper rolled back.
	var sent []agentprotocol.NativeUpgrade
	behave := "upgrade"
	m.NativeUpgrade = func(_ context.Context, id string, up agentprotocol.NativeUpgrade, file string, out io.Writer) error {
		got, _ := os.ReadFile(file)
		if id != agent || string(got) != string(binary) || up.Version != "1.22.0" || up.Platform != "linux-amd64" || up.Manifest == "" || up.Signature == "" || up.Timeout != nativeTimeout {
			t.Errorf("sent %s %+v %q", id, up, got)
		}
		sent = append(sent, up)
		io.WriteString(out, "Started the upgrade helper.\n")
		go func() {
			time.Sleep(100 * time.Millisecond)
			if behave == "upgrade" {
				db.Exec(context.Background(), `UPDATE agents SET version='1.22.0',upgrade_note='' WHERE id=$1`, agent)
			} else {
				db.Exec(context.Background(), `UPDATE agents SET upgrade_note=$2 WHERE id=$1`, agent, up.ID+":rolled-back")
			}
		}()
		return nil
	}
	run := func() (Upgrade, error) {
		t.Helper()
		up, err := m.insertUpgrade(ctx, Upgrade{Kind: "agent", Target: agent, Name: "web-1", From: "1.21.4", To: "1.22.0"}, "admin")
		if err != nil {
			t.Fatal(err)
		}
		err = m.upgradeAgent(ctx, up, ManifestImage{})
		up, _ = scanUpgrade(db.QueryRow(ctx, `SELECT `+upgradeColumns+` FROM version_upgrades WHERE id=$1`, up.ID))
		return up, err
	}

	up, err := run()
	if err != nil || up.Status != "succeeded" || !strings.Contains(up.Log, "Started the upgrade helper") || sent[0].ID != up.ID {
		t.Fatalf("upgrade: %v %+v", err, up)
	}

	db.Exec(ctx, `UPDATE agents SET version='1.21.4' WHERE id=$1`, agent)
	behave = "rollback"
	if _, err = run(); err == nil {
		t.Fatal("a rolled-back upgrade succeeded")
	} else if _, ok := err.(*rolledBack); !ok {
		t.Fatalf("rollback reported as %v", err)
	}

	// A binary the signed release does not name is never sent.
	publish(map[string]string{"linux-amd64": "sha256:" + strings.Repeat("0", 64)})
	n := len(sent)
	if _, err = run(); err == nil || !strings.Contains(err.Error(), "not the one release 1.22.0 signed") || len(sent) != n {
		t.Fatalf("changed binary: %v", err)
	}
	// Nor for a release from before native upgrades.
	publish(nil)
	if _, err = run(); err == nil || !strings.Contains(err.Error(), "install.sh --upgrade") || len(sent) != n {
		t.Fatalf("no binaries: %v", err)
	}
}
