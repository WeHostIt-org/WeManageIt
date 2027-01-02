package filechannel

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/terminal"
)

// openDrives serves folders as the drives C and D.
func openDrives(t *testing.T) (c *Client, dirC, dirD string) {
	t.Helper()
	dirs := map[string]string{"C": t.TempDir(), "D": t.TempDir()}
	s := serve(newDrives(false, func() []string { return []string{"C", "D"} }, func(l string) string { return dirs[l] }), time.Minute)
	c, err := NewClient(pipe{s})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, dirs["C"], dirs["D"]
}

func TestDrives(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("its folders are in protected places there")
	}
	c, dirC, dirD := openDrives(t)
	ctx := context.Background()
	os.WriteFile(filepath.Join(dirC, "a.txt"), []byte("on c"), 0o644)
	list, err := c.ReadDir("/")
	if err != nil || len(list) != 2 || list[0].Name() != "C" || !list[1].IsDir() {
		t.Fatalf("%v %v", list, err)
	}
	f, err := c.Open("/c/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(f); string(b) != "on c" {
		t.Fatalf("%q", b)
	}
	f.Close()
	w, err := c.Create("/D/b.txt")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("on d"))
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dirD, "b.txt")); string(b) != "on d" {
		t.Fatalf("%q", b)
	}
	if _, err = c.Change(ctx, "rename", "/D/b.txt", hostinfo.Change{Target: "/D/c.txt"}); err != nil {
		t.Fatal(err)
	}
	if sum, n, err := c.Hash(ctx, "/D/c.txt", 0, 4); err != nil || n != 4 || sum == "" {
		t.Fatal(sum, n, err)
	}
	for what, err := range map[string]error{
		"one drive to another": func() error {
			_, err := c.Change(ctx, "rename", "/D/c.txt", hostinfo.Change{Target: "/C/c.txt"})
			return err
		}(),
		"access lists": func() error {
			_, err := c.Change(ctx, "chmod", "/D/c.txt", hostinfo.Change{Mode: "0600"})
			return err
		}(),
		"does not exist": func() error { _, err := c.ReadDir("/E"); return err }(),
		"cannot have":    func() error { _, err := c.Create("/D/c.txt:hidden"); return err }(),
		"list of drives": func() error {
			_, err := c.Change(ctx, "mkdir", "/", hostinfo.Change{})
			return err
		}(),
	} {
		if err == nil || !strings.Contains(err.Error(), what) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// TestWindowsFiles works on the real drives of a Windows computer.
func TestWindowsFiles(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	dir, err := os.MkdirTemp(`C:\`, "wmi-files-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	at := "/C/" + filepath.Base(dir)
	s, err := NewSession(`C:\`, terminal.FilesSpec{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(pipe{s})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if list, err := c.ReadDir("/"); err != nil || !slices.ContainsFunc(list, func(f os.FileInfo) bool { return f.Name() == "C" }) {
		t.Fatalf("%v %v", list, err)
	}
	for _, text := range []string{"one", "two"} {
		w, err := c.Create(at + "/a.txt")
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(text))
		if err = w.Close(); err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != text {
			t.Fatalf("%q", b)
		}
	}
	for _, p := range []string{"/C/windows/system32/a.txt", "/C/WINDOWS", "/C/Program Files/x.txt", "/C/ProgramData"} {
		if _, err := c.Change(ctx, "mkdir", p, hostinfo.Change{}); err == nil || !strings.Contains(err.Error(), "never changes") {
			t.Errorf("%s: %v", p, err)
		}
	}
	// A link inside a harmless folder does not lead around the list.
	if err := os.Symlink(`C:\windows`, filepath.Join(dir, "link")); err != nil {
		t.Log("no links here:", err)
	} else if _, err := c.Change(ctx, "mkdir", at+"/link/x", hostinfo.Change{}); err == nil {
		t.Error("a link led into Windows")
	}
	if _, err := c.Change(ctx, "delete", at+"/a.txt", hostinfo.Change{}); err != nil {
		t.Error(err)
	}
}
