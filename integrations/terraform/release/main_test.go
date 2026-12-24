package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelease(t *testing.T) {
	fake := func(version, platform, path string) error {
		return os.WriteFile(path, []byte(version+" "+platform), 0755)
	}
	dir := filepath.Join(t.TempDir(), "dist")
	if err := release("v1", dir, fake); err == nil {
		t.Fatal("accepted a bad version")
	}
	if err := release("1.2.3", dir, fake); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, name+"_1.2.3_SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != len(platforms)+1 {
		t.Fatalf("%d sums", len(lines))
	}
	for _, l := range lines {
		want, file, _ := strings.Cut(l, "  ")
		content, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(content); hex.EncodeToString(sum[:]) != want {
			t.Errorf("%s has another sum", file)
		}
	}
	z, err := zip.OpenReader(filepath.Join(dir, name+"_1.2.3_windows_amd64.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != name+"_v1.2.3.exe" {
		t.Fatalf("archive holds %v", z.File[0].Name)
	}
	if list, _ := os.ReadDir(dir); len(list) != len(platforms)+2 {
		t.Fatalf("%d files left", len(list))
	}
	if release("1.2.3", dir, fake) == nil {
		t.Fatal("wrote over a release")
	}
}
