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
