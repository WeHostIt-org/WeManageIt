package plugins

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// TestAPI4 runs the API 4 example plugin (web/tests/fixtures/plugin-api4)
// with two named connections: files, events from polling and from a
// verified webhook with their alerts, triggers and audit, Flow steps with
// checked inputs and outputs, contributions and the bundle cache.
func TestAPI4(t *testing.T) {
	m, db := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	m.BundleDir = t.TempDir()
	ctx := context.Background()
	for _, s := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
	} {
		if _, err := db.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','admin')`, admin.ID, admin.Username); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var raised []Alert
	var resolved []string
	var fired []FiredEvent
	m.Host = Host{
		Raise: func(_ context.Context, _ string, a Alert) error {
			mu.Lock()
			defer mu.Unlock()
			raised = append(raised, a)
			return nil
		},
		Resolve: func(_ context.Context, key, message string) error {
			mu.Lock()
			defer mu.Unlock()
			resolved = append(resolved, key+": "+message)
			return nil
		},
		Fire: func(_ context.Context, e FiredEvent) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			fired = append(fired, e)
			return 1, nil
		},
		PublicURL: func(context.Context) string { return "https://manage.example.com" },
	}
	b, err := pluginkit.Load(os.DirFS("../../../web/tests/fixtures/plugin-api4"))
	if err != nil {
		t.Fatal(err)
	}
	p := installBundle(t, m, b)
	conns := map[string]string{}
	for _, name := range []string{"Main", "Spare"} {
		w := serve(t, m.saveNamedConnection, "POST", "/", NamedConnectionInput{Name: name, Values: map[string]string{"instance": strings.ToLower(name)}}, map[string]string{"id": p.ID})
		if w.Code != 200 {
			t.Fatalf("connection: %d %s", w.Code, w.Body)
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		conns[name] = out["id"].(string)
	}
	call := func(conn, handler string, args map[string]any) (*httptest.ResponseRecorder, Result) {
		t.Helper()
		w := serve(t, m.call, "POST", "/", CallInput{Args: args, Connection: conn}, map[string]string{"id": p.ID, "handler": handler})
		var res Result
		json.Unmarshal(w.Body.Bytes(), &res)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", handler, w.Code, w.Body)
		}
		return w, res
	}
	if _, res := call(conns["Main"], "seed", nil); res.Error != "" {
		t.Fatalf("seed: %s %s", res.Error, res.Logs)
	}

	// Files: bytes and text become checked downloads, and each is audited.
	_, res := call(conns["Main"], "invoicePdf", map[string]any{"invoiceId": "inv-7"})
	var pdf struct{ File File }
	json.Unmarshal(res.Result, &pdf)
	content, _ := base64.StdEncoding.DecodeString(pdf.File.Base64)
	if res.Error != "" || pdf.File.Name != "inv-7.pdf" || pdf.File.Type != "application/pdf" || !strings.HasPrefix(string(content), "%PDF-1.4") || pdf.File.Size != len(content) {
		t.Fatalf("pdf: %s %+v", res.Error, pdf.File)
	}
	_, res = call(conns["Main"], "attachment", map[string]any{"ticketId": "t2", "n": 1})
	if !strings.Contains(string(res.Result), `"name":"t2-1.log","type":"text/plain"`) {
		t.Fatalf("attachment: %s %s", res.Result, res.Error)
	}
	var outcome string
	db.QueryRow(ctx, `SELECT outcome FROM audit WHERE action='plugin.call' AND resource=$1`, p.ID+"/invoicePdf").Scan(&outcome)
	if outcome != "success; file inv-7.pdf (application/pdf, "+jsonNumber(len(content))+" bytes)" {
		t.Fatalf("file audit: %q", outcome)
	}

	// Polling: each connection with its cursor; events once, with alerts
	// and triggers, and each in Activity.
	started := map[string]bool{}
	var running sync.Map
	poll := func() {
		t.Helper()
		db.Exec(ctx, `UPDATE plugin_event_sources SET last_at='-infinity', ok=NULL WHERE source='tickets'`)
		m.backgroundTick(ctx, started, &running)
		deadline := time.Now().Add(60 * time.Second)
		for {
			var done int
			db.QueryRow(ctx, `SELECT count(*) FROM plugin_event_sources WHERE source='tickets' AND ok IS NOT NULL`).Scan(&done)
			if done == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("polling did not finish")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	poll()
	var pollErrors string
	db.QueryRow(ctx, `SELECT string_agg(error,'|') FROM plugin_event_sources WHERE NOT ok`).Scan(&pollErrors)
	if pollErrors != "" {
		t.Fatalf("poll errors: %s", pollErrors)
	}
	events := func() []string {
		rows, _ := db.Query(ctx, `SELECT type||':'||key||':'||resolve FROM plugin_events ORDER BY type,key`)
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	want := "invoiceOverdue:inv-7:false|ticketAwaitingReply:t1:true|ticketAwaitingReply:t2:false|ticketOpened:t1:false|ticketOpened:t2:false"
	if got := strings.Join(events(), "|"); got != want {
		t.Fatalf("events:\n%s\nwant\n%s", got, want)
	}
	var cursor string
	db.QueryRow(ctx, `SELECT cursor::text FROM plugin_event_sources WHERE connection=$1 AND source='tickets'`, conns["Main"]).Scan(&cursor)
	mu.Lock()
	if cursor != "2" || len(raised) != 2 || len(resolved) != 1 || len(fired) != 5 {
		t.Fatalf("cursor %s raised %+v resolved %v fired %d", cursor, raised, resolved, len(fired))
	}
	var awaiting Alert
	for _, a := range raised {
		if a.Type == "ticketAwaitingReply" {
			awaiting = a
		}
	}
	if awaiting.Key != "plugin:"+p.ID+":event:ticketAwaitingReply:"+conns["Main"]+":t2" || awaiting.Level != "warning" || !strings.Contains(awaiting.Message, "waited") {
		t.Fatalf("awaiting alert: %+v", awaiting)
	}
	var opened FiredEvent
	for _, e := range fired {
		if e.Event == "ticketOpened" && e.Key == "t2" {
			opened = e
		}
	}
	if opened.ConnectionName != "Main" || opened.PluginName != "Fixture Desk" || !strings.Contains(string(opened.Data), `"subject":"Server unreachable"`) {
		t.Fatalf("fired: %+v", opened)
	}
	mu.Unlock()
	// Polling again finds nothing new: the events carry IDs.
	poll()
	mu.Lock()
	if len(events()) != 5 || len(fired) != 5 {
		t.Fatalf("a second poll repeated events: %v", events())
	}
	mu.Unlock()
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='plugin.event'`).Scan(&audited)
	if audited != 5 {
		t.Fatalf("%d events audited", audited)
	}

	// Webhooks: unknown until a secret is made; Core checks the secret
	// before the handler runs.
	hook := func(conn, signature string, body string) (int, string) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("X-Signature", signature)
		r.SetPathValue("plugin", p.ID)
		r.SetPathValue("source", "service")
		r.SetPathValue("conn", conn)
		m.webhook(w, r)
		return w.Code, w.Body.String()
	}
	accepted := `{"event":"OrderAccepted","orderId":"o9","product":"vps-small","clientId":"c1"}`
	if code, _ := hook(conns["Main"], "sha256=00", accepted); code != 404 {
		t.Fatalf("a webhook without a secret: %d", code)
	}
	w := serve(t, m.rotateSecret, "POST", "/", SecretInput{Connection: conns["Main"]}, map[string]string{"id": p.ID, "source": "service"})
	var secret WebhookSecret
	json.Unmarshal(w.Body.Bytes(), &secret)
	if w.Code != 200 || len(secret.Secret) != 64 || secret.URL != "https://manage.example.com/hooks/plugin-events/"+p.ID+"/service/"+conns["Main"] {
		t.Fatalf("secret: %d %s", w.Code, w.Body)
	}
	sign := func(body string) string {
		mac := hmac.New(sha256.New, []byte(secret.Secret))
		mac.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	if code, _ := hook(conns["Main"], sign(accepted+" "), accepted); code != 401 {
		t.Fatalf("a wrong signature: %d", code)
	}
	if code, _ := hook(conns["Spare"], sign(accepted), accepted); code != 404 {
		t.Fatalf("another connection's address has no secret: %d", code)
	}
	if code, body := hook(conns["Main"], sign(accepted), accepted); code != 200 || !strings.Contains(body, `"accepted":1`) {
		t.Fatalf("webhook: %d %s", code, body)
	}
	if code, body := hook(conns["Main"], sign(accepted), accepted); code != 200 || !strings.Contains(body, `"accepted":0`) {
		t.Fatalf("a repeated webhook: %d %s", code, body)
	}
	failed := `{"event":"AfterModuleCreateFailed","serviceId":"s4","error":"no IPs left"}`
	if code, _ := hook(conns["Main"], strings.TrimPrefix(sign(failed), "sha256="), failed); code != 200 {
		t.Fatalf("module create failed: %d", code)
	}
	ignored := `{"event":"ClientLogin"}`
	if code, body := hook(conns["Main"], sign(ignored), ignored); code != 202 || body != `{"ignored":"ClientLogin"}`+"\n" {
		t.Fatalf("the handler's own answer: %d %q", code, body)
	}
	mu.Lock()
	last := raised[len(raised)-1]
	if last.Level != "critical" || last.Message != "no IPs left" || fired[len(fired)-2].Event != "orderAccepted" || !strings.Contains(string(fired[len(fired)-2].Data), `"orderId":"o9"`) {
		t.Fatalf("webhook events: %+v %+v", last, fired[len(fired)-2])
	}
	mu.Unlock()
	var rejected int
	db.QueryRow(ctx, `SELECT rejected FROM plugin_event_sources WHERE source='service' AND connection=$1`, conns["Main"]).Scan(&rejected)
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='plugin.webhook.rejected'`).Scan(&audited)
	if rejected != 1 || audited != 1 {
		t.Fatalf("rejections %d, audited %d", rejected, audited)
	}
	w = serve(t, m.listSources, "GET", "/", nil, map[string]string{"id": p.ID})
	var sources []SourceState
	json.Unmarshal(w.Body.Bytes(), &sources)
	if len(sources) != 4 || strings.Contains(w.Body.String(), secret.Secret) {
		t.Fatalf("sources: %s", w.Body)
	}
	for _, s := range sources {
		if s.Source == "service" && s.Connection == conns["Main"] && (!s.SecretSet || s.Events != 2 || s.Rejected != 1 || s.Header != "X-Signature") {
			t.Fatalf("webhook state: %+v", s)
		}
	}
	w = serve(t, m.listEvents, "GET", "/?limit=3", nil, map[string]string{"id": p.ID})
	if !strings.Contains(w.Body.String(), `"label":"Module create failed"`) || !strings.Contains(w.Body.String(), `"connectionName":"Main"`) {
		t.Fatalf("events: %s", w.Body)
	}

	// Flow steps: inputs checked and coerced, outputs checked, as an
	// active administrator, audited.
	out, err := m.RunFlowStep(ctx, admin, "plugin:"+p.ID+":create-order", "Main", map[string]any{"clientId": "c1", "product": "vps-large", "quantity": "2"}, "run-1/a")
	if err != nil || !strings.Contains(jsonString(out), `"orderId":"o1"`) || !strings.Contains(jsonString(out), `"total":96`) {
		t.Fatalf("create order: %v %v", out, err)
	}
	for name, c := range map[string]struct {
		ref, conn string
		args      map[string]any
		want      string
	}{
		"required":    {"create-order", "Main", map[string]any{"product": "vps-small"}, "Client ID is required"},
		"option":      {"create-order", "Main", map[string]any{"clientId": "c1", "product": "gold"}, "Product must be one of its options"},
		"number":      {"create-order", "Main", map[string]any{"clientId": "c1", "product": "vps-small", "quantity": "many"}, "Quantity must be a number"},
		"undeclared":  {"create-order", "Main", map[string]any{"clientId": "c1", "product": "vps-small", "coupon": "x"}, `takes no input "coupon"`},
		"connection":  {"create-order", "", map[string]any{"clientId": "c1", "product": "vps-small"}, "Choose one of Fixture Desk's connections"},
		"unknown":     {"refund", "Main", nil, `has no Flow step "refund"`},
		"handler":     {"accept-order", "Main", map[string]any{"orderId": "o7"}, "There is no order o7"},
		"other conn":  {"create-order", "Spare", map[string]any{"clientId": "c1", "product": "vps-small"}, "There is no client c1"},
		"no such one": {"create-order", "Nope", map[string]any{"clientId": "c1", "product": "vps-small"}, `has no connection "Nope"`},
	} {
		if _, err := m.RunFlowStep(ctx, admin, "plugin:"+p.ID+":"+c.ref, c.conn, c.args, "run-1/b"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := m.RunFlowStep(ctx, platform.User{ID: platform.ID(), Username: "eve", Role: "admin"}, "plugin:"+p.ID+":accept-order", "Main", map[string]any{"orderId": "o1"}, "run-2/a"); err == nil {
		t.Fatal("a Flow step must run for an active administrator")
	}
	if err := m.CheckFlowStep(ctx, "plugin:"+p.ID+":accept-order", conns["Spare"]); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='plugin.call' AND resource=$1`, p.ID+"/createOrder").Scan(&audited)
	// The calls that reached the plugin, not the inputs Core refused.
	if audited != 2 {
		t.Fatalf("flow steps audited %d times", audited)
	}

	// Contributions: Flow steps, events for triggers and the alerts events
	// raise.
	list, err := m.Contributions(ctx)
	kinds := map[string]int{}
	for _, c := range list {
		kinds[c.Kind]++
		if c.Kind == "flowStep" && c.ID == "plugin:"+p.ID+":create-order" && (len(c.Fields) != 3 || len(c.Outputs) != 2 || len(c.Connections) != 2) {
			t.Fatalf("flow step contribution: %+v", c)
		}
	}
	if err != nil || kinds["flowStep"] != 2 || kinds["event"] != 5 || kinds["alert"] != 3 {
		t.Fatalf("contributions %v %v", kinds, err)
	}
	if m.CheckEvent(ctx, p.ID, "orderAccepted") != nil || m.CheckEvent(ctx, p.ID, "orderShipped") == nil {
		t.Fatal("CheckEvent")
	}

	// One extracted copy of the bundle served every call.
	entries, _ := os.ReadDir(m.BundleDir)
	if len(entries) != 1 {
		t.Fatalf("bundle copies: %d", len(entries))
	}

	// Removing a connection drops its webhook secret; uninstalling drops
	// events and sources.
	serve(t, m.removeNamedConnection, "DELETE", "/", nil, map[string]string{"id": p.ID, "conn": conns["Main"]})
	if code, _ := hook(conns["Main"], sign(accepted), accepted); code != 404 {
		t.Fatalf("a removed connection's webhook: %d", code)
	}
	serve(t, m.uninstall, "DELETE", "/", nil, map[string]string{"id": p.ID})
	var left int
	db.QueryRow(ctx, `SELECT (SELECT count(*) FROM plugin_events)+(SELECT count(*) FROM plugin_event_sources)`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d event rows left", left)
	}
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestNormalizeFile(t *testing.T) {
	for name, c := range map[string]struct{ in, want, problem string }{
		"no file":    {`{"message":"hi"}`, `{"message":"hi"}`, ""},
		"text":       {`{"file":{"name":"a.txt","type":"text/plain; charset=utf-8","text":"hi"}}`, `{"file":{"name":"a.txt","type":"text/plain","base64":"aGk=","size":2}}`, ""},
		"html":       {`{"file":{"name":"x.html","type":"text/html","text":"<script>"}}`, `"type":"application/octet-stream"`, ""},
		"svg":        {`{"file":{"name":"x.svg","type":"image/svg+xml","text":"<svg/>"}}`, `"type":"application/octet-stream"`, ""},
		"path":       {`{"file":{"name":"..\\..\\etc/pass\"wd","type":"","base64":"aGk="}}`, `"name":"passwd","type":"application/octet-stream"`, ""},
		"empty name": {`{"file":{"name":"..","text":""}}`, `"name":"download"`, ""},
		"base64":     {`{"file":{"name":"a","base64":"***"}}`, "", "not valid base64"},
		"both":       {`{"file":{"name":"a","base64":"aGk=","text":"hi"}}`, "", "one of bytes, base64 or text"},
		"bytes":      {`{"file":{"name":"a","bytes":{"0":1}}}`, "", "must be a Uint8Array"},
		"large":      {`{"file":{"name":"a","text":"` + strings.Repeat("x", maxFile+1) + `"}}`, "", "larger than 5 MiB"},
	} {
		out, _, err := normalizeFile(json.RawMessage(c.in))
		switch {
		case c.problem != "" && (err == nil || !strings.Contains(err.Error(), c.problem)):
			t.Errorf("%s: %v", name, err)
		case c.problem == "" && (err != nil || !strings.Contains(string(out), c.want)):
			t.Errorf("%s: %s %v", name, out, err)
		}
	}
}

func TestVerifyWebhook(t *testing.T) {
	req := func(header, value, query string) *http.Request {
		r := httptest.NewRequest("POST", "/"+query, nil)
		if header != "" {
			r.Header.Set(header, value)
		}
		return r
	}
	token := &pluginkit.Webhook{Verify: "token"}
	named := &pluginkit.Webhook{Verify: "token", Header: "X-Token"}
	query := &pluginkit.Webhook{Verify: "query"}
	for name, c := range map[string]struct {
		h    *pluginkit.Webhook
		r    *http.Request
		want bool
	}{
		"bearer":         {token, req("Authorization", "Bearer s3", ""), true},
		"bearer case":    {token, req("Authorization", "bearer s3", ""), true},
		"bearer wrong":   {token, req("Authorization", "Bearer s4", ""), false},
		"bearer missing": {token, req("", "", ""), false},
		"no bearer":      {token, req("Authorization", "s3", ""), false},
		"header":         {named, req("X-Token", "s3", ""), true},
		"header wrong":   {named, req("Authorization", "Bearer s3", ""), false},
		"query":          {query, req("", "", "?token=s3"), true},
		"query empty":    {query, req("", "", "?token="), false},
	} {
		if got := verifyWebhook(c.h, "s3", c.r, nil); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestStepOutputs(t *testing.T) {
	outs := []pluginkit.Output{{Key: "id", Label: "ID", Type: "string"}, {Key: "n", Label: "N", Type: "number"}, {Key: "tags", Label: "Tags", Type: "list"}}
	if err := stepOutputs(outs, map[string]any{"id": "a", "n": 1.0, "tags": []any{}, "extra": true}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []any{nil, "a", map[string]any{"id": "a", "n": "1", "tags": []any{}}, map[string]any{"id": "a", "n": 1.0}} {
		if stepOutputs(outs, bad) == nil {
			t.Errorf("%v must fail", bad)
		}
	}
}
