package work

import (
	"net/http"
	"testing"
)

// TestPublishGates: publishing a workflow asks for a recent sign-in and is
// refused during a change freeze (or when the freeze needs an approval);
// an edition without the Change Calendar does not stop it.
func TestPublishGates(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	outcome := "block"
	answer := 200
	h.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/changes/check" {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(answer)
		w.Write([]byte(`{"outcome":"` + outcome + `","reason":"Quarter-end freeze"}`))
	})
	recent := false
	h.m.StepUp = func(w http.ResponseWriter, r *http.Request) bool {
		if !recent {
			w.WriteHeader(403)
		}
		return recent
	}
	wf := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Gated"}, 201))
	h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 403)
	recent = true
	if body := string(h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 409)); !contains(body, "Quarter-end freeze") {
		t.Fatalf("freeze: %s", body)
	}
	outcome = "approval"
	h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 409)
	answer = 500
	h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 409)
	answer = 404
	h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 200)
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
