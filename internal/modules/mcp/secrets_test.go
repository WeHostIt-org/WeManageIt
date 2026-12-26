package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestSecretsTools: AI reads metadata only, with GET, and what looks like a
// secret in it is masked. There is no tool to reveal, change or rotate one.
func TestSecretsTools(t *testing.T) {
	const planted = "AKIAZ7Q3M5K9T2WXYB4D"
	var asked []string
	m := &Module{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"items":[{"name":"DB_PASSWORD","purpose":"was ` + planted + `"}]}`))
	})}
	r := httptest.NewRequest("POST", "/api/mcp", nil)
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "ada", Role: "admin"}))
	want := map[string]string{"wmi_secrets_list": "GET /api/secrets", "wmi_secrets_usage": "GET /api/secrets/usages", "wmi_secrets_exposures": "GET /api/secret-exposures", "wmi_secrets_commits": "GET /api/secret-commits"}
	found := 0
	for _, s := range m.catalog() {
		if s.Domain != "secrets" {
			continue
		}
		found++
		if s.Tier != "read" || s.read == nil || s.ask != nil || s.exec != nil || s.Annotations["readOnlyHint"] != true {
			t.Errorf("%s is not a read tool", s.Name)
			continue
		}
		asked = nil
		out, err := s.read(m, r, map[string]any{})
		b, _ := json.Marshal(out)
		if err != nil || len(asked) != 1 || asked[0] != want[s.Name] || !strings.Contains(string(b), "DB_PASSWORD") {
			t.Errorf("%s: %v %v %s", s.Name, err, asked, b)
		}
		if strings.Contains(string(b), planted) {
			t.Errorf("%s passes on what looks like a secret", s.Name)
		}
	}
	if found != len(want) {
		t.Fatalf("%d secrets tools", found)
	}
}
