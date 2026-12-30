package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/bundle"
)

const sourcesBundle = `apiVersion: observe.wemanageit/v1
datasources:
  - uid: prod-prometheus
    name: Production Prometheus
    kind: prometheus
    url: https://prometheus.example.com
    isDefault: true
    users: [viewer]
    settings: {httpMethod: POST}
    secrets:
      basicAuthPassword: {env: OBSERVE_SECRET_PROM}
folders:
  - {uid: team, title: Team}
dashboards:
  - uid: api
    folder: team
    file: dashboards/api.json
rules:
  - folder: team
    file: rules/api.yml
    datasources: {}
`

func TestProvisionSources(t *testing.T) {
	m, db := testModule(t)
	h, _ := mux(m)
	ctx := context.Background()
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS users(id uuid PRIMARY KEY, username text NOT NULL, role text NOT NULL DEFAULT 'viewer', status text NOT NULL DEFAULT 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username) VALUES('00000000-0000-0000-0000-0000000000f1','viewer')`); err != nil {
		t.Fatal(err)
	}
	const folder = "11111111-2222-3333-4444-555555555555"
	var gotDash string
	m.ProvisionDashboards = func(_ context.Context, _ platform.User, _ string, f []bundle.Folder, d []bundle.Dashboard, dry bool) ([]ProvisionChange, map[string]string, error) {
		out, ids := []ProvisionChange{}, map[string]string{}
		for _, x := range f {
			ids[x.UID] = folder
			out = append(out, ProvisionChange{Kind: "folder", Name: x.Title, Action: "create"})
		}
		for _, x := range d {
			gotDash = string(x.Dashboard)
		}
		return out, ids, nil
	}
	t.Setenv("OBSERVE_SECRET_PROM", "s3cret")
	t.Setenv("MASTER_KEY", "core")
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("dashboards/api.json", `{"name":"API"}`)
	write("rules/api.yml", "groups:\n  - name: api\n    rules:\n      - {alert: HighLoad, expr: load > 5}\n")
	write("observe.yaml", sourcesBundle)
	m.provisionFiles(ctx, dir)
	s, err := m.source(ctx, "prod-prometheus")
	if err != nil || s.Provisioned != "file:observe.yaml" || !s.IsDefault || len(s.Users) != 1 || !s.Secrets["basicAuthPassword"] {
		t.Fatalf("%+v %v", s, err)
	}
	if plain, _, err := m.Vault.OpenFor(sealPurpose+".basicAuthPassword", s.ID, s.sealed["basicAuthPassword"]); err != nil || plain != "s3cret" {
		t.Fatal(plain, err)
	}
	if gotDash != `"{\"name\":\"API\"}"` {
		t.Fatal(gotDash)
	}
	list, err := m.loadRules(ctx, "", []any{}...)
	if err != nil || len(list) != 1 || list[0].Group.FolderID != folder {
		t.Fatalf("%+v %v", list, err)
	}
	// Again: nothing changes. A new password does.
	m.provisionFiles(ctx, dir)
	if s2, _ := m.source(ctx, "prod-prometheus"); s2.Version != s.Version {
		t.Fatalf("version %d to %d", s.Version, s2.Version)
	}
	t.Setenv("OBSERVE_SECRET_PROM", "")
	write("pw", "n3w\n")
	t.Setenv("OBSERVE_SECRET_PROM_FILE", filepath.Join(dir, "pw"))
	m.provisionFiles(ctx, dir)
	s, _ = m.source(ctx, "prod-prometheus")
	if plain, _, _ := m.Vault.OpenFor(sealPurpose+".basicAuthPassword", s.ID, s.sealed["basicAuthPassword"]); plain != "n3w" {
		t.Fatal(plain)
	}
	// Read-only elsewhere.
	if w := call(t, h, "PUT", "/api/observe/datasources/prod-prometheus", DatasourceInput{Name: "Mine", Version: s.Version}, adminUser, nil); w.Code != 409 {
		t.Errorf("changed: %d", w.Code)
	}
	if w := call(t, h, "DELETE", "/api/observe/datasources/prod-prometheus", nil, adminUser, nil); w.Code != 409 {
		t.Errorf("deleted: %d", w.Code)
	}

	// What a bundle may not hold.
	one := func(extra string) string {
		return "apiVersion: observe.wemanageit/v1\ndatasources:\n  - {uid: x, name: X, kind: prometheus, url: 'https://x.example.com'" + extra + "}\n"
	}
	post := func(path, text string) (int, string) {
		w := call(t, h, "POST", "/api/observe/provisioning/"+path, ProvisionInput{Source: "git:b", Content: text}, adminUser, nil)
		return w.Code, w.Body.String()
	}
	for text, want := range map[string]string{
		one(", secrets: {basicAuthPassword: {env: MASTER_KEY}}"):                                "env must begin with OBSERVE_SECRET_",
		one(", secrets: {basicAuthPassword: {env: OBSERVE_SECRET_NONE}}"):                       "is not set on the server",
		one(", secrets: {nope: {value: a}}"):                                                    "not a credential field",
		one(", groups: [nobody]"):                                                               "no group named nobody",
		one(", viaAgent: nowhere"):                                                              "no server named nowhere",
		strings.Replace(one(""), "uid: x", "uid: wmi-x", 1):                                     "not beginning with wmi-",
		strings.Replace(one(""), "uid: x", "uid: prod-prometheus", 1):                           "is not from this source",
		strings.Replace(one(""), "name: X", "name: Production Prometheus", 1):                   "has this name",
		"apiVersion: observe.wemanageit/v1\nrules:\n  - {folder: zzz, content: 'groups: []'}\n": "no folder with the uid zzz",
		"apiVersion: observe.wemanageit/v1\nrules:\n  - {file: rules/api.yml}\n":                "only bundles in OBSERVE_PROVISIONING_DIR",
	} {
		if code, out := post("plan", text); !strings.Contains(out, want) {
			t.Errorf("%s: %d %s", want, code, out)
		}
	}
	// A file cannot lead out of the directory.
	if _, err := readBeside(dir, "../"+filepath.Base(dir)+"/pw"); err == nil {
		t.Error("read outside the directory")
	}

	// A rule on a source that the same bundle adds can be planned.
	graf := one("") + `rules:
  - format: grafana
    content: |
      apiVersion: 1
      groups:
        - {name: g, folder: f, interval: 1m, rules: [{uid: r1, title: R, condition: C, for: 1m, data: [{refId: A, datasourceUid: x, relativeTimeRange: {from: 600, to: 0}, model: {refId: A, expr: up}}, {refId: C, datasourceUid: __expr__, model: {refId: C, type: threshold, expression: A, conditions: [{evaluator: {type: gt, params: [1]}}]}}]}]}
    datasources: {x: x}
`
	if code, out := post("plan", graf); code != 200 || strings.Contains(out, `"error"`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := post("apply", graf); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	// Dropping the source while a rule still reads it is refused.
	i := strings.Index(graf, "rules:")
	if code, out := post("apply", "apiVersion: observe.wemanageit/v1\n"+graf[i:]); code != 409 || !strings.Contains(out, "no longer has the data source") {
		t.Errorf("%d %s", code, out)
	}

	// Credentials and private access need a recent sign-in; a key has none.
	asked := 0
	m.Recent = func(w http.ResponseWriter, r *http.Request) bool {
		asked++
		platform.Error(w, 403, "Confirm it's you")
		return false
	}
	if code, _ := post("apply", one(", allowPrivate: true")); code != 403 || asked != 1 {
		t.Errorf("private: %d, asked %d", code, asked)
	}
	if code, _ := post("apply", one("")); code != 200 || asked != 1 {
		t.Errorf("plain: %d, asked %d", code, asked)
	}
	body, _ := json.Marshal(ProvisionInput{Source: "git:b", Content: one(", secrets: {basicAuthPassword: {value: a}}")})
	req, _ := http.NewRequestWithContext(platform.WithUser(ctx, adminUser), "POST", "/api/observe/provisioning/apply", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer x")
	if w := serve(h, req); w.Code != 403 || !strings.Contains(w.Body.String(), "API key") || asked != 1 {
		t.Errorf("key: %d %s", w.Code, w.Body)
	}
	// The bundle that drops it removes it.
	if code, _ := post("apply", "apiVersion: observe.wemanageit/v1\n"); code != 200 {
		t.Error(code)
	}
	if _, err := m.source(ctx, "x"); err == nil {
		t.Error("the dropped source is still there")
	}
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
