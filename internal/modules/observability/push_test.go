package observability

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"

	"github.com/klauspost/compress/zstd"
)

type pushCase struct {
	name, path, contentType, body string
	auth                          func(tok string) (string, string)
	want                          int
}

func bearer(tok string) (string, string) { return "Authorization", "Bearer " + tok }

func pushTo(public http.Handler, path, contentType, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	public.ServeHTTP(w, r)
	return w
}

func newIngestToken(t *testing.T, private http.Handler, signals []string, env string) (string, string) {
	t.Helper()
	w := call(t, private, "POST", "/api/observe/ingest-tokens", map[string]any{"name": "push " + strings.Join(signals, ","), "signals": signals, "environmentId": env}, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	var created struct{ ID, Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	return created.ID, created.Token
}

// Every push protocol: the token's server replaces a forged
// wmi_environment, bad tokens are refused, oversized bodies are refused.
func TestPushProtocolsSecurity(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	for id, name := range map[string]string{envA: "web-a", envB: "db-b"} {
		_, _ = db.Exec(ctx, `INSERT INTO environments VALUES($1,$2)`, id, name)
	}
	private, public := mux(m)
	_, tok := newIngestToken(t, private, []string{"metrics", "logs"}, envA)
	ns := strconv.FormatInt(time.Now().UnixNano(), 10)
	nowRFC := time.Now().UTC().Format(time.RFC3339Nano)
	basic := func(tok string) (string, string) {
		return "Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte("telegraf:"+tok))
	}
	cases := []pushCase{
		{"loki", "/loki/api/v1/push", "application/json",
			`{"streams":[{"stream":{"job":"forge","wmi_environment":"` + envB + `"},"values":[["` + ns + `","level=error forged"]]}]}`, bearer, 204},
		{"influx v2", "/ingest/influx/api/v2/write?precision=ns", "text/plain", "forge_m,wmi_environment=" + envB + " value=1 " + ns + "\n",
			func(tok string) (string, string) { return "Authorization", "Token " + tok }, 204},
		{"influx v1", "/ingest/influx/write?db=telegraf", "text/plain", "forge_v1,host=a value=2 " + ns + "\n", basic, 204},
		{"bulk", "/ingest/elastic/_bulk", "application/x-ndjson", `{"index":{"_index":"forge"}}` + "\n" + `{"@timestamp":"` + nowRFC + `","message":"bulk forged","wmi_environment":"` + envB + `"}` + "\n", basic, 200},
	}
	for _, c := range cases {
		k, v := c.auth(tok)
		if w := pushTo(public, c.path, c.contentType, c.body, map[string]string{k: v}); w.Code != c.want {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
		}
		if w := pushTo(public, c.path, c.contentType, c.body, map[string]string{"Authorization": "Bearer wmi_ingest_wrong"}); w.Code != 401 {
			t.Fatalf("%s with a bad token: %d", c.name, w.Code)
		}
		if w := pushTo(public, c.path, c.contentType, c.body, nil); w.Code != 401 {
			t.Fatalf("%s without a token: %d", c.name, w.Code)
		}
		big := strings.Repeat("x", maxIngestBody+10)
		if w := pushTo(public, c.path, c.contentType, big, map[string]string{k: v}); w.Code != 413 {
			t.Fatalf("%s oversized: %d", c.name, w.Code)
		}
	}
	_ = m.Store.Flush(ctx)
	for _, metric := range []string{"forge_m_value", "forge_v1_value"} {
		var env string
		if err := m.Store.DB.QueryRow(ctx, `SELECT environment_id FROM obs_series WHERE metric=$1`, metric).Scan(&env); err != nil || env != envA {
			t.Fatalf("%s environment %q (%v), want the token's", metric, env, err)
		}
	}
	rows, err := m.Store.DB.Query(ctx, `SELECT labels->>'wmi_environment', labels->>'wmi_source' FROM obs_log_streams WHERE labels ? 'job' OR labels ? 'index'`)
	if err != nil {
		t.Fatal(err)
	}
	streams := 0
	for rows.Next() {
		var env, src string
		_ = rows.Scan(&env, &src)
		if env != envA {
			t.Fatalf("log stream from %s labelled %q", src, env)
		}
		streams++
	}
	rows.Close()
	if streams != 2 {
		t.Fatalf("log streams %d, want loki and bulk", streams)
	}
	// A gzip-compressed Loki JSON push.
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`{"streams":[{"stream":{"job":"gz"},"values":[["` + ns + `","compressed"]]}]}`))
	_ = zw.Close()
	if w := pushTo(public, "/loki/api/v1/push", "application/json", gz.String(), map[string]string{"Authorization": "Bearer " + tok, "Content-Encoding": "gzip"}); w.Code != 204 {
		t.Fatalf("gzip loki: %d %s", w.Code, w.Body)
	}
	// Partial writes keep the good lines and say which line failed.
	w := pushTo(public, "/ingest/influx/api/v2/write", "text/plain", "ok value=1\nbad value=\n", map[string]string{"Authorization": "Token " + tok})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "partial write") || !strings.Contains(w.Body.String(), "line 2") {
		t.Fatalf("partial write: %d %s", w.Code, w.Body)
	}
	// A metrics-only token may not push logs.
	_, mtok := newIngestToken(t, private, []string{"metrics"}, envA)
	if w := pushTo(public, "/loki/api/v1/push", "application/json", `{"streams":[]}`, map[string]string{"Authorization": "Bearer " + mtok}); w.Code != 403 {
		t.Fatalf("metrics token pushing logs: %d", w.Code)
	}
	// Stats count by protocol.
	var stats struct {
		Pushes map[string]PushStats `json:"pushes"`
	}
	_ = json.Unmarshal(call(t, private, "GET", "/api/observe/ingest/stats", nil, adminUser, nil).Body.Bytes(), &stats)
	if stats.Pushes["influx"].Rejected != 1 || stats.Pushes["loki"].Accepted != 2 {
		t.Fatalf("push stats %+v", stats.Pushes)
	}
	// Each refused line has its reason, in the message and as data.
	var partial struct {
		Code, Message string
		Data          []influxLineError
	}
	w = pushTo(public, "/ingest/influx/api/v2/write", "text/plain", "ok value=1\nbad value=\nnofields\nok value=2 yesterday\n"+strings.Repeat("x\n", 9), map[string]string{"Authorization": "Token " + tok})
	if err := json.Unmarshal(w.Body.Bytes(), &partial); err != nil || w.Code != 400 || partial.Code != "invalid" || len(partial.Data) != 12 {
		t.Fatalf("partial write: %d %v %s", w.Code, err, w.Body)
	}
	if d := partial.Data[1]; d.Line != 3 || d.Original != "nofields" || d.Reason == "" {
		t.Fatalf("the third line's error %+v", d)
	}
	for _, want := range []string{"1 values stored, 12 lines refused", "line 2: ", "line 3: ", "line 4: invalid timestamp", "and 2 more"} {
		if !strings.Contains(partial.Message, want) {
			t.Fatalf("message %q lacks %q", partial.Message, want)
		}
	}
	w = pushTo(public, "/ingest/influx/write", "text/plain", "bad value=\n", map[string]string{"Authorization": "Token " + tok})
	if !strings.Contains(w.Body.String(), `"error":"partial write: 0 values stored, 1 lines refused; line 1: `) {
		t.Fatalf("version 1's partial write: %s", w.Body)
	}

}

func TestIngestSources(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	_, _ = db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA)
	private, public := mux(m)
	tokID, tok := newIngestToken(t, private, []string{"metrics", "logs"}, envA)

	// Only administrators manage sources.
	in := map[string]any{"name": "Telegraf", "protocol": "influx", "tokenId": tokID, "config": map[string]any{"counters": []string{"net_*"}},
		"relabel": []map[string]any{{"source_labels": []string{"__name__"}, "regex": "drop_.*", "action": "drop"}}, "maxBodyBytes": 2048}
	if w := call(t, private, "POST", "/api/observe/ingest-sources", in, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer create: %d", w.Code)
	}
	w := call(t, private, "POST", "/api/observe/ingest-sources", in, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created struct {
		Source IngestSource `json:"source"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	// Relabelling drops, the source's body limit applies.
	ns := strconv.FormatInt(time.Now().UnixNano(), 10)
	w = pushTo(public, "/ingest/influx/api/v2/write", "", "drop_me value=1 "+ns+"\nkeep_me value=2 "+ns+"\n", map[string]string{"Authorization": "Token " + tok})
	if w.Code != 204 {
		t.Fatalf("push: %d %s", w.Code, w.Body)
	}
	_ = m.Store.Flush(ctx)
	var n int
	_ = m.Store.DB.QueryRow(ctx, `SELECT count(*) FROM obs_series WHERE metric IN ('drop_me_value','keep_me_value')`).Scan(&n)
	if n != 1 {
		t.Fatalf("series after relabelling: %d", n)
	}
	if w := pushTo(public, "/ingest/influx/api/v2/write", "", strings.Repeat("a value=1\n", 300), map[string]string{"Authorization": "Token " + tok}); w.Code != 413 {
		t.Fatalf("source body limit: %d", w.Code)
	}
	// Turned off, the source refuses its token on that protocol only.
	created.Source.Enabled = false
	upd := map[string]any{"name": "Telegraf", "tokenId": tokID, "enabled": false, "config": created.Source.Config, "version": created.Source.Version}
	if w := call(t, private, "PUT", "/api/observe/ingest-sources/"+created.Source.ID, upd, adminUser, nil); w.Code != 200 {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	if w := pushTo(public, "/ingest/influx/api/v2/write", "", "a value=1\n", map[string]string{"Authorization": "Token " + tok}); w.Code != 403 {
		t.Fatalf("disabled source: %d", w.Code)
	}
	if w := call(t, private, "PUT", "/api/observe/ingest-sources/"+created.Source.ID, upd, adminUser, nil); w.Code != 409 {
		t.Fatalf("stale version: %d", w.Code)
	}

	// An HTTP endpoint with its own token, a mapping and a signing secret.
	ep := map[string]any{"name": "Builds", "protocol": "http", "slug": "builds", "signingSecret": "s3cret",
		"config":   map[string]any{"mapping": map[string]any{"format": "json", "signal": "logs", "body": "{{repository.full_name}} {{action}}", "labels": map[string]string{"repository": "repository.full_name"}}},
		"newToken": map[string]any{"environmentId": envA}}
	w = call(t, private, "POST", "/api/observe/ingest-sources", ep, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("endpoint: %d %s", w.Code, w.Body)
	}
	var made struct {
		Source IngestSource `json:"source"`
		Token  string       `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &made)
	if !strings.HasPrefix(made.Token, tokenPrefix) || made.Source.TokenID == tokID || made.Source.Signal != "logs" {
		t.Fatalf("endpoint token %+v", made)
	}
	body := `{"action":"completed","repository":{"full_name":"example/app"},"wmi_environment":"x"}`
	if w := pushTo(public, "/ingest/v1/http/builds", "application/json", body, map[string]string{"Authorization": "Bearer " + made.Token}); w.Code != 200 || !strings.Contains(w.Body.String(), `"accepted":1`) {
		t.Fatalf("endpoint push: %d %s", w.Code, w.Body)
	}
	// Another token, even a valid one, is not this endpoint's.
	if w := pushTo(public, "/ingest/v1/http/builds", "application/json", body, map[string]string{"Authorization": "Bearer " + tok}); w.Code != 401 {
		t.Fatalf("other token: %d", w.Code)
	}
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write([]byte(body))
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if w := pushTo(public, "/ingest/v1/http/builds", "application/json", body, map[string]string{"X-Hub-Signature-256": sig}); w.Code != 200 {
		t.Fatalf("signed push: %d %s", w.Code, w.Body)
	}
	if w := pushTo(public, "/ingest/v1/http/builds", "application/json", body+" ", map[string]string{"X-Hub-Signature-256": sig}); w.Code != 401 {
		t.Fatalf("bad signature: %d", w.Code)
	}
	if w := pushTo(public, "/ingest/v1/http/nope", "application/json", body, map[string]string{"Authorization": "Bearer " + made.Token}); w.Code != 404 {
		t.Fatalf("unknown endpoint: %d", w.Code)
	}
	// Preview stores nothing; Send Test Data stores through the same path.
	pv := call(t, private, "POST", "/api/observe/ingest-sources/preview", map[string]any{"protocol": "influx", "body": "cpu,host=a idle=1,name=\"x\"\nbad\n"}, adminUser, nil)
	var res PreviewResult
	_ = json.Unmarshal(pv.Body.Bytes(), &res)
	if pv.Code != 200 || res.Report.Accepted != 1 || res.Report.Rejected != 1 || res.Report.Dropped["string field"] != 1 || len(res.Rows) != 1 || res.Written {
		t.Fatalf("preview: %d %s", pv.Code, pv.Body)
	}
	tw := call(t, private, "POST", "/api/observe/ingest-sources/"+made.Source.ID+"/test", map[string]any{"body": body}, adminUser, nil)
	_ = json.Unmarshal(tw.Body.Bytes(), &res)
	if tw.Code != 200 || !res.Written || res.Report.Accepted != 1 {
		t.Fatalf("test data: %d %s", tw.Code, tw.Body)
	}
	if w := call(t, private, "POST", "/api/observe/ingest-sources/"+made.Source.ID+"/test", map[string]any{}, adminUser, nil); w.Code != 400 {
		t.Fatalf("endpoint test without a sample: %d", w.Code)
	}
	// The list carries counters and never the signing secret.
	w = call(t, private, "GET", "/api/observe/ingest-sources", nil, adminUser, nil)
	if strings.Contains(w.Body.String(), "s3cret") || !strings.Contains(w.Body.String(), `"signingSecret":true`) {
		t.Fatalf("list: %s", w.Body)
	}
	var view SourcesView
	_ = json.Unmarshal(w.Body.Bytes(), &view)
	for _, s := range view.Sources {
		if s.Slug == "builds" && s.Stats.Accepted != 3 {
			t.Fatalf("endpoint stats %+v", s.Stats)
		}
	}
	// Listener tokens must be bound to a server or workspace; listeners
	// start turned off.
	_, _ = db.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,created_by) VALUES('33333333-3333-3333-3333-333333333333','free','\x02','wmi_ingest_free','{metrics}','t')`)
	ls := map[string]any{"name": "Apps StatsD", "protocol": "statsd", "tokenId": "33333333-3333-3333-3333-333333333333",
		"config": map[string]any{"templates": []map[string]any{{"match": "app.*.req", "name": "requests", "labels": map[string]string{"app": "$1"}}}}}
	if w := call(t, private, "POST", "/api/observe/ingest-sources", ls, adminUser, nil); w.Code != 400 {
		t.Fatalf("unbound listener: %d %s", w.Code, w.Body)
	}
	ls["tokenId"] = tokID
	w = call(t, private, "POST", "/api/observe/ingest-sources", ls, adminUser, nil)
	var lst struct{ Source IngestSource }
	_ = json.Unmarshal(w.Body.Bytes(), &lst)
	if w.Code != 201 || lst.Source.Enabled || lst.Source.Config.FlushSeconds != 15 {
		t.Fatalf("listener: %d %s", w.Code, w.Body)
	}
	if w := call(t, private, "DELETE", "/api/observe/ingest-sources/"+lst.Source.ID, nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
}

// The gateway's listeners: tokens copied from the definition's scope,
// switched by the definition, revoked with the gateway.
func TestGatewayListeners(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	_, _ = db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA)
	private, public := mux(m)
	m.CoreURL = func(context.Context) string { return "https://wmi.example.com" }
	tokID, _ := newIngestToken(t, private, []string{"metrics"}, envA)
	ls := map[string]any{"name": "Carbon", "protocol": "graphite", "tokenId": tokID, "enabled": true, "config": map[string]any{"flushSeconds": 10,
		"templates": []map[string]any{{"match": "servers.*.cpu", "name": "cpu", "labels": map[string]string{"server": "$1"}}}}}
	w := call(t, private, "POST", "/api/observe/ingest-sources", ls, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("listener: %d %s", w.Code, w.Body)
	}
	var lst struct{ Source IngestSource }
	_ = json.Unmarshal(w.Body.Bytes(), &lst)
	// The definition's token has a rate and an expiry the copy must keep.
	_, _ = db.Exec(ctx, `UPDATE obs_ingest_tokens SET bytes_per_s=1000000, expires_at=now()+interval '1 day' WHERE id=$1`, tokID)
	if _, _, _, err := m.ProvisionGateway(ctx, "gw", map[string]string{"GRAPHITE_LISTENER": "nope"}); err == nil {
		t.Fatal("unknown listener accepted")
	}
	values, installed, _, err := m.ProvisionGateway(ctx, "gw", map[string]string{"GRAPHITE_LISTENER": "carbon"})
	if err != nil {
		t.Fatal(err)
	}
	installed(ctx, "dep-9")
	if values["GRAPHITE_LISTEN"] != ":9109" || !strings.Contains(values["GRAPHITE_MAPPING"], `server: "$1"`) || !strings.HasPrefix(values["WMI_GRAPHITE_TOKEN"], tokenPrefix) ||
		values["WMI_STATSD_TOKEN"] != "" || !strings.Contains(values["ALLOY_CONFIG"], `prometheus.remote_write "graphite"`) || strings.Contains(values["ALLOY_CONFIG"], "prometheus.exporter.statsd") ||
		!strings.Contains(values["ALLOY_CONFIG"], `scrape_interval = "10s"`) {
		t.Fatalf("values %v", values)
	}
	var env, managed string
	_ = db.QueryRow(ctx, `SELECT coalesce(environment_id::text,''), managed_by FROM obs_ingest_tokens WHERE name='Alloy Gateway gw graphite'`).Scan(&env, &managed)
	if env != envA || managed != "listener:"+lst.Source.ID+"@dep-9" {
		t.Fatalf("listener token %s %s", env, managed)
	}
	// Remote write with the listener's token: counted for the listener,
	// labelled wmi_source=graphite, refused while it is off.
	rw := func() int {
		r := httptest.NewRequest("POST", "/ingest/v1/write", bytes.NewReader(remoteWriteBody(t, "cpu", map[string]string{"server": "web1"})))
		r.Header.Set("Authorization", "Bearer "+values["WMI_GRAPHITE_TOKEN"])
		rec := httptest.NewRecorder()
		public.ServeHTTP(rec, r)
		return rec.Code
	}
	if c := rw(); c != 200 {
		t.Fatalf("listener write: %d", c)
	}
	_ = m.Store.Flush(ctx)
	var src string
	_ = m.Store.DB.QueryRow(ctx, `SELECT labels->>'wmi_source' FROM obs_series WHERE metric='cpu'`).Scan(&src)
	if src != "graphite" {
		t.Fatalf("wmi_source %q", src)
	}
	var rate int
	var expires *time.Time
	_ = db.QueryRow(ctx, `SELECT bytes_per_s, expires_at FROM obs_ingest_tokens WHERE name='Alloy Gateway gw graphite'`).Scan(&rate, &expires)
	if rate != 1000000 || expires == nil {
		t.Fatalf("listener token rate %d, expiry %v: broader than the definition's token", rate, expires)
	}
	// The listener's token sends remote write only, where the definition
	// applies: not line protocol or OTLP around a listener that is off.
	gwTok := map[string]string{"Authorization": "Bearer " + values["WMI_GRAPHITE_TOKEN"]}
	if w := pushTo(public, "/ingest/influx/api/v2/write", "text/plain", "around value=1\n", gwTok); w.Code != 403 {
		t.Fatalf("listener token on line protocol: %d", w.Code)
	}
	if w := pushTo(public, "/otlp/v1/metrics", "application/json", `{"resourceMetrics":[]}`, gwTok); w.Code != 403 {
		t.Fatalf("listener token on OTLP: %d", w.Code)
	}
	// Revoking the definition's token stops the gateway's copy.
	_, _ = db.Exec(ctx, `UPDATE obs_ingest_tokens SET revoked_at=now() WHERE id=$1`, tokID)
	m.sources.forget()
	if c := rw(); c != 403 {
		t.Fatalf("listener after its definition's token was revoked: %d", c)
	}
	_, _ = db.Exec(ctx, `UPDATE obs_ingest_tokens SET revoked_at=NULL WHERE id=$1`, tokID)
	m.sources.forget()
	if c := rw(); c != 200 {
		t.Fatalf("listener write: %d", c)
	}
	_, _ = db.Exec(ctx, `UPDATE obs_ingest_sources SET enabled=false`)
	m.sources.forget()
	if c := rw(); c != 403 {
		t.Fatalf("listener off: %d", c)
	}
	m.CollectorRemoved(ctx, "dep-9")
	if c := rw(); c != 401 {
		t.Fatalf("removed gateway's listener token: %d", c)
	}
}

// An HTTP endpoint's public path: unknown slugs do not grow the source
// cache without bound, and an unsigned request is refused before it can
// spend the endpoint's rate or be unpacked; the signature covers the body
// as sent.
func TestHTTPEndpointUnauthenticatedLimits(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	_, _ = db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA)
	private, public := mux(m)

	for i := 0; i < maxCachedSources+500; i++ {
		if w := pushTo(public, "/ingest/v1/http/nope-"+strconv.Itoa(i), "application/json", "{}", nil); w.Code != 404 {
			t.Fatalf("unknown endpoint: %d", w.Code)
		}
	}
	if w := pushTo(public, "/ingest/v1/http/"+strings.Repeat("x", 5000), "application/json", "{}", nil); w.Code != 404 {
		t.Fatalf("long slug: %d", w.Code)
	}
	m.sources.mu.Lock()
	cached := len(m.sources.by)
	m.sources.mu.Unlock()
	if cached > maxCachedSources {
		t.Fatalf("%d source lookups cached", cached)
	}

	endpoint := func(slug string, bytesPerS int) {
		t.Helper()
		ep := map[string]any{"name": slug, "protocol": "http", "slug": slug, "signingSecret": "s3cret", "bytesPerSecond": bytesPerS,
			"config":   map[string]any{"mapping": map[string]any{"format": "json", "signal": "logs", "body": "msg"}},
			"newToken": map[string]any{"environmentId": envA}}
		if w := call(t, private, "POST", "/api/observe/ingest-sources", ep, adminUser, nil); w.Code != 201 {
			t.Fatalf("endpoint: %d %s", w.Code, w.Body)
		}
	}
	sign := func(b []byte) string {
		mac := hmac.New(sha256.New, []byte("s3cret"))
		mac.Write(b)
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	// 100 bytes a second allows a burst of 200: forged requests must not
	// spend it.
	endpoint("limited", 100)
	body := `{"msg":"` + strings.Repeat("a", 120) + `"}`
	for i := 0; i < 3; i++ {
		if w := pushTo(public, "/ingest/v1/http/limited", "application/json", body, map[string]string{"X-Hub-Signature-256": "sha256=00"}); w.Code != 401 {
			t.Fatalf("forged signature %d: %d", i, w.Code)
		}
	}
	if w := pushTo(public, "/ingest/v1/http/limited", "application/json", body, map[string]string{"X-Hub-Signature-256": sign([]byte(body))}); w.Code != 200 {
		t.Fatalf("signed push after forged ones: %d %s", w.Code, w.Body)
	}
	// A compressed body is signed as sent.
	endpoint("packed", 0)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`{"msg":"packed"}`))
	_ = zw.Close()
	if w := pushTo(public, "/ingest/v1/http/packed", "application/json", gz.String(), map[string]string{"Content-Encoding": "gzip", "X-Hub-Signature-256": sign(gz.Bytes())}); w.Code != 200 {
		t.Fatalf("signed gzip push: %d %s", w.Code, w.Body)
	}
}

func TestAutomationWrite(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	for id, name := range map[string]string{envA: "web-a", envB: "db-b"} {
		_, _ = db.Exec(ctx, `INSERT INTO environments VALUES($1,$2)`, id, name)
	}
	private, _ := mux(m)
	in := map[string]any{"environmentId": envA, "metrics": []map[string]any{{"name": "backup_seconds", "value": 42, "labels": map[string]string{"job": "nightly", "wmi_environment": envB}}},
		"logs": []map[string]any{{"body": "backup finished", "level": "info"}}}
	// Write access to the server is required; reading is not enough.
	readOnly := func(kind, id string) bool { return false }
	if w := call(t, private, "POST", "/api/observe/write", in, viewerUser, readOnly); w.Code != 403 {
		t.Fatalf("no write access: %d", w.Code)
	}
	w := call(t, private, "POST", "/api/observe/write", in, viewerUser, onlyA)
	if w.Code != 200 {
		t.Fatalf("write: %d %s", w.Code, w.Body)
	}
	var rep struct{ Accepted, Rejected int }
	_ = json.Unmarshal(w.Body.Bytes(), &rep)
	if rep.Accepted != 1 || rep.Rejected != 1 {
		// A reserved label is refused, not rewritten.
		t.Fatalf("report %s", w.Body)
	}
	delete(in["metrics"].([]map[string]any)[0]["labels"].(map[string]string), "wmi_environment")
	w = call(t, private, "POST", "/api/observe/write", in, viewerUser, onlyA)
	_ = json.Unmarshal(w.Body.Bytes(), &rep)
	if w.Code != 200 || rep.Accepted != 2 {
		t.Fatalf("write: %d %s", w.Code, w.Body)
	}
	_ = m.Store.Flush(ctx)
	var env, src string
	_ = m.Store.DB.QueryRow(ctx, `SELECT environment_id, labels->>'wmi_source' FROM obs_series WHERE metric='backup_seconds'`).Scan(&env, &src)
	if env != envA || src != "automation" {
		t.Fatalf("stored %s %s", env, src)
	}
	delete(in, "environmentId")
	if w := call(t, private, "POST", "/api/observe/write", in, viewerUser, onlyA); w.Code != 403 {
		t.Fatalf("instance-level by a viewer: %d", w.Code)
	}
	if w := call(t, private, "POST", "/api/observe/write", in, adminUser, nil); w.Code != 200 {
		t.Fatalf("instance-level by an administrator: %d", w.Code)
	}
}

func remoteWriteBody(t *testing.T, metric string, labels map[string]string) []byte {
	t.Helper()
	ls := model.FromMap(labels).With(model.MetricName, metric)
	b, err := ingest.EncodeRemoteWrite(ingest.Batch{Series: []model.Series{{Labels: ls, Samples: []model.Sample{{T: time.Now().UnixMilli(), V: 1}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The Datadog agent's addresses: the key check, each kind of body and its
// compression, and what a token may send.
func TestDatadogPush(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	_, _ = db.Exec(ctx, `INSERT INTO environments VALUES($1,'web-a')`, envA)
	private, public := mux(m)
	_, tok := newIngestToken(t, private, []string{"metrics", "logs"}, envA)
	_, mtok := newIngestToken(t, private, []string{"metrics"}, envA)
	for key, code := range map[string]int{tok: 200, "wmi_ingest_nope": 403, "": 403} {
		if w := call(t, public, "GET", "/ingest/datadog/api/v1/validate?api_key="+key, nil, adminUser, nil); w.Code != code {
			t.Fatalf("validate %q: %d %s", key, w.Code, w.Body)
		}
	}
	now := strconv.FormatInt(time.Now().Unix(), 10)
	pack := func(encoding, body string) string {
		var b bytes.Buffer
		var w io.WriteCloser
		switch encoding {
		case "zstd":
			w, _ = zstd.NewWriter(&b)
		case "deflate":
			w = zlib.NewWriter(&b)
		default:
			return body
		}
		_, _ = w.Write([]byte(body))
		_ = w.Close()
		return b.String()
	}
	for _, c := range []struct {
		path, encoding, body, token string
		code                        int
	}{
		{"/api/v1/series", "deflate", `{"series":[{"metric":"dd.gauge","points":[[` + now + `,2]],"tags":["wmi_environment:elsewhere"]}]}`, tok, 202},
		{"/api/v2/series", "zstd", `{"series":[{"metric":"dd.count","type":1,"points":[{"timestamp":` + now + `,"value":4}]}]}`, tok, 202},
		{"/api/v1/check_run", "", `[{"check":"up","status":0,"timestamp":` + now + `}]`, tok, 202},
		{"/api/v2/logs", "zstd", `[{"message":"dd log","service":"web"}]`, tok, 202},
		{"/intake/", "", `{"events":{"api":[{"msg_title":"dd event","timestamp":` + now + `}]}}`, tok, 202},
		{"/intake/", "", `{"events":{"api":[{"msg_title":"left out","timestamp":` + now + `}]}}`, mtok, 202},
		{"/api/v2/logs", "", `[{"message":"refused"}]`, mtok, 403},
		{"/api/v1/series", "", `{"series":[]}`, "wmi_ingest_nope", 403},
		{"/api/v1/series", "", `nonsense`, tok, 400},
		{"/api/v2/series", "zstd", "not zstd", tok, 400},
	} {
		body := c.body
		if body != "not zstd" {
			body = pack(c.encoding, body)
		}
		w := pushTo(public, "/ingest/datadog"+c.path, "application/json", body, map[string]string{"DD-API-KEY": c.token, "Content-Encoding": c.encoding})
		if w.Code != c.code {
			t.Fatalf("%s: %d %s, want %d", c.path, w.Code, w.Body, c.code)
		}
	}
	_ = m.Store.Flush(ctx)
	var series, logs int
	_ = m.Store.DB.QueryRow(ctx, `SELECT count(*) FROM obs_series WHERE metric IN ('dd_gauge','dd_count','datadog_service_check') AND environment_id=$1 AND labels->>'wmi_source'='datadog'`, envA).Scan(&series)
	_ = m.Store.DB.QueryRow(ctx, `SELECT count(*) FROM obs_logs WHERE body IN ('dd log','dd event','left out','refused')`).Scan(&logs)
	if series != 3 || logs != 2 {
		t.Fatalf("%d series and %d logs stored, want 3 and 2", series, logs)
	}
	// A preview starts counts from nothing and stores nothing.
	pv := call(t, private, "POST", "/api/observe/ingest-sources/preview", map[string]any{"protocol": "datadog", "body": `{"series":[{"metric":"dd.count","type":"count","points":[[` + now + `,4]]}]}`}, adminUser, nil)
	if pv.Code != 200 || !strings.Contains(pv.Body.String(), `"metric":"dd_count"`) || !strings.Contains(pv.Body.String(), `"value":4`) {
		t.Fatalf("preview: %d %s", pv.Code, pv.Body)
	}
}
