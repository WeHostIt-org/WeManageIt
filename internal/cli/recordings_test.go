package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRecordingExportCompleteness: an export that ends without Core's
// trailers (cut short, or aborted because a chunk failed its check) is not
// saved; a whole one is.
func TestRecordingExportCompleteness(t *testing.T) {
	whole := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-asciicast")
		if whole {
			w.Header().Set("Trailer", "X-WMI-Recording-Chunks, X-WMI-Recording-Status")
		}
		w.Write([]byte("{\"version\":2}\n[0.1, \"o\", \"hi\"]\n"))
		if whole {
			w.Header().Set("X-WMI-Recording-Chunks", "1")
			w.Header().Set("X-WMI-Recording-Status", "verified")
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(dir, "c.json")}
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	out := filepath.Join(dir, "a.cast")
	if code, stdout, errs := run("recordings", "export", "rec", "-o", out); code != 0 || !strings.Contains(stdout, "verified") {
		t.Fatalf("whole export %d %q %q", code, stdout, errs)
	}
	whole = false
	short := filepath.Join(dir, "b.cast")
	if code, _, errs := run("recordings", "export", "rec", "-o", short); code == 0 || !strings.Contains(errs, "ended early") {
		t.Fatalf("short export %d %q", code, errs)
	}
	if _, err := os.Stat(short); err == nil {
		t.Fatal("a short export was saved")
	}
}
