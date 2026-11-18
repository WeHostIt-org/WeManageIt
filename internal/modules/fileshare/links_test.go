package fileshare

import (
	"net/http"
	"strings"
	"testing"
)

func TestCapLockTimeout(t *testing.T) {
	for in, want := range map[string]string{"": "Second-600", "Infinite": "Second-600", "Second-30": "Second-30", "Second-99999999999999": "Second-600", "Infinite, Second-4100000000": "Second-600", "Second-x": "Second-600"} {
		r, _ := http.NewRequest("LOCK", "/dav/x", nil)
		if in != "" {
			r.Header.Set("Timeout", in)
		}
		capLockTimeout(r)
		if got := r.Header.Get("Timeout"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestLinkNeeds(t *testing.T) {
	read, upload, write := Access{Caps: capsOf("read")}, Access{Caps: capsOf("upload")}, Access{Caps: capsOf("write")}
	files, drop, both, one := Link{Kind: "files", Target: "folder"}, Link{Kind: "dropbox", Target: "folder"}, Link{Kind: "files", Target: "folder", AllowUpload: true}, Link{Kind: "files", Target: "file"}
	if !linkNeeds(files, read) || linkNeeds(drop, read) || linkNeeds(both, read) || !linkNeeds(one, read) {
		t.Fatal("read")
	}
	if linkNeeds(files, upload) || !linkNeeds(drop, upload) || linkNeeds(both, upload) {
		t.Fatal("upload")
	}
	if !linkNeeds(both, write) || !linkNeeds(drop, write) {
		t.Fatal("write")
	}
}

func TestLinkTokens(t *testing.T) {
	a, da := newLinkToken()
	b, _ := newLinkToken()
	if a == b || !strings.HasPrefix(a, "wms_") || len(a) != 4+43 || len(da) != 32 || string(linkDigest(a)) != string(da) {
		t.Fatalf("%s %s", a, b)
	}
	v := &linkView{Link: Link{Path: "/docs", Target: "folder"}}
	for in, want := range map[string]string{"/": "/docs", "/../..": "/docs", "/a/../b": "/docs/b"} {
		if got, err := v.inside(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	f := &linkView{Link: Link{Path: "/docs/plan.txt", Target: "file"}}
	if got, _ := f.inside(""); got != "/docs/plan.txt" {
		t.Fatal(got)
	}
	if _, err := f.inside("/other.txt"); err == nil {
		t.Fatal("file link opened another file")
	}
}
