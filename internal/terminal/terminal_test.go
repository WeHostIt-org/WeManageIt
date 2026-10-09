package terminal_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/terminal"
	"wemanageit/internal/terminal/dockertest"
)

// readUntil reads s until want appears or the deadline passes.
func readUntil(t *testing.T, s io.Reader, want string) string {
	t.Helper()
	var got bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for !strings.Contains(got.String(), want) {
			n, err := s.Read(buf)
			got.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for %q; got %q", want, got.String())
	}
	if !strings.Contains(got.String(), want) {
		t.Fatalf("output %q lacks %q", got.String(), want)
	}
	return got.String()
}

func TestDockerExecUpgradesAndReportsExit(t *testing.T) {
	engine := dockertest.New(t)
	ctx := context.Background()
	if _, err := terminal.DockerExec(ctx, &http.Client{}, engine.URL, terminal.Spec{Container: "missing", Command: []string{"sh"}}); err == nil || !strings.Contains(err.Error(), "No such container") {
		t.Fatalf("missing container: %v", err)
	}
	s, err := terminal.DockerExec(ctx, &http.Client{}, engine.URL, terminal.Spec{Container: "web", Command: []string{"/bin/sh"}, Cols: 100, Rows: 40})
	if err != nil {
		t.Fatal(err)
	}
	x := engine.Last()
	if x.Container != "web" || x.Cmd[0] != "/bin/sh" || x.Env[0] != "TERM=xterm-256color" {
		t.Fatalf("exec %+v", x)
	}
	if _, err = s.Write([]byte("echo hello-$((40+2))\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, s, "hello-42")
	if err = s.Resize(132, 50); err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("exit 7\n"))
	io.Copy(io.Discard, s)
	if code := s.ExitCode(); code != 7 {
		t.Fatalf("exit code %d", code)
	}
	s.Close()
	if got := strings.Join(engine.Resizes, ","); got != "100x40,132x50" {
		t.Fatalf("resizes %s", got)
	}
}

type fakeSession struct {
	in  chan []byte
	out chan []byte
	// resized reports each resize; the bridge applies it on its own goroutine.
	resized chan string
	closed  atomic.Bool
}

func (f *fakeSession) Read(p []byte) (int, error) {
	b, ok := <-f.out
	if !ok {
		return 0, io.EOF
	}
	return copy(p, b), nil
}
func (f *fakeSession) Write(p []byte) (int, error) {
	f.in <- append([]byte(nil), p...)
	return len(p), nil
}
func (f *fakeSession) Resize(c, r int) error {
	f.resized <- string(rune('0'+c%10)) + string(rune('0'+r%10))
	return nil
}

// Close is called from both Serve goroutines, like a real session.
func (f *fakeSession) Close() error  { f.closed.Store(true); return nil }
func (f *fakeSession) ExitCode() int { return 4 }

// TestServeAndRemoteRoundTrip runs the agent-side bridge and the Core-side
// adapter over a real WebSocket.
func TestServeAndRemoteRoundTrip(t *testing.T) {
	fake := &fakeSession{in: make(chan []byte, 4), out: make(chan []byte, 4), resized: make(chan string, 4)}
	reject := false
	served := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		if reject {
			terminal.Reject(r.Context(), conn, "Host terminals are disabled")
			return
		}
		terminal.Serve(context.Background(), conn, fake)
		close(served)
	}))
	defer srv.Close()
	ctx := context.Background()
	dial := func() *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	closed := 0
	s, err := terminal.Remote(ctx, dial(), func() { closed++ })
	if err != nil {
		t.Fatal(err)
	}
	s.Write([]byte("ls\n"))
	if got := string(<-fake.in); got != "ls\n" {
		t.Fatalf("input %q", got)
	}
	if err = s.Resize(81, 25); err != nil {
		t.Fatal(err)
	}
	// Ending the output closes the session, so wait for the resize first.
	select {
	case got := <-fake.resized:
		if got != "15" {
			t.Fatalf("resize %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the resize did not reach the session")
	}
	fake.out <- []byte("file.txt\n")
	readUntil(t, s, "file.txt")
	close(fake.out)
	if n, err := s.Read(make([]byte, 10)); n != 0 || err != io.EOF {
		t.Fatalf("expected EOF, got %d %v", n, err)
	}
	if s.ExitCode() != 4 {
		t.Fatalf("exit %d", s.ExitCode())
	}
	<-served
	if !fake.closed.Load() || len(fake.resized) != 0 {
		t.Fatalf("closed=%v extra resizes=%d", fake.closed.Load(), len(fake.resized))
	}
	s.Close()
	s.Close()
	if closed != 1 {
		t.Fatalf("closed callback ran %d times", closed)
	}
	reject = true
	if _, err = terminal.Remote(ctx, dial(), func() { closed++ }); err == nil || err.Error() != "Host terminals are disabled" || closed != 2 {
		t.Fatalf("rejection: %v closed=%d", err, closed)
	}
}

func TestSizeClamps(t *testing.T) {
	if c, r := terminal.Size(0, -1); c != 120 || r != 32 {
		t.Fatal(c, r)
	}
	if c, r := terminal.Size(5000, 900); c != 1000 || r != 500 {
		t.Fatal(c, r)
	}
}
