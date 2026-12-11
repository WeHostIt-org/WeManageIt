package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestCloudToolsOnlyRead: the Cloud tools are marked read-only, send only
// GET requests through Core's API as the client, and are not offered to
// members.
func TestCloudToolsOnlyRead(t *testing.T) {
	var seen []string
	m := &Module{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" "+platform.CurrentUser(r).Username)
		w.Write([]byte(`{"servers":[]}`))
	})}
	for name := range cloudReads {
		found := false
		for _, tool := range management {
			if tool.Name == name {
				found = true
				if tool.Annotations["readOnlyHint"] != true {
					t.Errorf("%s is not marked read-only", name)
				}
			}
		}
		if !found {
			t.Errorf("%s is not offered", name)
		}
		if memberTools[name] {
			t.Errorf("%s is offered to members", name)
		}
	}
	req := httptest.NewRequest("POST", "/api/mcp", nil)
	req = req.WithContext(platform.WithUser(req.Context(), platform.User{ID: "u1", Username: "lee", Role: "admin"}))
	if _, err := m.call(req, "list_cloud_servers", map[string]any{"kind": "unmanaged"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.call(req, "list_cloud_findings", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != "GET /api/cloud/servers?kind=unmanaged lee" || !strings.HasPrefix(seen[1], "GET /api/cloud/findings ") {
		t.Fatal("calls:", seen)
	}
	member := httptest.NewRequest("POST", "/api/mcp", nil)
	member = member.WithContext(platform.WithUser(member.Context(), platform.User{ID: "u2", Username: "kim", Role: "viewer"}))
	if _, err := m.call(member, "list_cloud_servers", map[string]any{}); err == nil {
		t.Fatal("a member called a Cloud tool")
	}
}
