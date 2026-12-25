package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// workloadBodies are requests that deploy or run something, each with a
// password in every field that can hold one. All of them contain SECRET.
var workloadBodies = map[string]string{
	"POST /api/app-catalog/apps/{source}/{app}/install":                          `{"name":"keep","values":{"PASS":"SECRET"}}`,
	"POST /api/app-catalog/apps/{source}/{app}/review":                           `{"name":"keep","values":{"PASS":"SECRET"}}`,
	"POST /api/app-catalog/installations/{id}/update":                            `{"note":"keep","values":{"PASS":"SECRET"}}`,
	"POST /api/app-catalog/installations/{id}/update/review":                     `{"note":"keep","values":{"PASS":"SECRET"}}`,
	"POST /api/app-catalog/import":                                               `{"format":"keep","main":"PASSWORD=SECRET","compose":"PASSWORD=SECRET"}`,
	"POST /api/app-catalog/check":                                                `{"format":"keep","text":"PASSWORD: SECRET"}`,
	"PUT /api/app-catalog/apps":                                                  `{"format":"keep","text":"PASSWORD: SECRET"}`,
	"POST /api/tenant/apps/{source}/{app}/install":                               `{"name":"keep","values":{"PASS":"SECRET"}}`,
	"POST /api/environments/{id}/containers":                                     `{"name":"keep","env":["PASSWORD=SECRET"],"command":["--password=SECRET"],"args":["-e","PASSWORD=SECRET"]}`,
	"POST /api/environments/{id}/containers/{container}/replace":                 `{"name":"keep","env":["PASSWORD=SECRET"],"command":["--password=SECRET"],"args":["-e","PASSWORD=SECRET"]}`,
	"POST /api/environments/{id}/containers/{container}/exec":                    `{"user":"keep","command":"PASSWORD=SECRET psql","args":["PASSWORD=SECRET"]}`,
	"POST /api/swarms/{id}/services":                                             `{"name":"keep","env":["PASSWORD=SECRET"],"command":["SECRET"],"args":["SECRET"]}`,
	"PUT /api/swarms/{id}/services/{service}":                                    `{"name":"keep","env":["PASSWORD=SECRET"],"command":["SECRET"],"args":["SECRET"]}`,
	"POST /api/swarms/{id}/services/from-container":                              `{"name":"keep","deployment":{"env":["PASSWORD=SECRET"],"command":["SECRET"],"args":["SECRET"]}}`,
	"POST /api/swarms/{id}/stacks":                                               `{"name":"keep","compose":"environment: {PASSWORD: SECRET}","variables":{"PASS":"SECRET"}}`,
	"POST /api/stacks":                                                           `{"name":"keep","definition":"environment: [PASSWORD=SECRET]","configuration":{"envFile":"PASSWORD=SECRET","files":[{"name":"a.env","content":"PASSWORD=SECRET"}],"arguments":{"up":["SECRET"]},"commands":{"deploy":{"command":"SECRET","env":{"PASS":"SECRET"}}}}}`,
	"PUT /api/stacks/{id}":                                                       `{"name":"keep","definition":"environment: [PASSWORD=SECRET]","configuration":{"envFile":"PASSWORD=SECRET"}}`,
	"POST /api/tenant/servers/{id}/containers":                                   `{"name":"keep","env":["PASSWORD=SECRET"],"command":["SECRET"]}`,
	"POST /api/aci/connections/{id}/groups":                                      `{"name":"keep","containers":[{"env":{"PASS":"SECRET"},"secrets":{"X":"SECRET"},"command":["SECRET"]}]}`,
	"POST /api/builds":                                                           `{"name":"keep","args":{"PASS":"SECRET"},"secrets":{"X":"SECRET"},"flags":["--build-arg=SECRET"],"preBuild":"SECRET","dockerfileContent":"ENV PASSWORD=SECRET"}`,
	"PUT /api/builds/{id}":                                                       `{"name":"keep","args":{"PASS":"SECRET"}}`,
	"POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications":        `{"spec":{"name":"keep","env":[{"name":"PASSWORD","value":"SECRET"}],"command":["SECRET"],"args":["SECRET"]}}`,
	"PUT /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}":  `{"spec":{"name":"keep","env":[{"name":"PASSWORD","value":"SECRET"}]}}`,
	"POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview":        `{"name":"keep","values":"password: SECRET"}`,
	"POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases":       `{"name":"keep","values":"password: SECRET"}`,
	"PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}": `{"name":"keep","values":"password: SECRET"}`,
	"POST /api/environments/{id}/kubernetes/kubectl":                             `{"command":"keep","input":"stringData: {password: SECRET}"}`,
	"POST /api/fleets/deployments":                                               `{"name":"keep","compose":"PASSWORD=SECRET","variables":{"PASS":"SECRET"}}`,
	"PUT /api/fleets/deployments/{id}":                                           `{"name":"keep","compose":"PASSWORD=SECRET","variables":{"PASS":"SECRET"}}`,
	"POST /api/fleets/groups":                                                    `{"name":"keep","variables":{"PASS":"SECRET"}}`,
	"PUT /api/fleets/groups/{id}":                                                `{"name":"keep","variables":{"PASS":"SECRET"}}`,
	"POST /api/fleets/preview":                                                   `{"name":"keep","variables":{"PASS":"SECRET"}}`,
	"PUT /api/fleets/devices/{id}/variables":                                     `{"variables":{"keep":"SECRET"}}`,
	"POST /api/fleets/edge-jobs":                                                 `{"name":"keep","script":"PASSWORD=SECRET ./run"}`,
	"PUT /api/fleets/edge-jobs/{id}":                                             `{"name":"keep","script":"PASSWORD=SECRET ./run"}`,
	"POST /api/templates/deploy":                                                 `{"name":"keep","values":{"PASS":"SECRET"}}`,
	"POST /api/templates/{id}/preview":                                           `{"values":{"keep":"SECRET"}}`,
	"POST /api/terminals/{id}/execute":                                           `{"timeoutSeconds":7,"command":"PASSWORD=SECRET ./run"}`,
	"PUT /api/addons/{id}/installations/{installation}":                          `{"values":{"keep":"SECRET"}}`,
	"POST /api/backup-policies":                                                  `{"name":"keep","hooks":[{"command":"SECRET","args":["PASSWORD=SECRET"]}],"sources":[{"command":"SECRET","args":["SECRET"],"preExec":["SECRET"],"postExec":["SECRET"]}]}`,
	"PUT /api/backup-policies/{id}":                                              `{"name":"keep","hooks":[{"command":"SECRET","args":["PASSWORD=SECRET"]}],"sources":[{"command":"SECRET","args":["SECRET"],"preExec":["SECRET"],"postExec":["SECRET"]}]}`,
	"POST /api/backup-policies/review":                                           `{"name":"keep","hooks":[{"command":"SECRET","args":["PASSWORD=SECRET"]}],"sources":[{"command":"SECRET","args":["SECRET"],"preExec":["SECRET"],"postExec":["SECRET"]}]}`,
	"POST /api/backup-policies/preview":                                          `{"environmentId":"keep","sources":[{"command":"SECRET","args":["SECRET"]}]}`,
	"POST /api/actions":                                                          `{"runtime":"keep","settings":{"env":{"PASS":"SECRET"},"command":"PASSWORD=SECRET ./run"}}`,
	"PUT /api/actions/{id}":                                                      `{"runtime":"keep","settings":{"env":{"PASS":"SECRET"},"command":"PASSWORD=SECRET ./run"}}`,
	"PUT /api/actions/{id}/draft":                                                `{"runtime":"keep","settings":{"env":{"PASS":"SECRET"},"command":"PASSWORD=SECRET ./run"}}`,
	"POST /api/action-dependencies":                                              `{"runtime":"keep","settings":{"env":{"PASS":"SECRET"},"command":"PASSWORD=SECRET ./run"}}`,
	"POST /api/checkouts":                                                        `{"name":"keep","env":{"PASS":"SECRET"},"command":"SECRET","onClone":"SECRET","onPull":"SECRET"}`,
	"PUT /api/checkouts/{id}":                                                    `{"name":"keep","env":{"PASS":"SECRET"},"command":"SECRET","onClone":"SECRET","onPull":"SECRET"}`,
	"POST /api/checkouts/{id}/{action}":                                          `{"command":"PASSWORD=SECRET git clean"}`,
}

func TestAuditKeepsNoWorkloadSecrets(t *testing.T) {
	for route, body := range workloadBodies {
		var in any
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		out, _ := json.Marshal(platform.RedactRoute(route, in))
		if strings.Contains(string(out), "SECRET") {
			t.Errorf("%s: %s", route, out)
		}
		if strings.Contains(body, "keep") && !strings.Contains(string(out), "keep") {
			t.Errorf("%s: the rest of the body was not kept: %s", route, out)
		}
	}
}

// TestAuditWorkloadEntries checks the stored trail: a request is stored
// without its environment, command and arguments, and entries an earlier
// version stored with them are redacted at the next start.
func TestAuditWorkloadEntries(t *testing.T) {
	f := newInfraFixture(t, "auditworkloads", nil)
	db := f.app.Audit.DB
	stored := func() string {
		t.Helper()
		var text string
		if err := db.QueryRow(f.ctx, `SELECT COALESCE(string_agg(details::text,' '),'') FROM audit WHERE action='api.request'`).Scan(&text); err != nil {
			t.Fatal(err)
		}
		return text
	}
	body := map[string]any{"name": "marker-new", "image": "nginx:1", "env": []string{"PASSWORD=SECRET"}, "command": []string{"--password=SECRET"}, "args": []string{"PASSWORD=SECRET"}}
	f.call(f.admin, "POST", "/api/environments/missing/containers", body, 400)
	f.call(f.admin, "POST", "/api/environments/missing/containers/web/replace", body, 400)
	if s := stored(); strings.Contains(s, "SECRET") || strings.Count(s, "marker-new") != 2 {
		t.Fatalf("stored entries: %s", s)
	}

	for route, body := range workloadBodies {
		details := fmt.Sprintf(`{"route":%q,"body":%s}`, route, body)
		if _, err := db.Exec(f.ctx, `INSERT INTO audit(actor,action,resource,outcome,category,details) VALUES('ada','api.request',$1,'success','request',$2::jsonb)`, route, details); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.app.Audit.Seal(f.ctx); err != nil {
		t.Fatal(err)
	}
	// What the version before this rule left behind.
	if _, err := db.Exec(f.ctx, `UPDATE audit_settings SET redaction_version=3`); err != nil {
		t.Fatal(err)
	}
	if n, err := f.app.Audit.Reredact(f.ctx); err != nil || n != len(workloadBodies) {
		t.Fatalf("%d entries redacted, %v", n, err)
	}
	if s := stored(); strings.Contains(s, "SECRET") {
		t.Fatalf("still stored: %s", s)
	}
	if v, err := f.app.Audit.Verify(f.ctx); err != nil || !v.OK {
		t.Fatalf("%+v %v", v, err)
	}
}
