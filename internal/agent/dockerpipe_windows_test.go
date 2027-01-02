package agent

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// TestDockerPipe asks an engine behind a named pipe, as Docker offers on
// Windows.
func TestDockerPipe(t *testing.T) {
	// Wine answers the connection and then never completes a read or write.
	if windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
		t.Skip("Wine does not finish overlapped named pipe calls")
	}
	const name = `\\.\pipe\wemanageit_test_engine`
	l, err := winio.ListenPipe(name, nil)
	if err != nil {
		t.Skip("no named pipes here: ", err)
	}
	defer l.Close()
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "pong "+r.URL.Path) }))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := dialDocker(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(conn, "GET /_ping HTTP/1.0\r\n\r\n")
	b, _ := io.ReadAll(conn)
	if len(b) < 10 || string(b[len(b)-11:]) != "pong /_ping" {
		t.Fatalf("%q", b)
	}
}
