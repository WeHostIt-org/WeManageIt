package terminal

import (
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestConsole runs the command prompt on a pseudo console.
func TestConsole(t *testing.T) {
	// Wine gives a program no console by itself, so this one opens it.
	wine := windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil
	s, err := startConsole(`cmd.exe /c "cmd.exe <CONIN$ >CONOUT$"`, `C:\`, 90, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var mu sync.Mutex
	var all strings.Builder
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		buf := make([]byte, 4096)
		for {
			n, err := s.Read(buf)
			mu.Lock()
			all.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	until := func(want string) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			out := all.String()
			mu.Unlock()
			if strings.Contains(out, want) {
				return
			}
		}
		t.Fatalf("no %q in %q", want, all.String())
	}
	until(`C:\>`)
	s.Write([]byte("echo in-%OS%\r"))
	until("in-Windows_NT")
	if err := s.Resize(100, 40); err != nil && !wine {
		t.Fatal(err)
	}
	s.Write([]byte("exit 3\r"))
	select {
	case <-ended:
	case <-time.After(8 * time.Second):
		t.Fatalf("the output did not end with the shell: %q", all.String())
	}
	if code := s.ExitCode(); code != 3 {
		t.Fatalf("exit code %d", code)
	}
}
