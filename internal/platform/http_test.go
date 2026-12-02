package platform

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDuplicateKeys(t *testing.T) {
	for _, body := range []string{
		`{"environmentId":"a","EnvironmentId":"b"}`,
		`{"a":1,"a":2}`,
		`{"serverId":"a","ſerverId":"b"}`,
		`{"x":{"name":"a","NAME":"b"}}`,
		`{"x":[1,{"k":1,"K":2}]}`,
	} {
		if !DuplicateKeys([]byte(body)) {
			t.Errorf("missed %s", body)
		}
	}
	for _, body := range []string{
		`{"a":"A","b":{"a":1},"c":[{"a":1},{"a":2}]}`,
		`{"a":"b","b":"a"}`,
		`[{"a":1},{"a":1}]`,
		`not json`,
		``,
	} {
		if DuplicateKeys([]byte(body)) {
			t.Errorf("flagged %s", body)
		}
	}
}

// Decode refuses a body that names a field twice in any letter case,
// which encoding/json would otherwise resolve to the last one.
func TestDecodeRefusesCaseVariantKeys(t *testing.T) {
	var in struct {
		EnvironmentID string `json:"environmentId"`
	}
	w := httptest.NewRecorder()
	if Decode(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"environmentId":"a","EnvironmentId":"b"}`)), &in) || w.Code != 400 {
		t.Fatal(w.Code, in)
	}
	if !Decode(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"EnvironmentId":"b"}`)), &in) || in.EnvironmentID != "b" {
		t.Fatal(in)
	}
	w = httptest.NewRecorder()
	if Decode(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"environmentId":"a"} {}`)), &in) || w.Code != 400 {
		t.Fatal("trailing value accepted")
	}
}

// TestErrorRequestID keeps the error shape and adds request_id when the
// response has an X-Request-ID.
func TestErrorRequestID(t *testing.T) {
	rec := httptest.NewRecorder()
	Error(rec, 404, "Not found")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"Not found"}` {
		t.Errorf("without an ID: %s", got)
	}
	rec = httptest.NewRecorder()
	rec.Header().Set(RequestIDHeader, "abcd-1234")
	Error(rec, 500, "Broken")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"Broken","request_id":"abcd-1234"}` || rec.Code != 500 {
		t.Errorf("with an ID: %d %s", rec.Code, got)
	}
	for id, ok := range map[string]bool{"abcd1234": true, "0f8c2a3e-1b2c-4d5e-8f90-123456789abc": true, "a_b-C_d-": true, "short": false,
		"has space here": false, "new\nline1234": false, strings.Repeat("a", 65): false, "dots.are.no": false, "": false} {
		if ValidRequestID(id) != ok {
			t.Errorf("ValidRequestID(%q) != %v", id, ok)
		}
	}
	if !ValidRequestID(ID()) {
		t.Error("generated IDs must be valid")
	}
}
