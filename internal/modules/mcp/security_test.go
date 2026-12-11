package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestSecurityTools: the security tools are listed read-only for
// administrators and not for workspace members, call only GET routes as the
// client, pass their filters on and check their arguments.
func TestSecurityTools(t *testing.T) {
	var calls []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("%s %s changes something", r.Method, r.URL)
		}
		if u := platform.CurrentUser(r); u.ID != "u1" {
			t.Errorf("called as %+v", u)
		}
		calls = append(calls, r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/actions", "/api/flows", "/api/detections/hits":
			w.Write([]byte(`[]`))
		case "/api/cases/7":
			w.Write([]byte(`{"number":7,"title":"Brute force"}`))
		case "/api/detections/hits/9":
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"No such hit"}`))
		default:
			w.Write([]byte(`{"ok":true}`))
		}
	})
	m := &Module{API: api}
	req := func(role string) *http.Request {
		r := httptest.NewRequest("POST", "/api/mcp", nil)
		return r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Role: role}))
	}
	tools, err := m.tools(req("admin"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, tl := range tools {
		listed[tl.Name] = true
		if securityToolNames[tl.Name] && (tl.Annotations["readOnlyHint"] != true || tl.Annotations["destructiveHint"] != false) {
			t.Errorf("%s is not marked read-only", tl.Name)
		}
	}
	for name := range securityToolNames {
		if !listed[name] {
			t.Errorf("%s not listed", name)
		}
	}
	if len(securityToolNames) != 9 {
		t.Fatalf("%d security tools", len(securityToolNames))
	}
	tools, _ = m.tools(req("viewer"))
	for _, tl := range tools {
		if securityToolNames[tl.Name] {
			t.Fatalf("members get %s", tl.Name)
		}
	}
	if _, err := m.call(req("viewer"), "list_detection_hits", nil); err != errUnknownTool {
		t.Fatalf("member call: %v", err)
	}

	calls = nil
	out, err := m.call(req("admin"), "list_detection_hits", map[string]any{"severity": "high", "limit": float64(20), "status": "open"})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(out); string(b) != `{"count":0,"items":[]}` {
		t.Fatalf("hits %s", b)
	}
	if out, err = m.call(req("admin"), "get_security_case", map[string]any{"case": "#7"}); err != nil || out.(map[string]any)["title"] != "Brute force" {
		t.Fatalf("case %v %v", out, err)
	}
	if _, err = m.call(req("admin"), "get_security_case", map[string]any{"case": float64(7)}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.call(req("admin"), "get_detection_hit", map[string]any{"id": "9"}); err == nil || err.Error() != "No such hit" {
		t.Fatalf("missing hit: %v", err)
	}
	for _, name := range []string{"security_overview", "list_detection_rules", "security_coverage", "list_secret_findings", "list_security_cases"} {
		if _, err = m.call(req("admin"), name, map[string]any{}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err = m.call(req("admin"), "security_digest", map[string]any{"days": float64(30)}); err != nil {
		t.Fatal(err)
	}
	want := []string{"/api/detections/hits?limit=20&severity=high&status=open", "/api/cases/7", "/api/cases/7", "/api/detections/hits/9",
		"/api/detections", "/api/detections/rules", "/api/detections/coverage", "/api/secret-scanning/findings?", "/api/cases?",
		"/api/security-reports/digest?days=30"}
	if strings.Join(calls, " ") != strings.Join(want, " ") {
		t.Fatalf("calls\n%v\nwant\n%v", calls, want)
	}
	for _, bad := range []struct {
		name string
		a    map[string]any
	}{
		{"list_detection_hits", map[string]any{"limit": float64(900)}},
		{"list_detection_hits", map[string]any{"limit": 2.5}},
		{"get_detection_hit", map[string]any{}},
		{"get_detection_hit", map[string]any{"id": "x"}},
		{"get_security_case", map[string]any{}},
		{"security_digest", map[string]any{"days": float64(14)}},
	} {
		if _, err := m.call(req("admin"), bad.name, bad.a); err == nil {
			t.Fatalf("%s %v passed", bad.name, bad.a)
		}
	}
}
