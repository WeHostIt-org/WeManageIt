package plugins

import (
	"strings"
	"testing"
)

// TestRuntimeRequestHeader: Core's Security middleware refuses a POST to
// /api/ without X-WMI-Request, bearer token or not, so the runtime's relay
// requests and ctx.wmi calls must send it. Without it every request to a
// host with a Core-held credential failed against a running Core with
// "Missing request protection header"; tests that mount the relay alone did
// not see it.
func TestRuntimeRequestHeader(t *testing.T) {
	relay := strings.Index(wrapper, `"/api/plugin-runtime/relay"`)
	if relay < 0 || !strings.Contains(wrapper[relay:relay+300], `"X-WMI-Request": "1"`) {
		t.Fatal("the relay request does not send X-WMI-Request")
	}
	if !strings.Contains(wrapper, `const headers = { "Authorization": "Bearer " + core.token, "X-WMI-Request": "1" };`) {
		t.Fatal("ctx.wmi calls do not send X-WMI-Request")
	}
}
