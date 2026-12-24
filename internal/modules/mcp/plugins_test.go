package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPluginToolsReadOnly: a read-tier client may run a plugin's tools,
// which are read handlers, and no other plugin route.
func TestPluginToolsReadOnly(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/plugins/dev.example.proxy/tools/explain":   true,
		"/api/plugins/dev.example.proxy/tools/explain/x": false,
		"/api/plugins/dev.example.proxy/call/apply":      false,
		"/api/plugins/install":                           false,
	} {
		if readOnlyPost(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
	found := 0
	for _, s := range (&Module{}).catalog() {
		if s.Domain == "plugins" {
			found++
			if s.Tier != "read" || s.read == nil || s.exec != nil {
				t.Errorf("%s is not a read tool", s.Name)
			}
		}
	}
	if found != 2 || !ValidDomain("plugins") {
		t.Fatalf("%d plugin tools", found)
	}
}

// TestPluginToolMasks: secrets are masked in a tool's answer and in the
// error it gives instead.
func TestPluginToolMasks(t *testing.T) {
	key := "ghp_" + strings.Repeat("a1B2", 9)
	body := ""
	m := &Module{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	})}
	r := httptest.NewRequest("POST", "/mcp", nil)
	args := map[string]any{"plugin": "dev.example.proxy", "tool": "explain"}
	body = `{"result":{"rule":"` + key + `","router":"shop"}}`
	v, err := masked(runPluginTool)(m, r, args)
	if out, _ := json.Marshal(v); err != nil || strings.Contains(string(out), key) || !strings.Contains(string(out), "shop") {
		t.Errorf("answer: %s %v", out, err)
	}
	refused := 0
	m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refused > 0 {
			w.WriteHeader(refused)
		}
		w.Write([]byte(body))
	})
	body, refused = `{"error":"no answer with `+key+`"}`, 409
	var no apiError
	if _, err := masked(runPluginTool)(m, r, args); !errors.As(err, &no) || no.code != 409 || strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "no answer") {
		t.Errorf("refusal: %v", err)
	}
	refused = 0
	body = `{"error":"refused ` + key + `"}`
	if _, err := masked(runPluginTool)(m, r, args); err == nil || strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), "refused") {
		t.Errorf("error: %v", err)
	}
}
