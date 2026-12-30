package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestCloudPropose: a proposal only ever has Cloud check a change, shows
// the person its price and the page to make it on, and changes nothing once
// they agree.
func TestCloudPropose(t *testing.T) {
	var seen []string
	print := "f1"
	m := &Module{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Write([]byte(`{"name":"node-1"}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var in map[string]any
		_ = json.Unmarshal(raw, &in)
		if in["check"] != true {
			t.Errorf("not a check: %s %s", r.URL.Path, raw)
		}
		seen = append(seen, r.URL.Path+" "+string(raw))
		w.Write([]byte(`{"state":"checked","label":"Resize cloud server node-1 to cx32","monthly":"6.80","currency":"EUR","fingerprint":"` + print + `"}`))
	})}
	req := httptest.NewRequest("POST", "/api/mcp", nil)
	req = req.WithContext(platform.WithUser(req.Context(), platform.User{ID: "u1", Role: "admin"}))
	var s spec
	for _, x := range m.cloudTools() {
		if x.Name == "wmi_cloud_propose" {
			s = x
		} else if x.Tier != "read" || x.exec != nil {
			t.Errorf("%s is not a read tool", x.Name)
		}
	}
	if s.Tier != "propose" {
		t.Fatal("proposing is not a propose tool")
	}
	for _, a := range []map[string]any{{"change": "resize", "server": "s1", "type": "cx32"}, {"change": "erase", "server": "s1", "why": "x"}, {"change": "resize", "server": "s1", "why": "x"}, {"change": "create", "connection": "c", "name": "n", "why": "x"}} {
		if _, err := s.ask(m, req, a); err == nil {
			t.Errorf("asked with %v", a)
		}
	}
	a := map[string]any{"change": "resize", "server": "s1", "type": "cx32", "why": "It is short of memory"}
	in, err := s.ask(m, req, a)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"to cx32", "6.80 EUR", "short of memory", "changes nothing", "/#Cloud?server=s1"} {
		if !strings.Contains(in.Summary, w) {
			t.Errorf("the summary lacks %q:\n%s", w, in.Summary)
		}
	}
	print = "f2"
	out, err := s.exec(m, req, a)
	if err != nil {
		t.Fatal(err)
	}
	if o := out.(map[string]any); o["changed"] != false || o["stillTheSame"] != false {
		t.Fatalf("agreed: %v", o)
	}
	if len(seen) != 2 || !strings.HasPrefix(seen[0], "/api/cloud/servers/s1/change ") {
		t.Fatal("calls:", seen)
	}
	// A read tool's request may check a change, never make it.
	ro := readOnlyRequest(req)
	for _, body := range []any{nil, map[string]any{}, map[string]any{"check": false}, map[string]any{"check": "true"}} {
		if err := m.api(ro, "POST", "/api/cloud/servers/s1/destroy", body, nil); err == nil {
			t.Errorf("a read tool sent %v", body)
		}
	}
	if err := m.api(ro, "POST", "/api/cloud/pools", map[string]any{"check": true}, nil); err == nil {
		t.Error("a read tool added a pool")
	}
}
