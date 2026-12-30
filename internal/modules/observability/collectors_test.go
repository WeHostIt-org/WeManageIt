package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// h2c is an HTTP/2 client without TLS, as gRPC senders use.
func h2c() *http.Client {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Protocols: &p}}
}

func h2cServer(h http.Handler) *httptest.Server {
	s := httptest.NewUnstartedServer(h)
	s.Config.Protocols = new(http.Protocols)
	s.Config.Protocols.SetHTTP1(true)
	s.Config.Protocols.SetUnencryptedHTTP2(true)
	s.Start()
	return s
}

func TestProvisionGateway(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	if _, _, _, err := m.ProvisionGateway(ctx, "wmi-alloy-gateway", map[string]string{"SYSLOG": "off"}); err == nil {
		t.Fatal("provisioned without Core's address")
	}
	m.CoreURL = func(context.Context) string { return "https://wmi.example.com/" }
	m.CoreCA = func(context.Context) string { return "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n" }
	values, installed, failed, err := m.ProvisionGateway(ctx, "wmi-alloy-gateway", map[string]string{"SYSLOG": "rfc5424"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := values["ALLOY_CONFIG"]
	if !strings.Contains(cfg, `"https://wmi.example.com/otlp"`) || !strings.Contains(cfg, `syslog_format = "rfc5424"`) || !strings.Contains(cfg, "WMI_CORE_CA") || strings.Contains(cfg, "$") {
		t.Fatalf("config:\n%s", cfg)
	}
	if values["ALLOY_STABILITY"] != "generally-available" {
		t.Fatalf("stability %q", values["ALLOY_STABILITY"])
	}
	if !strings.HasPrefix(values["WMI_INGEST_TOKEN"], tokenPrefix) || !strings.Contains(values["CORE_CA"], "BEGIN CERTIFICATE") {
		t.Fatalf("values %v", values)
	}
	// The token sends the gateway's own data, labelled with its name.
	tok, err := m.lookupToken(ctx, values["WMI_INGEST_TOKEN"])
	if err != nil || tok.FixedLabels[gatewayLabel] != "wmi-alloy-gateway" || len(tok.Signals) != 4 || tok.EnvironmentID != "" {
		t.Fatalf("token %+v %v", tok, err)
	}
	installed(ctx, "dep-1")
	var by string
	_ = db.QueryRow(ctx, `SELECT managed_by FROM obs_ingest_tokens WHERE id=$1`, tok.ID).Scan(&by)
	if by != "addon:dep-1" {
		t.Fatalf("managed by %q", by)
	}
	m.CollectorRemoved(ctx, "dep-1")
	if _, err := m.lookupToken(ctx, values["WMI_INGEST_TOKEN"]); err == nil {
		t.Fatal("token still valid after removal")
	}
	// A failed install leaves no token behind.
	_, _, failed2, err := m.ProvisionGateway(ctx, "other", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	failed2(ctx)
	failed(ctx) // a no-op for a bound token
	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM obs_ingest_tokens WHERE managed_by='addon:'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d unbound tokens left", n)
	}
}

// An in-place update gives the gateway new tokens; the old ones keep
// working for the grace (the running gateway holds them until the redeploy)
// and then stop, even when the redeploy never happens. The new ones work
// throughout.
func TestCollectorSupersededGrace(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	m.CoreURL = func(context.Context) string { return "https://wmi.example.com/" }
	m.CoreCA = func(context.Context) string { return "" }
	old, installOld, _, err := m.ProvisionGateway(ctx, "gw", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	installOld(ctx, "dep-9")
	other, installOther, _, err := m.ProvisionGateway(ctx, "gw2", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	installOther(ctx, "dep-10")
	// The update: new tokens made, old ones superseded, new ones bound.
	fresh, installFresh, _, err := m.ProvisionGateway(ctx, "gw", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	m.CollectorSuperseded(ctx, "dep-9")
	installFresh(ctx, "dep-9")
	for name, tok := range map[string]string{"old": old["WMI_INGEST_TOKEN"], "new": fresh["WMI_INGEST_TOKEN"], "other": other["WMI_INGEST_TOKEN"]} {
		if _, err := m.lookupToken(ctx, tok); err != nil {
			t.Fatalf("%s token refused during the grace: %v", name, err)
		}
	}
	var oldExp, freshExp, otherExp *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT expires_at FROM obs_ingest_tokens WHERE prefix=$1`, old["WMI_INGEST_TOKEN"][:len(tokenPrefix)+4]).Scan(&oldExp)
	_ = m.DB.QueryRow(ctx, `SELECT expires_at FROM obs_ingest_tokens WHERE prefix=$1`, fresh["WMI_INGEST_TOKEN"][:len(tokenPrefix)+4]).Scan(&freshExp)
	_ = m.DB.QueryRow(ctx, `SELECT expires_at FROM obs_ingest_tokens WHERE prefix=$1`, other["WMI_INGEST_TOKEN"][:len(tokenPrefix)+4]).Scan(&otherExp)
	if oldExp == nil || time.Until(*oldExp) > SupersededGrace || time.Until(*oldExp) < SupersededGrace-time.Minute {
		t.Fatalf("old token expires at %v, want within %v", oldExp, SupersededGrace)
	}
	if freshExp != nil || otherExp != nil {
		t.Fatalf("new or unrelated token got an expiry: %v %v", freshExp, otherExp)
	}
	// After the grace the old token stops, and a second update does not
	// lengthen an expiry already set.
	if _, err := m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET expires_at=now()-interval '1 second' WHERE expires_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	m.CollectorSuperseded(ctx, "dep-9")
	if _, err := m.lookupToken(ctx, old["WMI_INGEST_TOKEN"]); err == nil {
		t.Fatal("old token still works after the grace")
	}
}

func TestGRPCThroughCore(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	_, public := mux(m)
	core := h2cServer(public)
	defer core.Close()
	tok, d := newToken()
	if _, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,created_by) VALUES(gen_random_uuid(),'app',$1,'wmi_',$2,'t')`, d, []string{"traces"}); err != nil {
		t.Fatal(err)
	}
	// The gateway sees the sender's own token and answers with trailers.
	var seen string
	gateway := h2cServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization") + " " + r.URL.Path + " " + r.Proto
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		_, _ = w.Write(body)
		w.Header().Set("Grpc-Status", "0")
	}))
	defer gateway.Close()
	running := false
	m.Collectors = func(context.Context) []CollectorState {
		if !running {
			return nil
		}
		return []CollectorState{{ID: "dep-1", Name: "wmi-alloy-gateway", Status: "running", GRPC: gateway.URL}}
	}
	send := func(path, token string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", core.URL+path, bytes.NewReader([]byte{0, 0, 0, 0, 2, 8, 1}))
		req.Header.Set("Content-Type", "application/grpc")
		req.Header.Set("Te", "trailers")
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := h2c().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res, body
	}
	status := func(res *http.Response) string {
		if s := res.Trailer.Get("Grpc-Status"); s != "" {
			return s
		}
		return res.Header.Get("Grpc-Status")
	}
	traces := "/opentelemetry.proto.collector.trace.v1.TraceService/Export"
	if res, _ := send(traces, tok); status(res) != "14" {
		t.Fatalf("no gateway: %d %q", res.StatusCode, status(res))
	}
	running = true
	m.gateways.reset()
	if res, _ := send(traces, "wmi_ingest_wrong"); status(res) != "16" {
		t.Fatalf("bad token: %q", status(res))
	}
	if res, _ := send("/opentelemetry.proto.collector.logs.v1.LogsService/Export", tok); status(res) != "7" {
		t.Fatalf("signal not allowed: %q", status(res))
	}
	res, body := send(traces, tok)
	if status(res) != "0" || !bytes.Equal(body, []byte{0, 0, 0, 0, 2, 8, 1}) {
		t.Fatalf("proxied: %q %v", status(res), body)
	}
	if seen != "Bearer "+tok+" "+traces+" HTTP/2.0" {
		t.Fatalf("gateway saw %q", seen)
	}
	// HTTP/1.1 and other content types are refused.
	if r, _ := http.Post(core.URL+traces, "application/grpc", nil); r.StatusCode != http.StatusHTTPVersionNotSupported {
		t.Fatalf("HTTP/1.1: %d", r.StatusCode)
	}
}

func TestListCollectors(t *testing.T) {
	m, _ := testModule(t)
	ctx := context.Background()
	m.CoreURL = func(context.Context) string { return "http://127.0.0.1:8080" }
	private, _ := mux(m)
	cfg := "logging {\n}\n"
	m.Collectors = func(context.Context) []CollectorState {
		return []CollectorState{{ID: "dep-1", Name: "gw", Server: "core-host", Status: "running", GRPC: "http://127.0.0.1:4317", Config: cfg, Values: map[string]string{"MEMORY_LIMIT": "512m"}}}
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,created_by,managed_by) VALUES(gen_random_uuid(),'gw','\x01','wmi_ingest_abcd','{metrics}','WeManageIt','addon:dep-1')`); err != nil {
		t.Fatal(err)
	}
	// The gateway's own metrics, as its token labels them.
	now := time.Now()
	series := func(labels map[string]string, values ...float64) model.Series {
		s := model.Series{Labels: model.FromMap(labels)}
		for i, v := range values {
			s.Samples = append(s.Samples, model.Sample{T: now.Add(time.Duration(i-len(values)) * 30 * time.Second).UnixMilli(), V: v})
		}
		return s
	}
	b := ingest.Batch{Series: []model.Series{
		series(map[string]string{"__name__": "alloy_build_info", "version": "v1.21.3"}, 1, 1),
		series(map[string]string{"__name__": "alloy_config_hash", "sha256": configHash(cfg)}, 1, 1),
		series(map[string]string{"__name__": "alloy_config_last_load_successful"}, 1, 1),
		series(map[string]string{"__name__": "process_resident_memory_bytes"}, 1e8, 1.2e8),
		series(map[string]string{"__name__": "otelcol_receiver_accepted_spans_total"}, 0, 300, 600, 900),
	}}
	if err := m.write(ctx, ingest.Sender{Source: "otlp", FixedLabels: map[string]string{gatewayLabel: "gw"}}, b); err != nil {
		t.Fatal(err)
	}
	if err := m.Store.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if w := call(t, private, "GET", "/api/observe/collectors", nil, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer: %d", w.Code)
	}
	w := call(t, private, "GET", "/api/observe/collectors", nil, adminUser, nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var v CollectorsView
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if !v.GRPC || v.Core != "http://127.0.0.1:8080" || len(v.Collectors) != 1 {
		t.Fatalf("%+v", v)
	}
	c := v.Collectors[0]
	if c.Version != "v1.21.3" || c.Reported != c.ConfigHash || c.ConfigLoaded == nil || !*c.ConfigLoaded || c.MemoryBytes == nil || *c.MemoryBytes != 1.2e8 ||
		c.Token != "wmi_ingest_abcd" || c.MemoryLimit != "512m" {
		t.Fatalf("%s", w.Body)
	}
	if f := c.Flows["traces"]; f.Accepted == nil || *f.Accepted <= 0 {
		t.Fatalf("flows %s", w.Body)
	}
	if w := call(t, private, "GET", "/api/observe/collectors/dep-1/config", nil, adminUser, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "logging") {
		t.Fatalf("config %d %s", w.Code, w.Body)
	}
	for format, want := range map[string]string{"alloy": "otelcol.receiver.otlp", "otelcol": "otlphttp/wemanageit"} {
		w := call(t, private, "POST", "/api/observe/collectors/render", map[string]any{"format": format, "signals": []string{"logs", "traces"}}, adminUser, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), "http://127.0.0.1:8080/otlp") {
			t.Fatalf("%s: %d %s", format, w.Code, w.Body)
		}
	}
	if w := call(t, private, "POST", "/api/observe/collectors/render", map[string]any{"format": "fluentd", "signals": []string{"logs"}}, adminUser, nil); w.Code != 400 {
		t.Fatalf("unknown format: %d", w.Code)
	}
}
