package git

import (
	"strings"
	"testing"

	"wemanageit/internal/modules/stacks"
)

// TestCompareEnv compares a Git Stack's environment with the Server's env
// file by HMAC: keys missing, added and changed, never values.
func TestCompareEnv(t *testing.T) {
	cfg := stacks.Configuration{Source: "git", Git: &stacks.GitSource{RunDirectory: "deploy"}, EnvFile: "DB_PASSWORD=hunter22\nLOG=info\nGONE=1\n"}
	files := stackEnvFiles(cfg)
	if files[0] != "deploy/.env" {
		t.Fatalf("env files %v", files)
	}
	nonce := []byte("0123456789abcdef0123456789abcdef")
	server := map[string]map[string]string{"deploy/.env": {
		"DB_PASSWORD": stacks.EnvHMAC(nonce, "changed-on-server"),
		"LOG":         stacks.EnvHMAC(nonce, "info"),
		"EXTRA":       stacks.EnvHMAC(nonce, "x"),
	}}
	items := compareEnv(cfg, nil, map[string]treeBlob{}, files, nonce, server)
	got := map[string]string{}
	for _, it := range items {
		got[it.Key] = it.Kind
		for _, s := range []string{it.Desired, it.Actual, it.Diff} {
			if strings.Contains(s, "hunter22") || strings.Contains(s, "changed-on-server") {
				t.Fatalf("a value leaked: %+v", it)
			}
		}
	}
	want := map[string]string{"env deploy/.env: DB_PASSWORD": "changed", "env deploy/.env: EXTRA": "extra", "env deploy/.env: GONE": "missing"}
	if len(got) != len(want) {
		t.Fatalf("items %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("items %v", got)
		}
	}
	// A missing env file is one item.
	items = compareEnv(cfg, nil, map[string]treeBlob{}, files, nonce, map[string]map[string]string{})
	if len(items) != 1 || items[0].Key != "env deploy/.env" || items[0].Kind != "missing" {
		t.Fatalf("missing file: %+v", items)
	}
}
