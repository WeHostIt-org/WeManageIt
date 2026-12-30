package observability

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/snmp"
	"wemanageit/internal/snmp/snmptest"
)

func snmpInput(address string, kv ...any) map[string]any {
	out := map[string]any{"name": "Core Switch", "address": address, "reader": "core", "signIn": map[string]any{"version": "2c"}, "community": "ops-community",
		"groups": []string{"system", "interfaces"}, "intervalSeconds": 10, "allowPrivate": true, "environmentId": envA, "enabled": true}
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] == nil {
			delete(out, kv[i].(string))
		} else {
			out[kv[i].(string)] = kv[i+1]
		}
	}
	return out
}

// Core reads a device: refused without a step-up, tried without storing,
// kept as labelled metrics, its community bound to the address it was
// entered for, and failing when the device stops answering. (WMI-1651)
func TestSNMPDevice(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	recent := false
	m.Recent = func(w http.ResponseWriter, _ *http.Request) bool {
		if !recent {
			w.WriteHeader(403)
		}
		return recent
	}
	dev := snmptest.Start(t, "ops-community", snmptest.Switch())
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		return call(t, private, method, "/api/observe/snmp-devices"+path, body, adminUser, nil)
	}
	if w := call(t, private, "GET", "/api/observe/snmp-devices", nil, viewerUser, nil); w.Code != 403 {
		t.Fatalf("a viewer listed them: %d", w.Code)
	}
	if w := do("POST", "", snmpInput(dev.Address)); w.Code != 403 {
		t.Fatalf("without a step-up: %d", w.Code)
	}
	recent = true
	for name, bad := range map[string]map[string]any{
		"address": snmpInput("http://x/"), "nothing": snmpInput(dev.Address, "groups", []string{}), "community": snmpInput(dev.Address, "community", nil),
		"version": snmpInput(dev.Address, "signIn", map[string]any{"version": "4"}), "reader": snmpInput(dev.Address, "reader", "me"),
		"agent": snmpInput(dev.Address, "reader", "agent"), "user": snmpInput(dev.Address, "signIn", map[string]any{"version": "3"}),
		"short": snmpInput(dev.Address, "signIn", map[string]any{"version": "3", "username": "u"}, "authPassword", "short"),
	} {
		if w := do("POST", "", bad); w.Code != 400 {
			t.Errorf("%s accepted: %d %s", name, w.Code, w.Body)
		}
	}

	w := do("POST", "/read", snmpInput(dev.Address, "groups", []string{"system", "interfaces", "ups"}))
	var read SNMPReadResult
	if err := json.Unmarshal(w.Body.Bytes(), &read); err != nil || w.Code != 200 || read.Values < 10 || read.Rows[0].Metric != "snmp_uptime_seconds" || !slices.Equal(read.Notes, []string{"The device has no UPS values"}) {
		t.Fatalf("read now: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/read", snmpInput(dev.Address, "allowPrivate", false)); w.Code != 502 || !strings.Contains(w.Body.String(), "private network") {
		t.Fatalf("a private address: %d %s", w.Code, w.Body)
	}

	w = do("POST", "", snmpInput(dev.Address))
	var d SNMPDevice
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || w.Code != 201 || !d.Auth["community"] || d.Status.State != "waiting" || strings.Contains(w.Body.String(), "ops-community") {
		t.Fatalf("created: %d %s", w.Code, w.Body)
	}
	var stored string
	if err := db.QueryRow(context.Background(), `SELECT sealed::text FROM obs_snmp_devices`).Scan(&stored); err != nil || strings.Contains(stored, "ops-community") {
		t.Fatalf("the community is stored as %s, %v", stored, err)
	}
	// The stored community stays with its address.
	for _, change := range [][]any{{"address", "10.9.9.9"}, {"reader", "agent", "agentServer", envA}} {
		if w := do("PUT", "/"+d.ID, snmpInput(dev.Address, append(change, "community", nil, "version", d.Version)...)); w.Code != 400 || !strings.Contains(w.Body.String(), "enter it again") {
			t.Fatalf("moved with its community: %d %s", w.Code, w.Body)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.snmpLoop(ctx)
	load := func() SNMPDevice {
		list, err := m.loadSNMP(context.Background(), "")
		if err != nil || len(list) != 1 {
			t.Fatalf("%v, %v", list, err)
		}
		return list[0]
	}
	eventually(t, "a reading", func() bool { d = load(); return d.Status.State == "answering" && d.Status.Values >= 10 })
	query := func(expr, want string) {
		t.Helper()
		if err := m.Store.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		w := call(t, private, "GET", "/api/prom/api/v1/query?query="+url.QueryEscape(expr), nil, adminUser, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d %s, want %s", expr, w.Code, w.Body, want)
		}
	}
	query(`snmp_interface_receive_bytes_total{device="Core Switch",instance="`+dev.Address+`",interface="Gi1/0/1",wmi_source="snmp:Core Switch"}`, `"912004118220"`)
	query(`up{job="snmp"}`, `"1"]`)

	dev.Community("other")
	w = do("PUT", "/"+d.ID, snmpInput(dev.Address, "community", nil, "version", d.Version))
	if w.Code != 200 {
		t.Fatalf("saved with the stored community: %d %s", w.Code, w.Body)
	}
	eventually(t, "a failure", func() bool { d = load(); return d.Status.State == "failing" })
	if d.Status.Failures != 1 || !strings.Contains(d.Status.Error, "no answer") || d.Status.LastRead == nil {
		t.Fatalf("failing: %+v", d.Status)
	}
	query(`up{job="snmp"}`, `"0"]`)
	if w := do("DELETE", "/"+d.ID, nil); w.Code != 200 {
		t.Fatalf("deleted: %d", w.Code)
	}
}

// An agent reads a device: it is given its secrets, only its own readings
// of its own devices count, and Read Now goes through it.
func TestSNMPAgentDevice(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	pushed := []string{}
	m.PushAgentConfig = func(_ context.Context, env string) error { pushed = append(pushed, env); return nil }
	m.AgentSNMP = func(_ context.Context, env string, d snmp.Device) (snmp.Reading, error) {
		if env != envA || d.AuthKey != "auth-password" || d.PrivKey != "priv-password" {
			return snmp.Reading{}, errors.New("wrong device")
		}
		return snmp.Reading{Text: "snmp_ups_charge_percent 97\n"}, nil
	}
	in := snmpInput("10.0.0.40", "reader", "agent", "agentServer", envA, "groups", []string{"ups"}, "community", nil, "authPassword", "auth-password", "privacyPassword", "priv-password",
		"signIn", map[string]any{"version": "3", "username": "wmi", "authProtocol": "sha256", "privProtocol": "aes"})
	if w := call(t, private, "POST", "/api/observe/snmp-devices/read", in, adminUser, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"value":97`) {
		t.Fatalf("read through the agent: %d %s", w.Code, w.Body)
	}
	w := call(t, private, "POST", "/api/observe/snmp-devices", in, adminUser, nil)
	var d SNMPDevice
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || w.Code != 201 || !slices.Equal(pushed, []string{envA}) || d.EnvironmentID != "" {
		t.Fatalf("created: %d %s, pushed %v", w.Code, w.Body, pushed)
	}
	cfg := m.AgentConfigFor(context.Background(), envA)
	if len(cfg.SNMP) != 1 || cfg.SNMP[0].ID != d.ID || cfg.SNMP[0].Address != "10.0.0.40:161" || cfg.SNMP[0].AuthKey != "auth-password" {
		t.Fatalf("the agent's settings: %+v", cfg.SNMP)
	}
	if other := m.AgentConfigFor(context.Background(), envB); len(other.SNMP) != 0 {
		t.Fatalf("another agent got the device: %+v", other.SNMP)
	}
	send := func(env string, s AgentScrape) SNMPDevice {
		raw, _ := json.Marshal(AgentPayload{Scrapes: []AgentScrape{s}})
		m.AgentCheckin(context.Background(), env, raw)
		list, err := m.loadSNMP(context.Background(), "")
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		return list[0]
	}
	reading := AgentScrape{Job: "snmp:" + d.ID, Instance: "10.0.0.40:161", Text: "snmp_ups_charge_percent 97\n", Millis: time.Now().UnixMilli(), Notes: []string{"a note"}}
	if got := send(envB, reading); got.Status.State != "waiting" {
		t.Fatalf("another server's agent answered for it: %+v", got.Status)
	}
	if got := send(envA, reading); got.Status.State != "answering" || got.Status.Values != 1 || !slices.Equal(got.Status.Notes, []string{"a note"}) {
		t.Fatalf("answering: %+v", got.Status)
	}
	bad := reading
	bad.Text, bad.Error = "", "no answer from SNMP agent"
	send(envA, bad)
	if got := send(envA, bad); got.Status.State != "failing" || got.Status.Failures != 2 || got.Status.LastRead == nil {
		t.Fatalf("failing: %+v", got.Status)
	}
	if _, err := db.Exec(context.Background(), `UPDATE obs_snmp_devices SET updated_at=now()-interval '1 day', status=status||'{"lastTry":"2020-01-01T00:00:00Z"}'`); err != nil {
		t.Fatal(err)
	}
	if list, _ := m.loadSNMP(context.Background(), ""); list[0].Status.State != "late" {
		t.Fatalf("a silent agent: %+v", list[0].Status)
	}
	m.Store.Flush(context.Background())
	if w := call(t, private, "DELETE", "/api/observe/snmp-devices/"+d.ID, nil, adminUser, nil); w.Code != 200 || !slices.Equal(pushed, []string{envA, envA}) {
		t.Fatalf("deleted: %d, pushed %v", w.Code, pushed)
	}
}
