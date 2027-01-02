package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestWindowsRestic(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("restic_windows_amd64.exe")
	w.Write([]byte("program"))
	z.Close()
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked++; w.Write(b.Bytes()) }))
	defer srv.Close()
	sum := sha256.Sum256(b.Bytes())
	dir := t.TempDir()
	c := &Client{goos: "windows", resticFrom: resticSource{srv.URL, strings.Repeat("0", 64), dir}}
	c.config.Restic = "no-such-restic"
	if _, err := c.resticBinary(); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a wrong checksum: %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	c.resticFrom.sum = hex.EncodeToString(sum[:])
	for range 2 {
		p, err := c.resticBinary()
		if got, _ := os.ReadFile(p); err != nil || string(got) != "program" {
			t.Fatalf("%s %q %v", p, got, err)
		}
	}
	if asked != 2 {
		t.Fatalf("asked %d times", asked)
	}
}

func TestWindowsPaths(t *testing.T) {
	for p, want := range map[string]string{"/C": `C:\`, "/C/Data/x y": `C:\Data\x y`, "/srv/app": "/srv/app", "/": "/"} {
		if got := windowsPath(p); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
	c := &Client{goos: "windows"}
	args := c.shadowArgs([]string{`C:\`, `D:\Data`})
	if runtime.GOARCH == "amd64" && !slices.Contains(args, "--use-fs-snapshot") || !slices.Contains(args, `C:\pagefile.sys`) || slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "D:") }) {
		t.Fatalf("args %q", args)
	}
	if c.goos = "linux"; c.shadowArgs([]string{"/"}) != nil {
		t.Fatal("Linux has no shadow copies")
	}
}

// A backup whose drive gave no shadow copy says so instead of passing.
func TestWindowsNoShadowCopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for restic")
	}
	for said, want := range map[string]string{"": "saved", `{"message_type":"error","error":{"message":"failed to create snapshot for [C:\\]: VSS error"}}`: "incomplete"} {
		p := filepath.Join(t.TempDir(), "restic")
		script := "#!/bin/sh\ncat >&2 <<'X'\n" + said + "\nX\necho '{\"message_type\":\"summary\",\"snapshot_id\":\"abcdef1234567890\"}'\n"
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if s := runRestic(context.Background(), p, nil, []string{"backup", "--use-fs-snapshot"}, nil, &bytes.Buffer{}); s.Status != want {
			t.Errorf("%q: %+v, want %s", said, s, want)
		}
	}
}
