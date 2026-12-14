package agent

import (
	"io"
	"testing"
	"time"
)

// TestExportWatch: an image export stream that sends nothing is stopped
// after its time; one that keeps sending is not. Only image exports are
// watched.
func TestExportWatch(t *testing.T) {
	for path, want := range map[string]bool{
		"/v1.48/images/sha256:abc/get": true,
		"/images/web%3A1/get":          true,
		"/v1.47/images/json":           false,
		"/v1.47/containers/x/logs":     false,
		"/v1.47/images/a/b/get":        false,
	} {
		if imageExport.MatchString(path) != want {
			t.Errorf("%s: watched %v", path, !want)
		}
	}
	stopped := make(chan struct{})
	w := watchIdle(80*time.Millisecond, func() { close(stopped) })
	defer w.stop()
	pr, pw := io.Pipe()
	go func() {
		<-stopped
		pw.CloseWithError(io.ErrUnexpectedEOF)
	}()
	start := time.Now()
	if _, err := io.Copy(io.Discard, w.reader(pr)); err == nil || !w.fired() || time.Since(start) > 5*time.Second {
		t.Fatalf("hanging stream: %v fired %v after %s", err, w.fired(), time.Since(start))
	}

	w = watchIdle(150*time.Millisecond, func() { t.Error("a steady stream was stopped") })
	pr, pw = io.Pipe()
	go func() {
		for range 6 {
			time.Sleep(50 * time.Millisecond)
			pw.Write([]byte("layer"))
		}
		pw.Close()
	}()
	if _, err := io.Copy(io.Discard, w.reader(pr)); err != nil || w.fired() {
		t.Fatalf("steady stream: %v", err)
	}
	w.stop()
	var none *idleWatch
	if none.fired() {
		t.Fatal("no watch fired")
	}
}
