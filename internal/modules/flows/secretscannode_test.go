package flows

import (
	"strings"
	"testing"
)

// The secrets below are made up for the test; none is a real credential.
func TestSecretScanNode(t *testing.T) {
	f := newFileRig(t)
	env := f.put(".env", "text/plain", []byte("APP=web\nDB_PASSWORD=hunter2hunter\nAWS=AKIAIOSFODNN7EXAMPLE\n"))
	clean := f.put("app.yaml", "text/yaml", []byte("password: ${DB_PASSWORD}\nimage: nginx:1.27\n"))
	lock := f.put("go.sum", "text/plain", []byte("token=ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789\n"))
	key := f.put("id_ed25519", "text/plain", []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----\n"))
	bin := f.put("logo.png", "image/png", []byte("\x89PNG\x00\x00AKIAIOSFODNN7EXAMPLE"))
	in := []Item{
		{JSON: map[string]any{"path": "deploy/.env", "commit": "abc123"}, Binary: map[string]BinaryRef{"data": env}},
		{JSON: map[string]any{"path": "deploy/app.yaml"}, Binary: map[string]BinaryRef{"data": clean}},
		{JSON: map[string]any{"path": "go.sum"}, Binary: map[string]BinaryRef{"data": lock}},
		{JSON: map[string]any{"path": "keys/id_ed25519"}, Binary: map[string]BinaryRef{"data": key}},
		{JSON: map[string]any{"path": "logo.png"}, Binary: map[string]BinaryRef{"data": bin}},
	}
	got := f.must("core.secretScan", map[string]any{"ignore": "*.sum"}, in)
	var seen []string
	for _, it := range got {
		seen = append(seen, it.JSON["path"].(string)+":"+it.JSON["kind"].(string))
		for _, v := range []string{"hunter2hunter", "AKIAIOSFODNN7EXAMPLE", "b3BlbnNzaC1rZXk"} {
			if strings.Contains(it.JSON["excerpt"].(string), v) {
				t.Errorf("the secret %s is in the output: %v", v, it.JSON)
			}
		}
	}
	if strings.Join(seen, ",") != "deploy/.env:password,deploy/.env:cloud_key,keys/id_ed25519:private_key" {
		t.Fatalf("findings: %v", seen)
	}
	if got[0].JSON["line"] != 2 || got[0].JSON["commit"] != "abc123" || got[0].JSON["excerpt"] != "DB_PASSWORD=[redacted]" {
		t.Errorf("first finding: %v", got[0].JSON)
	}

	sum := f.must("core.secretScan", map[string]any{"output": "summary"}, in)
	if len(sum) != 1 || sum[0].JSON["found"] != 4 || sum[0].JSON["binary"] != 1 || sum[0].JSON["filesWithSecrets"] != 3 {
		t.Errorf("summary: %v", sum)
	}

	if _, err := f.run("core.secretScan", map[string]any{"failWhenFound": true}, in); err == nil || !strings.Contains(err.Error(), "found 4 secrets in deploy/.env, go.sum, keys/id_ed25519") {
		t.Errorf("fail when found: %v", err)
	}
	if out := f.must("core.secretScan", map[string]any{"failWhenFound": true}, in[1:2]); len(out) != 0 {
		t.Errorf("a clean file: %v", out)
	}
	if _, err := f.run("core.secretScan", map[string]any{}, []Item{{JSON: map[string]any{}}}); err == nil || !strings.Contains(err.Error(), "has no files") {
		t.Errorf("no file: %v", err)
	}
}

// TestSecretScanTotalCountsBytesRead: an item that claims a size of 0
// still counts its bytes toward the step's 64 MiB.
func TestSecretScanTotalCountsBytesRead(t *testing.T) {
	f := newFileRig(t)
	big := f.put("big.txt", "text/plain", []byte(strings.Repeat("plain text line\n", (secretScanFileSize-1024)/16)))
	big.Size = 0
	in := make([]Item, 0, 40)
	for range 40 {
		in = append(in, Item{JSON: map[string]any{"path": "big.txt"}, Binary: map[string]BinaryRef{"data": big}})
	}
	if _, err := f.run("core.secretScan", map[string]any{"output": "summary"}, in); err == nil || !strings.Contains(err.Error(), "MiB in all") {
		t.Fatalf("the total was not held: %v", err)
	}
}
