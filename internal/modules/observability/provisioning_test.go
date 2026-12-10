package observability

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testBundle = `apiVersion: observe.wemanageit/v1
timeIntervals:
  - name: Weekends
    time_intervals:
      - weekdays: ["saturday", "sunday"]
policies:
  receivers: ["aaaaaaaa-0000-0000-0000-000000000001"]
  routes:
    - matchers: [{label: team, op: "=", value: db}]
      receivers: ["aaaaaaaa-0000-0000-0000-000000000002"]
      mute_time_intervals: [Weekends]
rules:
  - format: prometheus
    content: |
      groups:
        - name: provisioned
          rules:
            - alert: HighLoad
              expr: load > 5
              for: 1m
`

func TestProvisioning(t *testing.T) {
	if _, err := ParseBundle("apiVersion: nope"); err == nil {
		t.Fatal("accepted a wrong apiVersion")
	}
	if _, err := ParseBundle("apiVersion: observe.wemanageit/v1\nextra: 1"); err == nil {
		t.Fatal("accepted an unknown field")
	}
	m, _ := testModule(t)
	h, _ := mux(m)
	in := ProvisionInput{Source: "git:infra/observe", Content: testBundle}
	// Only administrators.
	if w := call(t, h, "POST", "/api/observe/provisioning/plan", in, operatorUser, nil); w.Code != 403 {
		t.Fatalf("operator planned: %d", w.Code)
	}
	if w := call(t, h, "POST", "/api/observe/provisioning/apply", ProvisionInput{Source: "file:x", Content: testBundle}, adminUser, nil); w.Code != 400 {
		t.Fatalf("file: source through the API: %d", w.Code)
	}
	var res ProvisionResult
	w := call(t, h, "POST", "/api/observe/provisioning/plan", in, adminUser, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.Applied || len(res.Errors) != 0 || len(res.Changes) != 3 {
		t.Fatalf("plan: %d %s", w.Code, w.Body)
	}
	if w := call(t, h, "GET", "/api/observe/time-intervals", nil, viewerUser, nil); strings.Contains(w.Body.String(), "Weekends") {
		t.Fatal("a plan changed something")
	}
	w = call(t, h, "POST", "/api/observe/provisioning/apply", in, adminUser, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || !res.Applied || len(res.Errors) != 0 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	// Applying again changes nothing but the rule's update.
	w = call(t, h, "POST", "/api/observe/provisioning/plan", in, adminUser, nil)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	for _, c := range res.Changes {
		if c.Kind != "rule" && c.Action != "unchanged" {
			t.Fatalf("second plan: %+v", res.Changes)
		}
	}
	// Provisioned items are read-only.
	var ivs []TimeInterval
	_ = json.Unmarshal(call(t, h, "GET", "/api/observe/time-intervals", nil, viewerUser, nil).Body.Bytes(), &ivs)
	if len(ivs) != 1 || ivs[0].ProvisionedFrom != "git:infra/observe" {
		t.Fatalf("%+v", ivs)
	}
	if w := call(t, h, "DELETE", "/api/observe/time-intervals/"+ivs[0].ID, nil, operatorUser, nil); w.Code != 409 {
		t.Fatalf("deleted a provisioned interval: %d", w.Code)
	}
	if w := call(t, h, "PUT", "/api/observe/policies", PolicyTree{Version: 1}, operatorUser, nil); w.Code != 409 {
		t.Fatalf("changed a provisioned tree: %d", w.Code)
	}
	var rules []Rule
	_ = json.Unmarshal(call(t, h, "GET", "/api/observe/rules", nil, viewerUser, nil).Body.Bytes(), &rules)
	if len(rules) != 1 || rules[0].Provisioned != "git:infra/observe" {
		t.Fatalf("rules %+v", rules)
	}
	if w := call(t, h, "DELETE", "/api/observe/rules/"+rules[0].UID, nil, operatorUser, nil); w.Code != 409 {
		t.Fatalf("deleted a provisioned rule: %d", w.Code)
	}
	// Another source cannot take them over.
	other := ProvisionInput{Source: "git:elsewhere", Content: testBundle}
	if w := call(t, h, "POST", "/api/observe/provisioning/apply", other, adminUser, nil); w.Code != 409 {
		t.Fatalf("other source: %d %s", w.Code, w.Body)
	}
	// A bundle that drops everything removes what it made.
	empty := ProvisionInput{Source: "git:infra/observe", Content: "apiVersion: observe.wemanageit/v1\n"}
	if w := call(t, h, "POST", "/api/observe/provisioning/apply", empty, adminUser, nil); w.Code != 200 {
		t.Fatalf("empty: %d %s", w.Code, w.Body)
	}
	_ = json.Unmarshal(call(t, h, "GET", "/api/observe/rules", nil, viewerUser, nil).Body.Bytes(), &rules)
	ivs = nil
	_ = json.Unmarshal(call(t, h, "GET", "/api/observe/time-intervals", nil, viewerUser, nil).Body.Bytes(), &ivs)
	tree, _, _ := m.loadPolicies(context.Background())
	if len(rules) != 0 || len(ivs) != 0 || tree.active() || tree.ProvisionedFrom != "" {
		t.Fatalf("left behind: %d rules, %d intervals, tree %+v", len(rules), len(ivs), tree)
	}

	// Files in a directory apply with the source file:<name>.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "observe.yaml"), []byte(testBundle), 0o600); err != nil {
		t.Fatal(err)
	}
	m.provisionFiles(context.Background(), dir)
	tree, _, _ = m.loadPolicies(context.Background())
	if tree.ProvisionedFrom != "file:observe.yaml" {
		t.Fatalf("file tree: %+v", tree)
	}
}
