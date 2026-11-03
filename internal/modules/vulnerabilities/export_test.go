package vulnerabilities

import (
	"net/url"
	"testing"
)

// TestExportPath asks Docker 28 (API 1.48) and later for only the platform
// scanned, so the containerd image store does not export every platform of
// a multi-platform image; older APIs have no such parameter. Engines use at
// most API 1.47 otherwise, so the request names 1.48.
func TestExportPath(t *testing.T) {
	id := "sha256:828beaddf624"
	if got := exportPath("/v1.47", "1.47", id, "linux/amd64"); got != "/v1.47/images/sha256:828beaddf624/get" {
		t.Fatal(got)
	}
	for _, api := range []string{"1.48", "1.52"} {
		got := exportPath("/v1.47", api, id, "linux/arm64/v8")
		u, err := url.Parse(got)
		if err != nil || u.Path != "/v1.48/images/sha256:828beaddf624/get" || u.Query().Get("platform") != `{"architecture":"arm64","os":"linux","variant":"v8"}` {
			t.Fatal(api, got)
		}
	}
	if got := exportPath("/v1.47", "1.51", id, "/"); got != "/v1.47/images/sha256:828beaddf624/get" {
		t.Fatal(got)
	}
}
