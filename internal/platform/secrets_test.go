package platform

import (
	"bytes"
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func TestVaultRoundTripAndTampering(t *testing.T) {
	v, err := NewVault(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	encrypted := v.Seal("private credential")
	if strings.Contains(encrypted, "private credential") {
		t.Fatal("plaintext leaked")
	}
	plain, err := v.Open(encrypted)
	if err != nil || plain != "private credential" {
		t.Fatal("round trip failed")
	}
	other, _ := NewVault(bytes.Repeat([]byte{8}, 32))
	if _, err = other.Open(encrypted); err == nil {
		t.Fatal("accepted wrong key")
	}
	if _, err = v.Open("invalid"); err == nil {
		t.Fatal("accepted malformed ciphertext")
	}
	if v.Seal("same") == v.Seal("same") {
		t.Fatal("nonce reused")
	}
}
func TestLoadKeyPersists(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadKey(dir)
	if err != nil || len(a) != 32 || !bytes.Equal(a, b) {
		t.Fatal("key did not persist")
	}
}

// TestVaultAssociatedData checks that values sealed for one purpose and
// row open only there, and that older values open as legacy for re-sealing.
func TestVaultAssociatedData(t *testing.T) {
	v, _ := NewVault(bytes.Repeat([]byte{7}, 32))
	sealed := v.SealFor("agents.ca", "row-1", "key")
	if !strings.HasPrefix(sealed, "v2:") {
		t.Fatalf("no version prefix: %s", sealed)
	}
	if plain, legacy, err := v.OpenFor("agents.ca", "row-1", sealed); err != nil || legacy || plain != "key" {
		t.Fatalf("round trip: %q %v %v", plain, legacy, err)
	}
	for _, c := range [][2]string{{"agents.ca", "row-2"}, {"certificates.ca", "row-1"}} {
		if _, _, err := v.OpenFor(c[0], c[1], sealed); err == nil {
			t.Fatalf("opened under %v", c)
		}
	}
	if _, err := v.Open(sealed); err == nil {
		t.Fatal("Open accepted a bound value")
	}
	old := v.Seal("older")
	if plain, legacy, err := v.OpenFor("agents.ca", "row-1", old); err != nil || !legacy || plain != "older" {
		t.Fatalf("legacy value: %q %v %v", plain, legacy, err)
	}
}

func TestLoadKeyFile(t *testing.T) {
	dir := t.TempDir()
	raw := bytes.Repeat([]byte{9}, 32)
	for name, content := range map[string][]byte{"raw": raw, "hex": []byte(strings.Repeat("09", 32) + "\n"), "base64": []byte(base64.StdEncoding.EncodeToString(raw) + "\n")} {
		p := dir + "/" + name
		if err := os.WriteFile(p, content, 0600); err != nil {
			t.Fatal(err)
		}
		if k, err := LoadKeyFile(p); err != nil || !bytes.Equal(k, raw) {
			t.Errorf("%s: %x %v", name, k, err)
		}
	}
	if _, err := LoadKeyFile(dir + "/missing"); err == nil {
		t.Fatal("a missing key file must fail, never be created")
	}
	t.Setenv("MASTER_KEY_FILE", dir+"/hex")
	if k, err := MasterKey(dir + "/data"); err != nil || !bytes.Equal(k, raw) {
		t.Fatalf("MASTER_KEY_FILE ignored: %v", err)
	}
	if _, err := os.Stat(dir + "/data/master.key"); err == nil {
		t.Fatal("a key was written to the data directory")
	}
}

func TestRedact(t *testing.T) {
	in := map[string]any{"name": "web", "password": "hunter2", "nested": map[string]any{"clientSecret": "x", "port": float64(8080)}, "list": []any{map[string]any{"token": "t"}, "wmi_abcdef"}, "ai": []any{"wmik_a", "wmio_b", "wmir_c", "wmis_d", "wmiu_e", "wmiv_f"}, "empty": map[string]any{"secret": ""}}
	out := Redact(in).(map[string]any)
	if out["name"] != "web" || out["password"] != "[redacted]" || out["nested"].(map[string]any)["clientSecret"] != "[redacted]" || out["nested"].(map[string]any)["port"] != float64(8080) {
		t.Fatalf("%v", out)
	}
	for _, v := range out["ai"].([]any) {
		if v != "[redacted]" {
			t.Fatalf("AI token kept: %v", v)
		}
	}
	if out["list"].([]any)[0].(map[string]any)["token"] != "[redacted]" || out["list"].([]any)[1] != "[redacted]" || out["empty"].(map[string]any)["secret"] != "" {
		t.Fatalf("%v", out)
	}
	type input struct {
		Name   string `json:"name"`
		APIKey string `json:"apiKey"`
	}
	if got := Redact(input{"a", "b"}).(map[string]any); got["apiKey"] != "[redacted]" || got["name"] != "a" {
		t.Fatalf("%v", got)
	}
	v, _ := NewVault(make([]byte, 32))
	if string(v.Derive("a")) == string(v.Derive("b")) || len(v.Derive("a")) != 32 {
		t.Fatal("derived keys must differ by purpose")
	}
}
