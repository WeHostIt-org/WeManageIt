package observability

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestProfilesAgainstPyroscope pushes a real profile through Core into a
// running Pyroscope (WMI_E2E_PYROSCOPE, such as http://127.0.0.1:4040) and
// reads it back through Core's API, scoped.
func TestProfilesAgainstPyroscope(t *testing.T) {
	store := os.Getenv("WMI_E2E_PYROSCOPE")
	if store == "" {
		t.Skip("WMI_E2E_PYROSCOPE not set")
	}
	m, db := testModule(t)
	_, _ = db.Exec(context.Background(), `INSERT INTO environments VALUES($1,'web-a'),($2,'db-b')`, envA, envB)
	private, public := mux(m)
	m.Addons = func(context.Context) []AddonState {
		return []AddonState{{ID: "dep-p", Name: "pyroscope", Signal: "profiles", Installed: true, URL: store, State: "running"}}
	}
	// A CPU profile of this test burning CPU, unique per run.
	run := fmt.Sprintf("e2e-%d", time.Now().UnixNano())
	var buf bytes.Buffer
	if err := pprof.StartCPUProfile(&buf); err != nil {
		t.Fatal(err)
	}
	burn(400 * time.Millisecond)
	pprof.StopCPUProfile()

	serverTok := issue(t, m, []string{"profiles"}, envA, "")
	coreTok := issue(t, m, []string{"profiles"}, "", "")
	for _, tok := range []string{serverTok, coreTok} {
		body := pushWith([][2]string{{"__name__", "process_cpu"}, {"service_name", run}, {"wmi_environment", envB}}, buf.Bytes())
		if w := send(public, "POST", "/push.v1.PusherService/Push", tok, "application/proto", body); w.Code != 200 {
			t.Fatalf("push: %d %s", w.Code, w.Body)
		}
	}
	const cpu = "process_cpu:cpu:nanoseconds:cpu:nanoseconds"
	q := map[string]any{"profileType": cpu, "selector": `{service_name="` + run + `"}`, "from": "now-10m", "to": "now+1m"}
	flame := func(u platform.User, reach platform.Reach) (float64, string) {
		w := call(t, private, "POST", "/api/observe/profiles/flamegraph", q, u, reach)
		if w.Code != 200 {
			t.Fatalf("flamegraph: %d %s", w.Code, w.Body)
		}
		var fg struct {
			Nodes []struct{ Label string }
			Total float64
		}
		_ = json.Unmarshal(w.Body.Bytes(), &fg)
		names := []string{}
		for _, n := range fg.Nodes {
			names = append(names, n.Label)
		}
		return fg.Total, strings.Join(names, " ")
	}
	// Pyroscope makes pushes queryable within seconds.
	var total float64
	var names string
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		if total, names = flame(adminUser, nil); total > 0 {
			break
		}
	}
	if total == 0 || !strings.Contains(names, "burn") {
		t.Fatalf("admin flame graph total %v, functions %.300s", total, names)
	}
	// A viewer reaching server A sees its profile only, never Core's.
	viewerTotal, _ := flame(viewerUser, onlyA)
	if viewerTotal <= 0 || viewerTotal >= total {
		t.Fatalf("viewer total %v of admin's %v", viewerTotal, total)
	}
	if none, _ := flame(viewerUser, func(string, string) bool { return false }); none != 0 {
		t.Fatalf("viewer without servers sees %v", none)
	}
	// Types, labels, series and diff answer through Core.
	w := call(t, private, "GET", "/api/observe/profiles/types?from=now-10m", nil, adminUser, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), cpu) {
		t.Fatalf("types: %d %s", w.Code, w.Body)
	}
	w = call(t, private, "GET", "/api/observe/profiles/labels/wmi_environment/values?from=now-10m", nil, viewerUser, onlyA)
	if w.Code != 200 || strings.Contains(w.Body.String(), envB) {
		t.Fatalf("label values: %d %s", w.Code, w.Body)
	}
	w = call(t, private, "POST", "/api/observe/profiles/series", map[string]any{"profileType": cpu, "selector": q["selector"], "from": "now-10m", "to": "now+1m", "groupBy": []string{"wmi_environment"}}, adminUser, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), envA) {
		t.Fatalf("series: %d %.300s", w.Code, w.Body)
	}
	// The built-in data source answers Explore and dashboard panels.
	body := map[string]any{"from": "now-10m", "to": "now+1m", "queries": []map[string]any{
		{"refId": "A", "datasource": map[string]string{"uid": "wmi-profiles"}, "profileTypeId": cpu, "labelSelector": q["selector"]},
	}}
	w = call(t, private, "POST", "/api/observe/query", body, viewerUser, onlyA)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "flamegraph") || !strings.Contains(w.Body.String(), "burn") {
		t.Fatalf("data source query: %d %.500s", w.Code, w.Body)
	}
	side := map[string]string{"selector": q["selector"].(string), "from": "now-10m", "to": "now+1m"}
	w = call(t, private, "POST", "/api/observe/profiles/diff", map[string]any{"profileType": cpu, "baseline": side, "comparison": side}, viewerUser, onlyA)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "totalRight") {
		t.Fatalf("diff: %d %.300s", w.Code, w.Body)
	}
}

// burn keeps a CPU busy so the profile has a function to show.
func burn(d time.Duration) {
	sum := sha256.Sum256(nil)
	for end := time.Now().Add(d); time.Now().Before(end); {
		for i := 0; i < 1000; i++ {
			sum = sha256.Sum256(sum[:])
		}
	}
}
