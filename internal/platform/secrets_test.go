package platform

import (
	"bytes"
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

func TestRedact(t *testing.T) {
	in := map[string]any{"name": "web", "password": "hunter2", "nested": map[string]any{"clientSecret": "x", "port": float64(8080)}, "list": []any{map[string]any{"token": "t"}, "wmi_abcdef"}, "empty": map[string]any{"secret": ""}}
	out := Redact(in).(map[string]any)
	if out["name"] != "web" || out["password"] != "[redacted]" || out["nested"].(map[string]any)["clientSecret"] != "[redacted]" || out["nested"].(map[string]any)["port"] != float64(8080) {
		t.Fatalf("%v", out)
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
