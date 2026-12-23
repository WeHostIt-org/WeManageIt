package main

import (
	"bytes"
	"path/filepath"
	"testing"

	"wemanageit/internal/supporter"
)

func TestIssue(t *testing.T) {
	file := filepath.Join(t.TempDir(), "signing.pem")
	var public, key bytes.Buffer
	if err := run([]string{"new-key", file}, &public); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"new-key", file}, &bytes.Buffer{}); err == nil {
		t.Fatal("replaced a signing key")
	}
	if err := run([]string{"issue", file, "Example Games", "2027-01-31"}, &key); err != nil {
		t.Fatal(err)
	}
	t.Setenv(supporter.Env, public.String())
	k, err := supporter.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := supporter.Read(k, key.String()); err != nil || got.Name != "Example Games" || got.Since != "2027-01-31" || got.ID == "" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, bad := range [][]string{{}, {"issue", file}, {"issue", file, ""}, {"issue", filepath.Join(t.TempDir(), "none"), "A"}} {
		if run(bad, &bytes.Buffer{}) == nil {
			t.Errorf("%v worked", bad)
		}
	}
}
