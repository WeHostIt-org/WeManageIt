package fileshare

import "testing"

func TestHostnames(t *testing.T) {
	for in, want := range map[string]string{"Files.Example.COM.": "files.example.com", " files.bücher.example ": "files.xn--bcher-kva.example"} {
		if got, err := normalizeHost(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "1.2.3.4", "[::1]", "*.example.com", "a/b.com", "files.example.com:443", "localhost", "a..b", "-a.example.com", "files.123"} {
		if _, err := normalizeHost(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if !sameSite("files.example.com", "core.example.com") || sameSite("files.example.com", "core.example.org") || sameSite("a.github.io", "b.github.io") {
		t.Error("sameSite")
	}
	for path, want := range map[string]bool{"/files/": true, "/files-api/me": true, "/s/x": true, "/dav/a": true, "/assets/x.js": true,
		"/api/me": false, "/api/auth/login": false, "/scim/v2": false, "/filesx": false, "/": false} {
		if fileHostPath("GET", path) != want {
			t.Errorf("%s", path)
		}
	}
	if !fileHostPath("POST", "/api/auth/login") {
		t.Error("sign-in")
	}
}
