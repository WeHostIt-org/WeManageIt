package fileshare

import (
	"errors"
	"strings"
	"testing"

	"wemanageit/internal/hostinfo"
)

func TestCleanPath(t *testing.T) {
	for in, want := range map[string]string{
		"":                  "/",
		"docs":              "/docs",
		"/docs/../a.txt":    "/a.txt",
		"/../../etc/passwd": "/etc/passwd",
		"/a//b/./c/":        "/a/b/c",
	} {
		got, err := CleanPath(in)
		if err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/a\x00b", "/a\nb", "/" + strings.Repeat("x", 256), strings.Repeat("/a", 2049), "/.wmi-part-0123", "/docs/.wmi-part-x/y"} {
		if _, err := CleanPath(in); err == nil {
			t.Errorf("CleanPath(%q) accepted", in)
		}
	}
	var h *hostinfo.Error
	if _, err := CleanPath("/.wmi-part-abc"); !errors.As(err, &h) || h.Status != 404 {
		t.Errorf("part file not hidden as 404: %v", err)
	}
}

func TestSystemFolder(t *testing.T) {
	for p, want := range map[string]string{
		"/etc":               "/etc",
		"/etc/nginx":         "/etc",
		"/var":               "/var/run",
		"/var/lib":           "/var/lib/docker",
		"/var/lib/docker/v":  "/var/lib/docker",
		"/srv/exchange":      "",
		"/etcetera":          "",
		"/home/alice/shared": "",
	} {
		if got := systemFolder(p); got != want {
			t.Errorf("systemFolder(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestLevels(t *testing.T) {
	if c := capsOf("upload"); !c.Create || c.Download || c.Modify || !c.OwnOnly {
		t.Errorf("upload %+v", c)
	}
	if c := capsOf("read"); !c.Download || c.Create {
		t.Errorf("read %+v", c)
	}
	if c := capsOf("bogus"); c != (Caps{}) {
		t.Errorf("unknown level %+v", c)
	}
	// Read and Upload Only together download and upload, seeing everything.
	if c := capsOf("read").union(capsOf("upload")); !c.Download || !c.Create || c.OwnOnly || c.Modify {
		t.Errorf("read+upload %+v", c)
	}
	if c := (Caps{}).union(capsOf("upload")); !c.OwnOnly {
		t.Errorf("upload alone %+v", c)
	}
	if levelRank["manage"] <= levelRank["write"] || levelRank["write"] <= levelRank["read"] || levelRank["read"] <= levelRank["upload"] {
		t.Error("level order")
	}
}
